package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"gopkg.in/yaml.v3"
)

// DefaultServerAddr is the built-in production server address used for the
// "default" environment when no config file exists.
// Overridden at build time via -ldflags:
//
//	-X github.com/kerynex/kerynex-cli/internal/config.DefaultServerAddr=https://...
var DefaultServerAddr = "https://kerynex.codectn.com"

// Environment holds server connection settings for one environment.
type Environment struct {
	ServerAddr string `yaml:"server_addr"`
}

// Config holds global settings and multi-environment definitions.
// Per-account data lives under RootDir/servers/<scope>/accounts/<identity>/.
type Config struct {
	Login        LoginOptions            `yaml:"-"`
	ActiveEnv    string                  `yaml:"active_env"`
	LogLevel     string                  `yaml:"log_level"`
	Environments map[string]*Environment `yaml:"environments"`

	// RootDir is the resolved ~/.kerynex path. Not serialized.
	RootDir string `yaml:"-"`
	// configPath is the file this config was loaded from. Not serialized.
	configPath string `yaml:"-"`
	// accountOverride is an in-memory active account override (not persisted).
	accountOverride string `yaml:"-"`
}

// ServerAddr returns the server address for the active environment.
func (c *Config) ServerAddr() string {
	if env, ok := c.Environments[c.ActiveEnv]; ok && env != nil {
		return env.ServerAddr
	}
	return DefaultServerAddr
}

// AccountEntry represents a known account in the registry.
type AccountEntry struct {
	Identity     string             `yaml:"identity"` // e.g., "user_10001"
	IdentityType apiv1.IdentityType `yaml:"identity_type"`
	RawValue     string             `yaml:"raw_value"` // original value, e.g., "+12025550101"
	UserID       int32              `yaml:"user_id"`
	Nickname     string             `yaml:"nickname,omitempty"`
}

// AccountsRegistry tracks all known accounts and the active one.
type AccountsRegistry struct {
	Active   string          `yaml:"active"`   // identity key of active account
	Accounts []*AccountEntry `yaml:"accounts"` // all known accounts
}

// Load reads the global config from ~/.kerynex/config.yaml.
// If configPath is empty, uses the default location.
// Creates default config file if it doesn't exist.
func Load(configPath string) (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get home dir: %w", err)
	}
	rootDir := filepath.Join(home, ".kerynex")

	cfg := &Config{
		ActiveEnv: "default",
		LogLevel:  "info",
		Environments: map[string]*Environment{
			"default": {ServerAddr: DefaultServerAddr},
		},
		RootDir: rootDir,
	}

	if configPath == "" {
		configPath = filepath.Join(rootDir, "config.yaml")
	}
	cfg.configPath = configPath

	data, err := os.ReadFile(configPath) //nolint:gosec // configPath is derived from user home dir
	if err != nil {
		if os.IsNotExist(err) {
			// Create default config file.
			if mkErr := os.MkdirAll(rootDir, 0700); mkErr != nil {
				return nil, fmt.Errorf("create root dir: %w", mkErr)
			}
			if wErr := cfg.Save(); wErr != nil {
				return nil, fmt.Errorf("write default config: %w", wErr)
			}
			return cfg, nil
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	for _, env := range cfg.Environments {
		if env == nil || ValidateServer(env.ServerAddr) != nil {
			return nil, fmt.Errorf("invalid environment server address")
		}
	}
	if cfg.Environments[cfg.ActiveEnv] == nil {
		return nil, fmt.Errorf("unknown active environment")
	}
	cfg.RootDir = rootDir
	cfg.configPath = configPath
	return cfg, nil
}

// Save writes the config to the stored config path.
func (c *Config) Save() error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return WritePrivateFile(c.configPath, data)
}

// SetActiveEnv switches the active environment and persists the change.
func (c *Config) SetActiveEnv(name string) error {
	if _, ok := c.Environments[name]; !ok {
		return fmt.Errorf("environment %q does not exist", name)
	}
	c.ActiveEnv = name
	return c.Save()
}

// AddEnvironment creates a new environment with the given server address.
func (c *Config) AddEnvironment(name, serverAddr string) error {
	if _, ok := c.Environments[name]; ok {
		return fmt.Errorf("environment %q already exists", name)
	}
	if err := ValidateServer(serverAddr); err != nil {
		return err
	}
	c.Environments[name] = &Environment{ServerAddr: serverAddr}
	return c.Save()
}

// RemoveEnvironment deletes an environment. Cannot delete the active env.
func (c *Config) RemoveEnvironment(name string) error {
	if name == c.ActiveEnv {
		return fmt.Errorf("cannot delete active environment %q; switch first", name)
	}
	if _, ok := c.Environments[name]; !ok {
		return fmt.Errorf("environment %q does not exist", name)
	}
	delete(c.Environments, name)
	return c.Save()
}

// ListEnvironments returns all environment names.
func (c *Config) ListEnvironments() []string {
	names := make([]string, 0, len(c.Environments))
	for name := range c.Environments {
		names = append(names, name)
	}
	return names
}

// --- Environment-scoped paths ---

// envDir returns the data directory for the active environment.
func (c *Config) envDir() string {
	// Environment names may be reused, and separate servers can assign the same user ID.
	scope := sha256.Sum256([]byte(c.ActiveEnv + "\x00" + strings.TrimRight(c.ServerAddr(), "/")))
	return filepath.Join(c.RootDir, "servers", hex.EncodeToString(scope[:]))
}

// EnvDir returns the data directory for the active environment (public).
func (c *Config) EnvDir() string {
	return c.envDir()
}

// AccountsDir returns the accounts directory for the active environment.
func (c *Config) AccountsDir() string {
	return filepath.Join(c.envDir(), "accounts")
}

// LogPath returns the global log file path for the active environment.
// Used before a specific account is known.
func (c *Config) LogPath() string {
	return filepath.Join(c.envDir(), "kerynex-cli.log")
}

// AccountLogPath returns the log file path scoped to a specific account.
func (c *Config) AccountLogPath(identity string) string {
	return filepath.Join(c.AccountDir(identity), "kerynex-cli.log")
}

// SetLogLevel updates the log level and persists the change.
func (c *Config) SetLogLevel(level string) error {
	c.LogLevel = level
	return c.Save()
}

// AccountDir returns the data directory for a specific account identity.
func (c *Config) AccountDir(identity string) string {
	return filepath.Join(c.AccountsDir(), identity)
}

// AccountDBPath returns the SQLite database path for a specific account.
func (c *Config) AccountDBPath(identity string) string {
	return filepath.Join(c.AccountDir(identity), "kerynex.db")
}

// AccountDownloadsDir returns the downloads directory for a specific account.
func (c *Config) AccountDownloadsDir(identity string) string {
	return filepath.Join(c.AccountDir(identity), "downloads")
}

// DeviceID returns a stable device identifier for this machine.
// Generated once and persisted to ~/.kerynex/device_id.
func (c *Config) DeviceID() string {
	p := filepath.Join(c.RootDir, "device_id")
	data, err := os.ReadFile(p) //nolint:gosec // path derived from user home dir
	if err == nil {
		id := strings.TrimSpace(string(data))
		if id != "" {
			return id
		}
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := "tui-" + hex.EncodeToString(b)
	_ = os.MkdirAll(c.RootDir, 0700)
	_ = WritePrivateFile(p, []byte(id))
	return id
}

// AccountLockPath returns the lock file path for a specific account.
func (c *Config) AccountLockPath(identity string) string {
	return filepath.Join(c.AccountDir(identity), "kerynex.lock")
}

// Account keys use the authenticated ID, independent of login aliases.

func IdentityKey(userID int32) string {
	return fmt.Sprintf("user_%d", userID)
}

// --- Accounts registry (per-environment) ---

func (c *Config) registryPath() string {
	return filepath.Join(c.envDir(), "accounts.yaml")
}

// LoadRegistry loads the accounts registry. Returns empty registry if file doesn't exist.
func (c *Config) LoadRegistry() (*AccountsRegistry, error) {
	if err := checkPath(c.registryPath(), false); err != nil {
		return nil, err
	}
	reg := &AccountsRegistry{}
	data, err := os.ReadFile(c.registryPath()) //nolint:gosec // path derived from user home dir
	if err != nil {
		if os.IsNotExist(err) {
			return reg, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(data, reg); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, a := range reg.Accounts {
		if a == nil || a.UserID <= 0 || a.Identity != IdentityKey(a.UserID) || seen[a.Identity] {
			return nil, fmt.Errorf("invalid account registry entry")
		}
		seen[a.Identity] = true
	}
	if reg.Active != "" && !seen[reg.Active] {
		return nil, fmt.Errorf("invalid active account")
	}
	return reg, nil
}

// SaveRegistry persists the accounts registry.
func (c *Config) SaveRegistry(reg *AccountsRegistry) error {
	if err := os.MkdirAll(c.envDir(), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(reg)
	if err != nil {
		return err
	}
	return WritePrivateFile(c.registryPath(), data)
}

// UpsertAccount adds or updates an account in the registry and sets it as active.
func (c *Config) UpsertAccount(entry *AccountEntry) error {
	if entry == nil || entry.UserID <= 0 || entry.Identity != IdentityKey(entry.UserID) {
		return fmt.Errorf("invalid account registry entry")
	}
	lock, err := c.lockRegistry()
	if err != nil {
		return err
	}
	defer lock()
	if err := checkPath(c.AccountDir(entry.Identity), true); err != nil {
		return err
	}
	reg, err := c.LoadRegistry()
	if err != nil {
		return err
	}

	found := false
	for i, a := range reg.Accounts {
		if a.Identity == entry.Identity {
			reg.Accounts[i] = entry
			found = true
			break
		}
	}
	if !found {
		reg.Accounts = append(reg.Accounts, entry)
	}
	reg.Active = entry.Identity

	// Ensure account directory exists.
	if err := os.MkdirAll(c.AccountDir(entry.Identity), 0700); err != nil {
		return err
	}

	return c.SaveRegistry(reg)
}

// ActiveAccount returns the currently active account, or nil if none.
func (c *Config) ActiveAccount() (*AccountEntry, error) {
	reg, err := c.LoadRegistry()
	if err != nil {
		return nil, err
	}
	active := reg.Active
	if c.accountOverride != "" {
		active = c.accountOverride
	}
	return reg.resolve(active)
}

// An alias can be reassigned. Never guess between cached accounts.
func (reg *AccountsRegistry) resolve(selector string) (*AccountEntry, error) {
	if selector == "" {
		return nil, nil
	}
	for _, a := range reg.Accounts {
		if a.Identity == selector {
			return a, nil
		}
	}
	var match *AccountEntry
	for _, a := range reg.Accounts {
		if a.RawValue == selector {
			if match != nil {
				return nil, fmt.Errorf("ambiguous account, specify a user_<id> key")
			}
			match = a
		}
	}
	return match, nil
}

// ListAccounts returns all known accounts.
func (c *Config) ListAccounts() ([]*AccountEntry, error) {
	reg, err := c.LoadRegistry()
	if err != nil {
		return nil, err
	}
	return reg.Accounts, nil
}

// SetActiveAccount switches the active account by identity key and persists the change.
// Accepts identity key or raw value (phone/email).
func (c *Config) SetActiveAccount(identity string) error {
	lock, err := c.lockRegistry()
	if err != nil {
		return err
	}
	defer lock()
	reg, err := c.LoadRegistry()
	if err != nil {
		return err
	}
	entry, err := reg.resolve(identity)
	if err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("account not found in this environment")
	}
	reg.Active = entry.Identity
	return c.SaveRegistry(reg)
}

// OverrideActiveAccount sets an in-memory account override for this session.
// This does not persist to the registry file.
func (c *Config) OverrideActiveAccount(identity string) {
	c.accountOverride = identity
}
