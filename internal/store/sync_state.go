package store

import (
	"context"
	"fmt"
)

// GetLocalSN returns the current local sequence number from the sync_state table.
func (s *Store) GetLocalSN(ctx context.Context) (int32, error) {
	var sn int32
	if err := s.db.QueryRowContext(ctx, "SELECT sn FROM sync_state WHERE key = 'current'").Scan(&sn); err != nil {
		return 0, fmt.Errorf("get local sn: %w", err)
	}
	return sn, nil
}

// SetLocalSN updates the current local sequence number in the sync_state table.
func (s *Store) SetLocalSN(ctx context.Context, sn int32) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE sync_state SET sn = ? WHERE key = 'current'", sn); err != nil {
		return fmt.Errorf("set local sn: %w", err)
	}
	return nil
}
