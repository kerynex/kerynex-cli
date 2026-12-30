package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LockFile keeps a stable inode. Closing the handle releases the lock even
// after a crash. Unlinking a lock on release would allow two live owners.
func LockFile(path string, shared bool) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := checkPath(path, false); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600) //nolint:gosec // fixed lock name under the selected local scope
	if err != nil {
		return nil, err
	}
	if err = tryLock(file, shared); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("local data is in use, close other clients for this environment and retry: %w", err)
	}
	return file, nil
}

// Check the path components before taking a maintenance lock. Never follow a
// redirected environment, accounts directory or registry during cleanup.
func (c *Config) LockCache(shared bool) (*os.File, error) {
	for _, dir := range []string{filepath.Join(c.RootDir, "servers"), c.envDir(), c.AccountsDir()} {
		if err := checkPath(dir, true); err != nil {
			return nil, err
		}
	}
	return LockFile(filepath.Join(c.envDir(), ".cache.lock"), shared)
}

func checkPath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return fmt.Errorf("unexpected file type for %s", filepath.Base(path))
	}
	return nil
}

// Keep registry updates short and serialized while multiple accounts run.
func (c *Config) lockRegistry() (func(), error) {
	guard, err := c.LockCache(true)
	if err != nil {
		return nil, err
	}
	lock, err := LockFile(filepath.Join(c.envDir(), ".registry.lock"), false)
	if err != nil {
		_ = guard.Close()
		return nil, err
	}
	return func() { _ = lock.Close(); _ = guard.Close() }, nil
}
