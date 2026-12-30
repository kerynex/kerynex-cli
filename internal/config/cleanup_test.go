package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func cacheFixture(t *testing.T) *Config {
	t.Helper()
	c := &Config{RootDir: t.TempDir(), ActiveEnv: "work", Environments: map[string]*Environment{"work": {ServerAddr: "https://team.example.org"}}}
	for _, id := range []int32{5, 6} {
		key := IdentityKey(id)
		if err := c.UpsertAccount(&AccountEntry{Identity: key, UserID: id, RawValue: key + "@example.org", Nickname: "name-" + key}); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{c.AccountDBPath(key), c.AccountLogPath(key), filepath.Join(c.AccountDir(key), "tokens.json")} {
			if err := WritePrivateFile(name, []byte("fixture")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := WritePrivateFile(c.LogPath(), []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	return c
}

func requireFixture(t *testing.T, name string) {
	t.Helper()
	b, err := os.ReadFile(name) //nolint:gosec // test directory
	if err != nil || string(b) != "fixture" {
		t.Fatalf("fixture changed: %v", err)
	}
}

func TestClearAccountForgetsProfileAndPreservesOtherAccount(t *testing.T) {
	c := cacheFixture(t)
	if err := c.ClearCache("user_5@example.org", false); err != nil {
		t.Fatal(err)
	}
	reg, err := c.LoadRegistry()
	if err != nil || len(reg.Accounts) != 1 || reg.Active != "user_6" {
		t.Fatal("lost other account", err)
	}
	data, err := os.ReadFile(c.registryPath()) //nolint:gosec // test directory
	if err != nil || strings.Contains(string(data), "user_5") {
		t.Fatal("profile retained", err)
	}
	if _, err := os.Stat(c.AccountDir("user_5")); !os.IsNotExist(err) {
		t.Fatal("cache retained")
	}
	requireFixture(t, c.AccountDBPath("user_6"))
	if err := c.ClearCache("", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.registryPath()); !os.IsNotExist(err) {
		t.Fatal("empty registry retained")
	}
	requireFixture(t, c.LogPath())
}

func TestMissingDirectoryAndNoAutomaticFallback(t *testing.T) {
	c := cacheFixture(t)
	if err := os.RemoveAll(c.AccountDir("user_6")); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearCache("", false); err != nil {
		t.Fatal(err)
	}
	if a, err := c.ActiveAccount(); err != nil || a != nil {
		t.Fatal("silently selected another account", err)
	}
	if err := c.ClearCache("", false); err == nil {
		t.Fatal("removed without an active account")
	}
	requireFixture(t, c.AccountDBPath("user_5"))
}

func TestCacheLockExcludesCleanupAndReleasesOnClose(t *testing.T) {
	c := cacheFixture(t)
	a, err := c.LockCache(true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.LockCache(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveAccount("user_5"); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []func() error{c.ClearLogs, func() error { return c.ClearCache("", true) }, func() error { return c.ClearCache("user_5", false) }} {
		if fn() == nil {
			t.Fatal("maintenance allowed while a client was running")
		}
	}
	requireFixture(t, c.AccountDBPath("user_5"))
	requireFixture(t, c.LogPath())
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	exclusive, err := c.LockCache(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveAccount("user_6"); err == nil {
		t.Fatal("account switch allowed during cleanup")
	}
	if err := exclusive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearLogs(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{c.LogPath(), c.AccountLogPath("user_5"), c.AccountLogPath("user_6")} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("log retained")
		}
	}
	requireFixture(t, c.AccountDBPath("user_6"))
}

func TestSingleAccountLock(t *testing.T) {
	c := cacheFixture(t)
	first, err := LockFile(c.AccountLockPath("user_5"), false)
	if err != nil {
		t.Fatal(err)
	}
	if dup, err := LockFile(c.AccountLockPath("user_5"), false); err == nil {
		_ = dup.Close()
		t.Fatal("duplicate owner")
	}
	other, err := LockFile(c.AccountLockPath("user_6"), false)
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Close()
	_ = first.Close()
	again, err := LockFile(c.AccountLockPath("user_5"), false)
	if err != nil {
		t.Fatal(err)
	}
	_ = again.Close()
}

func TestCacheAllIsScopedAndRepeatable(t *testing.T) {
	c := cacheFixture(t)
	old := c.AccountDBPath("user_5")
	c.Environments["work"].ServerAddr = "https://new.example.org"
	if err := c.UpsertAccount(&AccountEntry{Identity: "user_5", UserID: 5}); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearCache("user_5", true); err == nil {
		t.Fatal("ignored explicit selector")
	}
	for range 2 {
		if err := c.ClearCache("", true); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{c.registryPath(), c.AccountsDir()} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("scoped cache retained")
		}
	}
	requireFixture(t, old)
}

func TestInvalidOrAmbiguousAccountDoesNotDelete(t *testing.T) {
	c := cacheFixture(t)
	reg, err := c.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	reg.Accounts[0].RawValue = reg.Accounts[1].RawValue
	if err := c.SaveRegistry(reg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"user_6@example.org", "user_9", " ", ".."} {
		if err := c.ClearCache(name, false); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if err := c.SetActiveAccount("user_6@example.org"); err == nil {
		t.Fatal("ambiguous alias accepted")
	}
	reg.Accounts = append(reg.Accounts, reg.Accounts[0])
	if err := c.SaveRegistry(reg); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearCache("user_5", false); err == nil {
		t.Fatal("duplicate identities accepted")
	}
	if err := c.ClearLogs(); err == nil {
		t.Fatal("ignored bad registry")
	}
	requireFixture(t, c.LogPath())
	requireFixture(t, c.AccountDBPath("user_5"))
	requireFixture(t, c.AccountDBPath("user_6"))
}

func TestCleanupDoesNotFollowLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks can require elevated privileges")
	}
	c := cacheFixture(t)
	external := t.TempDir()
	outside := filepath.Join(external, "kerynex-cli.log")
	if err := WritePrivateFile(outside, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	dir := c.AccountDir("user_6")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, dir); err != nil {
		t.Fatal(err)
	}
	if c.ClearCache("", false) == nil || c.ClearLogs() == nil {
		t.Fatal("followed account symlink")
	}
	if err := c.ClearCache("", true); err != nil {
		t.Fatal(err)
	}
	requireFixture(t, outside)
	if err := os.Symlink(external, c.AccountsDir()); err != nil {
		t.Fatal(err)
	}
	if c.ClearCache("", true) == nil {
		t.Fatal("followed accounts symlink")
	}
	requireFixture(t, outside)
}
