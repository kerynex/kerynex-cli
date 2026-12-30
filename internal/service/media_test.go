package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
)

func TestStorageRetry(t *testing.T) {
	data := []byte("signed file")
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(data, body) || r.Header.Get("If-None-Match") != "*" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "id=test" {
			t.Error("request changed")
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	target := &apiv1.PrepareUploadResponse{UploadUrl: srv.URL + "?id=test", ExpiresAt: time.Now().Add(time.Minute).UnixMilli(), Headers: map[string]string{"If-None-Match": "*"}}
	if err := putDirect(t.Context(), srv.Client(), bytes.NewReader(data), int64(len(data)), target); err != nil || attempts.Load() != 2 {
		t.Fatalf("attempts=%d, err=%v", attempts.Load(), err)
	}
}

func TestStorageStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		ttl    time.Duration
		hint   string
		cancel bool
	}{
		{"denied", 403, time.Minute, "", false}, {"conflict", 412, time.Minute, "", false}, {"expired", 429, time.Second, "", false}, {"too late", 429, time.Minute, "65", false}, {"cancel", 429, time.Minute, "10", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var attempts atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header().Set("Retry-After", tc.hint)
				w.WriteHeader(tc.code)
				if tc.cancel {
					time.AfterFunc(20*time.Millisecond, cancel)
				}
			}))
			defer srv.Close()
			err := putDirect(ctx, srv.Client(), bytes.NewReader([]byte{1}), 1, &apiv1.PrepareUploadResponse{UploadUrl: srv.URL, ExpiresAt: time.Now().Add(tc.ttl).UnixMilli()})
			if err == nil || attempts.Load() != 1 || (tc.cancel && !errors.Is(err, context.Canceled)) {
				t.Errorf("unexpected retry or outcome: %v", err)
			}
		})
	}
}

func TestStorageDelay(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 8 {
		d := storageBackoff(i, "", now)
		capDelay := 250 * time.Millisecond << min(i, 5)
		if d < capDelay/2 || d >= capDelay {
			t.Fatal("delay outside jitter range")
		}
	}
	if storageBackoff(0, "4", now) != 4*time.Second || storageBackoff(0, now.Add(9*time.Second).Format(http.TimeFormat), now) != 9*time.Second {
		t.Error("ignored Retry-After")
	}
}

func TestDownloadRetriesFromStart(t *testing.T) {
	dir := t.TempDir()
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "id=one" || r.Header.Get("Range") != "" || r.Header.Get("Authorization") != "" {
			t.Error("changed request")
		}
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(429)
		case 2:
			w.Header().Set("Content-Length", "9")
			_, _ = w.Write([]byte("bad"))
		case 3:
			_, _ = w.Write([]byte("recovered"))
		default:
			t.Error("unexpected request")
		}
	}))
	defer srv.Close()
	path, err := downloadObject(t.Context(), srv.Client(), dir, "id", &apiv1.GetDownloadURLResponse{Url: srv.URL + "?id=one", ExpiresAt: time.Now().Add(time.Minute).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path) //nolint:gosec // Returned by CreateTemp in this test’s private directory.
	files, listErr := os.ReadDir(dir)
	if err != nil || listErr != nil || len(files) != 1 || string(contents) != "recovered" || attempts.Load() != 3 {
		t.Fatal("partial download or leftover file")
	}
}

func TestDownloadStops(t *testing.T) {
	for _, tc := range []struct {
		name         string
		code         int
		length, hint string
		ttl          time.Duration
		want         int32
	}{
		{"expired", 429, "", "", time.Second, 1}, {"wait", 503, "", "60", time.Minute, 1}, {"denied", 403, "", "", time.Minute, 1}, {"partial", 206, "", "", time.Minute, 1}, {"oversize", 200, "104857601", "", time.Minute, 1}, {"empty", 200, "0", "", time.Minute, 1}, {"truncated", 200, "11", "", time.Minute, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if tc.length != "" {
					w.Header().Set("Content-Length", tc.length)
				}
				w.Header().Set("Retry-After", tc.hint)
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()
			_, err := downloadObject(t.Context(), srv.Client(), dir, "id", &apiv1.GetDownloadURLResponse{Url: srv.URL + "?private=test", ExpiresAt: time.Now().Add(tc.ttl).UnixMilli()})
			files, listErr := os.ReadDir(dir)
			if err == nil || strings.Contains(err.Error(), "private") || calls.Load() != tc.want || listErr != nil || len(files) != 0 {
				t.Fatal("unexpected retry, disclosure or partial output")
			}
		})
	}
}

func TestDownloadRejectsInvalidTarget(t *testing.T) {
	for _, u := range []string{"http://example.org", "https://user@example.org", "https:///", "%"} {
		if _, err := downloadObject(t.Context(), nil, t.TempDir(), "id", &apiv1.GetDownloadURLResponse{Url: u}); err == nil {
			t.Fatal("accepted invalid target")
		}
	}
}

func TestGuardedRetryRequiresCreateOnlyAndStopsOnConflict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key      string
		value    string
		expected int32
	}{
		{"s3", "If-None-Match", "*", 2}, {"oss", "x-oss-forbid-overwrite", "true", 2}, {"unprotected", "Content-Type", "text/plain", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil || string(data) != "sample" || r.Header.Get(tc.key) != tc.value {
					t.Error("request changed")
				}
				if count.Add(1) == 1 {
					w.WriteHeader(503)
					return
				}
				w.WriteHeader(412)
			}))
			defer srv.Close()
			err := putDirect(t.Context(), srv.Client(), strings.NewReader("sample"), 6, &apiv1.PrepareUploadResponse{UploadUrl: srv.URL, Headers: map[string]string{tc.key: tc.value}, ExpiresAt: time.Now().Add(time.Minute).UnixMilli()})
			if err == nil || count.Load() != tc.expected {
				t.Fatal("unexpected upload result", err, count.Load())
			}
		})
	}
}

func TestAttachmentWriteError(t *testing.T) {
	for _, test := range []struct {
		cause error
		want  string
	}{
		{syscall.ENOSPC, "disk space"},
		{syscall.EDQUOT, "disk space"},
		{syscall.EACCES, "permissions"},
		{errors.Join(errors.New("private error"), syscall.ENOSPC), "disk space"},
	} {
		err := attachmentWriteError(&os.PathError{Op: "write", Path: "private/document", Err: test.cause})
		if !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "private") {
			t.Fatalf("expected %s without path details", test.want)
		}
	}
}
