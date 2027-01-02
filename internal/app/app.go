package app

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kerynex/kerynex-cli/internal/config"
	"github.com/kerynex/kerynex-cli/internal/logging"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/service"
	"github.com/kerynex/kerynex-cli/internal/store"
	"github.com/kerynex/kerynex-cli/internal/ui"
	"github.com/kerynex/kerynex-cli/internal/version"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// ServiceRegistry holds all service instances for dependency injection.
// UI models receive this instead of individual service references.
type ServiceRegistry struct {
	Auth    *service.AuthService
	Sync    *service.SyncEngine
	Message *service.MessageService
	Conv    *service.ConversationService
	Contact *service.ContactService
	Group   *service.GroupService
	Profile *service.ProfileService
	Media   *service.MediaService
}

// Options configures optional App behavior.
type Options struct {
	// ForceLogin skips auto-login and shows the login page.
	ForceLogin bool
	// AccountOverride sets an in-memory account override (not persisted).
	AccountOverride string
	// LogLevelOverride overrides the config log level.
	LogLevelOverride string
}

// App manages the kerynex-cli application lifecycle: initialization,
// TUI execution, account switching, and graceful shutdown.
type App struct {
	cfg       *config.Config
	rpc       *tuinet.RPCClient
	ws        *tuinet.WSClient
	store     *store.Store
	logWriter *logging.SwitchableWriter
	services  *ServiceRegistry

	tokenStore *tuinet.TokenStore
	opts       Options

	// tmpDBPath is the pre-login temporary DB path, cleaned up on shutdown.
	tmpDBPath string
}

// New creates an App with the given config and options.
// It does not start the TUI; call Run for that.
func New(cfg *config.Config, opts Options) (*App, error) {
	if opts.AccountOverride != "" {
		cfg.OverrideActiveAccount(opts.AccountOverride)
	}
	if opts.LogLevelOverride != "" {
		cfg.LogLevel = opts.LogLevelOverride
	}
	return &App{cfg: cfg, opts: opts}, nil
}

// Run initializes all dependencies and starts the TUI program.
// It blocks until the TUI exits, then returns any error.
func (a *App) Run(ctx context.Context) error {
	if err := config.ValidateServer(a.cfg.ServerAddr()); err != nil {
		return err
	}
	guard, err := a.cfg.LockCache(true)
	if err != nil {
		return err
	}
	defer func() { _ = guard.Close() }()
	if err := os.MkdirAll(a.cfg.AccountsDir(), 0700); err != nil {
		return fmt.Errorf("create accounts dir: %w", err)
	}

	// Set up file-based logging (TUI occupies stdout).
	if err := a.initLogging(); err != nil {
		return err
	}
	defer func() { _ = a.logWriter.Close() }()

	slog.Info("kerynex-cli starting",
		"env", a.cfg.ActiveEnv,
		"server", a.cfg.ServerAddr(),
		"log_level", a.cfg.LogLevel,
	)

	// Initialize RPC client.
	a.tokenStore = tuinet.NewTokenStore()
	a.rpc = tuinet.NewRPCClient(a.cfg.ServerAddr(), a.tokenStore, tuinet.RPCCallbacks{})

	// Fetch WS URL from server via GetClientConfig.
	wsURL, login, err := a.rpc.Discover(ctx)
	a.cfg.Login = login
	if err != nil {
		slog.Warn("gateway discovery failed, will retry on connection", "err", err)
		wsURL = ""
	}

	// Open a pre-login temporary DB.
	a.tmpDBPath = filepath.Join(a.cfg.AccountsDir(), "tmp_kerynex.db")
	a.store, err = store.Open(a.tmpDBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer a.cleanupTmpDB()

	// Initialize WebSocket client.
	a.ws = tuinet.NewWSClient(wsURL, a.tokenStore, &apiv1.DeviceInput{
		DeviceId:   a.cfg.DeviceID(),
		DeviceType: sharedv1.DeviceType_DEVICE_TYPE_CLI,
		DeviceName: "Kerynex TUI",
		AppVersion: version.GitVersion,
	}, tuinet.WSCallbacks{})
	a.ws.SetDiscovery(a.rpc)

	// Initialize services.
	a.services = a.buildServices()

	// Build root TUI model.
	appModel := ui.NewAppModel(
		a.store, a.cfg, a.rpc, a.ws, a.logWriter,
		a.services.Auth, a.services.Sync, a.services.Message,
		a.services.Conv, a.services.Contact, a.services.Group,
		a.services.Profile, a.services.Media,
	)
	if a.opts.ForceLogin {
		appModel.SkipAutoLogin = true
	}

	p := tea.NewProgram(&appModel, tea.WithAltScreen(), tea.WithReportFocus(), tea.WithMouseCellMotion())
	appModel.SetProgram(p)

	final, err := p.Run()
	if err != nil {
		return err
	}

	a.Shutdown()
	if model, ok := final.(ui.AppModel); ok && model.DeletedUser() > 0 {
		// Close the active account log and shared cache lock before the exclusive sweep.
		_ = a.logWriter.Close()
		_ = guard.Close()
		key := config.IdentityKey(model.DeletedUser())
		if err := a.cfg.ClearCache(key, false); err != nil {
			return fmt.Errorf("account deleted; close other clients and clear local cache for %s: %w", key, err)
		}
		fmt.Println("Account deleted. Local account data cleared.")
	}
	return nil
}

// Shutdown releases resources in reverse initialization order.
func (a *App) Shutdown() {
	// The AppModel.Shutdown handles WS close, DB close, and lock release.
	// We only need to handle anything not covered by the TUI model.
	slog.Info("app shutdown complete")
}

// SwitchAccount reopens the DB, switches the log file, and rebinds all
// services for the given account identity. Called after successful login.
func (a *App) SwitchAccount(identityKey string, userID int32) error {
	// Switch log output to account-specific file.
	if a.logWriter != nil {
		accountLogPath := a.cfg.AccountLogPath(identityKey)
		if err := a.logWriter.SwitchTo(accountLogPath); err != nil {
			slog.Warn("failed to switch log to account path", "err", err)
		} else {
			slog.Info("log switched to account", "identity", identityKey)
		}
	}

	// Open account-specific DB.
	accountDB, err := store.Open(a.cfg.AccountDBPath(identityKey))
	if err != nil {
		return fmt.Errorf("open account db: %w", err)
	}

	// Close old DB and swap.
	if a.store != nil {
		_ = a.store.Close()
	}
	a.store = accountDB

	// Rebind all services to the new DB.
	a.services.Sync.SetDB(accountDB)
	a.services.Sync.SetUserID(userID)
	a.services.Message.SetDB(accountDB)
	a.services.Message.SetUserID(userID)
	a.services.Conv.SetDB(accountDB)
	a.services.Contact.SetDB(accountDB)
	a.services.Group.SetDB(accountDB)
	a.services.Profile.SetDB(accountDB)
	a.services.Media = service.NewMediaService(a.rpc, a.cfg.AccountDownloadsDir(identityKey))

	return nil
}

// initLogging sets up file-based logging with a switchable writer.
func (a *App) initLogging() error {
	logPath := a.cfg.LogPath()
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600) //nolint:gosec // G304: log path from config
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	a.logWriter = logging.NewSwitchableWriter(logFile)

	level := logging.ParseLevel(a.cfg.LogLevel)
	logging.Setup(a.logWriter, level)

	// Route standard log output to the same file.
	log.SetOutput(a.logWriter)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.Lshortfile)
	return nil
}

// buildServices creates all service instances wired to the current RPC and store.
func (a *App) buildServices() *ServiceRegistry {
	return &ServiceRegistry{
		Auth:    service.NewAuthService(a.rpc, a.cfg),
		Sync:    service.NewSyncEngine(a.rpc, a.store),
		Message: service.NewMessageService(a.rpc, a.store, 0),
		Conv:    service.NewConversationService(a.rpc, a.store),
		Contact: service.NewContactService(a.rpc, a.store),
		Group:   service.NewGroupService(a.rpc, a.store),
		Profile: service.NewProfileService(a.rpc, a.store),
		Media:   service.NewMediaService(a.rpc, ""),
	}
}

// cleanupTmpDB removes the temporary pre-login database files.
func (a *App) cleanupTmpDB() {
	if a.store != nil {
		_ = a.store.Close()
	}
	if a.tmpDBPath != "" {
		_ = os.Remove(a.tmpDBPath)
		_ = os.Remove(a.tmpDBPath + "-wal")
		_ = os.Remove(a.tmpDBPath + "-shm")
	}
}
