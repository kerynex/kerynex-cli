package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	_ "modernc.org/sqlite"
)

// Store provides typed access to the local SQLite database.
type Store struct {
	db *sql.DB
}

const schemaVersion = 3

// Open creates or opens the SQLite database at dbPath, enables WAL mode,
// and initializes a new cache.
func Open(dbPath string) (*Store, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	// Each pooled connection must wait for concurrent sync and send writes.
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// Force the driver to create the file by pinging the connection.
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close() //nolint:errcheck // best-effort cleanup on init failure
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	// Restrict file permissions to owner-only read/write (skip on Windows
	// where POSIX permissions are not meaningful).
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dbPath, 0600); err != nil {
			_ = db.Close() //nolint:errcheck // best-effort cleanup on init failure
			return nil, fmt.Errorf("chmod db file: %w", err)
		}
	}

	ctx := context.Background()

	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close() //nolint:errcheck // best-effort cleanup on init failure
		return nil, fmt.Errorf("enable WAL mode: %w", err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		_ = db.Close() //nolint:errcheck // best-effort cleanup on init failure
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	s := &Store{db: db}
	if err := s.initialize(ctx); err != nil {
		_ = db.Close() //nolint:errcheck // best-effort cleanup on init failure
		return nil, fmt.Errorf("initialize cache: %w", err)
	}
	return s, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// ClearAll deletes all rows from every table and resets the local SN to zero.
func (s *Store) ClearAll(ctx context.Context) error {
	tables := []string{
		"messages",
		"conversations",
		"contacts",
		"users_cache",
		"groups",
		"groups_cache",
		"agents_cache",
		"group_members_cache",
		"incomplete_streams",
		"my_profile",
		"pending_friend_requests",
		"blocked_users",
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin clear-all tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	for _, t := range tables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+t); err != nil { //nolint:gosec
			return fmt.Errorf("clear table %s: %w", t, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sync_state SET sn = 0 WHERE key = 'current'"); err != nil {
		return fmt.Errorf("reset sync_state: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit clear-all tx: %w", err)
	}
	return nil
}

func (s *Store) initialize(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == schemaVersion {
		return nil
	}
	if version == 2 {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE messages ADD COLUMN thread_root_id INTEGER NOT NULL DEFAULT 0; PRAGMA user_version = 3"); err != nil {
			return err
		}
		return tx.Commit()
	}
	if version != 0 {
		return fmt.Errorf("unsupported cache schema %d", version)
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

const schema = `
CREATE TABLE IF NOT EXISTS sync_state (
    key  TEXT PRIMARY KEY,
    sn   INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO sync_state (key, sn) VALUES ('current', 0);

CREATE TABLE IF NOT EXISTS conversations (
    conversation_id      INTEGER PRIMARY KEY,
    conversation_type    INTEGER NOT NULL DEFAULT 0,
    peer_user_id         INTEGER NOT NULL DEFAULT 0,
    group_id             INTEGER NOT NULL DEFAULT 0,
    last_message_time    INTEGER NOT NULL DEFAULT 0,
    last_message_id      INTEGER NOT NULL DEFAULT 0,
    last_read_message_id INTEGER NOT NULL DEFAULT 0,
    is_muted             INTEGER NOT NULL DEFAULT 0,
    draft                TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS messages (
    conversation_id    INTEGER NOT NULL,
    message_id         INTEGER NOT NULL,
    sender_id          INTEGER NOT NULL DEFAULT 0,
    msg_type           INTEGER NOT NULL DEFAULT 0,
    content            TEXT    NOT NULL DEFAULT '',
    body               BLOB,
    thread_root_id     INTEGER NOT NULL DEFAULT 0,
    reply_to_msg_id    INTEGER NOT NULL DEFAULT 0,
    reply_context      BLOB,
    edited_at          INTEGER NOT NULL DEFAULT 0,
    edited             INTEGER NOT NULL DEFAULT 0,
    created_at         INTEGER NOT NULL DEFAULT 0,
    send_state         INTEGER NOT NULL DEFAULT 0,
    client_message_id  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (conversation_id, message_id)
);

CREATE TABLE IF NOT EXISTS contacts (
    user_id      INTEGER PRIMARY KEY,
    alias        TEXT    NOT NULL DEFAULT '',
    account_type INTEGER NOT NULL DEFAULT 1,
    added_at     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS users_cache (
    user_id      INTEGER PRIMARY KEY,
    username     TEXT    NOT NULL DEFAULT '',
    nickname     TEXT    NOT NULL DEFAULT '',
    avatar_url   TEXT    NOT NULL DEFAULT '',
    signature    TEXT    NOT NULL DEFAULT '',
    account_type INTEGER NOT NULL DEFAULT 1,
    updated_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS groups (
    group_id        INTEGER PRIMARY KEY,
    conversation_id INTEGER NOT NULL DEFAULT 0,
    joined_at       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS groups_cache (
    group_id    INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL DEFAULT '',
    avatar_url  TEXT    NOT NULL DEFAULT '',
    description TEXT    NOT NULL DEFAULT '',
    owner_id    INTEGER NOT NULL DEFAULT 0,
    status      INTEGER NOT NULL DEFAULT 1,
    updated_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS agents_cache (
    agent_user_id INTEGER PRIMARY KEY,
    description   TEXT    NOT NULL DEFAULT '',
    commands      TEXT    NOT NULL DEFAULT '',
    creator_id    INTEGER NOT NULL DEFAULT 0,
    status        INTEGER NOT NULL DEFAULT 1,
    created_at    INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS group_members_cache (
    group_id  INTEGER NOT NULL,
    user_id   INTEGER NOT NULL,
    role      INTEGER NOT NULL DEFAULT 1,
    joined_at INTEGER NOT NULL DEFAULT 0,
    cached_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (group_id, user_id)
);

CREATE TABLE IF NOT EXISTS incomplete_streams (
    conversation_id INTEGER NOT NULL,
    message_id      INTEGER NOT NULL,
    started_at      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (conversation_id, message_id)
);

CREATE TABLE IF NOT EXISTS my_profile (
    user_id             INTEGER PRIMARY KEY,
    username            TEXT    NOT NULL DEFAULT '',
    phone               TEXT    NOT NULL DEFAULT '',
    email               TEXT    NOT NULL DEFAULT '',
    nickname            TEXT    NOT NULL DEFAULT '',
    avatar_url          TEXT    NOT NULL DEFAULT '',
    signature           TEXT    NOT NULL DEFAULT '',
    has_password        INTEGER NOT NULL DEFAULT 0,
    can_change_username INTEGER NOT NULL DEFAULT 0,
    created_at          INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS pending_friend_requests (
    request_id      INTEGER PRIMARY KEY,
    from_user_id    INTEGER NOT NULL,
    from_nickname   TEXT    NOT NULL DEFAULT '',
    from_avatar_url TEXT    NOT NULL DEFAULT '',
    message         TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS blocked_users (
    user_id    INTEGER PRIMARY KEY,
    blocked_at INTEGER NOT NULL DEFAULT 0
);
`
