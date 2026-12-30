package store

import (
	"context"
	"fmt"
)

// --- My Profile table ---

// UpsertMyProfile inserts or replaces the current user's profile.
func (s *Store) UpsertMyProfile(ctx context.Context, p *MyProfile) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO my_profile
			(user_id, username, phone, email, nickname, avatar_url, signature,
			 has_password, can_change_username, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.UserID, p.Username, p.Phone, p.Email, p.Nickname, p.AvatarURL, p.Signature,
		p.HasPassword, p.CanChangeUsername, p.CreatedAt,
	); err != nil {
		return fmt.Errorf("upsert my profile %d: %w", p.UserID, err)
	}
	return nil
}

// GetMyProfile retrieves the current user's profile.
func (s *Store) GetMyProfile(ctx context.Context) (*MyProfile, error) {
	p := &MyProfile{}
	if err := s.db.QueryRowContext(ctx, `
		SELECT user_id, username, phone, email, nickname, avatar_url, signature,
			has_password, can_change_username, created_at
		FROM my_profile LIMIT 1`).
		Scan(&p.UserID, &p.Username, &p.Phone, &p.Email, &p.Nickname, &p.AvatarURL,
			&p.Signature, &p.HasPassword, &p.CanChangeUsername, &p.CreatedAt,
		); err != nil {
		return nil, fmt.Errorf("get my profile: %w", err)
	}
	return p, nil
}

// --- Pending Friend Requests table ---

// UpsertPendingRequest inserts or replaces a pending friend request.
func (s *Store) UpsertPendingRequest(ctx context.Context, r *PendingRequest) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO pending_friend_requests
			(request_id, from_user_id, from_nickname, from_avatar_url, message, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		r.RequestID, r.FromUserID, r.FromNickname, r.FromAvatarURL, r.Message, r.CreatedAt,
	); err != nil {
		return fmt.Errorf("upsert pending request %d: %w", r.RequestID, err)
	}
	return nil
}

// DeletePendingRequest removes a pending friend request by ID.
func (s *Store) DeletePendingRequest(ctx context.Context, reqID int64) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM pending_friend_requests WHERE request_id = ?", reqID,
	); err != nil {
		return fmt.Errorf("delete pending request %d: %w", reqID, err)
	}
	return nil
}

// ListPendingRequests returns all pending friend requests ordered by created_at DESC.
func (s *Store) ListPendingRequests(ctx context.Context) ([]*PendingRequest, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT request_id, from_user_id, from_nickname, from_avatar_url, message, created_at
		FROM pending_friend_requests ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list pending requests: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var reqs []*PendingRequest
	for rows.Next() {
		r := &PendingRequest{}
		if err := rows.Scan(&r.RequestID, &r.FromUserID, &r.FromNickname, &r.FromAvatarURL, &r.Message, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan pending request: %w", err)
		}
		reqs = append(reqs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending requests: %w", err)
	}
	return reqs, nil
}

// ClearPendingRequests removes all pending friend requests.
func (s *Store) ClearPendingRequests(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM pending_friend_requests"); err != nil {
		return fmt.Errorf("clear pending requests: %w", err)
	}
	return nil
}

// --- Blocked Users table ---

// UpsertBlocked inserts or replaces a blocked user record.
func (s *Store) UpsertBlocked(ctx context.Context, userID int32, blockedAt int64) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO blocked_users (user_id, blocked_at)
		VALUES (?, ?)`,
		userID, blockedAt,
	); err != nil {
		return fmt.Errorf("upsert blocked user %d: %w", userID, err)
	}
	return nil
}

// DeleteBlocked removes a user from the blocked list.
func (s *Store) DeleteBlocked(ctx context.Context, userID int32) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM blocked_users WHERE user_id = ?", userID,
	); err != nil {
		return fmt.Errorf("delete blocked user %d: %w", userID, err)
	}
	return nil
}
