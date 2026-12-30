package store

import (
	"context"
	"fmt"
)

// UpsertContact inserts or replaces a contact record.
func (s *Store) UpsertContact(ctx context.Context, c *Contact) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO contacts (user_id, alias, account_type, added_at)
		VALUES (?, ?, ?, ?)`,
		c.UserID, c.Alias, c.AccountType, c.AddedAt,
	); err != nil {
		return fmt.Errorf("upsert contact %d: %w", c.UserID, err)
	}
	return nil
}

// DeleteContact removes a contact by user ID.
func (s *Store) DeleteContact(ctx context.Context, userID int32) error {
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM contacts WHERE user_id = ?", userID,
	); err != nil {
		return fmt.Errorf("delete contact %d: %w", userID, err)
	}
	return nil
}

// ListContacts returns all contacts ordered by added_at DESC.
func (s *Store) ListContacts(ctx context.Context) ([]*Contact, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT user_id, alias, account_type, added_at FROM contacts ORDER BY added_at DESC")
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}
	defer rows.Close() //nolint:errcheck // rows.Err checked below

	var contacts []*Contact
	for rows.Next() {
		c := &Contact{}
		if err := rows.Scan(&c.UserID, &c.Alias, &c.AccountType, &c.AddedAt); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		contacts = append(contacts, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}
	return contacts, nil
}

// IsContact checks whether a user is in the contacts list.
func (s *Store) IsContact(ctx context.Context, userID int32) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM contacts WHERE user_id = ?", userID,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("check contact %d: %w", userID, err)
	}
	return count > 0, nil
}

// UpdateAlias updates the alias for a contact.
func (s *Store) UpdateAlias(ctx context.Context, userID int32, alias string) error {
	if _, err := s.db.ExecContext(ctx,
		"UPDATE contacts SET alias = ? WHERE user_id = ?", alias, userID,
	); err != nil {
		return fmt.Errorf("update alias for contact %d: %w", userID, err)
	}
	return nil
}
