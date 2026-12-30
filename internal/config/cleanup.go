package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ClearCache removes only local data for the selected server and environment.
// A missing account directory must not leave its profile in the registry.
func (c *Config) ClearCache(selector string, all bool) error {
	if all && selector != "" {
		return errors.New("choose an account or --all, not both")
	}
	guard, err := c.LockCache(false)
	if err != nil {
		return err
	}
	defer func() { _ = guard.Close() }()
	root, err := os.OpenRoot(c.envDir())
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if all {
		for _, path := range []string{c.LogPath(), c.registryPath()} {
			if err := checkPath(path, false); err != nil {
				return err
			}
		}
		if err := root.RemoveAll("accounts"); err != nil {
			return fmt.Errorf("clear accounts: %w", err)
		}
		return errors.Join(removeFile(root, "accounts.yaml"), removeFile(root, "kerynex-cli.log"))
	}
	reg, err := c.LoadRegistry()
	if err != nil {
		return err
	}
	if selector == "" {
		selector = reg.Active
	}
	if strings.TrimSpace(selector) == "" {
		return errors.New("no active account, specify a user ID or use --all")
	}
	account, err := reg.resolve(selector)
	if err != nil {
		return err
	}
	if account == nil {
		return errors.New("account not found in this environment")
	}
	if err := checkPath(c.AccountDir(account.Identity), true); err != nil {
		return err
	}
	if err := root.RemoveAll(filepath.Join("accounts", account.Identity)); err != nil {
		return fmt.Errorf("clear account data: %w", err)
	}
	kept := reg.Accounts[:0]
	for _, a := range reg.Accounts {
		if a.Identity != account.Identity {
			kept = append(kept, a)
		}
	}
	reg.Accounts = kept
	if reg.Active == account.Identity {
		reg.Active = ""
	}
	if len(kept) == 0 {
		err = removeFile(root, "accounts.yaml")
	} else {
		err = c.SaveRegistry(reg)
	}
	if err != nil {
		return fmt.Errorf("local files removed but account registry update failed, retry cleanup: %w", err)
	}
	return nil
}

func removeFile(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unexpected file type for %s", name)
	}
	return root.Remove(name)
}

// ClearLogs refuses partial success on a malformed registry or failed removal.
func (c *Config) ClearLogs() error {
	guard, err := c.LockCache(false)
	if err != nil {
		return err
	}
	defer func() { _ = guard.Close() }()
	accounts, err := c.ListAccounts()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(c.envDir())
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	names := []string{"kerynex-cli.log"}
	for _, a := range accounts {
		if err := checkPath(c.AccountDir(a.Identity), true); err != nil {
			return err
		}
		names = append(names, filepath.Join("accounts", a.Identity, "kerynex-cli.log"))
	}
	for _, name := range names {
		if err := removeFile(root, name); err != nil {
			return fmt.Errorf("clear logs: %w", err)
		}
	}
	return nil
}
