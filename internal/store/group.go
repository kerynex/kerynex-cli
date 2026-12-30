package store

import (
	"context"
	"database/sql"
	"fmt"
)

// --- Groups table ---

// UpsertGroup inserts or replaces a joined group record.
func (s *Store) UpsertGroup(ctx context.Context, g *Group) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO groups (group_id, conversation_id, joined_at)
		VALUES (?, ?, ?)`,
		g.GroupID, g.ConversationID, g.JoinedAt,
	); err != nil {
		return fmt.Errorf("upsert group %d: %w", g.GroupID, err)
	}
	return nil
}

// DeleteGroup discards local access to a group and its cached content together.
func (s *Store) DeleteGroup(ctx context.Context, groupID int32) error {
	if groupID <= 0 {
		return fmt.Errorf("invalid group ID %d", groupID)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := purgeGroup(ctx, tx, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

func purgeGroup(ctx context.Context, tx *sql.Tx, groupID int32) error {
	for _, query := range []string{
		"DELETE FROM messages WHERE conversation_id = ?",
		"DELETE FROM incomplete_streams WHERE conversation_id = ?",
		"DELETE FROM conversations WHERE conversation_id = ?",
		"DELETE FROM group_members_cache WHERE group_id = ?",
		"DELETE FROM groups WHERE group_id = ?",
		"DELETE FROM groups_cache WHERE group_id = ?",
	} {
		if _, err := tx.ExecContext(ctx, query, groupID); err != nil {
			return fmt.Errorf("purge group %d: %w", groupID, err)
		}
	}
	return nil
}

// ListGroups returns all joined groups ordered by joined_at DESC.
func (s *Store) ListGroups(ctx context.Context) ([]*Group, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT group_id, conversation_id, joined_at FROM groups ORDER BY joined_at DESC")
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var groups []*Group
	for rows.Next() {
		g := &Group{}
		if err := rows.Scan(&g.GroupID, &g.ConversationID, &g.JoinedAt); err != nil {
			return nil, fmt.Errorf("scan group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate groups: %w", err)
	}
	return groups, nil
}

// --- Groups Cache table ---

// UpsertGroupCache inserts or replaces a group cache record.
func (s *Store) UpsertGroupCache(ctx context.Context, gc *GroupCache) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO groups_cache
			(group_id, name, avatar_url, description, owner_id, status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		gc.GroupID, gc.Name, gc.AvatarURL, gc.Description, gc.OwnerID, gc.Status, gc.UpdatedAt,
	); err != nil {
		return fmt.Errorf("upsert group cache %d: %w", gc.GroupID, err)
	}
	return nil
}

// GetGroupCache retrieves a cached group by ID.
func (s *Store) GetGroupCache(ctx context.Context, groupID int32) (*GroupCache, error) {
	gc := &GroupCache{}
	if err := s.db.QueryRowContext(ctx, `
		SELECT group_id, name, avatar_url, description, owner_id, status, updated_at
		FROM groups_cache WHERE group_id = ?`, groupID).
		Scan(&gc.GroupID, &gc.Name, &gc.AvatarURL, &gc.Description, &gc.OwnerID, &gc.Status, &gc.UpdatedAt); err != nil {
		return nil, fmt.Errorf("get group cache %d: %w", groupID, err)
	}
	return gc, nil
}

// --- Agents Cache table ---

// UpsertAgentCache inserts or replaces an agent cache record.
func (s *Store) UpsertAgentCache(ctx context.Context, ac *AgentCache) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO agents_cache
			(agent_user_id, description, commands, creator_id, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ac.AgentUserID, ac.Description, ac.Commands, ac.CreatorID, ac.Status, ac.CreatedAt, ac.UpdatedAt,
	); err != nil {
		return fmt.Errorf("upsert agent cache %d: %w", ac.AgentUserID, err)
	}
	return nil
}

// GetAgentCache retrieves a cached agent by user ID.
func (s *Store) GetAgentCache(ctx context.Context, agentUserID int32) (*AgentCache, error) {
	ac := &AgentCache{}
	if err := s.db.QueryRowContext(ctx, `
		SELECT agent_user_id, description, commands, creator_id, status, created_at, updated_at
		FROM agents_cache WHERE agent_user_id = ?`, agentUserID).
		Scan(&ac.AgentUserID, &ac.Description, &ac.Commands, &ac.CreatorID, &ac.Status, &ac.CreatedAt, &ac.UpdatedAt); err != nil {
		return nil, fmt.Errorf("get agent cache %d: %w", agentUserID, err)
	}
	return ac, nil
}

// --- Group Members Cache table ---

// UpsertGroupMember inserts or replaces a group member cache record.
func (s *Store) UpsertGroupMember(ctx context.Context, gm *GroupMemberCache) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO group_members_cache
			(group_id, user_id, role, joined_at, cached_at)
		VALUES (?, ?, ?, ?, ?)`,
		gm.GroupID, gm.UserID, gm.Role, gm.JoinedAt, gm.CachedAt,
	); err != nil {
		return fmt.Errorf("upsert group member %d/%d: %w", gm.GroupID, gm.UserID, err)
	}
	return nil
}

// ListGroupMembers returns all cached members for a group.
func (s *Store) ListGroupMembers(ctx context.Context, groupID int32) ([]*GroupMemberCache, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id, user_id, role, joined_at, cached_at
		FROM group_members_cache WHERE group_id = ?`, groupID)
	if err != nil {
		return nil, fmt.Errorf("list group members %d: %w", groupID, err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var members []*GroupMemberCache
	for rows.Next() {
		gm := &GroupMemberCache{}
		if err := rows.Scan(&gm.GroupID, &gm.UserID, &gm.Role, &gm.JoinedAt, &gm.CachedAt); err != nil {
			return nil, fmt.Errorf("scan group member: %w", err)
		}
		members = append(members, gm)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group members: %w", err)
	}
	return members, nil
}

// DeleteGroupMembers removes all cached members for a group.
func (s *Store) DeleteGroupMembers(ctx context.Context, groupID int32) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM group_members_cache WHERE group_id = ?", groupID,
	); err != nil {
		return fmt.Errorf("delete group members %d: %w", groupID, err)
	}
	return nil
}

// --- Incomplete Streams table ---

// InsertIncompleteStream records a streaming message that has started but not completed.
func (s *Store) InsertIncompleteStream(ctx context.Context, is *IncompleteStream) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO incomplete_streams (conversation_id, message_id, started_at)
		VALUES (?, ?, ?)`,
		is.ConversationID, is.MessageID, is.StartedAt,
	); err != nil {
		return fmt.Errorf("insert incomplete stream %d/%d: %w", is.ConversationID, is.MessageID, err)
	}
	return nil
}

// DeleteIncompleteStream removes a completed or failed streaming message record.
func (s *Store) DeleteIncompleteStream(ctx context.Context, convID int64, msgID int64) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM incomplete_streams WHERE conversation_id = ? AND message_id = ?", convID, msgID,
	); err != nil {
		return fmt.Errorf("delete incomplete stream %d/%d: %w", convID, msgID, err)
	}
	return nil
}

// ListIncompleteStreams returns all incomplete streaming message records.
func (s *Store) ListIncompleteStreams(ctx context.Context) ([]*IncompleteStream, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT conversation_id, message_id, started_at FROM incomplete_streams")
	if err != nil {
		return nil, fmt.Errorf("list incomplete streams: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var streams []*IncompleteStream
	for rows.Next() {
		is := &IncompleteStream{}
		if err := rows.Scan(&is.ConversationID, &is.MessageID, &is.StartedAt); err != nil {
			return nil, fmt.Errorf("scan incomplete stream: %w", err)
		}
		streams = append(streams, is)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incomplete streams: %w", err)
	}
	return streams, nil
}
