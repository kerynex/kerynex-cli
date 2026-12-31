package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kerynex/kerynex-cli/internal/config"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/service"
	kxerr "github.com/kerynex/kerynex-proto/errors"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

func TestSessionExpiryBeforeDialogAndStaleNotification(t *testing.T) {
	cfg := &config.Config{RootDir: t.TempDir(), ActiveEnv: "local"}
	rpc := tuinet.NewRPCClient("", tuinet.NewTokenStore(), tuinet.RPCCallbacks{})
	rpc.SetTokens("current", "valid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := AppModel{page: pageContacts, ctx: ctx, cancelSession: cancel, authSvc: service.NewAuthService(rpc, cfg), identityKey: "account", userID: 7, width: 90, height: 24, dialog: NewDialogModel()}
	m.dialog, _ = m.dialog.Update(DialogShowMsg{Kind: DialogHelp, Title: "Open dialog"})
	lock := cfg.AccountLockPath(m.identityKey)
	f, err := acquireLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	m.accountLockFile = f
	tokens := filepath.Join(cfg.AccountDir(m.identityKey), "tokens.json")
	if err = os.WriteFile(tokens, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !m.dialog.Visible() {
		t.Fatal("dialog not shown")
	}
	stale, _ := m.Update(sessionExpiredMsg{session: context.Background()})
	if stale.(AppModel).page != pageContacts || rpc.GetAccessToken() == "" {
		t.Fatal("stale event ended current session")
	}
	next, _ := m.Update(sessionExpiredMsg{session: ctx})
	signedOut := next.(AppModel)
	if signedOut.page != pageLogin || signedOut.dialog.Visible() || signedOut.userID != 0 || ctx.Err() == nil || rpc.GetAccessToken() != "" {
		t.Fatal("revocation failed")
	}
	if _, err := os.Stat(tokens); !os.IsNotExist(err) {
		t.Fatal("credentials retained")
	}
	reopened, err := acquireLock(lock)
	if err != nil {
		t.Fatal("lock retained", err)
	}
	releaseLock(reopened)
}

func TestLoginErrorText(t *testing.T) {
	if !strings.Contains(loginErrorText(kxerr.ToConnect(kxerr.ErrVerifyCodeRateLimited)), "Wait") {
		t.Fatal("cooldown hint missing")
	}
	if !strings.Contains(loginErrorText(kxerr.ToConnect(kxerr.ErrVerifyCodeDailyLimit)), "tomorrow") {
		t.Fatal("daily limit hint missing")
	}
	if strings.Contains(loginErrorText(errors.New("untrusted detail")), "untrusted") {
		t.Fatal("raw error shown")
	}
}

func TestExplicitLogoutOwnsSessionUntilRPCCompletes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := AppModel{page: pageProfile, ctx: ctx, cancelSession: cancel, userID: 7, width: 90, height: 24, dialog: NewDialogModel()}
	pending, cmd := m.Update(LogoutCmd{})
	if cmd == nil {
		t.Fatal("logout was not started")
	}
	frame := &apiv1.GatewayErrorFrame{Fatal: true, Error: &sharedv1.ErrorDetail{ErrorCode: tuinet.CodeConnectionReplaced}}
	for _, event := range []any{LogoutCmd{}, sessionExpiredMsg{session: ctx}, wsErrorMsg{session: ctx, frame: frame}, logoutSuccessMsg{session: context.Background()}} {
		pending, cmd = pending.Update(event)
		if cmd != nil || ctx.Err() != nil || pending.(AppModel).userID != 7 {
			t.Fatalf("%T interrupted local logout", event)
		}
	}
	next, _ := pending.Update(logoutSuccessMsg{session: ctx})
	out := next.(AppModel)
	if ctx.Err() == nil || out.page != pageLogin || out.loggingOut || out.login.err != "" || out.userID != 0 {
		t.Fatal("manual logout must return to a clean sign-in screen")
	}
	late, _ := out.Update(sessionExpiredMsg{session: ctx})
	if late.(AppModel).login.err != "" {
		t.Fatal("late revocation displayed an error")
	}
}

func TestDeletionWaitsForConfirmationAfterSocketRevocation(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		cfg := &config.Config{RootDir: t.TempDir(), ActiveEnv: "local"}
		rpc := tuinet.NewRPCClient("", tuinet.NewTokenStore(), tuinet.RPCCallbacks{})
		rpc.SetTokens("current", "valid")
		panel := &safetyPanel{busy: true, deleting: true}
		m := AppModel{ctx: ctx, cancelSession: cancel, page: pageMain, userID: 7, authSvc: service.NewAuthService(rpc, cfg), safety: panel}
		waiting, _ := m.Update(sessionExpiredMsg{session: ctx})
		if ctx.Err() != nil || !panel.revoked {
			t.Fatal("socket interrupted deletion")
		}
		final, cmd := waiting.Update(safetyResult{session: ctx, panel: panel, deleted: deleted})
		result := final.(AppModel)
		if ctx.Err() == nil || rpc.GetAccessToken() != "" {
			t.Fatal("session remained active")
		}
		if deleted && (result.DeletedUser() != 7 || cmd == nil) {
			t.Fatal("missing cleanup")
		}
		if !deleted && (result.DeletedUser() != 0 || result.page != pageLogin) {
			t.Fatal("unconfirmed cleanup")
		}
		cancel()
	}
}
