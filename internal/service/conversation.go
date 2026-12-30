package service

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// ConversationService handles conversation list, mute, and delete operations.
type ConversationService struct {
	rpc *net.RPCClient
	db  *store.Store
}

// NewConversationService creates a ConversationService with the given dependencies.
func NewConversationService(rpc *net.RPCClient, db *store.Store) *ConversationService {
	return &ConversationService{rpc: rpc, db: db}
}

// SetDB replaces the database (used when switching accounts).
func (c *ConversationService) SetDB(db *store.Store) { c.db = db }

// ListLocal returns conversations from the local DB sorted by last_message_time desc.
func (c *ConversationService) ListLocal() ([]*store.Conversation, error) {
	convs, err := c.db.ListConversations(context.Background())
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	return convs, nil
}

// GetDisplayName returns the display name for a conversation.
// GROUP conversations use the group cache; PRIVATE conversations use the user cache.
func (c *ConversationService) GetDisplayName(conv *store.Conversation) string {
	ctx := context.Background()
	if conv.ConversationType == store.ConversationTypeGroup {
		return c.db.GetGroupDisplayName(ctx, conv.GroupID)
	}
	return c.db.GetDisplayName(ctx, conv.PeerUserID)
}

// MuteConversation toggles the mute state for a conversation via RPC and updates local DB.
func (c *ConversationService) MuteConversation(ctx context.Context, convID int64, mute bool) error {
	action := sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_MUTE
	if !mute {
		action = sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_UNMUTE
	}
	_, err := c.rpc.Conversation.UpdateConversationAction(ctx, connect.NewRequest(&apiv1.UpdateConversationActionRequest{
		ConversationId: convID,
		Action:         action,
	}))
	if err != nil {
		return fmt.Errorf("update conversation action: %w", err)
	}
	if err := c.db.SetMuted(ctx, convID, mute); err != nil {
		return fmt.Errorf("set muted locally: %w", err)
	}
	return nil
}

// DeleteConversation soft-deletes a conversation via RPC and removes it from local DB.
func (c *ConversationService) DeleteConversation(ctx context.Context, convID int64) error {
	_, err := c.rpc.Conversation.UpdateConversationAction(ctx, connect.NewRequest(&apiv1.UpdateConversationActionRequest{
		ConversationId: convID,
		Action:         sharedv1.ConversationActionType_CONVERSATION_ACTION_TYPE_DELETE,
	}))
	if err != nil {
		return fmt.Errorf("delete conversation rpc: %w", err)
	}
	if err := c.db.DeleteConversation(ctx, convID); err != nil {
		return fmt.Errorf("delete conversation locally: %w", err)
	}
	return nil
}
