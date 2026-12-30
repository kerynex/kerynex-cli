package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/kerynex/kerynex-cli/internal/net"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// MediaService handles media upload and download operations.
type MediaService struct {
	rpc         *net.RPCClient
	downloadDir string
}

// NewMediaService creates a MediaService with the given dependencies.
func NewMediaService(rpc *net.RPCClient, downloadDir string) *MediaService {
	return &MediaService{rpc: rpc, downloadDir: downloadDir}
}

var storageClient = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (m *MediaService) UploadFile(ctx context.Context, path string, purpose sharedv1.MediaPurpose) (*sharedv1.MediaFileInfo, error) {
	f, err := os.Open(path) //nolint:gosec // Explicit local path supplied by the user via /file.
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > 100<<20 {
		return nil, errors.New("expected a regular file of 1 byte to 100 MiB")
	}
	name := filepath.Base(path)
	typ := detectContentType(name)
	rpc := m.rpc.Media
	res, err := rpc.PrepareUpload(ctx, connect.NewRequest(&apiv1.PrepareUploadRequest{FileName: name, ContentType: typ, Size: st.Size(), Purpose: purpose}))
	if err != nil {
		return nil, err
	}
	target := res.Msg
	id := target.SessionId

	if !strings.HasPrefix(target.UploadUrl, "https://") || id == "" {
		return nil, errors.New("invalid storage target")
	}
	if err := putDirect(ctx, storageClient, f, st.Size(), target); err != nil {
		return nil, err
	}
	r, err := rpc.CompleteUpload(ctx, connect.NewRequest(&apiv1.CompleteUploadRequest{SessionId: id}))
	if err != nil {
		return nil, err
	}
	return r.Msg.File, nil
}

// Only create-only signatures permit replay after an ambiguous transport failure.
func putDirect(ctx context.Context, client *http.Client, f io.ReaderAt, size int64, target *apiv1.PrepareUploadResponse) error {
	headers := http.Header{}
	for k, v := range target.Headers {
		switch strings.ToLower(k) {
		case "content-type", "x-oss-forbid-overwrite", "if-none-match":
			headers.Set(k, v)
		default:
			return errors.New("unexpected storage header")
		}
	}
	if size >= 10_000_000 {
		headers.Set("Expect", "100-continue")
	}
	createOnly := headers.Get("If-None-Match") == "*" || strings.EqualFold(headers.Get("x-oss-forbid-overwrite"), "true")
	interruptions := 0
	deadline := min(time.Now().Add(time.Minute).UnixMilli(), target.ExpiresAt-2000)
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt > 0 && time.Now().UnixMilli() >= deadline {
			return errors.New("storage retry window expired")
		}
		// Independent bounded readers avoid racing an HTTP transport that is
		// still closing a previous request after an early rejection.
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.UploadUrl, io.NewSectionReader(f, 0, size))
		if err != nil {
			return errors.New("invalid storage URL")
		}
		req.ContentLength = size
		req.Header = headers.Clone()
		resp, err := client.Do(req)
		status, hint := 0, ""
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var local *os.PathError
			var cert *tls.CertificateVerificationError
			if !createOnly || errors.As(err, &local) || errors.As(err, &cert) {
				return errors.New("storage upload failed")
			}
		} else {
			_ = resp.Body.Close()
			status = resp.StatusCode
			hint = resp.Header.Get("Retry-After")
			if status/100 == 2 {
				return nil
			}
		}
		if status != http.StatusTooManyRequests {
			if !createOnly || interruptions >= 3 || (status != 0 && status != 408 && status != 502 && status != 503 && status != 504) {
				if status == 0 {
					return errors.New("storage upload failed")
				}
				return fmt.Errorf("storage refused upload (%d)", status)
			}
			interruptions++
		}
		now := time.Now()
		wait := storageBackoff(attempt, hint, now)
		if attempt >= 8 || now.Add(wait).UnixMilli() >= deadline {
			return fmt.Errorf("storage upload retry window exhausted (%d)", status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func storageBackoff(attempt int, hint string, now time.Time) time.Duration {
	ceiling := 250 * time.Millisecond << min(attempt, 5)
	jitter := rand.N(ceiling / 2) //nolint:gosec // Non-security retry jitter.
	wait := ceiling/2 + jitter
	if seconds, err := strconv.ParseUint(strings.TrimSpace(hint), 10, 32); err == nil {
		return max(wait, time.Duration(seconds)*time.Second)
	}
	if date, err := http.ParseTime(hint); err == nil {
		return max(wait, date.Sub(now))
	}
	return wait
}

const maxDownloadSize = 100 << 20

func (m *MediaService) Download(ctx context.Context, id string) (string, error) {
	if m.downloadDir == "" {
		return "", errors.New("sign in before downloading")
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", errors.New("expected a file ID")
	}
	target, err := m.rpc.Media.GetDownloadURL(ctx, connect.NewRequest(&apiv1.GetDownloadURLRequest{FileId: id}))
	if err != nil {
		return "", fmt.Errorf("get download url: %w", err)
	}
	return downloadObject(ctx, storageClient, m.downloadDir, id, target.Msg)
}

// Reuse one signed URL. Never treat a partial response as a complete object.
func downloadObject(ctx context.Context, client *http.Client, dir, id string, target *apiv1.GetDownloadURLResponse) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.Url, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.Hostname() == "" || req.URL.User != nil {
		return "", errors.New("invalid storage URL")
	}
	req.Header.Set("Accept-Encoding", "identity")
	deadline := min(time.Now().Add(time.Minute).UnixMilli(), target.ExpiresAt-2000)
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if attempt > 0 && time.Now().UnixMilli() >= deadline {
			return "", errors.New("download retry window expired")
		}
		path, hint, retry, err := fetchObject(client, req, dir, id)
		if ctx.Err() != nil && err != nil {
			return "", ctx.Err()
		}
		if !retry || attempt >= 3 {
			return path, err
		}
		now := time.Now()
		wait := storageBackoff(attempt, hint, now)
		if now.Add(wait).UnixMilli() >= deadline {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
}

// Preserve actionable failures without displaying local paths or signed URLs.
func attachmentWriteError(err error) error {
	full := errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
	// Windows returns ERROR_DISK_FULL or ERROR_HANDLE_DISK_FULL.
	if runtime.GOOS == "windows" {
		full = full || errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))
	}
	if full {
		return errors.New("not enough disk space. Free space and retry the download")
	}
	return errors.New("cannot save attachment. Check the download directory and permissions")
}

func fetchObject(client *http.Client, req *http.Request, dir, id string) (string, string, bool, error) {
	res, err := client.Do(req)
	if err != nil {
		return "", "", true, errors.New("storage download failed")
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case 408, 429, 502, 503, 504:
		return "", res.Header.Get("Retry-After"), true, fmt.Errorf("download refused (%d)", res.StatusCode)
	case http.StatusOK:
	default:
		return "", "", false, fmt.Errorf("download refused (%d)", res.StatusCode)
	}
	if res.ContentLength == 0 || res.ContentLength > maxDownloadSize {
		return "", "", false, errors.New("invalid download size")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", "", false, attachmentWriteError(err)
	}
	file, err := os.CreateTemp(dir, id+"-*")
	if err != nil {
		return "", "", false, attachmentWriteError(err)
	}
	n, readErr := io.Copy(file, io.LimitReader(res.Body, maxDownloadSize+1))
	var syncErr error
	if readErr == nil && n > 0 && n <= maxDownloadSize {
		syncErr = file.Sync()
	}
	closeErr := errors.Join(syncErr, file.Close())
	if readErr == nil && closeErr == nil && n > 0 && n <= maxDownloadSize && (res.ContentLength < 0 || n == res.ContentLength) {
		return file.Name(), "", false, nil
	}
	if err = os.Remove(file.Name()); err != nil {
		return "", "", false, errors.New("cannot remove incomplete download. Check the download directory")
	}
	var disk *os.PathError
	if closeErr != nil || errors.As(readErr, &disk) {
		return "", "", false, attachmentWriteError(errors.Join(readErr, closeErr))
	}
	if n > maxDownloadSize {
		return "", "", false, errors.New("invalid download size")
	}
	return "", "", true, errors.New("incomplete download")
}

// detectContentType infers MIME type from file extension.
func detectContentType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".m4a":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg":
		return "audio/ogg"
	case ".pdf":
		return "application/pdf"
	default:
		return "application/octet-stream"
	}
}
