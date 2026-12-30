package store

import (
	"context"
	"fmt"
)

// UpsertConversation inserts or replaces a conversation record.
func (s *Store) UpsertConversation(ctx context.Context, c *Conversation) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO conversations
			(conversation_id, conversation_type, peer_user_id, group_id,
			 last_message_time, last_message_id, last_read_message_id, is_muted, draft)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ConversationID, c.ConversationType, c.PeerUserID, c.GroupID,
		c.LastMessageTime, c.LastMessageID, c.LastReadMessageID, c.IsMuted, c.Draft,
	); err != nil {
		return fmt.Errorf("upsert conversation %d: %w", c.ConversationID, err)
	}
	return nil
}

// GetConversation retrieves a single conversation by ID.
func (s *Store) GetConversation(ctx context.Context, convID int64) (*Conversation, error) {
	c := &Conversation{}
	if err := s.db.QueryRowContext(ctx, `
		SELECT conversation_id, conversation_type, peer_user_id, group_id,
			last_message_time, last_message_id, last_read_message_id, is_muted, draft
		FROM conversations WHERE conversation_id = ?`, convID).
		Scan(&c.ConversationID, &c.ConversationType, &c.PeerUserID, &c.GroupID,
			&c.LastMessageTime, &c.LastMessageID, &c.LastReadMessageID, &c.IsMuted, &c.Draft,
		); err != nil {
		return nil, fmt.Errorf("get conversation %d: %w", convID, err)
	}
	return c, nil
}

// ListConversations returns all conversations ordered by last_message_time DESC.
func (s *Store) ListConversations(ctx context.Context) ([]*Conversation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT conversation_id, conversation_type, peer_user_id, group_id,
			last_message_time, last_message_id, last_read_message_id, is_muted, draft
		FROM conversations ORDER BY last_message_time DESC`)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var convs []*Conversation
	for rows.Next() {
		c := &Conversation{}
		if err := rows.Scan(&c.ConversationID, &c.ConversationType, &c.PeerUserID, &c.GroupID,
			&c.LastMessageTime, &c.LastMessageID, &c.LastReadMessageID, &c.IsMuted, &c.Draft,
		); err != nil {
			return nil, fmt.Errorf("scan conversation: %w", err)
		}
		convs = append(convs, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conversations: %w", err)
	}
	return convs, nil
}

// UpdateLastMessage updates the last message ID and time for a conversation.
// The update only applies if the new message ID is greater than the current one.
func (s *Store) UpdateLastMessage(ctx context.Context, convID, msgID, msgTime int64) error {
	if _, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET last_message_id = ?, last_message_time = ?
		WHERE conversation_id = ? AND last_message_id < ?`,
		msgID, msgTime, convID, msgID,
	); err != nil {
		return fmt.Errorf("update last message for conversation %d: %w", convID, err)
	}
	return nil
}

// UpdateReadWatermark advances the read watermark for a conversation.
// The update only applies if the new message ID is greater than the current watermark.
func (s *Store) UpdateReadWatermark(ctx context.Context, convID int64, msgID int64) error {
	if _, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET last_read_message_id = ?
		WHERE conversation_id = ? AND last_read_message_id < ?`,
		msgID, convID, msgID,
	); err != nil {
		return fmt.Errorf("update read watermark for conversation %d: %w", convID, err)
	}
	return nil
}

// SetMuted sets the muted state for a conversation.
func (s *Store) SetMuted(ctx context.Context, convID int64, muted bool) error {
	if _, err := s.db.ExecContext(ctx,
		"UPDATE conversations SET is_muted = ? WHERE conversation_id = ?", muted, convID,
	); err != nil {
		return fmt.Errorf("set muted for conversation %d: %w", convID, err)
	}
	return nil
}

// DeleteConversation removes a conversation record.
func (s *Store) DeleteConversation(ctx context.Context, convID int64) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM conversations WHERE conversation_id = ?", convID,
	); err != nil {
		return fmt.Errorf("delete conversation %d: %w", convID, err)
	}
	return nil
}

// EnsureGroupConversation links cached group messages to the sidebar without
// overwriting drafts, mute settings or an existing read watermark.
func (s *Store) EnsureGroupConversation(ctx context.Context, groupID int32) error {
	id := MakeGroupConversationID(groupID)
	_, err := s.db.ExecContext(ctx, `
  INSERT INTO conversations(conversation_id,conversation_type,group_id,last_message_time,last_message_id)
  SELECT conversation_id,?,?,created_at,message_id FROM messages
  WHERE conversation_id = ? AND NOT EXISTS (SELECT 1 FROM conversations WHERE conversation_id = ?)
  ORDER BY message_id DESC LIMIT 1
  ON CONFLICT(conversation_id) DO NOTHING`, ConversationTypeGroup, groupID, id, id)
	if err != nil {
		return fmt.Errorf("ensure group conversation: %w", err)
	}
	return nil
}
