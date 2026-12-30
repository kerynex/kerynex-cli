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
