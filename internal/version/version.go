// Package version holds build-time metadata injected via ldflags.
//
//	go build -ldflags "-X github.com/kerynex/kerynex-cli/internal/version.GitVersion=v1.0.0 -X github.com/kerynex/kerynex-cli/internal/version.ReleasesBaseURL=https://... -X github.com/kerynex/kerynex-cli/internal/version.ReleaseChannel=stable"
package version

// GitVersion is set at build time via -ldflags.
var GitVersion = "dev"

// ReleasesBaseURL is the base URL for release metadata (e.g. https://downloads.example.com/releases),
// set at build time via -ldflags.
var ReleasesBaseURL = ""

// ReleaseChannel is the release channel (stable or dev), set at build time via -ldflags.
var ReleaseChannel = "stable"

// ReleasesURL returns the full URL for cli.json release metadata.
// Returns empty string if ReleasesBaseURL is not configured.
func ReleasesURL() string {
	if ReleasesBaseURL == "" {
		return ""
	}
	return ReleasesBaseURL + "/cli/channels/" + ReleaseChannel + "/cli.json"
}
