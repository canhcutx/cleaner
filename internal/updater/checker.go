package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"mole-desktop/internal/config"
)

const (
	defaultGitHubAPIBase = "https://api.github.com"
	installerAssetName   = "MoleDesktop-Setup.exe"
	checksumsAssetName   = "checksums.txt"
)

var (
	// ErrPortableMode is returned when download or silent installer launch is attempted without .installed.
	ErrPortableMode = errors.New("auto-update download is disabled in portable mode")
	// ErrUntrustedHost is returned when an update URL or redirect target is not in the exact host allowlist.
	ErrUntrustedHost = errors.New("untrusted update host")
	// ErrInsecureScheme is returned when an update URL or redirect target does not use HTTPS.
	ErrInsecureScheme = errors.New("update URL must use HTTPS")
	// ErrChecksumMismatch is returned when the downloaded installer SHA-256 does not match checksums.txt.
	ErrChecksumMismatch = errors.New("installer SHA-256 checksum mismatch")
	// ErrChecksumNotFound is returned when checksums.txt does not contain an entry for MoleDesktop-Setup.exe.
	ErrChecksumNotFound = errors.New("installer checksum entry not found in checksums.txt")
)

// UpdateCheckResult summarizes the outcome of checking GitHub Releases for a newer version.
type UpdateCheckResult struct {
	Configured      bool   `json:"configured"`
	UpdateAvailable bool   `json:"update_available"`
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	ReleaseURL      string `json:"release_url"`
	InstallerURL    string `json:"installer_url"`
	ChecksumsURL    string `json:"checksums_url"`
	ReleaseNotes    string `json:"release_notes,omitempty"`
	InstalledMode   bool   `json:"installed_mode"`
}

// Option configures an Updater instance.
type Option func(*Updater)

type launcherFunc func(exe string, args []string, creationFlags uint32) error

// Updater checks GitHub Releases and performs verified silent updates for installed editions.
type Updater struct {
	paths        config.Paths
	buildInfo    config.BuildInfo
	apiBaseURL   string
	httpClient   *http.Client
	allowedHosts map[string]struct{}
	launchFn     launcherFunc
}

// NewUpdater creates an Updater bound to the given Paths and BuildInfo.
func NewUpdater(paths config.Paths, buildInfo config.BuildInfo, opts ...Option) *Updater {
	u := &Updater{
		paths:        paths,
		buildInfo:    buildInfo,
		apiBaseURL:   defaultGitHubAPIBase,
		allowedHosts: copyHostSet(defaultAllowedHosts),
		launchFn:     defaultLaunchDetached,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(u)
		}
	}
	if u.httpClient == nil {
		u.httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return u
}

func withAPIBaseURLForTest(baseURL string) Option {
	return func(u *Updater) {
		u.apiBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
}

func withHTTPClientForTest(client *http.Client) Option {
	return func(u *Updater) {
		u.httpClient = client
	}
}

func withLauncherForTest(fn launcherFunc) Option {
	return func(u *Updater) {
		if fn != nil {
			u.launchFn = fn
		}
	}
}

func copyHostSet(in map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// IsInstalledMode reports whether the application was installed via setup (.installed marker present).
func (u *Updater) IsInstalledMode() bool {
	if strings.TrimSpace(u.paths.InstalledMarker) == "" {
		return false
	}
	info, err := os.Stat(u.paths.InstalledMarker)
	return err == nil && !info.IsDir()
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// CheckLatest queries GitHub Releases (/repos/<repo>/releases/latest) with a 10s timeout.
// When GitHubRepo is empty, it returns Configured: false cleanly without error.
func (u *Updater) CheckLatest(ctx context.Context) (UpdateCheckResult, error) {
	result := UpdateCheckResult{
		CurrentVersion: u.buildInfo.Version,
		InstalledMode:  u.IsInstalledMode(),
	}

	repo := strings.Trim(strings.TrimSpace(u.buildInfo.GitHubRepo), "/")
	if repo == "" {
		return result, nil
	}
	if strings.Count(repo, "/") != 1 {
		return result, fmt.Errorf("invalid github_repo format %q", u.buildInfo.GitHubRepo)
	}
	result.Configured = true

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", u.apiBaseURL, repo)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", fmt.Sprintf("MoleDesktop/%s", u.userAgentVersion()))

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return result, fmt.Errorf("github releases API returned HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return result, fmt.Errorf("decode github release response: %w", err)
	}

	result.LatestVersion = rel.TagName
	result.ReleaseURL = rel.HTMLURL
	result.ReleaseNotes = rel.Body

	for _, asset := range rel.Assets {
		switch {
		case asset.Name == installerAssetName:
			result.InstallerURL = asset.BrowserDownloadURL
		case asset.Name == checksumsAssetName:
			result.ChecksumsURL = asset.BrowserDownloadURL
		}
	}

	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.TagName) == "" {
		result.UpdateAvailable = false
		return result, nil
	}

	newer, err := IsNewerVersion(u.buildInfo.Version, rel.TagName)
	if err != nil {
		return result, err
	}
	result.UpdateAvailable = newer
	return result, nil
}

func (u *Updater) userAgentVersion() string {
	v := strings.TrimSpace(u.buildInfo.Version)
	if v == "" {
		return "dev"
	}
	return v
}
