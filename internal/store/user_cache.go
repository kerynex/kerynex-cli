package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// UpsertUserCache inserts or replaces a user cache record.
func (s *Store) UpsertUserCache(ctx context.Context, u *UserCache) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO users_cache
			(user_id, username, nickname, avatar_url, signature, account_type, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.UserID, u.Username, u.Nickname, u.AvatarURL, u.Signature, u.AccountType, u.UpdatedAt,
	); err != nil {
		return fmt.Errorf("upsert user cache %d: %w", u.UserID, err)
	}
	return nil
}

// GetUserCache retrieves a cached user by ID.
func (s *Store) GetUserCache(ctx context.Context, userID int32) (*UserCache, error) {
	u := &UserCache{}
	if err := s.db.QueryRowContext(ctx, `
		SELECT user_id, username, nickname, avatar_url, signature, account_type, updated_at
		FROM users_cache WHERE user_id = ?`, userID).
		Scan(&u.UserID, &u.Username, &u.Nickname, &u.AvatarURL, &u.Signature, &u.AccountType, &u.UpdatedAt); err != nil {
		return nil, fmt.Errorf("get user cache %d: %w", userID, err)
	}
	return u, nil
}

// GetDisplayName returns the best available display name for a user.
// Priority: nickname > username > "User {id}".
func (s *Store) GetDisplayName(ctx context.Context, userID int32) string {
	var nickname, username string
	err := s.db.QueryRowContext(ctx,
		"SELECT nickname, username FROM users_cache WHERE user_id = ?", userID,
	).Scan(&nickname, &username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Sprintf("User %d", userID)
		}
		return fmt.Sprintf("User %d", userID)
	}
	if nickname != "" {
		return nickname
	}
	if username != "" {
		return username
	}
	return fmt.Sprintf("User %d", userID)
}

// BatchUpsertUserCache inserts or replaces multiple user cache records in a single transaction.
func (s *Store) BatchUpsertUserCache(ctx context.Context, users []*UserCache) error {
	if len(users) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin batch upsert user cache tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO users_cache
			(user_id, username, nickname, avatar_url, signature, account_type, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare batch upsert user cache: %w", err)
	}
	defer stmt.Close() //nolint:errcheck // tx.Commit handles finalization

	for _, u := range users {
		if _, err := stmt.ExecContext(ctx,
			u.UserID, u.Username, u.Nickname, u.AvatarURL, u.Signature, u.AccountType, u.UpdatedAt,
		); err != nil {
			return fmt.Errorf("batch upsert user cache %d: %w", u.UserID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit batch upsert user cache tx: %w", err)
	}
	return nil
}

// GetGroupDisplayName returns the display name for a group.
// Falls back to "Group" if not found in cache.
func (s *Store) GetGroupDisplayName(ctx context.Context, groupID int32) string {
	var name string
	err := s.db.QueryRowContext(ctx,
		"SELECT name FROM groups_cache WHERE group_id = ?", groupID,
	).Scan(&name)
	if err != nil || name == "" {
		return "Group"
	}
	return name
}
