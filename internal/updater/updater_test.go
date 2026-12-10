package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mole-desktop/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newMockClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler(rec, r)
			res := rec.Result()
			res.Request = r
			return res, nil
		}),
	}
}

func newUpdaterTestPaths(t *testing.T, installed bool) config.Paths {
	t.Helper()
	appRoot := t.TempDir()
	marker := filepath.Join(appRoot, ".installed")
	if installed {
		if err := os.WriteFile(marker, []byte("installed\n"), 0o644); err != nil {
			t.Fatalf("write .installed marker: %v", err)
		}
	}
	return config.Paths{
		AppRoot:         appRoot,
		InstalledMarker: marker,
	}
}

func TestSemverRejectsDowngradeAndEqualVersion(t *testing.T) {
	cases := []struct {
		current   string
		candidate string
		wantNewer bool
		wantErr   bool
	}{
		{"1.0.0", "1.0.1", true, false},
		{"v1.0.0", "v1.1.0", true, false},
		{"1.2.3", "2.0.0", true, false},
		{"1.0.0-dev", "1.0.0", true, false},
		{"1.0.0-alpha.1", "1.0.0-alpha.2", true, false},
		{"1.0.0-alpha", "1.0.0-beta", true, false},
		{"1.0.0", "1.0.0", false, false},
		{"v1.2.3", "1.2.3", false, false},
		{"1.2.0", "1.1.9", false, false},
		{"2.0.0", "1.9.9", false, false},
		{"1.2.0", "1.2.0-rc.1", false, false},
		{"1.0.0", "not-a-version", false, true},
		{"invalid", "1.0.0", false, true},
		{"1.0", "1.0.1", false, true},
	}

	for _, tc := range cases {
		got, err := IsNewerVersion(tc.current, tc.candidate)
		if (err != nil) != tc.wantErr {
			t.Errorf("IsNewerVersion(%q, %q) err=%v, wantErr=%v", tc.current, tc.candidate, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.wantNewer {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.current, tc.candidate, got, tc.wantNewer)
		}
	}
}

func TestCheckLatestConfiguredAndUnconfigured(t *testing.T) {
	paths := newUpdaterTestPaths(t, false)

	// Unconfigured repo returns cleanly with Configured=false.
	unconf := NewUpdater(paths, config.BuildInfo{Version: "1.0.0", GitHubRepo: ""})
	res, err := unconf.CheckLatest(t.Context())
	if err != nil {
		t.Fatalf("CheckLatest unconfigured error: %v", err)
	}
	if res.Configured || res.UpdateAvailable {
		t.Fatalf("unexpected unconfigured result: %#v", res)
	}

	// Configured repo calls /repos/<repo>/releases/latest with MoleDesktop/<ver> User-Agent.
	var gotUA string
	var gotPath string
	apiClient := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.3.0",
			"html_url": "https://github.com/acme/mole-desktop/releases/tag/v1.3.0",
			"body":     "Bug fixes",
			"assets": []map[string]any{
				{
					"name":                 "MoleDesktop-Setup.exe",
					"browser_download_url": "https://github.com/acme/mole-desktop/releases/download/v1.3.0/MoleDesktop-Setup.exe",
				},
				{
					"name":                 "checksums.txt",
					"browser_download_url": "https://github.com/acme/mole-desktop/releases/download/v1.3.0/checksums.txt",
				},
			},
		})
	})

	u := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.2.0", GitHubRepo: "acme/mole-desktop"},
		withAPIBaseURLForTest("https://api.github.com"),
		withHTTPClientForTest(apiClient),
	)
	res, err = u.CheckLatest(t.Context())
	if err != nil {
		t.Fatalf("CheckLatest error: %v", err)
	}
	if !res.Configured || !res.UpdateAvailable {
		t.Fatalf("expected Configured=true and UpdateAvailable=true, got %#v", res)
	}
	if res.LatestVersion != "v1.3.0" || res.InstallerURL == "" || res.ChecksumsURL == "" || res.ReleaseURL == "" {
		t.Fatalf("missing fields in CheckLatest result: %#v", res)
	}
	if gotPath != "/repos/acme/mole-desktop/releases/latest" {
		t.Fatalf("API path = %q", gotPath)
	}
	if gotUA != "MoleDesktop/1.2.0" {
		t.Fatalf("User-Agent = %q, want %q", gotUA, "MoleDesktop/1.2.0")
	}
	if res.InstalledMode {
		t.Fatalf("expected InstalledMode=false in portable mode")
	}
}

func TestUpdaterRejectsUntrustedRedirectHost(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	paths := newUpdaterTestPaths(t, true)

	// Verify exact production allowlist rejects untrusted hosts and HTTP.
	allowedURLs := []string{
		"https://github.com/acme/mole/releases/download/v1.0.0/MoleDesktop-Setup.exe",
		"https://objects.githubusercontent.com/github-production-release-asset/1234",
		"https://release-assets.githubusercontent.com/github-production-release-asset/5678",
	}
	for _, raw := range allowedURLs {
		if err := validateUpdateURL(raw, defaultAllowedHosts); err != nil {
			t.Errorf("expected allowed URL %q, got err=%v", raw, err)
		}
	}
	disallowedURLs := []string{
		"http://github.com/acme/mole/releases/download/v1.0.0/MoleDesktop-Setup.exe",
		"https://evil.example.com/Setup.exe",
		"https://github.com.evil.com/Setup.exe",
		"https://sub.github.com/Setup.exe",
		"https://api.github.com/Setup.exe",
		"https://github.com:8443/Setup.exe",
	}
	for _, raw := range disallowedURLs {
		if err := validateUpdateURL(raw, defaultAllowedHosts); err == nil {
			t.Errorf("expected rejection for untrusted/insecure URL %q", raw)
		}
	}

	// Reject initial untrusted host before making any network call.
	var hits atomic.Int32
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	prodUpdater := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withHTTPClientForTest(client),
	)
	_, err := prodUpdater.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://evil.example.com/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, nil)
	if !errors.Is(err, ErrUntrustedHost) {
		t.Fatalf("expected ErrUntrustedHost, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 requests for untrusted initial URL, got %d", hits.Load())
	}

	// Redirecting from github.com -> https://evil.example.com must fail in CheckRedirect!
	var evilHits atomic.Int32
	installerBytes := []byte("MZ-dummy-installer")
	sum := sha256.Sum256(installerBytes)
	checksumBody := fmt.Sprintf("%s  MoleDesktop-Setup.exe\n", hex.EncodeToString(sum[:]))

	redirectClient := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case "evil.example.com":
			evilHits.Add(1)
			w.WriteHeader(http.StatusOK)
		case "github.com":
			if strings.HasSuffix(r.URL.Path, "/checksums.txt") {
				_, _ = w.Write([]byte(checksumBody))
				return
			}
			http.Redirect(w, r, "https://evil.example.com/MoleDesktop-Setup.exe", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})

	u := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withHTTPClientForTest(redirectClient),
	)

	_, err = u.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://github.com/acme/mole/releases/download/v1.1.0/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, nil)
	if !errors.Is(err, ErrUntrustedHost) {
		t.Fatalf("expected ErrUntrustedHost on 302 redirect, got %v", err)
	}
	if evilHits.Load() != 0 {
		t.Fatalf("evil host received %d requests, want 0", evilHits.Load())
	}

	// Redirecting from github.com -> http://objects.githubusercontent.com (HTTP downgrade) must fail!
	downgradeClient := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/checksums.txt") {
			_, _ = w.Write([]byte(checksumBody))
			return
		}
		http.Redirect(w, r, "http://objects.githubusercontent.com/asset/MoleDesktop-Setup.exe", http.StatusFound)
	})
	uDowngrade := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withHTTPClientForTest(downgradeClient),
	)
	_, err = uDowngrade.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://github.com/acme/mole/releases/download/v1.1.0/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, nil)
	if !errors.Is(err, ErrInsecureScheme) {
		t.Fatalf("expected ErrInsecureScheme on HTTP redirect, got %v", err)
	}

	// Verify temp update dir has no leftover installer.
	updateDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp", "MoleDesktop-Update")
	entries, _ := os.ReadDir(updateDir)
	for _, e := range entries {
		t.Fatalf("expected no leftover files in update dir, found %q", e.Name())
	}
}

func TestUpdaterDeletesFileOnChecksumMismatch(t *testing.T) {
	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	paths := newUpdaterTestPaths(t, true)

	installerBytes := []byte("MZ-corrupted-or-tampered-installer-payload")
	wrongHex := strings.Repeat("0", 64)
	checksumBody := fmt.Sprintf("%s  MoleDesktop-Setup.exe\n", wrongHex)

	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			_, _ = w.Write([]byte(checksumBody))
		case strings.HasSuffix(r.URL.Path, "/MoleDesktop-Setup.exe"):
			_, _ = w.Write(installerBytes)
		default:
			http.NotFound(w, r)
		}
	})

	u := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withHTTPClientForTest(client),
	)

	installerPath, err := u.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://github.com/acme/mole/releases/download/v1.1.0/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, nil)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got err=%v", err)
	}
	if installerPath != "" {
		t.Fatalf("expected empty installerPath on mismatch, got %q", installerPath)
	}

	updateDir := filepath.Join(localAppData, "Temp", "MoleDesktop-Update")
	entries, err := os.ReadDir(updateDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir(%q): %v", updateDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected corrupted installer deleted from %q, found %d entries", updateDir, len(entries))
	}
}

func TestUpdaterDownloadAndVerifySuccess(t *testing.T) {
	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	paths := newUpdaterTestPaths(t, true)

	installerBytes := []byte("MZ-valid-installer-binary-content-1234567890")
	sum := sha256.Sum256(installerBytes)
	checksumBody := fmt.Sprintf("%s *MoleDesktop-Setup.exe\n", hex.EncodeToString(sum[:]))

	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Host == "github.com" && strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			_, _ = w.Write([]byte(checksumBody))
		case r.URL.Host == "github.com" && strings.HasSuffix(r.URL.Path, "/MoleDesktop-Setup.exe"):
			http.Redirect(w, r, "https://objects.githubusercontent.com/github-production-release-asset/1234/MoleDesktop-Setup.exe", http.StatusFound)
		case r.URL.Host == "objects.githubusercontent.com":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(installerBytes)))
			_, _ = w.Write(installerBytes)
		default:
			http.NotFound(w, r)
		}
	})

	u := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withHTTPClientForTest(client),
	)

	var lastDownloaded, lastTotal int64
	gotPath, err := u.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://github.com/acme/mole/releases/download/v1.1.0/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, func(downloaded, total int64) {
		lastDownloaded = downloaded
		lastTotal = total
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify error: %v", err)
	}
	expectedDir := filepath.Join(localAppData, "Temp", "MoleDesktop-Update")
	if filepath.Dir(gotPath) != expectedDir {
		t.Fatalf("installer saved in %q, want %q", filepath.Dir(gotPath), expectedDir)
	}
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", gotPath, err)
	}
	if string(gotBytes) != string(installerBytes) {
		t.Fatalf("downloaded bytes mismatch")
	}
	if lastDownloaded != int64(len(installerBytes)) || lastTotal != int64(len(installerBytes)) {
		t.Fatalf("progress callback got (%d, %d), want (%d, %d)", lastDownloaded, lastTotal, len(installerBytes), len(installerBytes))
	}
}

func TestUpdaterPortableModeReportsNotifyOnly(t *testing.T) {
	paths := newUpdaterTestPaths(t, false)
	u := NewUpdater(paths, config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"})

	if u.IsInstalledMode() {
		t.Fatalf("IsInstalledMode() = true without .installed marker, want false")
	}

	_, err := u.DownloadAndVerify(t.Context(), UpdateCheckResult{
		UpdateAvailable: true,
		InstallerURL:    "https://github.com/acme/mole/releases/download/v1.1.0/MoleDesktop-Setup.exe",
		ChecksumsURL:    "https://github.com/acme/mole/releases/download/v1.1.0/checksums.txt",
	}, nil)
	if !errors.Is(err, ErrPortableMode) {
		t.Fatalf("expected ErrPortableMode from DownloadAndVerify, got %v", err)
	}

	dummyExe := filepath.Join(t.TempDir(), "MoleDesktop-Setup.exe")
	_ = os.WriteFile(dummyExe, []byte("MZ"), 0o755)
	if err := u.LaunchSilentUpdate(dummyExe); !errors.Is(err, ErrPortableMode) {
		t.Fatalf("expected ErrPortableMode from LaunchSilentUpdate, got %v", err)
	}
}

func TestLaunchSilentUpdateArgsAndFlags(t *testing.T) {
	paths := newUpdaterTestPaths(t, true)
	dummyExe := filepath.Join(t.TempDir(), "MoleDesktop-Setup.exe")
	if err := os.WriteFile(dummyExe, []byte("MZ"), 0o755); err != nil {
		t.Fatalf("write dummy installer: %v", err)
	}

	var gotExe string
	var gotArgs []string
	var gotFlags uint32
	u := NewUpdater(
		paths,
		config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole"},
		withLauncherForTest(func(exe string, args []string, creationFlags uint32) error {
			gotExe = exe
			gotArgs = append([]string(nil), args...)
			gotFlags = creationFlags
			return nil
		}),
	)

	if err := u.LaunchSilentUpdate(dummyExe); err != nil {
		t.Fatalf("LaunchSilentUpdate error: %v", err)
	}
	if gotExe != dummyExe {
		t.Fatalf("exe = %q, want %q", gotExe, dummyExe)
	}
	wantArgs := []string{"/SILENT", "/CLOSEAPPLICATIONS", "/RESTARTAPPLICATIONS"}
	if strings.Join(gotArgs, "|") != strings.Join(wantArgs, "|") {
		t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
	}
	if gotFlags != createNoWindow {
		t.Fatalf("creationFlags = 0x%x, want 0x%x", gotFlags, createNoWindow)
	}
}
