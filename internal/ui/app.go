package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kerynex/kerynex-cli/internal/config"
	"github.com/kerynex/kerynex-cli/internal/logging"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/service"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

type appPage int

const (
	pageLogin appPage = iota
	pageMain
	pageContacts
	pageGroupInfo
	pageSearch
	pageProfile
)

// AppModel is the root Bubble Tea model that orchestrates all pages.
type AppModel struct {
	safety   *safetyPanel
	page     appPage
	prevPage appPage
	width    int
	height   int

	// Compact mode state: in compact layout, sidebar and chat are full-screen
	// pages that switch on Enter/Esc instead of showing side-by-side.
	compactShowChat bool

	// Sub-models.
	login     LoginModel
	sidebar   SidebarModel
	chat      ChatModel
	contacts  ContactListModel
	groupInfo GroupInfoModel
	statusBar StatusBarModel
	search    SearchModel
	profile   ProfileModel
	devices   devicePanel
	dialog    DialogModel
	toast     ToastModel

	// Services.
	authSvc    *service.AuthService
	syncEngine *service.SyncEngine
	msgSvc     *service.MessageService
	convSvc    *service.ConversationService
	contactSvc *service.ContactService
	groupSvc   *service.GroupService
	profileSvc *service.ProfileService
	mediaSvc   *service.MediaService
	rpc        *tuinet.RPCClient
	ws         *tuinet.WSClient
	db         *store.Store
	cfg        *config.Config
	logWriter  *logging.SwitchableWriter

	userID        int32
	identityKey   string
	ctx           context.Context
	cancelSession context.CancelFunc
	loggingOut    bool
	deletedUser   int32
	program       *tea.Program

	// Dedup: last mark-read state to avoid redundant RPCs.
	activity         tuiActivity
	lastMarkedConvID int64
	lastMarkedMsgID  int64

	// WS reconnect storm protection.
	wsConnected       bool
	warmStartInFlight bool

	// SkipAutoLogin forces the login page on startup (set by --login flag).
	SkipAutoLogin bool

	// accountLockFile holds the lock file handle for the active account directory.
	accountLockFile *os.File

	// pendingHighSurrogate holds a UTF-16 high surrogate from a previous
	// KeyMsg, waiting to be paired with the next low surrogate to form a
	// complete emoji/supplementary-plane rune. This is needed because
	// Windows Console sends emoji as two separate KEY_EVENT_RECORDs.
	pendingHighSurrogate rune
}

// SetProgram injects the tea.Program reference for async message bridging.
// Must be called after tea.NewProgram() but before Run().
func (m *AppModel) SetProgram(p *tea.Program) {
	m.program = p
}

// NewAppModel builds the root model.
func NewAppModel(
	db *store.Store,
	cfg *config.Config,
	rpc *tuinet.RPCClient,
	ws *tuinet.WSClient,
	logWriter *logging.SwitchableWriter,
	authSvc *service.AuthService,
	syncEngine *service.SyncEngine,
	msgSvc *service.MessageService,
	convSvc *service.ConversationService,
	contactSvc *service.ContactService,
	groupSvc *service.GroupService,
	profileSvc *service.ProfileService,
	mediaSvc *service.MediaService,
) AppModel {
	var login config.LoginOptions
	if cfg != nil {
		login = cfg.Login
	}
	return AppModel{
		page:       pageLogin,
		login:      newLoginModel(login),
		sidebar:    NewSidebarModel(db, 0),
		contacts:   NewContactListModel(db),
		groupInfo:  NewGroupInfoModel(db),
		statusBar:  NewStatusBarModel(),
		search:     NewSearchModel(),
		profile:    NewProfileModel(),
		dialog:     NewDialogModel(),
		toast:      NewToastModel(),
		authSvc:    authSvc,
		syncEngine: syncEngine,
		msgSvc:     msgSvc,
		convSvc:    convSvc,
		contactSvc: contactSvc,
		groupSvc:   groupSvc,
		profileSvc: profileSvc,
		mediaSvc:   mediaSvc,
		rpc:        rpc,
		ws:         ws,
		db:         db,
		cfg:        cfg,
		logWriter:  logWriter,
		ctx:        context.Background(),
	}
}

func (m AppModel) Init() tea.Cmd {
	if m.SkipAutoLogin {
		return m.login.Init()
	}
	return tea.Batch(m.login.Init(), m.tryAutoLogin())
}

// tryAutoLogin attempts to restore a previous session.
func (m AppModel) tryAutoLogin() tea.Cmd {
	return func() tea.Msg {
		userID, identityKey, err := m.authSvc.TryAutoLogin(m.ctx)
		if err != nil {
			return nil // Show login page
		}
		return LoginSuccessMsg{UserID: userID, IdentityKey: identityKey}
	}
}

func (m AppModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	// --- UTF-16 surrogate pair reassembly (Windows emoji input) ---
	// Windows Console API sends emoji (and other supplementary-plane chars)
	// as two separate KEY_EVENT_RECORDs containing UTF-16 surrogate halves.
	// Bubble Tea / coninput passes them through as individual runes in the
	// surrogate range (0xD800–0xDFFF), which are invalid Unicode code points.
	// We intercept them here and reassemble the full rune.
	if km, ok := msg.(tea.KeyMsg); ok && km.Type == tea.KeyRunes && len(km.Runes) == 1 {
		r := km.Runes[0]
		if r >= 0xD800 && r <= 0xDBFF {
			// High surrogate — stash it and swallow the event.
			m.pendingHighSurrogate = r
			return m, nil
		}
		if r >= 0xDC00 && r <= 0xDFFF && m.pendingHighSurrogate != 0 {
			// Low surrogate — combine with pending high surrogate.
			full := 0x10000 + (m.pendingHighSurrogate-0xD800)*0x400 + (r - 0xDC00)
			m.pendingHighSurrogate = 0
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{full}}
		} else {
			// Not a surrogate — clear any stale pending state.
			m.pendingHighSurrogate = 0
		}
	}

	// A modal must never swallow session termination.
	switch event := msg.(type) {
	case sessionExpiredMsg:
		// Revocation can reach the socket before the logout RPC completes.
		// Let Logout finish clearing credentials before releasing the account lock.
		if m.loggingOut || m.page == pageLogin || event.session != m.ctx {
			return m, nil
		}
		return m.revokeSession()
	case logoutSuccessMsg:
		if event.session != m.ctx {
			return m, nil
		}
		return m.endSession(false)
	case wsErrorMsg:
		if m.loggingOut || event.session != m.ctx {
			return m, nil
		}
		if event.frame.GetFatal() && event.frame.GetError().GetErrorCode() == tuinet.CodeConnectionReplaced {
			return m.revokeSession()
		}
	}

	if result, ok := msg.(deviceResult); ok {
		if m.page == pageProfile {
			m.devices.apply(result)
		}
		return m, nil
	}

	if result, ok := msg.(safetyResult); ok {
		if result.session != m.ctx || result.panel != m.safety || m.safety == nil {
			return m, nil
		}
		if result.deleted {
			m.deletedUser = m.userID
			m.authSvc.ClearSession(m.identityKey)
			m.Shutdown()
			return m, tea.Quit
		}
		if m.safety.revoked {
			return m.endSession(true)
		}
		m.safety.deleting = false
		p := m.safety
		p.busy = false
		p.safetyStep = result.next
		if p.challenge != "" {
			p.input.EchoMode = textinput.EchoPassword
		}
		return m, nil
	}
	if k, ok := msg.(tea.KeyMsg); ok && k.String() != "ctrl+c" && k.String() != "ctrl+q" {
		if m.safety != nil {
			return m.safetyKey(k)
		}
		if !m.dialog.Visible() && m.page == pageMain && k.String() == "ctrl+g" {
			m.safety = newSafety(m.chat)
			return m, nil
		}
	}
	// Dialog intercepts all input when visible.
	if m.dialog.Visible() {
		var cmd tea.Cmd
		m.dialog, cmd = m.dialog.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	}

	// Toast updates.
	{
		var cmd tea.Cmd
		m.toast, cmd = m.toast.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// View renders a copy. Persist the scroll geometry even with sidebar focus.
		if m.page != pageLogin && m.chat.db != nil {
			m.chat.setTerminalSize(m.width, m.height)
		}

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "ctrl+q":
			return m, tea.Quit
		}
		if m.page == pageProfile && !m.profile.Editing() && (m.devices.active || msg.String() == "d") {
			cmd := m.devices.key(m.ctx, m.profileSvc, msg.String())
			return m, cmd
		}
		switch msg.String() {
		case "?":
			// Toggle help panel (not in login or when chat input is focused).
			if m.page != pageLogin && (m.page != pageMain || !m.chat.focused) {
				body := RenderHelpPanel(BuildHelpSections(), m.width-12)
				m.dialog, _ = m.dialog.Update(DialogShowMsg{
					Kind:  DialogHelp,
					Title: "Keyboard Shortcuts",
					Body:  body,
				})
				return m, nil
			}
		}

		if m.page == pageMain {
			switch msg.String() {
			case "tab":
				if m.sidebar.Focused() {
					m.sidebar.SetFocused(false)
					m.chat.SetFocused(true)
				} else {
					m.sidebar.SetFocused(true)
					m.chat.SetFocused(false)
				}
				return m, nil
			case "c":
				if m.sidebar.Focused() {
					m.prevPage = pageMain
					m.page = pageContacts
					m.contacts.Refresh()
					return m, m.refreshPendingRequests()
				}
			case "/":
				if m.sidebar.Focused() {
					m.prevPage = pageMain
					m.page = pageSearch
					return m, nil
				}
			case "p":
				if m.sidebar.Focused() {
					m.prevPage = pageMain
					m.page = pageProfile
					return m, m.loadProfile()
				}
			}
		}

		if msg.String() == "esc" {
			switch m.page {
			case pageLogin:
				// No esc handling on login page.
			case pageMain:
				// In compact mode, Esc in chat returns to sidebar.
				if IsCompact(m.width) && m.compactShowChat {
					m.compactShowChat = false
					m.chat.SetFocused(false)
					m.sidebar.SetFocused(true)
					return m, nil
				}
			case pageContacts, pageGroupInfo, pageSearch, pageProfile:
				if m.page == pageContacts && m.contacts.page != contactPageList {
					m.contacts.page = contactPageList
					return m, nil
				}
				if m.page == pageSearch {
					m.search.resetResults()
				}
				if m.page == pageProfile && m.profile.Editing() {
					break
				}
				m.page = pageMain
				m.sidebar.Refresh()
				return m, nil
			}
		}

	// Login flow messages.
	case VerifyCodeSentMsg, resetVerifiedMsg, passwordUpdatedMsg:
		var cmd tea.Cmd
		m.login, cmd = m.login.Update(msg)
		return m, cmd

	case LoginSuccessMsg:
		// Reopen DB under account-specific directory.
		if msg.IdentityKey != "" {
			// Acquire account lock to prevent same-account multi-instance.
			lockPath := m.cfg.AccountLockPath(msg.IdentityKey)
			lockFile, err := acquireLock(lockPath)
			if err != nil {
				m.login.SetError("This account is already in use by another terminal.")
				return m, nil
			}
			accountDB, err := store.Open(m.cfg.AccountDBPath(msg.IdentityKey))
			if err != nil {
				releaseLock(lockFile)
				m.authSvc.ClearSession(msg.IdentityKey)
				m.login.SetError("Cannot open account storage. Check free space and permissions.")
				return m, nil
			}
			m.accountLockFile = lockFile

			m.userID = msg.UserID
			m.identityKey = msg.IdentityKey
			m.msgSvc.SetUserID(msg.UserID)

			// Switch log output to account-specific file.
			if m.logWriter != nil {
				accountLogPath := m.cfg.AccountLogPath(msg.IdentityKey)
				if err := m.logWriter.SwitchTo(accountLogPath); err != nil {
					slog.Warn("failed to switch log to account path", "error", err)
				} else {
					slog.Info("log switched to account")
				}
			}

			if closeErr := m.db.Close(); closeErr != nil {
				slog.Warn("close previous db", "error", closeErr)
			}
			m.db = accountDB
			m.sidebar = NewSidebarModel(m.db, msg.UserID)
			m.contacts = NewContactListModel(m.db)
			m.groupInfo = NewGroupInfoModel(m.db)
			m.syncEngine.SetDB(m.db)
			m.syncEngine.SetUserID(msg.UserID)
			m.msgSvc.SetDB(m.db)
			m.convSvc.SetDB(m.db)
			m.contactSvc.SetDB(m.db)
			m.groupSvc.SetDB(m.db)
			m.profileSvc.SetDB(m.db)
			m.mediaSvc = service.NewMediaService(m.rpc, m.cfg.AccountDownloadsDir(msg.IdentityKey))
		}

		// Drop completed forms and their password and verification bindings.
		m.login = newLoginModel(m.login.options)
		m.chat = NewChatModel(m.db, m.userID)
		m.chat.setTerminalSize(m.width, m.height)
		// Set status bar identity from account registry (best-effort before sync).
		if acct, _ := m.cfg.ActiveAccount(); acct != nil {
			m.statusBar.SetUser(acct.Nickname, "")
		}
		m.page = pageMain
		m.ctx, m.cancelSession = context.WithCancel(context.Background())
		m.activity = tuiActivity{}
		return m, tea.Batch(m.afterLogin(), activityTick(m.ctx))

	case LoginErrorMsg:
		m.login.SetError(loginErrorText(msg.Err))
		return m, m.login.Init()

	// Sync complete → refresh sidebar and current chat.
	case syncCompleteMsg:
		m.refreshAfterSync()
		m.contacts.Refresh()
		m.updateUnreadCount()
		m.updatePendingCount()
		// Refresh status bar identity from synced profile.
		if p, err := m.db.GetMyProfile(context.Background()); err == nil && p != nil {
			m.statusBar.SetUser(p.Nickname, p.Username)
		}
		// Reload current chat messages from DB (WS push may have inserted new ones).
		if m.chat.ConversationID() != 0 {
			m.chat.ReloadMessages()
			// Auto mark-read if chat is focused.
			if m.chat.focused {
				return m, m.markCurrentChatRead()
			}
		}
		return m, nil

	// Mark-read completed — refresh unread counts.
	case markReadDoneMsg:
		if msg.failed && m.lastMarkedConvID == msg.ConversationID && m.lastMarkedMsgID == msg.UpToMsgID {
			m.lastMarkedConvID, m.lastMarkedMsgID = 0, 0
		}
		m.sidebar.Refresh()
		m.updateUnreadCount()
		return m, nil

	// WS events.
	case ConnectionStatusMsg:
		if msg.Connected == m.wsConnected {
			return m, nil
		}
		m.wsConnected = msg.Connected
		m.statusBar, _ = m.statusBar.Update(msg)
		if msg.Connected {
			if m.warmStartInFlight {
				return m, nil
			}
			m.warmStartInFlight = true
			return m, func() tea.Msg {
				if err := m.syncEngine.WarmStart(m.ctx); err != nil {
					slog.Warn("warm start after reconnect failed", "error", err)
				}
				return wsWarmStartDoneMsg{}
			}
		}
		return m, nil

	case wsWarmStartDoneMsg:
		m.warmStartInFlight = false
		return m, func() tea.Msg { return syncCompleteMsg{} }

	case wsUpdateMsg:
		// Check for CardActionAnswer in NonSnUpdate — display as toast/alert.
		if caa := msg.update.GetNonSnUpdate().GetCardActionAnswer(); caa != nil {
			if caa.GetShowAlert() {
				m.dialog, _ = m.dialog.Update(DialogShowMsg{
					Kind:  DialogInfo,
					Title: "Alert",
					Body:  caa.GetText(),
				})
			} else if caa.GetText() != "" {
				var toastCmd tea.Cmd
				m.toast, toastCmd = m.toast.Update(ToastShowMsg{Message: caa.GetText()})
				return m, toastCmd
			}
			return m, nil
		}

		// Process WS updates synchronously to avoid concurrent Cmd race
		// conditions on localSN reads/writes in HandleUpdate.
		m.syncEngine.HandleUpdate(msg.update)
		m.refreshContactUpdate(msg.update.GetSnUpdate())
		m.refreshAfterSync()
		m.updateUnreadCount()
		if m.chat.ConversationID() != 0 {
			m.chat.ReloadMessages()
			if m.chat.focused {
				return m, m.markCurrentChatRead()
			}
		}
		return m, nil

	case wsErrorMsg:
		ef := msg.frame
		if ef.GetFatal() {
			errName := ""
			if ef.GetError() != nil {
				errName = ef.GetError().GetErrorName()
			}
			slog.Error("fatal WS error received", "error_name", errName)
			// Other fatal connection errors do not invalidate local credentials.
			if m.ws != nil {
				m.ws.Close()
			}
			m.wsConnected = false
			m.statusBar, _ = m.statusBar.Update(ConnectionStatusMsg{Connected: false})
			var toastCmd tea.Cmd
			m.toast, toastCmd = m.toast.Update(ToastShowMsg{
				Message: fmt.Sprintf("Disconnected: %s", errName),
				IsError: true,
			})
			return m, toastCmd
		}
		// Non-fatal error: check for reconnect anomaly.
		errName := ""
		if ef.GetError() != nil {
			errName = ef.GetError().GetErrorName()
		}
		if errName == "CONNECTION_ANOMALY" {
			slog.Warn("WS reconnect anomaly detected")
			m.statusBar, _ = m.statusBar.Update(ReconnectAnomalyMsg{})
			var toastCmd tea.Cmd
			m.toast, toastCmd = m.toast.Update(ToastShowMsg{
				Message: "Connection anomaly: unable to reach server",
				IsError: true,
			})
			return m, toastCmd
		}
		slog.Warn("non-fatal WS error received", "error_name", errName)
		var toastCmd tea.Cmd
		m.toast, toastCmd = m.toast.Update(ToastShowMsg{
			Message: fmt.Sprintf("Server error: %s", errName),
			IsError: true,
		})
		return m, toastCmd

	case newMessageMsg:
		m.sidebar.Refresh()
		if msg.msg.ConversationID == m.chat.ConversationID() {
			m.chat.AddMessage(msg.msg)
			// Auto mark-read if the chat is focused.
			if m.chat.focused {
				m.updateUnreadCount()
				return m, m.markCurrentChatRead()
			}
		}
		m.updateUnreadCount()
		return m, nil

	// Conversation selected in sidebar.
	case ConversationSelectedMsg:
		if msg.Conversation.ConversationType == store.ConversationTypeGroup {
			if _, err := m.db.GetConversation(m.ctx, msg.Conversation.ConversationID); err != nil {
				return m, nil
			}
		}
		loadCmd := m.chat.SetConversation(msg.Conversation)
		m.chat.SetFocused(true)
		m.sidebar.SetFocused(false)
		if IsCompact(m.width) {
			m.compactShowChat = true
		}
		return m, tea.Batch(loadCmd, m.markCurrentChatRead())

	// Send message.
	case SendMessageMsg:
		if msg.ConversationID == 0 || msg.ConversationID != m.chat.ConversationID() {
			return m, nil
		}
		return m, m.sendMessage(msg)

	// Sent message confirmed — reload chat from DB and advance local read state.
	case messageSentMsg:
		if msg.ConversationID == m.chat.ConversationID() {
			m.chat.ReloadMessages()
			m.advanceReadState(msg.ConversationID, msg.MessageID)
		}
		m.sidebar.Refresh()
		m.updateUnreadCount()
		return m, nil

	// Load older message history from server.
	case LoadHistoryMsg:
		if msg.ConversationID != m.chat.ConversationID() || msg.epoch != m.chat.historyEpoch {
			return m, nil
		}
		convID := msg.ConversationID
		beforeID := msg.BeforeMsgID
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
			defer cancel()
			var envelopes []*sharedv1.MessageEnvelope
			var err error
			more := false
			if msg.Root > 0 {
				page, fetchErr := m.msgSvc.GetThreadHistory(ctx, convID, msg.Root, beforeID)
				if fetchErr != nil {
					return threadFailed{request: msg}
				}
				envelopes = page.Replies
				if page.Root != nil {
					envelopes = append(envelopes, page.Root)
				}
				more = page.HasMore
			} else {
				envelopes, err = m.msgSvc.GetHistory(ctx, convID, beforeID, 30)
			}
			if err != nil {
				slog.Warn("load history failed", "error", err, "conv_id", convID)
				return MessagesLoadedMsg{ConversationID: convID, epoch: msg.epoch}
			}
			var msgs []*store.Message
			for _, env := range envelopes {
				sm, decodeErr := service.StoredMessage(env)
				if decodeErr != nil || sm.ConversationID != convID {
					continue
				}
				msgs = append(msgs, sm)
			}
			return MessagesLoadedMsg{ConversationID: convID, epoch: msg.epoch, Messages: msgs, More: more}
		}

	case threadFailed:
		if msg.request.epoch != m.chat.historyEpoch || msg.request.ConversationID != m.chat.ConversationID() {
			return m, nil
		}
		m.chat.loadingHistory = false
		m.chat.updateViewport()
		return m, notice("Could not load thread. Use /back to return.")

	// Message history loaded.
	case MessagesLoadedMsg:
		m.chat, _ = m.chat.Update(msg)
		return m, nil

	// Contact search.
	case *searchRequest:
		return m, m.searchUsers(msg)
	case searchReply:
		var cmd tea.Cmd
		if msg.request.global {
			m.search, cmd = m.search.Update(msg)
		} else {
			m.contacts, cmd = m.contacts.Update(msg)
		}
		return m, cmd

	// Friend request actions.
	case AcceptRequestCmd:
		return m, m.acceptFriendRequest(msg.RequestID)
	case RejectRequestCmd:
		return m, m.rejectFriendRequest(msg.RequestID)
	case SendFriendRequestCmd:
		return m, m.sendFriendRequest(msg.UserID, msg.Message)
	case AddContactCmd:
		return m, m.addContact(msg.UserID)

	// Contact selected — open DM conversation.
	case ContactSelectedMsg:
		convID := store.MakePrivateConversationID(m.userID, msg.UserID)
		conv, err := m.db.GetConversation(context.Background(), convID)
		if err != nil {
			// Conversation does not exist locally yet — create a stub.
			conv = &store.Conversation{
				ConversationID:   convID,
				ConversationType: 1, // PRIVATE
				PeerUserID:       msg.UserID,
			}
			if dbErr := m.db.UpsertConversation(context.Background(), conv); dbErr != nil {
				slog.Warn("upsert stub conversation", "error", dbErr, "conv_id", convID)
			}
		}
		m.page = pageMain
		m.sidebar.Refresh()
		loadCmd := m.chat.SetConversation(conv)
		m.chat.SetFocused(true)
		m.sidebar.SetFocused(false)
		if IsCompact(m.width) {
			m.compactShowChat = true
		}
		return m, tea.Batch(loadCmd, m.markCurrentChatRead())

	// Status feedback from async operations.
	case groupExitMsg:
		m.refreshAfterSync()
		m.updateUnreadCount()
		return m, func() tea.Msg { return StatusTextMsg{Text: string(msg)} }
	case StatusTextMsg:
		m.statusBar, _ = m.statusBar.Update(msg)
		// Show as toast notification.
		var toastCmd tea.Cmd
		m.toast, toastCmd = m.toast.Update(ToastShowMsg{Message: msg.Text})
		// Also forward to search/contacts for inline feedback.
		m.search, _ = m.search.Update(msg)
		return m, toastCmd

	// Contacts changed — refresh lists after accept/reject/delete.
	case contactsChangedMsg:
		m.contacts.Refresh()
		m.sidebar.Refresh()
		m.updatePendingCount()
		var toastCmd tea.Cmd
		m.toast, toastCmd = m.toast.Update(ToastShowMsg{Message: msg.Status})
		return m, toastCmd

	// Pending requests refreshed from server.
	case pendingRefreshedMsg:
		m.contacts.Refresh()
		m.updatePendingCount()
		return m, nil

	// Toast dismissed — clear the status bar text.
	case toastTickMsg:
		m.statusBar, _ = m.statusBar.Update(ClearStatusMsg{})
		return m, nil

	// Group actions.
	case LeaveGroupCmd:
		return m, m.leaveGroup(msg.GroupID)
	case DissolveGroupCmd:
		return m, m.dissolveGroup(msg.GroupID)
	case RemoveMemberCmd:
		return m, m.removeMember(msg.GroupID, msg.UserID)

	// Profile actions.
	case ProfileLoadedMsg:
		m.profile, _ = m.profile.Update(msg)
		if msg.Profile != nil {
			m.statusBar.SetUser(msg.Profile.Nickname, msg.Profile.Username)
		}
		return m, nil
	case UpdateNicknameCmd:
		return m, m.updateNickname(msg.Value)
	case UpdateSignatureCmd:
		return m, m.updateSignature(msg.Value)
	case SetUsernameCmd:
		return m, m.setUsername(msg.Value)
	case ProfileUpdatedMsg:
		m.profile, _ = m.profile.Update(msg)
		return m, m.loadProfile() // Refresh profile
	case ProfileErrorMsg:
		m.profile, _ = m.profile.Update(msg)
		return m, nil
	case LogoutCmd:
		if m.loggingOut || m.page == pageLogin {
			return m, nil
		}
		m.loggingOut = true
		return m, m.logout()

	}

	// Propagate to active sub-models.
	switch m.page {
	case pageLogin:
		var cmd tea.Cmd
		m.login, cmd = m.login.Update(msg)
		cmds = append(cmds, cmd)
		// Check if login submitted an action.
		if cmd := m.handleLoginAction(); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case pageMain:
		if m.sidebar.Focused() {
			var cmd tea.Cmd
			m.sidebar, cmd = m.sidebar.Update(msg)
			cmds = append(cmds, cmd)
		} else {
			var cmd tea.Cmd
			m.chat, cmd = m.chat.Update(msg)
			cmds = append(cmds, cmd)
		}
		{
			var cmd tea.Cmd
			m.statusBar, cmd = m.statusBar.Update(msg)
			cmds = append(cmds, cmd)
		}

	case pageContacts:
		var cmd tea.Cmd
		m.contacts, cmd = m.contacts.Update(msg)
		cmds = append(cmds, cmd)

	case pageGroupInfo:
		var cmd tea.Cmd
		m.groupInfo, cmd = m.groupInfo.Update(msg)
		cmds = append(cmds, cmd)

	case pageSearch:
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		cmds = append(cmds, cmd)

	case pageProfile:
		var cmd tea.Cmd
		m.profile, cmd = m.profile.Update(msg)
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

func (m AppModel) View() string {
	if m.safety != nil {
		return m.safety.view(m.width, m.height)
	}
	var page string

	switch m.page {
	case pageLogin:
		return m.login.View()

	case pageMain:
		contentHeight := ContentHeight(m.height)

		if IsCompact(m.width) {
			// Compact mode: full-screen page switching.
			if m.compactShowChat {
				page = m.chat.View()
			} else {
				m.sidebar.SetSize(m.width, contentHeight)
				page = m.sidebar.View()
			}
		} else {
			sidebarWidth := SidebarWidth(m.width)
			chatWidth := ChatWidth(m.width)

			// Resize sub-models.
			m.sidebar.SetSize(sidebarWidth, contentHeight)

			sView := lipgloss.NewStyle().
				Width(sidebarWidth).
				Height(contentHeight).
				Render(m.sidebar.View())

			// Full-height vertical divider.
			var divLines []string
			for range contentHeight {
				divLines = append(divLines, BorderThin)
			}
			divider := DimStyle.Render(strings.Join(divLines, "\n"))

			cView := lipgloss.NewStyle().
				Width(chatWidth).
				Height(contentHeight).
				Render(m.chat.View())

			page = lipgloss.JoinHorizontal(lipgloss.Top, sView, divider, cView)
		}

		helpLine := m.statusBar.HelpView(pageMain, m.sidebar.Focused())
		page = page + "\n" + m.statusBar.View() + "\n" + helpLine

	case pageContacts:
		helpLine := m.statusBar.HelpView(pageContacts, false)
		page = m.contacts.View() + "\n\n" + helpLine

	case pageGroupInfo:
		helpLine := m.statusBar.HelpView(pageGroupInfo, false)
		page = m.groupInfo.View() + "\n\n" + helpLine

	case pageSearch:
		helpLine := m.statusBar.HelpView(pageSearch, false)
		page = m.search.View() + "\n\n" + helpLine

	case pageProfile:
		if m.devices.active {
			page = m.devices.view(m.width, m.height)
			break
		}
		helpLine := m.statusBar.HelpView(pageProfile, false)
		page = m.profile.View() + "\n\n" + helpLine

	default:
		return ""
	}

	// Overlay toast notification on the bottom-right corner without adding lines.
	if m.toast.Visible() {
		toast := m.toast.View()
		toastW := lipgloss.Width(toast)
		toastH := lipgloss.Height(toast)
		// Split page into lines, overlay toast on the last few lines at the right edge.
		lines := strings.Split(page, "\n")
		startLine := len(lines) - toastH - 1
		if startLine < 0 {
			startLine = 0
		}
		toastLines := strings.Split(toast, "\n")
		for i, tl := range toastLines {
			lineIdx := startLine + i
			if lineIdx >= len(lines) {
				break
			}
			lineW := lipgloss.Width(lines[lineIdx])
			padLeft := m.width - toastW - 1
			if padLeft < lineW+1 {
				padLeft = lineW + 1
			}
			if padLeft+toastW <= m.width {
				lines[lineIdx] = lines[lineIdx] + strings.Repeat(" ", padLeft-lineW) + tl
			}
		}
		page = strings.Join(lines, "\n")
	}

	// Overlay dialog on top.
	if m.dialog.Visible() {
		dialogView := m.dialog.View(m.width, m.height)
		// Place dialog at center — use lipgloss Place.
		overlay := lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, dialogView)
		return overlay
	}

	return page
}

// --- Helper messages ---

type syncCompleteMsg struct{}
type wsUpdateMsg struct{ update *apiv1.Update }
type wsErrorMsg struct {
	session context.Context
	frame   *apiv1.GatewayErrorFrame
}
type wsWarmStartDoneMsg struct{}
type threadFailed struct{ request LoadHistoryMsg }
type newMessageMsg struct{ msg *store.Message }
type logoutSuccessMsg struct{ session context.Context }
type sessionExpiredMsg struct{ session context.Context }
type messageSentMsg struct {
	ConversationID int64
	MessageID      int64
}
type contactsChangedMsg struct{ Status string }

// --- Login action handling ---

func (m *AppModel) handleLoginAction() tea.Cmd {
	step := m.login.Step()
	if !m.login.IsLoading() {
		return nil
	}
	// Consume the loading flag immediately so we don't fire twice
	// (e.g. on the next spinner tick).
	m.login.ConsumeLoading()

	switch step {
	case loginStepIdentity:
		// Identity input step — no action needed until method is selected.
	case loginStepMethod:
		// Send the challenge for the selected sign-in or recovery flow.
		identity := m.login.Identity()
		idType := m.login.IdentityType()
		if m.login.resetting() {
			return func() tea.Msg {
				token, err := m.authSvc.RequestPasswordReset(m.ctx, idType, identity)
				if err != nil {
					return LoginErrorMsg{Err: err}
				}
				return VerifyCodeSentMsg{VerifyToken: token}
			}
		}
		slog.Info("login: requesting verify code", "identity_type", idType)
		return func() tea.Msg {
			token, err := m.authSvc.RequestVerifyCode(m.ctx, idType, identity)
			if err != nil {
				slog.Warn("login: request verify code failed", "error", err)
				return LoginErrorMsg{Err: err}
			}
			slog.Info("login: verify code sent")
			return VerifyCodeSentMsg{VerifyToken: token}
		}

	case loginStepCode:
		// User entered the verification code and pressed Enter.
		identity := m.login.Identity()
		idType := m.login.IdentityType()
		code := m.login.Code()
		token := m.login.VerifyToken()
		if m.login.resetting() {
			return func() tea.Msg {
				reset, err := m.authSvc.VerifyPasswordReset(m.ctx, token, code)
				if err != nil {
					return LoginErrorMsg{Err: err}
				}
				return resetVerifiedMsg{token: reset}
			}
		}
		slog.Info("login: verifying code", "identity_type", idType)
		return func() tea.Msg {
			uid, identityKey, _, err := m.authSvc.VerifyCode(m.ctx, idType, identity, token, code)
			if err != nil {
				slog.Warn("login: verify code failed", "error", err)
				return LoginErrorMsg{Err: err}
			}
			slog.Info("login: verify code success", "user_id", uid)
			return LoginSuccessMsg{UserID: uid, IdentityKey: identityKey}
		}

	case loginStepNewPassword:
		token, password := m.login.VerifyToken(), m.login.Password()
		return func() tea.Msg {
			if err := m.authSvc.ConfirmPasswordReset(m.ctx, token, password); err != nil {
				return LoginErrorMsg{Err: err}
			}
			return passwordUpdatedMsg{}
		}
	case loginStepPassword:
		// User entered the password and pressed Enter.
		identity := m.login.Identity()
		idType := m.login.IdentityType()
		password := m.login.Password()
		slog.Info("login: password login", "identity_type", idType)
		return func() tea.Msg {
			uid, identityKey, err := m.authSvc.LoginPassword(m.ctx, idType, identity, password)
			if err != nil {
				slog.Warn("login: password login failed", "error", err)
				return LoginErrorMsg{Err: err}
			}
			slog.Info("login: password login success", "user_id", uid)
			return LoginSuccessMsg{UserID: uid, IdentityKey: identityKey}
		}
	}
	return nil
}

// --- Post-login initialization ---

func (m AppModel) afterLogin() tea.Cmd {
	return func() tea.Msg {
		// Set up token refresh persistence and auth failure handling.
		identityKey := m.identityKey
		m.rpc.SetCallbacks(tuinet.RPCCallbacks{
			OnTokenRefreshed: func(access, refresh string) {
				if identityKey != "" {
					active, _ := m.cfg.ActiveAccount()
					if active != nil && active.Identity == identityKey && m.ctx.Err() == nil {
						// Persist new tokens to the account directory.
						data, err := json.Marshal(struct { //nolint:gosec // G117: intentional token persistence
							AccessToken  string `json:"access_token"`
							RefreshToken string `json:"refresh_token"`
							UserID       int32  `json:"user_id"`
						}{access, refresh, active.UserID})
						if err != nil {
							slog.Warn("marshal tokens", "error", err)
							return
						}
						tokPath := filepath.Join(m.cfg.AccountDir(identityKey), "tokens.json")
						if err := config.WritePrivateFile(tokPath, data); err != nil {
							slog.Warn("persist tokens", "error", err)
						}
					}
				}
			},
			OnAuthFailed: func() {
				if m.program != nil && m.ctx.Err() == nil {
					m.program.Send(sessionExpiredMsg{session: m.ctx})
				}
			},
		})

		// Sync: warm-start if local data exists, cold-start otherwise.
		if err := m.syncEngine.Start(m.ctx); err != nil {
			slog.Warn("sync start failed", "error", err)
		} else {
			slog.Info("sync start completed")
		}

		// Start WebSocket in background with event bridging.
		m.ws.SetCallbacks(tuinet.WSCallbacks{
			OnUpdate: func(u *apiv1.Update) {
				if m.program != nil && m.ctx.Err() == nil {
					m.program.Send(wsUpdateMsg{update: u})
				}
			},
			OnError: func(ef *apiv1.GatewayErrorFrame) {
				if m.program != nil && m.ctx.Err() == nil {
					m.program.Send(wsErrorMsg{session: m.ctx, frame: ef})
				}
			},
			OnConnect: func() {
				if m.program != nil && m.ctx.Err() == nil {
					m.program.Send(ConnectionStatusMsg{Connected: true})
				}
			},
			OnDisconnect: func() {
				if m.program != nil && m.ctx.Err() == nil {
					m.program.Send(ConnectionStatusMsg{Connected: false})
				}
			},
		})

		// When a background gap catch-up completes, notify UI to refresh.
		m.syncEngine.OnCatchUpDone = func() {
			if m.program != nil && m.ctx.Err() == nil {
				m.program.Send(syncCompleteMsg{})
			}
		}

		go m.ws.Connect(m.ctx)

		return syncCompleteMsg{}
	}
}

// --- Service command wrappers ---

// DeletedUser identifies a confirmed deletion, never a generic session expiry.
func (m AppModel) DeletedUser() int32 { return m.deletedUser }

func (m AppModel) revokeSession() (tea.Model, tea.Cmd) {
	// The socket may close before the bounded deletion request returns.
	if m.safety != nil && m.safety.deleting {
		m.safety.revoked = true
		return m, nil
	}
	return m.endSession(true)
}

func (m AppModel) endSession(expired bool) (tea.Model, tea.Cmd) {
	m.safety = nil
	m.loggingOut = false
	if m.cancelSession != nil {
		m.cancelSession()
		m.cancelSession = nil
	}
	if m.ws != nil {
		m.ws.Close()
		m.ws = m.ws.NewSession()
	}
	if expired {
		m.authSvc.ClearSession(m.identityKey)
	}
	releaseLock(m.accountLockFile)
	m.accountLockFile = nil
	m.ctx = context.Background()
	m.identityKey = ""
	m.userID = 0
	if m.msgSvc != nil {
		m.msgSvc.SetUserID(0)
	}
	m.wsConnected, m.warmStartInFlight, m.compactShowChat = false, false, false
	m.lastMarkedConvID, m.lastMarkedMsgID = 0, 0
	m.statusBar = NewStatusBarModel()
	m.toast = NewToastModel()
	m.dialog = NewDialogModel()
	m.search = NewSearchModel()
	m.profile = NewProfileModel()
	m.devices = devicePanel{}
	m.chat = ChatModel{}
	m.page, m.prevPage = pageLogin, pageLogin
	m.login = newLoginModel(m.login.options)
	m.login, _ = m.login.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	if expired {
		m.login.SetError("Session ended. Sign in again.")
	}
	return m, m.login.Init()
}

func (m AppModel) logout() tea.Cmd {
	return func() tea.Msg {
		if err := m.authSvc.Logout(m.ctx); err != nil {
			slog.Warn("logout failed", "error", err)
		}
		return logoutSuccessMsg{session: m.ctx}
	}
}

func (m AppModel) sendMessage(msg SendMessageMsg) tea.Cmd {
	return func() tea.Msg {
		sender := m.msgSvc.ReplyTo(msg.ReplyTo)
		var messageID int64
		var err error
		switch {
		case strings.HasPrefix(msg.Text, "/md "):
			messageID, err = sender.SendMarkdownMessage(m.ctx, msg.ConversationID, strings.TrimPrefix(msg.Text, "/md "))
		case strings.HasPrefix(msg.Text, "/file "), strings.HasPrefix(msg.Text, "/media "):
			command, path, _ := strings.Cut(msg.Text, " ")
			var f *sharedv1.MediaFileInfo
			f, err = m.mediaSvc.UploadFile(m.ctx, strings.TrimSpace(path), sharedv1.MediaPurpose_MEDIA_PURPOSE_MESSAGE)
			if err == nil && command == "/media" {
				messageID, err = sender.SendMediaMessage(m.ctx, msg.ConversationID, f)
			} else if err == nil {
				messageID, err = sender.SendFileMessage(m.ctx, msg.ConversationID, f)
			}
		case strings.HasPrefix(msg.Text, "/download "):
			path, downloadErr := m.mediaSvc.Download(m.ctx, strings.TrimSpace(strings.TrimPrefix(msg.Text, "/download ")))
			if downloadErr != nil {
				return StatusTextMsg{Text: "Download failed: " + downloadErr.Error()}
			}
			return StatusTextMsg{Text: "Saved " + path}
		default:
			messageID, err = sender.SendTextMessage(m.ctx, msg.ConversationID, msg.Text)
		}
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Send failed: %v", err)}
		}
		return messageSentMsg{ConversationID: msg.ConversationID, MessageID: messageID}
	}
}

func (m AppModel) searchUsers(req *searchRequest) tea.Cmd {
	return func() tea.Msg {
		users, err := m.contactSvc.SearchUsersWithType(m.ctx, req.query, req.accountType)
		if err != nil {
			return searchReply{request: req, failed: true}
		}
		var results []searchResult
		for _, u := range users {
			isContact, _ := m.db.IsContact(m.ctx, u.GetUserId())
			results = append(results, searchResult{
				UserID:    u.GetUserId(),
				Nickname:  u.GetNickname(),
				Username:  u.GetUsername(),
				IsContact: isContact,
				IsAgent:   u.GetAccountType() == sharedv1.AccountType_ACCOUNT_TYPE_AGENT,
			})
		}
		return searchReply{request: req, results: results}
	}
}

func (m AppModel) loadProfile() tea.Cmd {
	return func() tea.Msg {
		profile, err := m.profileSvc.GetProfile(m.ctx)
		if err != nil {
			return ProfileErrorMsg{Err: err}
		}
		return ProfileLoadedMsg{Profile: profile}
	}
}

func (m AppModel) updateNickname(value string) tea.Cmd {
	return func() tea.Msg {
		err := m.profileSvc.UpdateNickname(m.ctx, value)
		if err != nil {
			return ProfileErrorMsg{Err: err}
		}
		return ProfileUpdatedMsg{}
	}
}

func (m AppModel) updateSignature(value string) tea.Cmd {
	return func() tea.Msg {
		err := m.profileSvc.UpdateSignature(m.ctx, value)
		if err != nil {
			return ProfileErrorMsg{Err: err}
		}
		return ProfileUpdatedMsg{}
	}
}

func (m AppModel) setUsername(value string) tea.Cmd {
	return func() tea.Msg {
		err := m.profileSvc.SetUsername(m.ctx, value)
		if err != nil {
			return ProfileErrorMsg{Err: err}
		}
		return ProfileUpdatedMsg{}
	}
}

func (m AppModel) acceptFriendRequest(reqID int64) tea.Cmd {
	return func() tea.Msg {
		err := m.contactSvc.AcceptFriendRequest(m.ctx, reqID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Accept failed: %v", err)}
		}
		return contactsChangedMsg{Status: "Friend request accepted"}
	}
}

func (m AppModel) rejectFriendRequest(reqID int64) tea.Cmd {
	return func() tea.Msg {
		err := m.contactSvc.RejectFriendRequest(m.ctx, reqID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Reject failed: %v", err)}
		}
		return contactsChangedMsg{Status: "Friend request rejected"}
	}
}

func (m AppModel) sendFriendRequest(userID int32, message string) tea.Cmd {
	return func() tea.Msg {
		err := m.contactSvc.SendFriendRequest(m.ctx, userID, message)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Send request failed: %v", err)}
		}
		return StatusTextMsg{Text: "Friend request sent"}
	}
}

func (m AppModel) addContact(userID int32) tea.Cmd {
	return func() tea.Msg {
		err := m.contactSvc.AddContact(m.ctx, userID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Add agent failed: %v", err)}
		}
		return contactsChangedMsg{Status: "Agent added"}
	}
}

func (m AppModel) leaveGroup(groupID int32) tea.Cmd {
	return func() tea.Msg {
		err := m.groupSvc.LeaveGroup(m.ctx, groupID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Leave failed: %v", err)}
		}
		return groupExitMsg("Left group")
	}
}

func (m AppModel) dissolveGroup(groupID int32) tea.Cmd {
	return func() tea.Msg {
		err := m.groupSvc.DissolveGroup(m.ctx, groupID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Dissolve failed: %v", err)}
		}
		return groupExitMsg("Group dissolved")
	}
}

func (m AppModel) removeMember(groupID int32, userID int32) tea.Cmd {
	return func() tea.Msg {
		err := m.groupSvc.RemoveMember(m.ctx, groupID, userID)
		if err != nil {
			return StatusTextMsg{Text: fmt.Sprintf("Remove failed: %v", err)}
		}
		return StatusTextMsg{Text: "Member removed"}
	}
}

// updateUnreadCount recomputes total unread from all conversations.
func (m *AppModel) updateUnreadCount() {
	convs, err := m.db.ListConversations(m.ctx)
	if err != nil {
		return
	}
	var total int64
	for _, c := range convs {
		if !c.IsMuted {
			total += c.UnreadCount()
		}
	}
	m.statusBar, _ = m.statusBar.Update(UnreadUpdateMsg{Total: int(total)})
}

// refreshContactUpdate runs after sync has applied the event to the local store.
func (m *AppModel) refreshContactUpdate(sn *sharedv1.SnUpdate) {
	switch sn.GetUpdate().(type) {
	case *sharedv1.SnUpdate_FriendRequestReceived, *sharedv1.SnUpdate_FriendRequestAccepted,
		*sharedv1.SnUpdate_FriendRequestRejected:
		m.updatePendingCount()
	case *sharedv1.SnUpdate_ContactAdded, *sharedv1.SnUpdate_ContactDeleted,
		*sharedv1.SnUpdate_ContactAliasUpdated, *sharedv1.SnUpdate_UserProfileUpdated,
		*sharedv1.SnUpdate_UsernameChanged, *sharedv1.SnUpdate_UserBlockToggled,
		*sharedv1.SnUpdate_AgentStatusChanged:
	default:
		return
	}
	if m.page == pageContacts {
		m.contacts.Refresh()
	}
}

// updatePendingCount refreshes the pending friend request badge.
func (m *AppModel) updatePendingCount() {
	reqs, err := m.db.ListPendingRequests(m.ctx)
	if err != nil {
		return
	}
	m.statusBar, _ = m.statusBar.Update(PendingReqsUpdateMsg{Count: len(reqs)})
}

type pendingRefreshedMsg struct{}

// refreshPendingRequests fetches pending friend requests from the server
// and updates the local DB. Handles cases where WS push was missed.
func (m AppModel) refreshPendingRequests() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		resp, err := m.rpc.Contact.ListPendingRequests(ctx, connect.NewRequest(&apiv1.ListPendingRequestsRequest{}))
		if err != nil {
			return nil
		}
		if err := m.db.ClearPendingRequests(m.ctx); err != nil {
			slog.Warn("clear pending requests", "error", err)
		}
		// Build user lookup from related users.
		userMap := make(map[int32]*sharedv1.UserInfo, len(resp.Msg.GetUsers()))
		for _, u := range resp.Msg.GetUsers() {
			userMap[u.GetUserId()] = u
		}
		for _, r := range resp.Msg.GetItems() {
			nick, avatar := "", ""
			if u := userMap[r.GetFromUserId()]; u != nil {
				nick = u.GetNickname()
				avatar = u.GetAvatarUrl()
			}
			if err := m.db.UpsertPendingRequest(m.ctx, &store.PendingRequest{
				RequestID:     r.GetRequestId(),
				FromUserID:    r.GetFromUserId(),
				FromNickname:  nick,
				FromAvatarURL: avatar,
				Message:       r.GetMessage(),
				CreatedAt:     r.GetCreatedAt(),
			}); err != nil {
				slog.Warn("upsert pending request", "error", err, "request_id", r.GetRequestId())
			}
		}
		return pendingRefreshedMsg{}
	}
}

// markCurrentChatRead marks messages as read up to the latest message ID in
// the current chat. Runs asynchronously to avoid blocking the UI.
// Skips the RPC if the same (convID, maxID) was already marked.
func (m *AppModel) markCurrentChatRead() tea.Cmd {
	convID := m.chat.ConversationID()
	if m.activity.blurred || m.chat.threadRoot > 0 {
		return nil
	}
	maxID := max(m.chat.entryLast, m.chat.MaxMessageID())
	if convID == 0 || maxID == 0 {
		return nil
	}
	if latest := m.chat.LatestMessage(); latest != nil && latest.MessageID == maxID && latest.SenderID == m.userID {
		m.advanceReadState(convID, latest.MessageID)
		return nil
	}
	if convID == m.lastMarkedConvID && maxID == m.lastMarkedMsgID {
		return nil
	}
	m.lastMarkedConvID = convID
	m.lastMarkedMsgID = maxID
	ctx := m.ctx
	return func() tea.Msg {
		if err := m.msgSvc.MarkAsRead(ctx, convID, maxID); err != nil {
			slog.Warn("mark as read failed", "error", err, "conv_id", convID)
			return markReadDoneMsg{ConversationID: convID, UpToMsgID: maxID, failed: true}
		}
		return markReadDoneMsg{ConversationID: convID, UpToMsgID: maxID}
	}
}

func (m *AppModel) advanceReadState(convID, msgID int64) {
	if convID == 0 || msgID == 0 {
		return
	}
	if convID == m.lastMarkedConvID && msgID <= m.lastMarkedMsgID {
		return
	}
	m.lastMarkedConvID = convID
	m.lastMarkedMsgID = msgID
	if err := m.db.UpdateReadWatermark(m.ctx, convID, msgID); err != nil {
		slog.Warn("advance read state failed", "error", err, "conv_id", convID)
	}
}

type markReadDoneMsg struct {
	failed         bool
	ConversationID int64
	UpToMsgID      int64
}

// Shutdown cleanly closes all resources (WS, DB, sync engine, account lock).
func (m *AppModel) Shutdown() {
	if m.cancelSession != nil {
		m.cancelSession()
	}
	if m.ws != nil {
		m.ws.Close()
	}
	if m.db != nil {
		if err := m.db.Close(); err != nil {
			slog.Warn("close db on shutdown", "error", err)
		}
	}
	releaseLock(m.accountLockFile)
	m.accountLockFile = nil
	slog.Info("kerynex-cli shutdown complete")
}

func acquireLock(path string) (*os.File, error) {
	return config.LockFile(path, false)
}

func releaseLock(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}

type groupExitMsg string

// A sync or local exit can remove the open group while history is in flight.
func (m *AppModel) refreshAfterSync() {
	m.sidebar.Refresh()
	if m.chat.groupID == 0 {
		return
	}
	if _, err := m.db.GetConversation(m.ctx, m.chat.ConversationID()); !errors.Is(err, sql.ErrNoRows) {
		return
	}
	epoch := m.chat.historyEpoch + 1
	w, h := m.chat.width, m.chat.height
	m.chat = NewChatModel(m.db, m.userID)
	m.chat.historyEpoch = epoch
	if w > 0 && h > 0 {
		m.chat.SetSize(w, h)
	}
	m.groupInfo = NewGroupInfoModel(m.db)
	if m.page == pageGroupInfo {
		m.page = pageMain
	}
	m.sidebar.SetFocused(true)
	m.compactShowChat = false
}
