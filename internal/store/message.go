package store

import (
	"context"
	"database/sql"
	"fmt"
)

// InsertMessage inserts a new message. Uses INSERT OR REPLACE to handle
// idempotent re-inserts (e.g. optimistic send followed by server confirmation).
func (s *Store) InsertMessage(ctx context.Context, m *Message) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO messages
			(conversation_id, message_id, sender_id, msg_type, content, body,
			 thread_root_id, reply_to_msg_id, reply_context, edited_at, edited, created_at,
			 send_state, client_message_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ConversationID, m.MessageID, m.SenderID, m.MsgType,
		m.Content, m.Body, m.ThreadRootID, m.ReplyToMsgID, m.ReplyContext,
		m.EditedAt, m.Edited, m.CreatedAt, m.SendState, m.ClientMessageID,
	); err != nil {
		return fmt.Errorf("insert message %d in conversation %d: %w", m.MessageID, m.ConversationID, err)
	}
	return nil
}

// GetMessages returns messages for a conversation with cursor-based pagination.
// Messages with message_id < beforeID are returned in descending order, limited by limit.
// If beforeID <= 0, no upper bound is applied.
func (s *Store) GetMessages(ctx context.Context, convID int64, beforeID int64, limit int) ([]*Message, error) {
	var rows *sql.Rows
	var err error

	if beforeID > 0 {
		rows, err = s.db.QueryContext(ctx, `
			SELECT conversation_id, message_id, sender_id, msg_type, content, body,
				thread_root_id, reply_to_msg_id, reply_context, edited_at, edited, created_at,
				send_state, client_message_id
			FROM messages
			WHERE conversation_id = ? AND message_id < ?
			ORDER BY message_id DESC LIMIT ?`,
			convID, beforeID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT conversation_id, message_id, sender_id, msg_type, content, body,
				thread_root_id, reply_to_msg_id, reply_context, edited_at, edited, created_at,
				send_state, client_message_id
			FROM messages
			WHERE conversation_id = ?
			ORDER BY message_id DESC LIMIT ?`,
			convID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("get messages for conversation %d: %w", convID, err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, fmt.Errorf("scan messages for conversation %d: %w", convID, err)
	}
	return msgs, nil
}

// DeleteMessage removes a single message by conversation and message ID.
func (s *Store) DeleteMessage(ctx context.Context, convID, msgID int64) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM messages WHERE conversation_id = ? AND message_id = ?", convID, msgID,
	); err != nil {
		return fmt.Errorf("delete message %d in conversation %d: %w", msgID, convID, err)
	}
	return nil
}

// DeleteMessagesUpTo removes all messages in a conversation with message_id <= upToMsgID.
func (s *Store) DeleteMessagesUpTo(ctx context.Context, convID, upToMsgID int64) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM messages WHERE conversation_id = ? AND message_id <= ?", convID, upToMsgID,
	); err != nil {
		return fmt.Errorf("delete messages up to %d in conversation %d: %w", upToMsgID, convID, err)
	}
	return nil
}

// UpdateSendState updates the send state of a message.
func (s *Store) UpdateSendState(ctx context.Context, convID, msgID int64, state SendState) error {
	if _, err := s.db.ExecContext(ctx,
		"UPDATE messages SET send_state = ? WHERE conversation_id = ? AND message_id = ?",
		state, convID, msgID,
	); err != nil {
		return fmt.Errorf("update send state for message %d in conversation %d: %w", msgID, convID, err)
	}
	return nil
}

// MessageBody returns the last received payload for a single timeline entry.
func (s *Store) MessageBody(ctx context.Context, convID, msgID int64) ([]byte, error) {
	var b []byte
	err := s.db.QueryRowContext(ctx, "SELECT body FROM messages WHERE conversation_id = ? AND message_id = ?", convID, msgID).Scan(&b)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return b, err
}

// UpsertStreamMessage inserts or replaces a streaming message.
// Used for streaming message updates (DELTA/END phases).
func (s *Store) UpsertStreamMessage(ctx context.Context, msg *Message) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO messages
			(conversation_id, message_id, sender_id, msg_type, content, body,
			 thread_root_id, reply_to_msg_id, reply_context, edited_at, edited, created_at,
			 send_state, client_message_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ConversationID, msg.MessageID, msg.SenderID, msg.MsgType,
		msg.Content, msg.Body, msg.ThreadRootID, msg.ReplyToMsgID, msg.ReplyContext,
		msg.EditedAt, msg.Edited, msg.CreatedAt, msg.SendState, msg.ClientMessageID,
	); err != nil {
		return fmt.Errorf("upsert stream message %d in conversation %d: %w", msg.MessageID, msg.ConversationID, err)
	}
	return nil
}

func scanMessages(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]*Message, error) {
	var msgs []*Message
	for rows.Next() {
		m := &Message{}
		if err := rows.Scan(
			&m.ConversationID, &m.MessageID, &m.SenderID, &m.MsgType,
			&m.Content, &m.Body, &m.ThreadRootID, &m.ReplyToMsgID, &m.ReplyContext,
			&m.EditedAt, &m.Edited, &m.CreatedAt, &m.SendState, &m.ClientMessageID,
		); err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	return msgs, rows.Err()
}

func (s *Store) ThreadMessages(ctx context.Context, conv, root, oldest int64, includeRoot bool) ([]*Message, error) {
	rows, err := s.db.QueryContext(ctx, `
	SELECT conversation_id, message_id, sender_id, msg_type, content, body,
		thread_root_id, reply_to_msg_id, reply_context, edited_at, edited, created_at, send_state, client_message_id
	FROM messages WHERE conversation_id=? AND ((? AND message_id=?) OR (thread_root_id=? AND message_id>=?))
	ORDER BY message_id DESC`, conv, includeRoot, root, root, oldest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}
