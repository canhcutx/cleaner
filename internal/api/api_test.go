package api_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"mole-desktop/internal/api"
	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/scheduler"
	"mole-desktop/internal/security"
	"mole-desktop/internal/telemetry"
	"mole-desktop/internal/updater"
)

type fakeMole struct {
	mu sync.Mutex

	statusSnapshots []json.RawMessage
	statusErr       error
	streamHook      func(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error

	analyzeOverview mole.AnalyzeReport
	analyzeByPath   map[string]mole.AnalyzeReport
	recycleResults  []mole.RecycleResult
	revealedPaths   []string

	cleanCalls  []mole.CleanOptions
	cleanResult mole.CleanResult
	cleanHook   func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error)

	apps               []mole.InstalledApp
	lastRescan         bool
	uninstallOptsCalls []mole.UninstallOptions
	uninstallResult    mole.UninstallResult

	optimizeCalls  []mole.OptimizeOptions
	optimizeResult mole.OptimizeResult

	purgeScanResult   mole.PurgeScanResult
	purgeRemoveCalls  [][]string
	purgeRemoveResult mole.PurgeRemoveResult

	installerScanResult   mole.InstallerScanResult
	installerRemoveCalls  [][]string
	installerRemoveResult mole.InstallerRemoveResult

	historyLimit int
	historyJSON  json.RawMessage

	pickFolderTitle string
	pickFolderPath  string
}

func (f *fakeMole) StatusSnapshot(ctx context.Context) (json.RawMessage, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	if len(f.statusSnapshots) > 0 {
		return f.statusSnapshots[0], nil
	}
	return json.RawMessage(`{"cpu":{"usage":12.5}}`), nil
}

func (f *fakeMole) StreamStatus(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error {
	if f.streamHook != nil {
		return f.streamHook(ctx, interval, onSnapshot)
	}
	if f.statusErr != nil {
		return f.statusErr
	}
	for _, snap := range f.statusSnapshots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if onSnapshot != nil {
			onSnapshot(snap)
		}
	}
	return nil
}

func (f *fakeMole) AnalyzeOverview(ctx context.Context) (mole.AnalyzeReport, error) {
	return f.analyzeOverview, nil
}

func (f *fakeMole) AnalyzePath(ctx context.Context, targetPath string) (mole.AnalyzeReport, error) {
	if r, ok := f.analyzeByPath[targetPath]; ok {
		return r, nil
	}
	return mole.AnalyzeReport{ScanStatus: "complete", Path: targetPath, Entries: []mole.AnalyzeEntry{}}, nil
}

func (f *fakeMole) AnalyzeRecycle(ctx context.Context, items []mole.RecycleItem) ([]mole.RecycleResult, error) {
	if f.recycleResults != nil {
		return f.recycleResults, nil
	}
	out := make([]mole.RecycleResult, 0, len(items))
	for _, item := range items {
		out = append(out, mole.RecycleResult{Path: item.Path, Status: "recycled"})
	}
	return out, nil
}

func (f *fakeMole) RevealInExplorer(targetPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revealedPaths = append(f.revealedPaths, targetPath)
	return nil
}

func (f *fakeMole) Clean(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
	f.mu.Lock()
	f.cleanCalls = append(f.cleanCalls, opts)
	hook := f.cleanHook
	res := f.cleanResult
	f.mu.Unlock()

	if hook != nil {
		return hook(ctx, opts, cancelFile, emit)
	}
	if emit != nil {
		emit(jobs.Event{Type: "category_start", Message: "Scanning"})
	}
	return res, nil
}

func (f *fakeMole) ListApps(ctx context.Context, rescan bool) ([]mole.InstalledApp, error) {
	f.mu.Lock()
	f.lastRescan = rescan
	f.mu.Unlock()
	return f.apps, nil
}

func (f *fakeMole) UninstallAppsWithOptions(ctx context.Context, opts mole.UninstallOptions, cancelFile string, emit func(jobs.Event)) (mole.UninstallResult, error) {
	f.mu.Lock()
	f.uninstallOptsCalls = append(f.uninstallOptsCalls, opts)
	f.mu.Unlock()
	return f.uninstallResult, nil
}

func (f *fakeMole) Optimize(ctx context.Context, opts mole.OptimizeOptions, cancelFile string, emit func(jobs.Event)) (mole.OptimizeResult, error) {
	f.mu.Lock()
	f.optimizeCalls = append(f.optimizeCalls, opts)
	f.mu.Unlock()
	return f.optimizeResult, nil
}

func (f *fakeMole) PurgeScan(ctx context.Context) (mole.PurgeScanResult, error) {
	return f.purgeScanResult, nil
}

func (f *fakeMole) PurgeRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (mole.PurgeRemoveResult, error) {
	f.mu.Lock()
	f.purgeRemoveCalls = append(f.purgeRemoveCalls, append([]string(nil), paths...))
	f.mu.Unlock()
	return f.purgeRemoveResult, nil
}

func (f *fakeMole) InstallerScan(ctx context.Context) (mole.InstallerScanResult, error) {
	return f.installerScanResult, nil
}

func (f *fakeMole) InstallerRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (mole.InstallerRemoveResult, error) {
	f.mu.Lock()
	f.installerRemoveCalls = append(f.installerRemoveCalls, append([]string(nil), paths...))
	f.mu.Unlock()
	return f.installerRemoveResult, nil
}

func (f *fakeMole) History(ctx context.Context, limit int) (json.RawMessage, error) {
	f.mu.Lock()
	f.historyLimit = limit
	f.mu.Unlock()
	if len(f.historyJSON) > 0 {
		return f.historyJSON, nil
	}
	return json.RawMessage(`{"limit":200,"operations":[]}`), nil
}

func (f *fakeMole) PickFolder(ctx context.Context, title string) (string, error) {
	f.mu.Lock()
	f.pickFolderTitle = title
	f.mu.Unlock()
	return f.pickFolderPath, nil
}

type fakeUpdater struct {
	installedMode bool
	checkResult   updater.UpdateCheckResult
	checkErr      error
	downloadPath  string
	downloadErr   error
	downloadHook  func(ctx context.Context) (string, error)
	launchErr     error

	mu           sync.Mutex
	launchedPath string
}

func (u *fakeUpdater) IsInstalledMode() bool {
	return u.installedMode
}

func (u *fakeUpdater) CheckLatest(ctx context.Context) (updater.UpdateCheckResult, error) {
	return u.checkResult, u.checkErr
}

func (u *fakeUpdater) DownloadAndVerify(ctx context.Context, info updater.UpdateCheckResult, onProgress func(int64, int64)) (string, error) {
	if !u.installedMode {
		return "", updater.ErrPortableMode
	}
	if u.downloadHook != nil {
		return u.downloadHook(ctx)
	}
	if u.downloadErr != nil {
		return "", u.downloadErr
	}
	return u.downloadPath, nil
}

func (u *fakeUpdater) LaunchSilentUpdate(installerPath string) error {
	if !u.installedMode {
		return updater.ErrPortableMode
	}
	if u.launchErr != nil {
		return u.launchErr
	}
	u.mu.Lock()
	u.launchedPath = installerPath
	u.mu.Unlock()
	return nil
}

type testEnv struct {
	server    *api.Server
	paths     config.Paths
	verifier  *security.Verifier
	jobs      *jobs.Manager
	mole      *fakeMole
	telemetry *telemetry.Tracker
	updater   *fakeUpdater
	scheduler *scheduler.Runner

	startupStates []bool
	relaunchTabs  []string
	exitCalled    atomic.Bool
}

func newTestEnv(t *testing.T, isAdmin bool, allowedHost string) *testEnv {
	t.Helper()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}

	paths := config.Paths{
		ConfigDir:       cfgDir,
		DesktopJSON:     filepath.Join(cfgDir, "desktop.json"),
		WhitelistTxt:    filepath.Join(cfgDir, "whitelist.txt"),
		PurgePathsTxt:   filepath.Join(cfgDir, "purge_paths.txt"),
		OperationsLog:   filepath.Join(cfgDir, "operations.log"),
		CleanListTxt:    filepath.Join(cfgDir, "clean-list.txt"),
		TelemetryJSONL:  filepath.Join(cfgDir, "telemetry.jsonl"),
		AppRoot:         root,
		BinDir:          filepath.Join(root, "bin"),
		EngineDir:       filepath.Join(root, "engine"),
		BridgeDir:       filepath.Join(root, "engine", "bridge"),
		InstalledMarker: filepath.Join(root, ".installed"),
	}

	stubScript := []byte("# ok\n")
	scriptPath := filepath.Join(paths.EngineDir, "lib", "core", "base.ps1")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatalf("mkdir engine: %v", err)
	}
	if err := os.WriteFile(scriptPath, stubScript, 0o600); err != nil {
		t.Fatalf("write base.ps1: %v", err)
	}
	verifier := security.NewVerifier(root, security.Manifest{})
	// Use a valid single-file manifest so VerifyAll() returns OK: true without dev bypass.
	verifier = security.NewVerifier(root, security.Manifest{
		Files: map[string]string{
			"engine/lib/core/base.ps1": sha256HexString(stubScript),
		},
	})

	jobMgr := jobs.NewManager(verifier)
	t.Cleanup(jobMgr.Shutdown)

	settings := config.DefaultSettings()
	tracker := telemetry.NewTracker(paths, settings)
	sched := scheduler.NewRunner(scheduler.Deps{
		Paths:    paths,
		Settings: settings,
		IsAdmin:  isAdmin,
		Jobs:     jobMgr,
	})
	fm := &fakeMole{}
	fu := &fakeUpdater{
		installedMode: true,
		checkResult: updater.UpdateCheckResult{
			Configured:      true,
			UpdateAvailable: true,
			CurrentVersion:  "1.0.0",
			LatestVersion:   "1.1.0",
			ReleaseURL:      "https://github.com/acme/mole-desktop/releases/tag/v1.1.0",
			InstallerURL:    "https://github.com/acme/mole-desktop/releases/download/v1.1.0/MoleDesktop-Setup.exe",
			ChecksumsURL:    "https://github.com/acme/mole-desktop/releases/download/v1.1.0/checksums.txt",
			InstalledMode:   true,
		},
		downloadPath: filepath.Join(root, "MoleDesktop-Setup.exe"),
	}

	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>Mole Desktop</body></html>")},
		"app.js":     {Data: []byte("console.log('mole');")},
		"styles.css": {Data: []byte("body { color: #7C3AED; }")},
	}

	env := &testEnv{
		paths:     paths,
		verifier:  verifier,
		jobs:      jobMgr,
		mole:      fm,
		telemetry: tracker,
		updater:   fu,
		scheduler: sched,
	}

	srv, err := api.NewServer(api.Deps{
		Paths:       paths,
		BuildInfo:   config.BuildInfo{Version: "1.0.0", GitHubRepo: "acme/mole-desktop"},
		IsAdmin:     isAdmin,
		Verifier:    verifier,
		Jobs:        jobMgr,
		Mole:        fm,
		Telemetry:   tracker,
		Updater:     fu,
		Scheduler:   sched,
		UIAssets:    uiFS,
		AllowedHost: allowedHost,
		RelaunchAdmin: func(tab string) error {
			env.relaunchTabs = append(env.relaunchTabs, tab)
			return nil
		},
		ExitApp: func() {
			env.exitCalled.Store(true)
		},
		SyncStartup: func(enabled bool) error {
			env.startupStates = append(env.startupStates, enabled)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	env.server = srv
	return env
}

func sha256HexString(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func doRequest(t *testing.T, srv *api.Server, method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var bodyReader io.Reader
	hasBody := false
	switch v := body.(type) {
	case nil:
	case string:
		bodyReader = strings.NewReader(v)
		hasBody = true
	case []byte:
		bodyReader = bytes.NewReader(v)
		hasBody = true
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		bodyReader = bytes.NewReader(encoded)
		hasBody = true
	}

	req := httptest.NewRequest(method, target, bodyReader)
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func decodeJSONMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response JSON (%d %s): %v", rec.Code, rec.Body.String(), err)
	}
	return m
}

func TestAuthMiddlewareRejectsMissingOrWrongToken(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()

	if len(tok) != 64 {
		t.Fatalf("expected 64-char hex token (32 random bytes), got %d chars (%q)", len(tok), tok)
	}
	if _, err := hex.DecodeString(tok); err != nil {
		t.Fatalf("token is not valid hex: %v", err)
	}

	// Token must vary per server launch.
	env2 := newTestEnv(t, false, "")
	if env2.server.Token() == tok {
		t.Fatal("expected distinct per-launch random token across servers")
	}

	cases := []struct {
		name    string
		method  string
		path    string
		body    any
		headers map[string]string
	}{
		{"GET without token", http.MethodGet, "/api/app/info", nil, nil},
		{"GET with wrong token", http.MethodGet, "/api/app/info", nil, map[string]string{"X-Mole-Token": "0000"}},
		{"POST without token", http.MethodPost, "/api/clean", map[string]any{"dry_run": true}, nil},
		{"POST with wrong token", http.MethodPost, "/api/clean", map[string]any{"dry_run": true}, map[string]string{"X-Mole-Token": strings.Repeat("a", 64)}},
		{"Query param token rejected on non-SSE GET", http.MethodGet, "/api/app/info?token=" + tok, nil, nil},
		{"Query param token rejected on POST", http.MethodPost, "/api/clean?token=" + tok, map[string]any{"dry_run": true}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, env.server, tc.method, tc.path, tc.body, tc.headers)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("got status %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
			m := decodeJSONMap(t, rec)
			if m["error"] != "unauthorized" {
				t.Fatalf("expected error=unauthorized, got %v", m)
			}
		})
	}

	// Valid header token succeeds.
	okRec := doRequest(t, env.server, http.MethodGet, "/api/app/info", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d (%s)", okRec.Code, okRec.Body.String())
	}
}

func TestAuthMiddlewareRejectsCrossOriginRequest(t *testing.T) {
	env := newTestEnv(t, false, "127.0.0.1:45678")
	tok := env.server.Token()

	// Valid token + evil Origin -> 403 Forbidden.
	recEvil := doRequest(t, env.server, http.MethodGet, "http://127.0.0.1:45678/api/app/info", nil, map[string]string{
		"X-Mole-Token": tok,
		"Origin":       "https://evil.com",
	})
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("evil origin status=%d, want 403; body=%s", recEvil.Code, recEvil.Body.String())
	}

	// Valid token + mismatched loopback port Origin -> 403 Forbidden.
	recWrongPort := doRequest(t, env.server, http.MethodPost, "http://127.0.0.1:45678/api/clean", map[string]any{"dry_run": true}, map[string]string{
		"X-Mole-Token": tok,
		"Origin":       "http://127.0.0.1:9999",
	})
	if recWrongPort.Code != http.StatusForbidden {
		t.Fatalf("wrong port origin status=%d, want 403; body=%s", recWrongPort.Code, recWrongPort.Body.String())
	}

	// Mismatched Host header -> 403 Forbidden.
	recBadHost := doRequest(t, env.server, http.MethodGet, "http://evil.com/api/app/info", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	if recBadHost.Code != http.StatusForbidden {
		t.Fatalf("bad host status=%d, want 403; body=%s", recBadHost.Code, recBadHost.Body.String())
	}

	// Matching Host + Origin -> 200 OK.
	recOK := doRequest(t, env.server, http.MethodGet, "http://127.0.0.1:45678/api/app/info", nil, map[string]string{
		"X-Mole-Token": tok,
		"Origin":       "http://127.0.0.1:45678",
	})
	if recOK.Code != http.StatusOK {
		t.Fatalf("matching host+origin status=%d, want 200; body=%s", recOK.Code, recOK.Body.String())
	}
}

func TestCSPAndNoSniffHeadersPresentOnIndex(t *testing.T) {
	env := newTestEnv(t, false, "")
	wantCSP := "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'"

	recIndex := doRequest(t, env.server, http.MethodGet, "/", nil, nil)
	if recIndex.Code != http.StatusOK {
		t.Fatalf("GET / status=%d, want 200", recIndex.Code)
	}
	if got := recIndex.Header().Get("Content-Security-Policy"); got != wantCSP {
		t.Fatalf("CSP=%q, want %q", got, wantCSP)
	}
	if got := recIndex.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options=%q, want nosniff", got)
	}
	if !strings.Contains(recIndex.Body.String(), "Mole Desktop") {
		t.Fatalf("unexpected index body: %q", recIndex.Body.String())
	}

	// Verify ES module JS file gets proper JS MIME type + security headers.
	recJS := doRequest(t, env.server, http.MethodGet, "/app.js", nil, nil)
	if recJS.Code != http.StatusOK {
		t.Fatalf("GET /app.js status=%d, want 200", recJS.Code)
	}
	if ct := recJS.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("expected JavaScript Content-Type, got %q", ct)
	}
	if got := recJS.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options on JS=%q, want nosniff", got)
	}

	// Verify /api/* includes Cache-Control: no-store alongside CSP and nosniff.
	recAPI := doRequest(t, env.server, http.MethodGet, "/api/app/info", nil, map[string]string{
		"X-Mole-Token": env.server.Token(),
	})
	if recAPI.Code != http.StatusOK {
		t.Fatalf("GET /api/app/info status=%d, want 200", recAPI.Code)
	}
	if got := recAPI.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control on /api/*=%q, want no-store", got)
	}
	if got := recAPI.Header().Get("Content-Security-Policy"); got != wantCSP {
		t.Fatalf("CSP on /api/*=%q, want %q", got, wantCSP)
	}
}

func TestAdminRestrictedCleanRejectedInUserMode(t *testing.T) {
	userEnv := newTestEnv(t, false, "")
	tok := userEnv.server.Token()

	// system: true rejected in User Mode -> 403 admin_required
	rec1 := doRequest(t, userEnv.server, http.MethodPost, "/api/clean", map[string]any{
		"dry_run":    false,
		"system":     true,
		"categories": []string{"user"},
	}, map[string]string{"X-Mole-Token": tok})
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("system:true in user mode status=%d, want 403; body=%s", rec1.Code, rec1.Body.String())
	}
	if m := decodeJSONMap(t, rec1); m["error"] != "admin_required" {
		t.Fatalf("expected error=admin_required, got %v", m)
	}

	// categories: ["system"] also rejected in User Mode -> 403 admin_required
	rec2 := doRequest(t, userEnv.server, http.MethodPost, "/api/clean", map[string]any{
		"dry_run":    true,
		"system":     false,
		"categories": []string{"user", "system"},
	}, map[string]string{"X-Mole-Token": tok})
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("categories:[system] in user mode status=%d, want 403; body=%s", rec2.Code, rec2.Body.String())
	}
	if m := decodeJSONMap(t, rec2); m["error"] != "admin_required" {
		t.Fatalf("expected error=admin_required, got %v", m)
	}

	// Admin mode permits system clean -> 202 Accepted.
	adminEnv := newTestEnv(t, true, "")
	rec3 := doRequest(t, adminEnv.server, http.MethodPost, "/api/clean", map[string]any{
		"dry_run":    true,
		"system":     true,
		"categories": []string{"user"},
	}, map[string]string{"X-Mole-Token": adminEnv.server.Token()})
	if rec3.Code != http.StatusAccepted {
		t.Fatalf("system:true in admin mode status=%d, want 202; body=%s", rec3.Code, rec3.Body.String())
	}
}

func TestAdminOptimizeGateRejectedInUserMode(t *testing.T) {
	userEnv := newTestEnv(t, false, "")
	tok := userEnv.server.Token()

	for _, adminTask := range []string{"disk_optimize", "network", "dism", "sfc"} {
		rec := doRequest(t, userEnv.server, http.MethodPost, "/api/optimize", map[string]any{
			"dry_run": false,
			"tasks":   []string{"health", adminTask},
		}, map[string]string{"X-Mole-Token": tok})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("task %s in user mode status=%d, want 403; body=%s", adminTask, rec.Code, rec.Body.String())
		}
		if m := decodeJSONMap(t, rec); m["error"] != "admin_required" {
			t.Fatalf("task %s expected admin_required, got %v", adminTask, m)
		}
	}

	// Safe non-admin tasks succeed in User Mode.
	recSafe := doRequest(t, userEnv.server, http.MethodPost, "/api/optimize", map[string]any{
		"dry_run": true,
		"tasks":   []string{"health", "dns"},
	}, map[string]string{"X-Mole-Token": tok})
	if recSafe.Code != http.StatusAccepted {
		t.Fatalf("non-admin tasks status=%d, want 202; body=%s", recSafe.Code, recSafe.Body.String())
	}

	// Admin mode permits all tasks.
	adminEnv := newTestEnv(t, true, "")
	recAdmin := doRequest(t, adminEnv.server, http.MethodPost, "/api/optimize", map[string]any{
		"dry_run": true,
		"tasks":   []string{"disk_optimize", "network", "dism", "sfc"},
	}, map[string]string{"X-Mole-Token": adminEnv.server.Token()})
	if recAdmin.Code != http.StatusAccepted {
		t.Fatalf("admin tasks in admin mode status=%d, want 202; body=%s", recAdmin.Code, recAdmin.Body.String())
	}
}

func TestSettingsAndWhitelistEndpointsRoundTrip(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	// Settings GET -> PUT -> GET round trip.
	recGet := doRequest(t, env.server, http.MethodGet, "/api/settings", nil, hdr)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d, want 200", recGet.Code)
	}
	var loaded config.DesktopSettings
	if err := json.Unmarshal(recGet.Body.Bytes(), &loaded); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if loaded.Language != "vi" || loaded.WebhookEnabled {
		t.Fatalf("unexpected default settings: %+v", loaded)
	}

	loaded.Language = "en"
	loaded.Theme = "light"
	loaded.StartWithWindows = true
	loaded.ScheduleEnabled = true
	loaded.ScheduleFrequency = "daily"
	loaded.ScheduleTime = "09:30"
	loaded.LocalTelemetryEnabled = false

	recPut := doRequest(t, env.server, http.MethodPut, "/api/settings", loaded, hdr)
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings status=%d, want 200; body=%s", recPut.Code, recPut.Body.String())
	}
	if len(env.startupStates) != 1 || !env.startupStates[0] {
		t.Fatalf("expected SyncStartup(true), got %v", env.startupStates)
	}
	if st := env.scheduler.Status(); !st.Enabled || st.NextRun == "" {
		t.Fatalf("expected scheduler reloaded with enabled schedule, got %+v", st)
	}
	// Verify telemetry settings updated (LocalTelemetryEnabled=false writes nothing).
	env.telemetry.Record("clean", "Temp", 123, "")
	if sum := env.telemetry.Summary(); sum.TotalEvents != 0 {
		t.Fatalf("expected telemetry disabled after PUT /api/settings, got %+v", sum)
	}

	// Whitelist POST -> GET -> DELETE round trip with Vietnamese Unicode path.
	vnPath := `C:\Users\Nguyễn Văn A\Tài liệu\Dự án`
	recAdd := doRequest(t, env.server, http.MethodPost, "/api/whitelist", map[string]string{
		"entry": vnPath,
	}, hdr)
	if recAdd.Code != http.StatusOK {
		t.Fatalf("POST /api/whitelist status=%d, want 200; body=%s", recAdd.Code, recAdd.Body.String())
	}

	recList := doRequest(t, env.server, http.MethodGet, "/api/whitelist", nil, hdr)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/whitelist status=%d", recList.Code)
	}
	var wlResp struct {
		Entries []string `json:"entries"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode whitelist: %v", err)
	}
	if len(wlResp.Entries) != 1 || wlResp.Entries[0] != vnPath {
		t.Fatalf("whitelist round-trip failed: got %+v, want [%q]", wlResp.Entries, vnPath)
	}

	recDel := doRequest(t, env.server, http.MethodDelete, "/api/whitelist", map[string]string{
		"entry": vnPath,
	}, hdr)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/whitelist status=%d, want 200; body=%s", recDel.Code, recDel.Body.String())
	}
	recListAfter := doRequest(t, env.server, http.MethodGet, "/api/whitelist", nil, hdr)
	if err := json.Unmarshal(recListAfter.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode whitelist after delete: %v", err)
	}
	if len(wlResp.Entries) != 0 {
		t.Fatalf("expected empty whitelist after delete, got %+v", wlResp.Entries)
	}

	// Purge paths GET/PUT round trip.
	recPurgePut := doRequest(t, env.server, http.MethodPut, "/api/purge-paths", map[string]any{
		"paths": []string{vnPath, `D:\Projects`},
	}, hdr)
	if recPurgePut.Code != http.StatusOK {
		t.Fatalf("PUT /api/purge-paths status=%d; body=%s", recPurgePut.Code, recPurgePut.Body.String())
	}
	recPurgeGet := doRequest(t, env.server, http.MethodGet, "/api/purge-paths", nil, hdr)
	var purgeResp struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(recPurgeGet.Body.Bytes(), &purgeResp); err != nil {
		t.Fatalf("decode purge-paths: %v", err)
	}
	if len(purgeResp.Paths) != 2 || purgeResp.Paths[0] != vnPath {
		t.Fatalf("purge-paths round-trip mismatch: %+v", purgeResp.Paths)
	}
}

func TestSSEJobStreamReplayAndLive(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()

	firstEmitted := make(chan struct{})
	releaseJob := make(chan struct{})
	env.mole.cleanHook = func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
		emit(jobs.Event{Type: "category_start", Message: "event-1-replay"})
		close(firstEmitted)
		<-releaseJob
		emit(jobs.Event{Type: "category_done", Message: "event-2-live"})
		return mole.CleanResult{DryRun: true, TotalItems: 3, TotalHuman: "1.5 MB"}, nil
	}

	startRec := doRequest(t, env.server, http.MethodPost, "/api/clean", map[string]any{
		"dry_run":    true,
		"categories": []string{"user"},
	}, map[string]string{"X-Mole-Token": tok})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("start clean job status=%d, want 202; body=%s", startRec.Code, startRec.Body.String())
	}
	var startedSnap jobs.JobSnapshot
	if err := json.Unmarshal(startRec.Body.Bytes(), &startedSnap); err != nil {
		t.Fatalf("decode job snapshot: %v", err)
	}

	<-firstEmitted

	// Stream via ?token= query param on SSE route.
	streamReq := httptest.NewRequest(http.MethodGet, "/api/jobs/"+startedSnap.ID+"/stream?token="+tok, nil)
	streamRec := httptest.NewRecorder()
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		env.server.Handler().ServeHTTP(streamRec, streamReq)
	}()

	// Give Subscribe a moment to register, then release the job so live event + done event flush.
	time.Sleep(30 * time.Millisecond)
	close(releaseJob)

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE job stream completion")
	}

	if streamRec.Code != http.StatusOK {
		t.Fatalf("SSE status=%d, want 200; body=%s", streamRec.Code, streamRec.Body.String())
	}
	if ct := streamRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type=%q, want text/event-stream", ct)
	}
	if cc := streamRec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("SSE Cache-Control=%q, want no-cache", cc)
	}
	if !streamRec.Flushed {
		t.Fatal("expected SSE handler to flush response writer")
	}

	body := streamRec.Body.String()
	if !strings.Contains(body, "event-1-replay") || !strings.Contains(body, "event-2-live") || !strings.Contains(body, "event: done") {
		t.Fatalf("SSE output missing replay/live/done events:\n%s", body)
	}

	// Late replay via GET /api/jobs/{id}/stream after completion must also replay both logs and emit done.
	lateRec := doRequest(t, env.server, http.MethodGet, "/api/jobs/"+startedSnap.ID+"/stream?token="+tok, nil, nil)
	if lateRec.Code != http.StatusOK {
		t.Fatalf("late SSE status=%d, want 200", lateRec.Code)
	}
	lateBody := lateRec.Body.String()
	if !strings.Contains(lateBody, "event-1-replay") || !strings.Contains(lateBody, "event-2-live") || !strings.Contains(lateBody, "event: done") {
		t.Fatalf("late SSE replay missing events:\n%s", lateBody)
	}

	// GET /api/jobs/last?module=clean returns the finished snapshot.
	lastRec := doRequest(t, env.server, http.MethodGet, "/api/jobs/last?module=clean", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	if lastRec.Code != http.StatusOK {
		t.Fatalf("GET /api/jobs/last status=%d, want 200", lastRec.Code)
	}
	var lastSnap jobs.JobSnapshot
	if err := json.Unmarshal(lastRec.Body.Bytes(), &lastSnap); err != nil {
		t.Fatalf("decode last job: %v", err)
	}
	if lastSnap.ID != startedSnap.ID || lastSnap.State != jobs.StateCompleted {
		t.Fatalf("unexpected last snapshot: %+v", lastSnap)
	}
}

func TestUpdaterApplySafetyGates(t *testing.T) {
	// 1. Admin mode must reject apply with 403.
	adminEnv := newTestEnv(t, true, "")
	recAdmin := doRequest(t, adminEnv.server, http.MethodPost, "/api/updater/apply", nil, map[string]string{
		"X-Mole-Token": adminEnv.server.Token(),
	})
	if recAdmin.Code != http.StatusForbidden {
		t.Fatalf("updater/apply in admin mode status=%d, want 403; body=%s", recAdmin.Code, recAdmin.Body.String())
	}

	// 2. Active mutating job must reject apply with 409 Conflict.
	userEnv := newTestEnv(t, false, "")
	tok := userEnv.server.Token()
	gate := make(chan struct{})
	started := make(chan struct{})
	_, err := userEnv.jobs.Start("clean", jobs.KindMutating, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		close(started)
		<-gate
		return nil, nil
	})
	if err != nil {
		t.Fatalf("start mutating job: %v", err)
	}
	<-started

	recConflict := doRequest(t, userEnv.server, http.MethodPost, "/api/updater/apply", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	close(gate)
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("updater/apply with active mutating job status=%d, want 409; body=%s", recConflict.Code, recConflict.Body.String())
	}

	// Wait for active mutating job to clear.
	deadline := time.Now().Add(2 * time.Second)
	for userEnv.jobs.ActiveMutating() != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// 3. Portable mode must reject apply with 400.
	userEnv.updater.installedMode = false
	recPortable := doRequest(t, userEnv.server, http.MethodPost, "/api/updater/apply", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	if recPortable.Code != http.StatusBadRequest {
		t.Fatalf("updater/apply in portable mode status=%d, want 400; body=%s", recPortable.Code, recPortable.Body.String())
	}

	// 4. Installed User Mode with idle job manager succeeds and invokes ExitApp.
	userEnv.updater.installedMode = true
	recOK := doRequest(t, userEnv.server, http.MethodPost, "/api/updater/apply", nil, map[string]string{
		"X-Mole-Token": tok,
	})
	if recOK.Code != http.StatusOK {
		t.Fatalf("updater/apply valid status=%d, want 200; body=%s", recOK.Code, recOK.Body.String())
	}
	if !userEnv.exitCalled.Load() {
		t.Fatal("expected ExitApp callback to be invoked after silent updater launch")
	}
	if userEnv.updater.launchedPath != userEnv.updater.downloadPath {
		t.Fatalf("expected LaunchSilentUpdate(%q), got %q", userEnv.updater.downloadPath, userEnv.updater.launchedPath)
	}
}

func TestToolsAndSystemEndpointsCoverage(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	// Content-Type & body validation on mutating requests.
	recBadCT := doRequest(t, env.server, http.MethodPost, "/api/clean", `{"dry_run":true}`, map[string]string{
		"X-Mole-Token": tok,
		"Content-Type": "text/plain",
	})
	if recBadCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("invalid Content-Type status=%d, want 415", recBadCT.Code)
	}
	recBadJSON := doRequest(t, env.server, http.MethodPost, "/api/clean", `{bad-json`, hdr)
	if recBadJSON.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON status=%d, want 400", recBadJSON.Code)
	}

	// App info, relaunch-admin, security status, history, pick-folder.
	recInfo := doRequest(t, env.server, http.MethodGet, "/api/app/info", nil, hdr)
	infoMap := decodeJSONMap(t, recInfo)
	if infoMap["version"] != "1.0.0" || infoMap["is_admin"] != false || infoMap["is_installed_mode"] != true || infoMap["github_repo"] != "acme/mole-desktop" {
		t.Fatalf("unexpected /api/app/info payload: %v", infoMap)
	}

	recRelaunch := doRequest(t, env.server, http.MethodPost, "/api/app/relaunch-admin", map[string]string{"tab": "optimize"}, hdr)
	if recRelaunch.Code != http.StatusOK || len(env.relaunchTabs) != 1 || env.relaunchTabs[0] != "optimize" {
		t.Fatalf("relaunch-admin failed: code=%d tabs=%v body=%s", recRelaunch.Code, env.relaunchTabs, recRelaunch.Body.String())
	}

	recSec := doRequest(t, env.server, http.MethodGet, "/api/security/status", nil, hdr)
	if recSec.Code != http.StatusOK {
		t.Fatalf("security/status code=%d", recSec.Code)
	}

	recHist := doRequest(t, env.server, http.MethodGet, "/api/history?limit=25", nil, hdr)
	if recHist.Code != http.StatusOK || env.mole.historyLimit != 25 {
		t.Fatalf("history failed: code=%d limit=%d", recHist.Code, env.mole.historyLimit)
	}

	env.mole.pickFolderPath = `D:\Dự án`
	recPick := doRequest(t, env.server, http.MethodPost, "/api/pick-folder", map[string]string{"title": "Pick"}, hdr)
	if recPick.Code != http.StatusOK || decodeJSONMap(t, recPick)["path"] != `D:\Dự án` {
		t.Fatalf("pick-folder failed: code=%d body=%s", recPick.Code, recPick.Body.String())
	}

	// Status SSE stream with ?token=.
	env.mole.statusSnapshots = []json.RawMessage{
		json.RawMessage(`{"cpu":{"usage":22.0}}`),
	}
	recStatusSSE := doRequest(t, env.server, http.MethodGet, "/api/status/stream?token="+tok+"&interval=1s", nil, nil)
	if recStatusSSE.Code != http.StatusOK || !strings.Contains(recStatusSSE.Body.String(), `"usage":22.0`) {
		t.Fatalf("status/stream failed: code=%d body=%s", recStatusSSE.Code, recStatusSSE.Body.String())
	}
	scanner := bufio.NewScanner(strings.NewReader(recStatusSSE.Body.String()))
	foundData := false
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data: ") {
			foundData = true
		}
	}
	if !foundData {
		t.Fatalf("expected SSE data line in status stream: %s", recStatusSSE.Body.String())
	}

	// Analyze overview, path, reveal, and whitelist-guarded recycle.
	if rec := doRequest(t, env.server, http.MethodGet, "/api/analyze", nil, hdr); rec.Code != http.StatusOK {
		t.Fatalf("analyze overview status=%d", rec.Code)
	}
	vnScanPath := `C:\Users\Nguyễn Văn A\Tài liệu`
	if rec := doRequest(t, env.server, http.MethodGet, "/api/analyze?path="+url.QueryEscape(vnScanPath), nil, hdr); rec.Code != http.StatusOK {
		t.Fatalf("analyze path status=%d", rec.Code)
	}
	if rec := doRequest(t, env.server, http.MethodPost, "/api/analyze/reveal", map[string]string{"path": `C:\Temp`}, hdr); rec.Code != http.StatusOK {
		t.Fatalf("analyze reveal status=%d", rec.Code)
	}
	if err := config.WriteWhitelist(env.paths.WhitelistTxt, []string{`D:\Work\Secret`}); err != nil {
		t.Fatalf("WriteWhitelist: %v", err)
	}
	recRecycleBlocked := doRequest(t, env.server, http.MethodPost, "/api/analyze/recycle", map[string]any{
		"items": []mole.RecycleItem{{Path: `D:\Work`, Size: "1GB"}},
	}, hdr)
	if recRecycleBlocked.Code != http.StatusForbidden {
		t.Fatalf("recycle parent of whitelisted child status=%d, want 403; body=%s", recRecycleBlocked.Code, recRecycleBlocked.Body.String())
	}
	recRecycleOK := doRequest(t, env.server, http.MethodPost, "/api/analyze/recycle", map[string]any{
		"items": []mole.RecycleItem{{Path: `D:\Safe\old.log`, Size: "10MB"}},
	}, hdr)
	if recRecycleOK.Code != http.StatusAccepted {
		t.Fatalf("recycle safe item status=%d, want 202; body=%s", recRecycleOK.Code, recRecycleOK.Body.String())
	}
	var recJob jobs.JobSnapshot
	_ = json.Unmarshal(recRecycleOK.Body.Bytes(), &recJob)
	waitJobDone(t, env.jobs, recJob.ID)

	// Uninstall list + dry_run:true runs KindReadOnly with DryRun:true.
	recApps := doRequest(t, env.server, http.MethodGet, "/api/uninstall/apps?rescan=true", nil, hdr)
	if recApps.Code != http.StatusOK || !env.mole.lastRescan {
		t.Fatalf("uninstall/apps failed: code=%d rescan=%v", recApps.Code, env.mole.lastRescan)
	}
	recUninstDry := doRequest(t, env.server, http.MethodPost, "/api/uninstall/run", map[string]any{
		"keys":    []string{"registry:HKCU\\Foo"},
		"dry_run": true,
	}, hdr)
	if recUninstDry.Code != http.StatusAccepted {
		t.Fatalf("uninstall dry_run status=%d, want 202; body=%s", recUninstDry.Code, recUninstDry.Body.String())
	}
	var dryJob jobs.JobSnapshot
	_ = json.Unmarshal(recUninstDry.Body.Bytes(), &dryJob)
	if dryJob.Kind != jobs.KindReadOnly {
		t.Fatalf("expected KindReadOnly for uninstall dry_run, got %s", dryJob.Kind)
	}
	waitJobDone(t, env.jobs, dryJob.ID)
	if len(env.mole.uninstallOptsCalls) != 1 || !env.mole.uninstallOptsCalls[0].DryRun {
		t.Fatalf("expected UninstallAppsWithOptions DryRun=true call, got %+v", env.mole.uninstallOptsCalls)
	}

	// Purge scan/remove (including whitelist guard) and Installer scan/remove.
	recPurgeBlocked := doRequest(t, env.server, http.MethodPost, "/api/purge/remove", map[string]any{
		"paths": []string{`D:\Work\Secret\node_modules`},
	}, hdr)
	if recPurgeBlocked.Code != http.StatusForbidden {
		t.Fatalf("purge whitelisted path status=%d, want 403", recPurgeBlocked.Code)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/purge/scan", nil},
		{http.MethodPost, "/api/purge/remove", map[string]any{"paths": []string{`C:\proj\node_modules`}}},
		{http.MethodPost, "/api/installer/scan", nil},
		{http.MethodPost, "/api/installer/remove", map[string]any{"paths": []string{`C:\Downloads\old.msi`}}},
	} {
		rec := doRequest(t, env.server, tc.method, tc.path, tc.body, hdr)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s %s status=%d, want 202; body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		var snap jobs.JobSnapshot
		_ = json.Unmarshal(rec.Body.Bytes(), &snap)
		waitJobDone(t, env.jobs, snap.ID)
	}

	// Jobs active / get / cancel / mutating lock 409.
	gate := make(chan struct{})
	started := make(chan struct{})
	env.mole.cleanHook = func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
		close(started)
		<-gate
		return mole.CleanResult{Cancelled: true}, jobs.ErrCooperativeCancel
	}
	recCleanStart := doRequest(t, env.server, http.MethodPost, "/api/clean", map[string]any{
		"dry_run":    false,
		"categories": []string{"user"},
	}, hdr)
	if recCleanStart.Code != http.StatusAccepted {
		t.Fatalf("clean start status=%d", recCleanStart.Code)
	}
	var cleanSnap jobs.JobSnapshot
	_ = json.Unmarshal(recCleanStart.Body.Bytes(), &cleanSnap)
	<-started

	recActive := doRequest(t, env.server, http.MethodGet, "/api/jobs/active", nil, hdr)
	if recActive.Code != http.StatusOK || decodeJSONMap(t, recActive)["active_mutating"] == nil {
		t.Fatalf("jobs/active expected active_mutating job: code=%d body=%s", recActive.Code, recActive.Body.String())
	}
	recGetJob := doRequest(t, env.server, http.MethodGet, "/api/jobs/"+cleanSnap.ID, nil, hdr)
	if recGetJob.Code != http.StatusOK {
		t.Fatalf("GET /api/jobs/{id} status=%d", recGetJob.Code)
	}
	recConflict := doRequest(t, env.server, http.MethodPost, "/api/purge/remove", map[string]any{
		"paths": []string{`C:\proj\dist`},
	}, hdr)
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("concurrent mutating job status=%d, want 409", recConflict.Code)
	}
	recCancel := doRequest(t, env.server, http.MethodPost, "/api/jobs/"+cleanSnap.ID+"/cancel", nil, hdr)
	if recCancel.Code != http.StatusOK || decodeJSONMap(t, recCancel)["cancel_requested"] != true {
		t.Fatalf("cancel job failed: code=%d body=%s", recCancel.Code, recCancel.Body.String())
	}
	close(gate)
	waitJobDone(t, env.jobs, cleanSnap.ID)

	// Scheduler status/pause, updater check, telemetry summary/issue-url/clear.
	if rec := doRequest(t, env.server, http.MethodPost, "/api/scheduler/pause", map[string]bool{"paused": true}, hdr); rec.Code != http.StatusOK || decodeJSONMap(t, rec)["paused"] != true {
		t.Fatalf("scheduler/pause failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(t, env.server, http.MethodGet, "/api/scheduler/status", nil, hdr); rec.Code != http.StatusOK {
		t.Fatalf("scheduler/status code=%d", rec.Code)
	}
	if rec := doRequest(t, env.server, http.MethodGet, "/api/updater/check", nil, hdr); rec.Code != http.StatusOK || decodeJSONMap(t, rec)["latest_version"] != "1.1.0" {
		t.Fatalf("updater/check failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	env.telemetry.Record("clean", "Temp", 2048, "")
	if rec := doRequest(t, env.server, http.MethodGet, "/api/telemetry/summary", nil, hdr); rec.Code != http.StatusOK {
		t.Fatalf("telemetry/summary failed: code=%d body=%s", rec.Code, rec.Body.String())
	} else {
		m := decodeJSONMap(t, rec)
		if m["total_events"].(float64) < 4 {
			t.Fatalf("expected >=4 telemetry events (recycle, purge, installer, clean), got %v", m)
		}
	}
	if rec := doRequest(t, env.server, http.MethodGet, "/api/telemetry/issue-url", nil, hdr); rec.Code != http.StatusOK || !strings.Contains(decodeJSONMap(t, rec)["url"].(string), "https://github.com/acme/mole-desktop/issues/new") {
		t.Fatalf("telemetry/issue-url failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(t, env.server, http.MethodDelete, "/api/telemetry", nil, hdr); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/telemetry failed: code=%d", rec.Code)
	}
	if env.telemetry.Summary().TotalEvents != 0 {
		t.Fatal("expected telemetry cleared after DELETE /api/telemetry")
	}

	// Null JSON body rejected on required mutating endpoints.
	if rec := doRequest(t, env.server, http.MethodPost, "/api/clean", "null", hdr); rec.Code != http.StatusBadRequest {
		t.Fatalf("null JSON body on /api/clean status=%d, want 400", rec.Code)
	}

	// Verify /api/security/status surfaces tampered file report cleanly.
	tamperPath := filepath.Join(env.paths.EngineDir, "lib", "core", "base.ps1")
	if err := os.WriteFile(tamperPath, []byte("# tampered\n"), 0o600); err != nil {
		t.Fatalf("tamper base.ps1: %v", err)
	}
	recSecTampered := doRequest(t, env.server, http.MethodGet, "/api/security/status", nil, hdr)
	if recSecTampered.Code != http.StatusOK {
		t.Fatalf("security/status tampered code=%d", recSecTampered.Code)
	}
	secMap := decodeJSONMap(t, recSecTampered)
	if secMap["ok"] != false {
		t.Fatalf("expected security ok=false after tamper, got %v", secMap)
	}

	// Ensure unused errors import stays satisfied if needed.
	_ = errors.New
}

func waitJobDone(t *testing.T, mgr *jobs.Manager, id string) {
	t.Helper()
	ch, _, unsub := mgr.Subscribe(id)
	defer unsub()
	for range ch {
	}
}

func TestConcurrentUpdaterApplyReturnsConflict(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	started := make(chan struct{})
	release := make(chan struct{})
	var failFirst atomic.Bool
	failFirst.Store(true)

	env.updater.downloadHook = func(ctx context.Context) (string, error) {
		if failFirst.Load() {
			close(started)
			<-release
			return "", updater.ErrChecksumMismatch
		}
		return env.updater.downloadPath, nil
	}

	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstDone <- doRequest(t, env.server, http.MethodPost, "/api/updater/apply", nil, hdr)
	}()

	<-started

	recSecond := doRequest(t, env.server, http.MethodPost, "/api/updater/apply", nil, hdr)
	if recSecond.Code != http.StatusConflict {
		close(release)
		t.Fatalf("concurrent updater/apply status=%d, want 409; body=%s", recSecond.Code, recSecond.Body.String())
	}
	if m := decodeJSONMap(t, recSecond); m["error"] != "update_in_progress" {
		close(release)
		t.Fatalf("expected error=update_in_progress, got %v", m)
	}

	close(release)
	recFirst := <-firstDone
	if recFirst.Code != http.StatusBadGateway {
		t.Fatalf("first updater/apply status=%d, want 502 on checksum failure", recFirst.Code)
	}

	// Guard must reset via defer even when the first apply fails, allowing a clean retry.
	failFirst.Store(false)
	recRetry := doRequest(t, env.server, http.MethodPost, "/api/updater/apply", nil, hdr)
	if recRetry.Code != http.StatusOK {
		t.Fatalf("retry updater/apply status=%d, want 200; body=%s", recRetry.Code, recRetry.Body.String())
	}
	if !env.exitCalled.Load() {
		t.Fatal("expected ExitApp callback after retry success")
	}
}

func TestShutdownCancelsBaseContextAndUnwindsSSE(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()

	streamStarted := make(chan struct{})
	env.mole.streamHook = func(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error {
		onSnapshot(json.RawMessage(`{"cpu":{"usage":10.0}}`))
		close(streamStarted)
		<-ctx.Done()
		return ctx.Err()
	}

	req := httptest.NewRequest(http.MethodGet, "/api/status/stream?token="+tok+"&interval=1s", nil).WithContext(env.server.BaseContext())
	rec := httptest.NewRecorder()
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		env.server.Handler().ServeHTTP(rec, req)
	}()

	select {
	case <-streamStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE stream to start")
	}

	if err := env.server.BaseContext().Err(); err != nil {
		t.Fatalf("expected active BaseContext before Shutdown, got %v", err)
	}

	if err := env.server.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	if err := env.server.BaseContext().Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected BaseContext cancelled after Shutdown, got %v", err)
	}

	select {
	case <-streamDone:
	case <-time.After(2 * time.Second):
		t.Fatal("active SSE handler did not unwind after Shutdown")
	}
}

func TestConcurrentWhitelistEditAndPathCheck(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			_ = doRequest(t, env.server, http.MethodPost, "/api/whitelist", map[string]string{
				"entry": `D:\Work\Secret`,
			}, hdr)
			_ = doRequest(t, env.server, http.MethodDelete, "/api/whitelist", map[string]string{
				"entry": `D:\Work\Secret`,
			}, hdr)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			rec := doRequest(t, env.server, http.MethodPost, "/api/purge/remove", map[string]any{
				"paths": []string{`D:\Work\Secret\node_modules`},
			}, hdr)
			if rec.Code == http.StatusAccepted {
				var snap jobs.JobSnapshot
				if json.Unmarshal(rec.Body.Bytes(), &snap) == nil {
					waitJobDone(t, env.jobs, snap.ID)
				}
			} else if rec.Code != http.StatusForbidden && rec.Code != http.StatusConflict {
				t.Errorf("unexpected status during concurrent whitelist/purge check: %d (%s)", rec.Code, rec.Body.String())
			}
		}
	}()
	wg.Wait()
}

func TestRelaunchAdminRejectedDuringMutatingJob(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	started := make(chan struct{})
	release := make(chan struct{})
	snap, err := env.jobs.Start("clean", jobs.KindMutating, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		close(started)
		<-release
		return nil, nil
	})
	if err != nil {
		t.Fatalf("start mutating job: %v", err)
	}
	<-started

	recConflict := doRequest(t, env.server, http.MethodPost, "/api/app/relaunch-admin", map[string]string{"tab": "clean"}, hdr)
	if recConflict.Code != http.StatusConflict {
		close(release)
		t.Fatalf("relaunch-admin during mutating job status=%d, want 409; body=%s", recConflict.Code, recConflict.Body.String())
	}
	conflictMap := decodeJSONMap(t, recConflict)
	if conflictMap["error"] != "mutating_job_active" {
		close(release)
		t.Fatalf("expected error=mutating_job_active, got %v", conflictMap)
	}
	if conflictMap["active_job"] == nil {
		close(release)
		t.Fatalf("expected active_job in 409 response, got %v", conflictMap)
	}
	if len(env.relaunchTabs) != 0 {
		close(release)
		t.Fatalf("relaunchAdmin callback invoked despite active mutating job: %v", env.relaunchTabs)
	}

	close(release)
	waitJobDone(t, env.jobs, snap.ID)

	recOK := doRequest(t, env.server, http.MethodPost, "/api/app/relaunch-admin", map[string]string{"tab": "clean"}, hdr)
	if recOK.Code != http.StatusOK {
		t.Fatalf("relaunch-admin after job completion status=%d, want 200; body=%s", recOK.Code, recOK.Body.String())
	}
	if len(env.relaunchTabs) != 1 || env.relaunchTabs[0] != "clean" {
		t.Fatalf("expected relaunchTabs=[clean], got %v", env.relaunchTabs)
	}

	// Verify ErrRelaunchInProgress maps to 409 Conflict relaunch_in_progress.
	inProgressEnv := newTestEnv(t, false, "")
	srv, err := api.NewServer(api.Deps{
		Paths:     inProgressEnv.paths,
		BuildInfo: config.BuildInfo{Version: "1.0.0"},
		Verifier:  inProgressEnv.verifier,
		Jobs:      inProgressEnv.jobs,
		Mole:      inProgressEnv.mole,
		RelaunchAdmin: func(tab string) error {
			return api.ErrRelaunchInProgress
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	recBusy := doRequest(t, srv, http.MethodPost, "/api/app/relaunch-admin", map[string]string{"tab": "optimize"}, map[string]string{
		"X-Mole-Token": srv.Token(),
	})
	if recBusy.Code != http.StatusConflict {
		t.Fatalf("ErrRelaunchInProgress status=%d, want 409; body=%s", recBusy.Code, recBusy.Body.String())
	}
	if m := decodeJSONMap(t, recBusy); m["error"] != "relaunch_in_progress" {
		t.Fatalf("expected error=relaunch_in_progress, got %v", m)
	}
}

func TestPutSettingsPreservesLastScheduledRun(t *testing.T) {
	env := newTestEnv(t, false, "")
	tok := env.server.Token()
	hdr := map[string]string{"X-Mole-Token": tok}

	const newerTimestamp = "2026-12-10T10:00:00Z"
	initial := config.DefaultSettings()
	initial.LastScheduledRun = newerTimestamp
	if err := config.SaveSettings(env.paths.DesktopJSON, initial); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	// Send stale non-empty timestamp from an out-of-date UI store snapshot.
	stalePayload := initial
	stalePayload.Theme = "light"
	stalePayload.LastScheduledRun = "2026-12-01T08:00:00Z"

	rec := doRequest(t, env.server, http.MethodPut, "/api/settings", stalePayload, hdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings status=%d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var updated config.DesktopSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if updated.Theme != "light" {
		t.Fatalf("expected theme=light, got %q", updated.Theme)
	}
	if updated.LastScheduledRun != newerTimestamp {
		t.Fatalf("LastScheduledRun overwritten: got %q, want %q", updated.LastScheduledRun, newerTimestamp)
	}

	// Also verify empty last_scheduled_run in payload preserves the persisted timestamp.
	emptyPayload := updated
	emptyPayload.Language = "en"
	emptyPayload.LastScheduledRun = ""
	recEmpty := doRequest(t, env.server, http.MethodPut, "/api/settings", emptyPayload, hdr)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings (empty timestamp) status=%d, want 200", recEmpty.Code)
	}
	persisted, err := config.LoadSettings(env.paths.DesktopJSON)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if persisted.Language != "en" || persisted.LastScheduledRun != newerTimestamp {
		t.Fatalf("persisted settings = %+v, want Language=en LastScheduledRun=%q", persisted, newerTimestamp)
	}
}
