package service

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// ContactService handles contact-related RPC calls and local Store operations.
type ContactService struct {
	rpc *net.RPCClient
	db  *store.Store
}

// NewContactService creates a ContactService with the given dependencies.
func NewContactService(rpc *net.RPCClient, db *store.Store) *ContactService {
	return &ContactService{rpc: rpc, db: db}
}

// SetDB replaces the database (used when switching accounts).
func (c *ContactService) SetDB(db *store.Store) { c.db = db }

// ListLocal returns contacts from the local DB.
func (c *ContactService) ListLocal() ([]*store.Contact, error) {
	contacts, err := c.db.ListContacts(context.Background())
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}
	return contacts, nil
}

// SearchUsersWithType searches users filtered by account type (0=all, 1=user, 2=agent).
func (c *ContactService) SearchUsersWithType(ctx context.Context, query string, accountType int32) ([]*sharedv1.UserInfo, error) {
	resp, err := c.rpc.Contact.SearchUsers(ctx, connect.NewRequest(&apiv1.SearchUsersRequest{
		Query:       query,
		AccountType: apiv1.SearchAccountType(accountType),
	}))
	if err != nil {
		return nil, fmt.Errorf("search users with type: %w", err)
	}
	return resp.Msg.GetItems(), nil
}

// SendFriendRequest sends a friend request to the target user.
func (c *ContactService) SendFriendRequest(ctx context.Context, userID int32, message string) error {
	_, err := c.rpc.Contact.SendFriendRequest(ctx, connect.NewRequest(&apiv1.SendFriendRequestRequest{
		TargetUserId: userID,
		Message:      message,
	}))
	if err != nil {
		return fmt.Errorf("send friend request: %w", err)
	}
	return nil
}

// AddContact directly adds an agent to contacts (no approval needed).
func (c *ContactService) AddContact(ctx context.Context, userID int32) error {
	_, err := c.rpc.Contact.AddContact(ctx, connect.NewRequest(&apiv1.AddContactRequest{
		TargetUserId: userID,
	}))
	if err != nil {
		return fmt.Errorf("add contact: %w", err)
	}
	return nil
}

// AcceptFriendRequest accepts a pending friend request and removes it from local DB.
func (c *ContactService) AcceptFriendRequest(ctx context.Context, requestID int64) error {
	_, err := c.rpc.Contact.AcceptFriendRequest(ctx, connect.NewRequest(&apiv1.AcceptFriendRequestRequest{
		RequestId: requestID,
	}))
	if err != nil {
		return fmt.Errorf("accept friend request: %w", err)
	}
	if err := c.db.DeletePendingRequest(ctx, requestID); err != nil {
		return fmt.Errorf("delete pending request: %w", err)
	}
	return nil
}

// RejectFriendRequest rejects a pending friend request and removes it from local DB.
func (c *ContactService) RejectFriendRequest(ctx context.Context, requestID int64) error {
	_, err := c.rpc.Contact.RejectFriendRequest(ctx, connect.NewRequest(&apiv1.RejectFriendRequestRequest{
		RequestId: requestID,
	}))
	if err != nil {
		return fmt.Errorf("reject friend request: %w", err)
	}
	if err := c.db.DeletePendingRequest(ctx, requestID); err != nil {
		return fmt.Errorf("delete pending request: %w", err)
	}
	return nil
}

// DeleteContact removes a contact via RPC and from local DB.
func (c *ContactService) DeleteContact(ctx context.Context, userID int32) error {
	_, err := c.rpc.Contact.DeleteContact(ctx, connect.NewRequest(&apiv1.DeleteContactRequest{
		ContactUserId: userID,
	}))
	if err != nil {
		return fmt.Errorf("delete contact: %w", err)
	}
	if err := c.db.DeleteContact(ctx, userID); err != nil {
		return fmt.Errorf("delete contact locally: %w", err)
	}
	return nil
}

// UpdateAlias sets or clears a custom alias for a contact via RPC and updates local DB.
func (c *ContactService) UpdateAlias(ctx context.Context, userID int32, alias string) error {
	_, err := c.rpc.Contact.UpdateContactAlias(ctx, connect.NewRequest(&apiv1.UpdateContactAliasRequest{
		ContactUserId: userID,
		Alias:         &alias,
	}))
	if err != nil {
		return fmt.Errorf("update contact alias: %w", err)
	}
	if err := c.db.UpdateAlias(ctx, userID, alias); err != nil {
		return fmt.Errorf("update alias locally: %w", err)
	}
	return nil
}

// BlockUser blocks a user via RPC and records it in local DB.
func (c *ContactService) BlockUser(ctx context.Context, userID int32) error {
	_, err := c.rpc.Contact.BlockUser(ctx, connect.NewRequest(&apiv1.BlockUserRequest{
		TargetUserId: userID,
	}))
	if err != nil {
		return fmt.Errorf("block user: %w", err)
	}
	if err := c.db.UpsertBlocked(ctx, userID, time.Now().UnixMilli()); err != nil {
		return fmt.Errorf("upsert blocked locally: %w", err)
	}
	return nil
}

// UnblockUser unblocks a user via RPC and removes the record from local DB.
func (c *ContactService) UnblockUser(ctx context.Context, userID int32) error {
	_, err := c.rpc.Contact.UnblockUser(ctx, connect.NewRequest(&apiv1.UnblockUserRequest{
		TargetUserId: userID,
	}))
	if err != nil {
		return fmt.Errorf("unblock user: %w", err)
	}
	if err := c.db.DeleteBlocked(ctx, userID); err != nil {
		return fmt.Errorf("delete blocked locally: %w", err)
	}
	return nil
}

// ListPendingRequests returns pending friend requests from local DB.
func (c *ContactService) ListPendingRequests() ([]*store.PendingRequest, error) {
	reqs, err := c.db.ListPendingRequests(context.Background())
	if err != nil {
		return nil, fmt.Errorf("list pending requests: %w", err)
	}
	return reqs, nil
}
