package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsolatedAccountScope(t *testing.T) {
	cfg := &Config{ActiveEnv: "work", RootDir: t.TempDir(), Environments: map[string]*Environment{"work": {ServerAddr: "https://a.example.org"}}}
	first := cfg.AccountDBPath(IdentityKey(7))
	if first == cfg.AccountDBPath(IdentityKey(8)) {
		t.Fatal("different users shared a database")
	}
	if err := cfg.UpsertAccount(&AccountEntry{Identity: IdentityKey(7), UserID: 7, RawValue: "one"}); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://b.example.org", "https://a.example.org/path", "https://a.example.org:8080", "http://a.example.org"} {
		cfg.Environments["work"].ServerAddr = url
		active, err := cfg.ActiveAccount()
		if err != nil || active != nil || cfg.AccountDBPath(IdentityKey(7)) == first {
			t.Fatal("different services shared an account", err)
		}
	}
	cfg.Environments["work"].ServerAddr = "https://a.example.org/"
	active, err := cfg.ActiveAccount()
	if err != nil || active == nil || active.UserID != 7 || cfg.AccountDBPath(IdentityKey(7)) != first {
		t.Fatal("original account lost", err)
	}
}
func TestFailedPublishCleansTemp(t *testing.T) {
	dir := t.TempDir()
	block := filepath.Join(dir, "directory")
	if err := os.Mkdir(block, 0700); err != nil {
		t.Fatal(err)
	}
	if WritePrivateFile(block, []byte("text")) == nil {
		t.Fatal("overwrote directory")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || !files[0].IsDir() {
		t.Fatal("unexpected files", err)
	}
}
