package service

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

// ProfileService handles user profile operations.
type ProfileService struct {
	rpc *net.RPCClient
	db  *store.Store
}

// NewProfileService creates a ProfileService with the given dependencies.
func NewProfileService(rpc *net.RPCClient, db *store.Store) *ProfileService {
	return &ProfileService{rpc: rpc, db: db}
}

// SetDB replaces the database (used when switching accounts).
func (p *ProfileService) SetDB(db *store.Store) { p.db = db }

// GetProfile fetches the current user's profile from the server and caches it locally.
func (p *ProfileService) GetProfile(ctx context.Context) (*store.MyProfile, error) {
	resp, err := p.rpc.User.GetProfile(ctx, connect.NewRequest(&apiv1.GetProfileRequest{}))
	if err != nil {
		return nil, fmt.Errorf("get profile: %w", err)
	}
	u := resp.Msg.GetProfile()
	profile := &store.MyProfile{
		UserID:            u.GetUserId(),
		Username:          u.GetUsername(),
		Phone:             u.GetPhone(),
		Email:             u.GetEmail(),
		Nickname:          u.GetNickname(),
		AvatarURL:         u.GetAvatarUrl(),
		Signature:         u.GetSignature(),
		HasPassword:       u.GetHasPassword(),
		CanChangeUsername: u.GetCanChangeUsername(),
		CreatedAt:         u.GetCreatedAt(),
	}
	if err := p.db.UpsertMyProfile(ctx, profile); err != nil {
		return profile, fmt.Errorf("cache profile: %w", err)
	}
	return profile, nil
}

// GetLocalProfile returns the cached profile from local DB.
func (p *ProfileService) GetLocalProfile(ctx context.Context) (*store.MyProfile, error) {
	profile, err := p.db.GetMyProfile(ctx)
	if err != nil {
		return nil, fmt.Errorf("get local profile: %w", err)
	}
	return profile, nil
}

// UpdateNickname updates the user's nickname via RPC.
func (p *ProfileService) UpdateNickname(ctx context.Context, nickname string) error {
	_, err := p.rpc.User.UpdateProfile(ctx, connect.NewRequest(&apiv1.UpdateProfileRequest{
		Nickname: &nickname,
	}))
	if err != nil {
		return fmt.Errorf("update nickname: %w", err)
	}
	return nil
}

// UpdateSignature updates the user's signature via RPC.
func (p *ProfileService) UpdateSignature(ctx context.Context, signature string) error {
	_, err := p.rpc.User.UpdateProfile(ctx, connect.NewRequest(&apiv1.UpdateProfileRequest{
		Signature: &signature,
	}))
	if err != nil {
		return fmt.Errorf("update signature: %w", err)
	}
	return nil
}

// UpdateAvatar updates the user's avatar URL via RPC.
func (p *ProfileService) UpdateAvatar(ctx context.Context, avatarURL string) error {
	_, err := p.rpc.User.UpdateProfile(ctx, connect.NewRequest(&apiv1.UpdateProfileRequest{
		AvatarUrl: &avatarURL,
	}))
	if err != nil {
		return fmt.Errorf("update avatar: %w", err)
	}
	return nil
}

// SetUsername sets the user's unique username via RPC.
func (p *ProfileService) SetUsername(ctx context.Context, username string) error {
	_, err := p.rpc.User.SetUsername(ctx, connect.NewRequest(&apiv1.SetUsernameRequest{
		Username: username,
	}))
	if err != nil {
		return fmt.Errorf("set username: %w", err)
	}
	return nil
}

// ListDevices returns the signed-in user's sessions without caching them.
func (p *ProfileService) ListDevices(ctx context.Context) ([]*apiv1.Device, error) {
	resp, err := p.rpc.User.ListDevices(ctx, connect.NewRequest(&apiv1.ListDevicesRequest{}))
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	return resp.Msg.GetDevices(), nil
}

// RemoveDevice revokes a different device on the current account.
func (p *ProfileService) RemoveDevice(ctx context.Context, id, sessionID string) error {
	_, err := p.rpc.User.RemoveDevice(ctx, connect.NewRequest(&apiv1.RemoveDeviceRequest{DeviceId: id, SessionId: sessionID}))
	if err != nil {
		return fmt.Errorf("remove device: %w", err)
	}
	return nil
}
