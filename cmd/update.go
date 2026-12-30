package cmd

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kerynex/kerynex-cli/internal/version"
	"github.com/spf13/cobra"
)

type releaseInfo struct {
	Version     string         `json:"version"`
	ReleaseDate string         `json:"release_date"`
	Assets      []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Platform    string `json:"platform"`
	Arch        string `json:"arch"`
	Available   bool   `json:"available"`
	DownloadURL string `json:"download_url"`
	Checksum    string `json:"checksum_sha256"`
	SizeBytes   int64  `json:"size_bytes"`
}

const (
	maxArchiveSize = 128 << 20
	maxBinarySize  = 256 << 20
)

var forceUpdate bool

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update kerynex-cli to the latest version",
	Long: `Check for a newer version and replace the current binary.

The command fetches release metadata, compares versions, downloads the
matching binary for your OS/architecture, verifies the SHA-256 checksum,
and replaces the running binary in-place.`,
	RunE: runUpdate,
}

func init() {
	updateCmd.Flags().BoolVarP(&forceUpdate, "force", "f", false, "re-install even if already on the latest version")
	rootCmd.AddCommand(updateCmd)
}

func runUpdate(_ *cobra.Command, _ []string) error {
	releasesURL := version.ReleasesURL()
	if releasesURL == "" {
		return fmt.Errorf("update is not available in this build (no releases URL configured)")
	}

	currentVersion := strings.TrimPrefix(version.GitVersion, "v")
	fmt.Printf("Current version: %s\n", currentVersion)

	// Fetch release metadata.
	fmt.Println("Checking for updates ...")
	release, err := fetchRelease(releasesURL)
	if err != nil {
		return fmt.Errorf("failed to check for updates: %w", err)
	}

	if release.Version == "" || release.Version == "0.0.0" {
		fmt.Println("No release available yet.")
		return nil
	}

	newer, err := newerVersion(release.Version, currentVersion)
	if err != nil {
		return err
	}
	if !newer && (!forceUpdate || release.Version != currentVersion) {
		fmt.Printf("Already on the latest version (v%s).\n", currentVersion)
		return nil
	}

	// Find matching asset.
	platform, arch := detectPlatformArch()
	asset, err := findAsset(release.Assets, platform, arch)
	if err != nil {
		return err
	}
	if asset == nil {
		return fmt.Errorf("no binary available for %s/%s", platform, arch)
	}
	if !asset.Available {
		return fmt.Errorf("binary for %s/%s is not yet available", platform, arch)
	}

	fmt.Printf("Updating to v%s (%s/%s) ...\n", release.Version, platform, arch)

	// Enforce HTTPS to prevent MITM attacks.
	if err := validateAsset(asset); err != nil {
		return err
	}

	// Download to temp file.
	tmpDir, err := os.MkdirTemp("", "kerynex-cli-update-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir) //nolint:errcheck // best-effort temp dir cleanup

	archivePath := filepath.Join(tmpDir, filepath.Base(asset.DownloadURL))
	fmt.Printf("Downloading %s ...\n", filepath.Base(asset.DownloadURL))
	if err := downloadFile(archivePath, asset.DownloadURL, asset.SizeBytes); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	actual, err := fileSHA256(archivePath)
	if err != nil {
		return fmt.Errorf("checksum calculation failed: %w", err)
	}
	if !strings.EqualFold(actual, asset.Checksum) {
		return fmt.Errorf("checksum mismatch")
	}
	// Extract binary.
	fmt.Println("Extracting ...")
	binaryName := "kerynex-cli"
	if runtime.GOOS == "windows" {
		binaryName = "kerynex-cli.exe"
	}
	extractedPath, err := extractBinary(archivePath, tmpDir, binaryName)
	if err != nil {
		return fmt.Errorf("extraction failed: %w", err)
	}

	if err := checkTarget(extractedPath); err != nil {
		return err
	}

	// Replace current binary.
	selfPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot determine current binary path: %w", err)
	}
	selfPath, err = filepath.EvalSymlinks(selfPath)
	if err != nil {
		return fmt.Errorf("cannot resolve symlinks: %w", err)
	}

	fmt.Printf("Replacing %s ...\n", selfPath)
	if err := replaceBinary(selfPath, extractedPath); err != nil {
		return fmt.Errorf("failed to replace binary: %w", err)
	}

	fmt.Printf("Updated to v%s successfully.\n", release.Version)
	return nil
}

var numericVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func newerVersion(candidate, current string) (bool, error) {
	if !numericVersion.MatchString(candidate) || !numericVersion.MatchString(current) {
		return false, fmt.Errorf("expected numeric release versions")
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	for i := range a {
		x, e := strconv.ParseUint(a[i], 10, 32)
		y, f := strconv.ParseUint(b[i], 10, 32)
		if e != nil || f != nil {
			return false, fmt.Errorf("version component out of range")
		}
		if x != y {
			return x > y, nil
		}
	}
	return false, nil
}

func validateAsset(asset *releaseAsset) error {
	u, err := url.Parse(asset.DownloadURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (!strings.HasSuffix(u.Path, ".tar.gz") && !strings.HasSuffix(u.Path, ".zip")) {
		return fmt.Errorf("expected an HTTPS archive URL")
	}
	if asset.SizeBytes <= 0 || asset.SizeBytes > maxArchiveSize {
		return fmt.Errorf("invalid archive size")
	}
	if (asset.Platform == "windows") != strings.HasSuffix(u.Path, ".zip") {
		return fmt.Errorf("unexpected archive type for target")
	}
	digest, err := hex.DecodeString(asset.Checksum)
	if err != nil || len(digest) != sha256.Size {
		return fmt.Errorf("missing or invalid SHA-256")
	}
	return nil
}

var updateClient = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || req.URL.Scheme != "https" {
		return fmt.Errorf("invalid release redirect")
	}
	return nil
}}

func fetchRelease(releasesURL string) (*releaseInfo, error) {
	if !strings.HasPrefix(releasesURL, "https://") {
		return nil, fmt.Errorf("expected HTTPS metadata")
	}
	ctx := context.Background()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := updateClient.Do(req) //nolint:gosec // URL is injected at build time via ldflags
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from releases endpoint", resp.StatusCode)
	}

	var release releaseInfo
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("release metadata too large")
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, fmt.Errorf("invalid release metadata: %w", err)
	}
	return &release, nil
}

func detectPlatformArch() (string, string) {
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}

	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x86_64"
	}
	// arm64 stays as-is

	return platform, arch
}

func findAsset(assets []releaseAsset, platform, arch string) (*releaseAsset, error) {
	var target *releaseAsset
	for i := range assets {
		if assets[i].Platform == platform && assets[i].Arch == arch {
			if target != nil {
				return nil, fmt.Errorf("duplicate release target %s/%s", platform, arch)
			}
			target = &assets[i]
		}
	}
	return target, nil
}

// Use a private staging directory and refuse to follow an existing output.
func newStagingFile(path string) (*os.File, error) {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

func downloadFile(dst, url string, size int64) error {
	ctx := context.Background()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // URL comes from trusted release metadata
	if err != nil {
		return err
	}
	resp, err := updateClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	if size <= 0 || size > maxArchiveSize || (resp.ContentLength >= 0 && resp.ContentLength != size) {
		return fmt.Errorf("archive size mismatch")
	}
	f, err := newStagingFile(dst)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, size+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("archive size mismatch")
	}
	return closeErr
}

func fileSHA256(path string) (string, error) {
	f, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractBinary(archivePath, destDir, binaryName string) (string, error) {
	if binaryName != "kerynex-cli" && binaryName != "kerynex-cli.exe" {
		return "", fmt.Errorf("invalid executable name")
	}
	lower := strings.ToLower(archivePath)

	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(archivePath, destDir, binaryName)
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(archivePath, destDir, binaryName)
	default:
		return "", fmt.Errorf("unsupported archive format: %s", filepath.Base(archivePath))
	}
}

// Only the single root executable from our release format is eligible.
func extractFromTarGz(archivePath, destDir, binaryName string) (string, error) {
	f, err := os.OpenInRoot(filepath.Dir(archivePath), filepath.Base(archivePath))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(io.LimitReader(gz, maxBinarySize+(16<<20)))
	path := ""
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Name != binaryName {
			continue
		}
		if path != "" || hdr.Typeflag != tar.TypeReg || hdr.Size <= 0 || hdr.Size > maxBinarySize {
			return "", fmt.Errorf("invalid binary entry")
		}
		path = filepath.Join(destDir, binaryName)
		if err := extractFile(path, tr, hdr.Size); err != nil {
			return "", err
		}
	}
	if path == "" {
		return "", fmt.Errorf("%s not found in archive", binaryName)
	}
	return path, nil
}

func extractFromZip(archivePath, destDir, binaryName string) (string, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	var target *zip.File
	for _, f := range r.File {
		if f.Name != binaryName {
			continue
		}
		if target != nil || !f.Mode().IsRegular() {
			return "", fmt.Errorf("invalid binary entry")
		}
		target = f
	}
	if target == nil {
		return "", fmt.Errorf("%s not found in archive", binaryName)
	}
	size := target.UncompressedSize64
	if size == 0 || size > maxBinarySize {
		return "", fmt.Errorf("invalid executable size")
	}
	rc, err := target.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	path := filepath.Join(destDir, binaryName)
	return path, extractFile(path, rc, int64(size))
}

func extractFile(path string, src io.Reader, size int64) error {
	f, err := newStagingFile(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, size+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("binary size mismatch")
	}
	return closeErr
}

func checkTarget(path string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil || info.Path != "github.com/kerynex/kerynex-cli" {
		return fmt.Errorf("expected a Kerynex CLI executable")
	}
	var platform, arch string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "GOOS":
			platform = setting.Value
		case "GOARCH":
			arch = setting.Value
		}
	}
	if platform != runtime.GOOS || arch != runtime.GOARCH {
		return fmt.Errorf("executable does not match the current platform")
	}
	return nil
}

// Stage the entire file next to the executable before changing the live path.
func replaceBinary(currentPath, newPath string) error {
	src, err := os.OpenInRoot(filepath.Dir(newPath), filepath.Base(newPath))
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBinarySize {
		return fmt.Errorf("invalid replacement executable")
	}
	stage, err := os.CreateTemp(filepath.Dir(currentPath), ".kerynex-update-*")
	if err != nil {
		return err
	}
	name := stage.Name()
	defer func() { _ = os.Remove(name) }()
	n, err := io.Copy(stage, io.LimitReader(src, info.Size()+1))
	if err == nil && n != info.Size() {
		err = fmt.Errorf("incomplete executable")
	}
	if err == nil {
		err = stage.Chmod(0755)
	}
	if err == nil {
		err = stage.Sync()
	}
	closeErr := stage.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if runtime.GOOS != "windows" {
		return os.Rename(name, currentPath)
	}

	// Windows locks the running executable. Keep an independent recovery path
	// until the staged file has replaced it, without deleting user backups.
	backup := name + ".old"
	if err := os.Rename(currentPath, backup); err != nil {
		return fmt.Errorf("save current executable: %w", err)
	}
	if err := os.Rename(name, currentPath); err != nil {
		if restoreErr := os.Rename(backup, currentPath); restoreErr != nil {
			return fmt.Errorf("install failed: %w, restore %s manually: %w", err, backup, restoreErr)
		}
		return err
	}
	_ = os.Remove(backup)
	return nil
}
