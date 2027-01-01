package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/config"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	"github.com/kerynex/kerynex-cli/internal/version"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// AuthService handles authentication, token lifecycle, and client
// configuration retrieval. It implements net.TokenProvider so that
// RPCClient and WSClient can obtain tokens without a circular dependency.
type AuthService struct {
	rpc      *net.RPCClient
	cfg      *config.Config
	deviceID string

	// identityKey of the currently active account, set after successful login.
	identityKey string
}

// NewAuthService creates an AuthService wired to the given RPC client and config.
func NewAuthService(rpc *net.RPCClient, cfg *config.Config) *AuthService {
	return &AuthService{rpc: rpc, cfg: cfg, deviceID: cfg.DeviceID()}
}

// ---------------------------------------------------------------------------
// net.TokenProvider implementation
// ---------------------------------------------------------------------------

// GetAccessToken returns the current access token from the RPC client.
func (a *AuthService) GetAccessToken() string {
	return a.rpc.GetAccessToken()
}

// GetRefreshToken returns the current refresh token from the RPC client.
func (a *AuthService) GetRefreshToken() string {
	return a.rpc.GetRefreshToken()
}

// SetTokens updates the token pair on the underlying RPC client.
func (a *AuthService) SetTokens(access, refresh string) {
	a.rpc.SetTokens(access, refresh)
}

// RefreshTokens attempts to refresh the access token via the AuthService
// RefreshToken RPC. On success it persists the new token pair and returns true.
func (a *AuthService) RefreshTokens(ctx context.Context) bool {
	ok := a.rpc.RefreshTokens(ctx)
	if !ok {
		return false
	}
	// Persist refreshed tokens to disk.
	if a.identityKey != "" {
		if err := a.saveTokens(
			a.identityKey,
			a.rpc.GetAccessToken(),
			a.rpc.GetRefreshToken(),
			0, // userID is not updated on refresh; existing file retains it.
		); err != nil {
			slog.Warn("persist refreshed tokens", "error", err)
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Core authentication methods
// ---------------------------------------------------------------------------

// savedTokens is the on-disk JSON format for persisted token pairs.
type savedTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	UserID       int32  `json:"user_id"`
}

// SavedAccessToken reads a single session without rotating the TUI's refresh token.
func SavedAccessToken(cfg *config.Config) (string, error) {
	active, err := cfg.ActiveAccount()
	if err != nil || active == nil || active.UserID <= 0 || active.Identity != config.IdentityKey(active.UserID) {
		return "", fmt.Errorf("no active account")
	}
	t, err := (&AuthService{cfg: cfg}).loadTokens(active.Identity)
	if err != nil || t.UserID != active.UserID || t.AccessToken == "" {
		return "", fmt.Errorf("no matching access token")
	}
	return t.AccessToken, nil
}

// TryAutoLogin loads saved tokens from the active account, sets them on the
// RPC client, and validates by calling GetProfile. If the token is expired it
// attempts a refresh. Returns (userID, identityKey, error).
func (a *AuthService) TryAutoLogin(ctx context.Context) (int32, string, error) {
	active, err := a.cfg.ActiveAccount()
	if err != nil || active == nil {
		return 0, "", fmt.Errorf("no active account")
	}

	t, err := a.loadTokens(active.Identity)
	if err != nil {
		return 0, "", fmt.Errorf("load tokens: %w", err)
	}

	if t.UserID != active.UserID || active.UserID <= 0 {
		return 0, "", fmt.Errorf("session account mismatch")
	}
	a.rpc.SetTokens(t.AccessToken, t.RefreshToken)
	a.identityKey = active.Identity

	// Validate the token by calling GetProfile.
	resp, err := a.rpc.User.GetProfile(ctx, connect.NewRequest(&apiv1.GetProfileRequest{}))
	// The transport handles refresh. Preserve rotated tokens even if the
	// retried profile request encounters a temporary outage.
	if rt := a.rpc.GetRefreshToken(); rt != "" && rt != t.RefreshToken {
		if saveErr := a.saveTokens(active.Identity, a.rpc.GetAccessToken(), rt, t.UserID); saveErr != nil {
			slog.Warn("persist refreshed tokens after auto-login", "error", saveErr)
		}
	}
	if err != nil {
		if a.rpc.GetRefreshToken() == "" {
			a.ClearSession(active.Identity)
		}
		a.rpc.SetTokens("", "")
		a.identityKey = ""
		return 0, "", fmt.Errorf("auto login failed: %w", err)
	}

	if resp.Msg.GetProfile().GetUserId() != active.UserID {
		a.ClearSession(active.Identity)
		return 0, "", fmt.Errorf("profile account mismatch")
	}
	return active.UserID, active.Identity, nil
}

// ---------------------------------------------------------------------------
// Login / registration methods (used by UI login flow)
// ---------------------------------------------------------------------------

// RequestVerifyCode sends a verification code to the given identity.
func (a *AuthService) RequestVerifyCode(ctx context.Context, identityType apiv1.IdentityType, value string) (string, error) {
	resp, err := a.rpc.Auth.RequestVerifyCode(ctx, connect.NewRequest(&apiv1.RequestVerifyCodeRequest{
		IdentityType:  identityType,
		IdentityValue: value,
	}))
	if err != nil {
		return "", err
	}
	return resp.Msg.GetVerifyToken(), nil
}

// VerifyCode performs verification-code login.
// Returns (userID, identityKey, isNewUser, error).
func (a *AuthService) VerifyCode(ctx context.Context, identityType apiv1.IdentityType, identityValue, verifyToken, code string) (int32, string, bool, error) {
	resp, err := a.rpc.Auth.VerifyCode(ctx, connect.NewRequest(&apiv1.VerifyCodeRequest{
		VerifyToken: verifyToken,
		Code:        code,
		DeviceInfo: &apiv1.DeviceInput{
			DeviceId:   a.deviceID,
			DeviceType: sharedv1.DeviceType_DEVICE_TYPE_CLI,
			DeviceName: "Kerynex TUI",
			AppVersion: version.GitVersion,
		},
	}))
	if err != nil {
		return 0, "", false, err
	}

	userID := resp.Msg.GetUserId()
	identityKey := config.IdentityKey(userID)

	a.rpc.SetTokens(resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken())
	a.identityKey = identityKey

	if err := a.saveTokens(identityKey, resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken(), userID); err != nil {
		return 0, "", false, fmt.Errorf("save tokens: %w", err)
	}

	if err := a.cfg.UpsertAccount(&config.AccountEntry{
		Identity:     identityKey,
		IdentityType: identityType,
		RawValue:     identityValue,
		UserID:       userID,
		Nickname:     resp.Msg.GetUser().GetNickname(),
	}); err != nil {
		return 0, "", false, fmt.Errorf("register account: %w", err)
	}

	return userID, identityKey, resp.Msg.GetIsNewUser(), nil
}

// LoginPassword performs password-based login.
// Returns (userID, identityKey, error).
func (a *AuthService) LoginPassword(ctx context.Context, identityType apiv1.IdentityType, identityValue, password string) (int32, string, error) {
	resp, err := a.rpc.Auth.LoginPassword(ctx, connect.NewRequest(&apiv1.LoginPasswordRequest{
		IdentityType:  identityType,
		IdentityValue: identityValue,
		Password:      password,
		DeviceInfo: &apiv1.DeviceInput{
			DeviceId:   a.deviceID,
			DeviceType: sharedv1.DeviceType_DEVICE_TYPE_CLI,
			DeviceName: "Kerynex TUI",
			AppVersion: version.GitVersion,
		},
	}))
	if err != nil {
		return 0, "", err
	}

	userID := resp.Msg.GetUserId()
	identityKey := config.IdentityKey(userID)

	a.rpc.SetTokens(resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken())
	a.identityKey = identityKey

	if err := a.saveTokens(identityKey, resp.Msg.GetAccessToken(), resp.Msg.GetRefreshToken(), userID); err != nil {
		return 0, "", fmt.Errorf("save tokens: %w", err)
	}

	if err := a.cfg.UpsertAccount(&config.AccountEntry{
		Identity:     identityKey,
		IdentityType: identityType,
		RawValue:     identityValue,
		UserID:       userID,
		Nickname:     resp.Msg.GetUser().GetNickname(),
	}); err != nil {
		return 0, "", fmt.Errorf("register account: %w", err)
	}

	return userID, identityKey, nil
}

// Logout logs out the current device and clears persisted tokens.
func (a *AuthService) Logout(ctx context.Context) error {
	_, err := a.rpc.Auth.Logout(ctx, connect.NewRequest(&apiv1.LogoutRequest{}))
	a.ClearSession(a.identityKey)
	return err
}

// ClearSession removes this account's credentials without calling a revoked session.
func (a *AuthService) ClearSession(identity string) {
	a.rpc.SetCallbacks(net.RPCCallbacks{})
	a.rpc.SetTokens("", "")
	if identity != "" {
		if err := a.clearTokens(identity); err != nil && !os.IsNotExist(err) {
			slog.Warn("failed to clear local session")
		}
	}
	a.identityKey = ""
}

// ---------------------------------------------------------------------------
// Token persistence helpers
// ---------------------------------------------------------------------------

func (a *AuthService) tokenPath(identityKey string) string {
	return filepath.Join(a.cfg.AccountDir(identityKey), "tokens.json")
}

func (a *AuthService) saveTokens(identityKey, access, refresh string, userID int32) error {
	dir := a.cfg.AccountDir(identityKey)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create account dir: %w", err)
	}

	// If userID is 0, try to preserve the existing value from disk.
	if userID == 0 {
		if existing, loadErr := a.loadTokens(identityKey); loadErr == nil {
			userID = existing.UserID
		}
	}

	data, err := json.Marshal(&savedTokens{ //nolint:gosec // G117: intentional token persistence
		AccessToken:  access,
		RefreshToken: refresh,
		UserID:       userID,
	})
	if err != nil {
		return fmt.Errorf("marshal tokens: %w", err)
	}
	return config.WritePrivateFile(a.tokenPath(identityKey), data)
}

func (a *AuthService) loadTokens(identityKey string) (*savedTokens, error) {
	data, err := os.ReadFile(a.tokenPath(identityKey))
	if err != nil {
		return nil, err
	}
	var t savedTokens
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("unmarshal tokens: %w", err)
	}
	return &t, nil
}

func (a *AuthService) clearTokens(identityKey string) error {
	return os.Remove(a.tokenPath(identityKey))
}

// ---------------------------------------------------------------------------
// Profile helper (used by SyncEngine during cold start)
// ---------------------------------------------------------------------------

// SaveProfileToStore saves a user profile from a login/sync response to the DB.
func SaveProfileToStore(ctx context.Context, db *store.Store, u *apiv1.User) error {
	if u == nil {
		return nil
	}
	return db.UpsertMyProfile(ctx, &store.MyProfile{
		UserID:      u.GetUserId(),
		Username:    u.GetUsername(),
		Phone:       u.GetPhone(),
		Email:       u.GetEmail(),
		Nickname:    u.GetNickname(),
		AvatarURL:   u.GetAvatarUrl(),
		Signature:   u.GetSignature(),
		HasPassword: u.GetHasPassword(),
		CreatedAt:   u.GetCreatedAt(),
	})
}

func (a *AuthService) RequestPasswordReset(ctx context.Context, kind apiv1.IdentityType, value string) (string, error) {
	res, err := a.rpc.Auth.ResetPasswordRequest(ctx, connect.NewRequest(&apiv1.ResetPasswordRequestRequest{IdentityType: kind, IdentityValue: value}))
	if err != nil {
		return "", err
	}
	return res.Msg.GetVerifyToken(), nil
}

func (a *AuthService) VerifyPasswordReset(ctx context.Context, token, code string) (string, error) {
	res, err := a.rpc.Auth.ResetPasswordVerify(ctx, connect.NewRequest(&apiv1.ResetPasswordVerifyRequest{VerifyToken: token, Code: code}))
	if err != nil {
		return "", err
	}
	return res.Msg.GetResetToken(), nil
}

func (a *AuthService) ConfirmPasswordReset(ctx context.Context, token, password string) error {
	_, err := a.rpc.Auth.ResetPasswordConfirm(ctx, connect.NewRequest(&apiv1.ResetPasswordConfirmRequest{ResetToken: token, NewPassword: password}))
	return err
}
