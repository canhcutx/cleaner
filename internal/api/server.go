package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/scheduler"
	"mole-desktop/internal/security"
	"mole-desktop/internal/telemetry"
	"mole-desktop/internal/updater"
)

// MoleClient defines the mole.Service operations consumed by the API server.
type MoleClient interface {
	StatusSnapshot(ctx context.Context) (json.RawMessage, error)
	StreamStatus(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error
	AnalyzeOverview(ctx context.Context) (mole.AnalyzeReport, error)
	AnalyzePath(ctx context.Context, targetPath string) (mole.AnalyzeReport, error)
	AnalyzeRecycle(ctx context.Context, items []mole.RecycleItem) ([]mole.RecycleResult, error)
	RevealInExplorer(targetPath string) error
	Clean(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error)
	ListApps(ctx context.Context, rescan bool) ([]mole.InstalledApp, error)
	UninstallAppsWithOptions(ctx context.Context, opts mole.UninstallOptions, cancelFile string, emit func(jobs.Event)) (mole.UninstallResult, error)
	Optimize(ctx context.Context, opts mole.OptimizeOptions, cancelFile string, emit func(jobs.Event)) (mole.OptimizeResult, error)
	PurgeScan(ctx context.Context) (mole.PurgeScanResult, error)
	PurgeRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (mole.PurgeRemoveResult, error)
	InstallerScan(ctx context.Context) (mole.InstallerScanResult, error)
	InstallerRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (mole.InstallerRemoveResult, error)
	History(ctx context.Context, limit int) (json.RawMessage, error)
	PickFolder(ctx context.Context, title string) (string, error)
}

// UpdaterClient defines the updater.Updater operations consumed by the API server.
type UpdaterClient interface {
	IsInstalledMode() bool
	CheckLatest(ctx context.Context) (updater.UpdateCheckResult, error)
	DownloadAndVerify(ctx context.Context, info updater.UpdateCheckResult, onProgress func(int64, int64)) (string, error)
	LaunchSilentUpdate(installerPath string) error
}

var (
	_ MoleClient    = (*mole.Service)(nil)
	_ UpdaterClient = (*updater.Updater)(nil)
)

// Deps configures dependencies for the authenticated local HTTP & SSE API server.
type Deps struct {
	Paths         config.Paths
	BuildInfo     config.BuildInfo
	IsAdmin       bool
	Verifier      *security.Verifier
	Jobs          *jobs.Manager
	Mole          MoleClient
	Telemetry     *telemetry.Tracker
	Updater       UpdaterClient
	Scheduler     *scheduler.Runner
	UIAssets      fs.FS
	RelaunchAdmin func(tab string) error
	ExitApp       func()
	SyncStartup   func(enabled bool) error
	AllowedHost   string
}

// Server exposes Mole Desktop's authenticated REST/SSE API and embedded UI assets over loopback HTTP.
type Server struct {
	paths         config.Paths
	buildInfo     config.BuildInfo
	isAdmin       bool
	verifier      *security.Verifier
	jobs          *jobs.Manager
	mole          MoleClient
	telemetry     *telemetry.Tracker
	updater       UpdaterClient
	scheduler     *scheduler.Runner
	uiAssets      fs.FS
	relaunchAdmin func(tab string) error
	exitApp       func()
	syncStartup   func(enabled bool) error

	token   string
	handler http.Handler

	mu          sync.RWMutex
	allowedHost string
	listener    net.Listener
	httpServer  *http.Server
	baseCtx     context.Context
	baseCancel  context.CancelFunc
	started     bool

	settingsMu      sync.Mutex
	whitelistMu     sync.Mutex
	purgePathsMu    sync.Mutex
	updaterApplying atomic.Bool
}

// NewServer constructs an API Server with a freshly generated 32-byte crypto/rand hex token.
func NewServer(deps Deps) (*Server, error) {
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return nil, fmt.Errorf("generate session token: %w", err)
	}

	buildInfo := deps.BuildInfo
	if buildInfo == (config.BuildInfo{}) {
		buildInfo = config.GetBuildInfo()
	}

	syncStartup := deps.SyncStartup
	if syncStartup == nil {
		syncStartup = func(enabled bool) error {
			return scheduler.SetStartWithWindows(enabled, "")
		}
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	s := &Server{
		paths:         deps.Paths,
		buildInfo:     buildInfo,
		isAdmin:       deps.IsAdmin,
		verifier:      deps.Verifier,
		jobs:          deps.Jobs,
		mole:          deps.Mole,
		telemetry:     deps.Telemetry,
		updater:       deps.Updater,
		scheduler:     deps.Scheduler,
		uiAssets:      deps.UIAssets,
		relaunchAdmin: deps.RelaunchAdmin,
		exitApp:       deps.ExitApp,
		syncStartup:   syncStartup,
		token:         hex.EncodeToString(tokenBytes[:]),
		allowedHost:   strings.TrimSpace(deps.AllowedHost),
		baseCtx:       baseCtx,
		baseCancel:    baseCancel,
	}

	apiMux := http.NewServeMux()
	s.registerCoreRoutes(apiMux)
	s.registerToolsRoutes(apiMux)
	s.registerSystemRoutes(apiMux)
	apiMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "API endpoint not found")
	})

	protectedAPI := s.apiAuthMiddleware(apiMux)
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			protectedAPI.ServeHTTP(w, r)
			return
		}
		s.serveUIAsset(w, r)
	})

	s.handler = s.securityHeadersMiddleware(s.originHostMiddleware(root))
	return s, nil
}

// Handler returns the configured HTTP handler (useful for hermetic httptest verification).
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Token returns the per-launch 64-character hex authentication token.
func (s *Server) Token() string {
	return s.token
}

// BaseContext returns the server's shared request context cancelled when Shutdown begins.
func (s *Server) BaseContext() context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.baseCtx != nil {
		return s.baseCtx
	}
	return context.Background()
}

func (s *Server) getAllowedHost() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.allowedHost
}

// Start binds an ephemeral loopback TCP listener (127.0.0.1:0) and starts serving HTTP & SSE.
func (s *Server) Start() (url string, token string, err error) {
	s.mu.Lock()
	if s.started {
		url = "http://" + s.allowedHost
		token = s.token
		s.mu.Unlock()
		return url, token, nil
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.mu.Unlock()
		return "", "", fmt.Errorf("listen on 127.0.0.1:0: %w", err)
	}

	if s.baseCtx == nil || s.baseCtx.Err() != nil {
		s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	}
	addr := ln.Addr().String()
	s.listener = ln
	s.allowedHost = addr
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return s.BaseContext()
		},
	}
	s.started = true
	srv := s.httpServer
	s.mu.Unlock()

	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			_ = serveErr
		}
	}()

	return "http://" + addr, s.token, nil
}

// Shutdown cancels open SSE/request contexts and gracefully drains the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.httpServer
	cancel := s.baseCancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if srv == nil {
		return nil
	}
	if ctx == nil {
		var deadlineCancel context.CancelFunc
		ctx, deadlineCancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer deadlineCancel()
	}
	return srv.Shutdown(ctx)
}

var staticContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
}

func (s *Server) serveUIAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET/HEAD permitted for UI assets")
		return
	}
	if s.uiAssets == nil {
		writeError(w, http.StatusNotFound, "not_found", "UI assets are not configured")
		return
	}

	clean := path.Clean("/" + strings.ReplaceAll(r.URL.Path, `\`, "/"))
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" {
		rel = "index.html"
	}

	info, err := fs.Stat(s.uiAssets, rel)
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "not_found", "asset not found")
		return
	}

	data, err := fs.ReadFile(s.uiAssets, rel)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "asset not found")
		return
	}

	ext := strings.ToLower(filepath.Ext(rel))
	ct, ok := staticContentTypes[ext]
	if !ok {
		ct = mime.TypeByExtension(ext)
	}
	if ct == "" {
		ct = http.DetectContentType(data)
	}

	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
