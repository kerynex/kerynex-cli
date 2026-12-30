package cmd

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReleaseChecks(t *testing.T) {
	a := releaseAsset{SizeBytes: 123, Platform: "linux", DownloadURL: "https://example.org/app.tar.gz", Checksum: strings.Repeat("ab", 32)}
	if err := validateAsset(&a); err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{"", "no", strings.Repeat("g", 64)} {
		b := a
		b.Checksum = digest
		if validateAsset(&b) == nil {
			t.Fatal("accepted invalid digest")
		}
	}
	a.DownloadURL = "http://example.org/app.zip"
	if validateAsset(&a) == nil {
		t.Fatal("accepted insecure download")
	}
	for _, tc := range []struct {
		version string
		want    bool
	}{{"1.0.1", false}, {"1.0.9", false}, {"1.0.10", true}, {"2.0.0", true}} {
		got, err := newerVersion(tc.version, "1.0.9")
		if err != nil || got != tc.want {
			t.Fatal(tc.version, got, err)
		}
	}
	if _, err := newerVersion("latest", "1.0.9"); err == nil {
		t.Fatal("accepted malformed release")
	}
}

func TestUniqueTarget(t *testing.T) {
	a := releaseAsset{Platform: "linux", Arch: "x86_64", Available: true, SizeBytes: 1, DownloadURL: "https://example.org/app.tar.gz", Checksum: strings.Repeat("ab", 32)}
	other := a
	other.Available = false
	if _, err := findAsset([]releaseAsset{a, other}, "linux", "x86_64"); err == nil {
		t.Fatal("accepted duplicate target")
	}
	if b, err := findAsset([]releaseAsset{a}, "linux", "arm64"); err != nil || b != nil {
		t.Fatal("unexpected target")
	}
	for _, size := range []int64{0, -1, maxArchiveSize + 1} {
		a.SizeBytes = size
		if validateAsset(&a) == nil {
			t.Fatal("accepted invalid size")
		}
	}
}

func TestDownloadBoundaries(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/meta" {
			_, _ = w.Write([]byte(`{"version":"0.1.0"}{}`))
			return
		}
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("abc"))
	}))
	defer srv.Close()
	old := updateClient
	updateClient = srv.Client()
	t.Cleanup(func() { updateClient = old })
	if _, err := fetchRelease(srv.URL + "/meta"); err == nil {
		t.Fatal("accepted extra manifest")
	}
	for _, size := range []int64{0, 2, 3, 4} {
		err := downloadFile(filepath.Join(t.TempDir(), "release"), srv.URL, size)
		if (err == nil) != (size == 3) {
			t.Fatalf("size %d: %v", size, err)
		}
	}
}

func TestReleaseArchive(t *testing.T) {
	for _, suffix := range []string{".tar.gz", ".zip"} {
		for _, tc := range []struct {
			names []string
			ok    bool
		}{
			{[]string{"kerynex-cli", "THIRD_PARTY_NOTICES.txt"}, true},
			{[]string{"nested/kerynex-cli"}, false},
			{[]string{"kerynex-cli", "kerynex-cli"}, false},
		} {
			d := t.TempDir()
			name := filepath.Join(d, "release"+suffix)
			f, err := newStagingFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if suffix == ".zip" {
				w := zip.NewWriter(f)
				for _, n := range tc.names {
					dst, err := w.Create(n)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = dst.Write([]byte("cli")); err != nil {
						t.Fatal(err)
					}
				}
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				gz := gzip.NewWriter(f)
				w := tar.NewWriter(gz)
				for _, n := range tc.names {
					if err = w.WriteHeader(&tar.Header{Name: n, Size: 3, Mode: 0755}); err != nil {
						t.Fatal(err)
					}
					if _, err = w.Write([]byte("cli")); err != nil {
						t.Fatal(err)
					}
				}
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
				if err = gz.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			path, err := extractBinary(name, d, "kerynex-cli")
			if (err == nil) != tc.ok {
				t.Fatalf("%s %v: %v", suffix, tc.names, err)
			}
			if tc.ok && checkTarget(path) == nil {
				t.Fatal("accepted non-executable")
			}
		}
	}
}

func TestReplaceBinary(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "cli")
	next := filepath.Join(t.TempDir(), "replacement")
	for path, content := range map[string]string{current: "first", current + ".bak": "preserve", next: ""} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	check := func(path, text string) {
		t.Helper()
		b, err := root.ReadFile(filepath.Base(path))
		if err != nil || string(b) != text {
			t.Fatalf("unexpected file %s: %v", path, err)
		}
	}
	for _, path := range []string{next, next + ".absent", dir} {
		if replaceBinary(current, path) == nil {
			t.Fatal("accepted invalid replacement")
		}
		check(current, "first")
		check(current+".bak", "preserve")
	}
	if err := os.WriteFile(next, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceBinary(current, next); err != nil {
		t.Fatal(err)
	}
	check(current, "second")
	check(current+".bak", "preserve")
	st, err := os.Stat(current)
	if err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0 {
		t.Fatal("missing executable mode")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatal("unexpected staged files")
	}
}

func TestExtractRejectsUnexpectedDestination(t *testing.T) {
	for _, name := range []string{"../kerynex-cli", "other", "subdir/kerynex-cli"} {
		if _, err := extractBinary("sample.zip", t.TempDir(), name); err == nil || err.Error() != "invalid executable name" {
			t.Fatal("accepted unexpected destination")
		}
	}
}
