package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/security"
)

var validCleanCategories = map[string]struct{}{
	"user":        {},
	"browsers":    {},
	"apps_cache":  {},
	"dev":         {},
	"apps":        {},
	"game_media":  {},
	"gpu_shaders": {},
	"system":      {},
}

var validOptimizeTasks = map[string]struct{}{
	"health":         {},
	"disk_health":    {},
	"disk_optimize":  {},
	"dns":            {},
	"network":        {},
	"startup":        {},
	"windows_update": {},
	"dism":           {},
	"sfc":            {},
}

var adminOptimizeTasks = map[string]struct{}{
	"disk_optimize": {},
	"network":       {},
	"dism":          {},
	"sfc":           {},
}

func (s *Server) registerToolsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status/stream", s.handleStatusStream)
	mux.HandleFunc("GET /api/analyze", s.handleAnalyze)
	mux.HandleFunc("POST /api/analyze/recycle", s.handleAnalyzeRecycle)
	mux.HandleFunc("POST /api/analyze/reveal", s.handleAnalyzeReveal)
	mux.HandleFunc("POST /api/clean", s.handleClean)
	mux.HandleFunc("GET /api/uninstall/apps", s.handleUninstallApps)
	mux.HandleFunc("POST /api/uninstall/run", s.handleUninstallRun)
	mux.HandleFunc("POST /api/optimize", s.handleOptimize)
	mux.HandleFunc("POST /api/purge/scan", s.handlePurgeScan)
	mux.HandleFunc("POST /api/purge/remove", s.handlePurgeRemove)
	mux.HandleFunc("POST /api/installer/scan", s.handleInstallerScan)
	mux.HandleFunc("POST /api/installer/remove", s.handleInstallerRemove)
	mux.HandleFunc("GET /api/jobs/active", s.handleJobsActive)
	mux.HandleFunc("GET /api/jobs/last", s.handleJobsLast)
	mux.HandleFunc("GET /api/jobs/{id}", s.handleJobsGet)
	mux.HandleFunc("GET /api/jobs/{id}/stream", s.handleJobsStream)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.handleJobsCancel)
}

func (s *Server) handleStatusStream(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	interval := strings.TrimSpace(r.URL.Query().Get("interval"))
	if interval == "" {
		interval = "1s"
	}
	if dur, err := time.ParseDuration(interval); err != nil || dur <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "interval must be a positive Go duration")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unsupported", "response writer does not support streaming")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	var writeMu sync.Mutex
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	err := s.mole.StreamStatus(r.Context(), interval, func(raw json.RawMessage) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = fmt.Fprintf(w, "data: %s\n\n", string(raw))
		flusher.Flush()
	})
	if err != nil && r.Context().Err() == nil {
		errPayload, _ := json.Marshal(map[string]string{"message": err.Error()})
		writeMu.Lock()
		_, _ = fmt.Fprintf(w, "event: stream_error\ndata: %s\n\n", string(errPayload))
		flusher.Flush()
		writeMu.Unlock()
	}
}

func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	targetPath := strings.TrimSpace(r.URL.Query().Get("path"))
	var (
		report mole.AnalyzeReport
		err    error
	)
	if targetPath == "" {
		report, err = s.mole.AnalyzeOverview(r.Context())
	} else {
		report, err = s.mole.AnalyzePath(r.Context(), targetPath)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			writeError(w, http.StatusRequestTimeout, "cancelled", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "analyze_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleAnalyzeRecycle(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var req struct {
		Items []mole.RecycleItem `json:"items"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	if len(req.Items) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "items must not be empty")
		return
	}
	pathsToCheck := make([]string, 0, len(req.Items))
	for i := range req.Items {
		req.Items[i].Path = strings.TrimSpace(req.Items[i].Path)
		if req.Items[i].Path == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "each recycle item must have a non-empty path")
			return
		}
		pathsToCheck = append(pathsToCheck, req.Items[i].Path)
	}
	if blockedPath, reason, err := s.checkPathsWhitelisted(pathsToCheck); err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_check_failed", err.Error())
		return
	} else if blockedPath != "" {
		writeError(w, http.StatusForbidden, "whitelisted_path", fmt.Sprintf("path %q is protected by whitelist (%s)", blockedPath, reason))
		return
	}

	items := req.Items
	s.startManagedJob(w, "analyze_recycle", jobs.KindMutating, func(ctx context.Context, _ string, _ func(jobs.Event)) (any, error) {
		res, err := s.mole.AnalyzeRecycle(ctx, items)
		s.recordTelemetry("recycle", "analyze", 0, err)
		return res, err
	})
}

func (s *Server) handleAnalyzeReveal(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	target := strings.TrimSpace(req.Path)
	if target == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}

	if err := s.mole.RevealInExplorer(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "reveal_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClean(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var opts mole.CleanOptions
	if !decodeJSONBody(w, r, &opts, true) {
		return
	}

	requestsSystem := opts.System
	for _, rawCat := range opts.Categories {
		cat := strings.ToLower(strings.TrimSpace(rawCat))
		if cat == "" {
			continue
		}
		if _, ok := validCleanCategories[cat]; !ok {
			writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("unsupported clean category %q", rawCat))
			return
		}
		if cat == "system" {
			requestsSystem = true
		}
	}

	if requestsSystem && !s.isAdmin {
		writeError(w, http.StatusForbidden, "admin_required", "system cleanup requires Administrator privileges")
		return
	}

	kind := jobs.KindMutating
	if opts.DryRun {
		kind = jobs.KindReadOnly
	}

	s.startManagedJob(w, "clean", kind, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		res, err := s.mole.Clean(ctx, opts, cancelFile, emit)
		if !opts.DryRun {
			s.recordCleanTelemetry(res.TotalBytes, err)
		}
		return res, err
	})
}

func (s *Server) handleUninstallApps(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	rescan := false
	if raw := strings.TrimSpace(r.URL.Query().Get("rescan")); raw != "" {
		parsed, err := strconvParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "rescan must be true or false")
			return
		}
		rescan = parsed
	}

	apps, err := s.mole.ListApps(r.Context(), rescan)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_apps_failed", err.Error())
		return
	}
	if apps == nil {
		apps = []mole.InstalledApp{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"apps":  apps,
		"count": len(apps),
	})
}

func (s *Server) handleUninstallRun(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var req mole.UninstallOptions
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	keys := trimNonEmptyStrings(req.Keys)
	if len(keys) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "keys must not be empty")
		return
	}

	opts := mole.UninstallOptions{
		Keys:   keys,
		DryRun: req.DryRun,
	}
	kind := jobs.KindMutating
	if opts.DryRun {
		kind = jobs.KindReadOnly
	}

	s.startManagedJob(w, "uninstall", kind, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		res, err := s.mole.UninstallAppsWithOptions(ctx, opts, cancelFile, emit)
		if !opts.DryRun {
			s.recordCooperativeTelemetry("uninstall", "uninstall", 0, err)
		}
		return res, err
	})
}

func (s *Server) handleOptimize(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var opts mole.OptimizeOptions
	if !decodeJSONBody(w, r, &opts, true) {
		return
	}

	normalizedTasks := make([]string, 0, len(opts.Tasks))
	seen := make(map[string]struct{}, len(opts.Tasks))
	for _, rawTask := range opts.Tasks {
		t := strings.ToLower(strings.TrimSpace(rawTask))
		if t == "" {
			continue
		}
		if _, ok := validOptimizeTasks[t]; !ok {
			writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("unsupported optimize task %q", rawTask))
			return
		}
		if _, isAdminTask := adminOptimizeTasks[t]; isAdminTask && !s.isAdmin {
			writeError(w, http.StatusForbidden, "admin_required", fmt.Sprintf("optimize task %q requires Administrator privileges", t))
			return
		}
		if _, exists := seen[t]; !exists {
			seen[t] = struct{}{}
			normalizedTasks = append(normalizedTasks, t)
		}
	}

	if len(normalizedTasks) == 0 && !s.isAdmin {
		normalizedTasks = []string{"health", "disk_health", "dns", "startup", "windows_update"}
	}
	opts.Tasks = normalizedTasks

	kind := jobs.KindMutating
	if opts.DryRun {
		kind = jobs.KindReadOnly
	}

	s.startManagedJob(w, "optimize", kind, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		res, err := s.mole.Optimize(ctx, opts, cancelFile, emit)
		if !opts.DryRun {
			s.recordCooperativeTelemetry("optimize", "optimize", 0, err)
		}
		return res, err
	})
}

func (s *Server) handlePurgeScan(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	s.startManagedJob(w, "purge_scan", jobs.KindReadOnly, func(ctx context.Context, _ string, _ func(jobs.Event)) (any, error) {
		return s.mole.PurgeScan(ctx)
	})
}

func (s *Server) handlePurgeRemove(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	paths := trimNonEmptyStrings(req.Paths)
	if len(paths) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "paths must not be empty")
		return
	}
	if blockedPath, reason, err := s.checkPathsWhitelisted(paths); err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_check_failed", err.Error())
		return
	} else if blockedPath != "" {
		writeError(w, http.StatusForbidden, "whitelisted_path", fmt.Sprintf("path %q is protected by whitelist (%s)", blockedPath, reason))
		return
	}

	s.startManagedJob(w, "purge_remove", jobs.KindMutating, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		res, err := s.mole.PurgeRemove(ctx, paths, cancelFile, emit)
		s.recordCooperativeTelemetry("purge", "purge", res.BytesFreed, err)
		return res, err
	})
}

func (s *Server) handleInstallerScan(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	s.startManagedJob(w, "installer_scan", jobs.KindReadOnly, func(ctx context.Context, _ string, _ func(jobs.Event)) (any, error) {
		return s.mole.InstallerScan(ctx)
	})
}

func (s *Server) handleInstallerRemove(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil || s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole/jobs service is not configured")
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	paths := trimNonEmptyStrings(req.Paths)
	if len(paths) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "paths must not be empty")
		return
	}

	s.startManagedJob(w, "installer_remove", jobs.KindMutating, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		res, err := s.mole.InstallerRemove(ctx, paths, cancelFile, emit)
		s.recordCooperativeTelemetry("installer", "installer", res.BytesRecycled, err)
		return res, err
	})
}

func (s *Server) handleJobsActive(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "job manager is not configured")
		return
	}
	all := s.jobs.List()
	if all == nil {
		all = []jobs.JobSnapshot{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active_mutating": s.jobs.ActiveMutating(),
		"jobs":            all,
	})
}

func (s *Server) handleJobsLast(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "job manager is not configured")
		return
	}
	module := strings.TrimSpace(r.URL.Query().Get("module"))
	if module == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "module query parameter is required")
		return
	}
	snap := s.jobs.LastResult(module)
	if snap == nil {
		writeError(w, http.StatusNotFound, "not_found", "no job recorded for module")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleJobsGet(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "job manager is not configured")
		return
	}
	jobID := strings.TrimSpace(r.PathValue("id"))
	snap := s.jobs.Get(jobID)
	if snap == nil {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleJobsStream(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "job manager is not configured")
		return
	}
	jobID := strings.TrimSpace(r.PathValue("id"))
	if s.jobs.Get(jobID) == nil {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unsupported", "response writer does not support streaming")
		return
	}

	ch, replay, unsub := s.jobs.Subscribe(jobID)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	for _, ev := range replay {
		writeSSEEvent(w, flusher, "log", ev)
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				if finalSnap := s.jobs.Get(jobID); finalSnap != nil {
					writeSSEEvent(w, flusher, "done", finalSnap)
				}
				return
			}
			writeSSEEvent(w, flusher, "log", ev)
		}
	}
}

func (s *Server) handleJobsCancel(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "job manager is not configured")
		return
	}
	jobID := strings.TrimSpace(r.PathValue("id"))
	if err := s.jobs.Cancel(jobID); err != nil {
		if errors.Is(err, jobs.ErrJobNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cancel_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.jobs.Get(jobID))
}

func (s *Server) startManagedJob(
	w http.ResponseWriter,
	module string,
	kind jobs.JobKind,
	fn func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error),
) {
	snap, err := s.jobs.Start(module, kind, fn)
	if err != nil {
		if errors.Is(err, jobs.ErrMutatingJobActive) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      "mutating_job_active",
				"message":    err.Error(),
				"active_job": s.jobs.ActiveMutating(),
			})
			return
		}
		if errors.Is(err, jobs.ErrManagerShuttingDown) {
			writeError(w, http.StatusServiceUnavailable, "shutting_down", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "job_start_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, snap)
}

func (s *Server) checkPathsWhitelisted(paths []string) (blockedPath, reason string, err error) {
	wlPath := strings.TrimSpace(s.paths.WhitelistTxt)
	if wlPath == "" {
		return "", "", nil
	}
	s.whitelistMu.Lock()
	defer s.whitelistMu.Unlock()
	matcher, err := security.NewWhitelistMatcherFromFile(wlPath)
	if err != nil {
		return "", "", err
	}
	for _, p := range paths {
		if ok, why := matcher.IsProtected(p); ok {
			return p, why, nil
		}
	}
	return "", "", nil
}

func (s *Server) recordCleanTelemetry(bytesFreed int64, err error) {
	s.recordCooperativeTelemetry("clean", "clean", bytesFreed, err)
}

func (s *Server) recordCooperativeTelemetry(eventType, feature string, bytesFreed int64, err error) {
	if s.telemetry == nil {
		return
	}
	if err != nil && !errors.Is(err, jobs.ErrCooperativeCancel) {
		s.telemetry.Record(eventType, feature, 0, err.Error())
		return
	}
	s.telemetry.Record(eventType, feature, bytesFreed, "")
}

func (s *Server) recordTelemetry(eventType, feature string, bytesFreed int64, err error) {
	if s.telemetry == nil {
		return
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	s.telemetry.Record(eventType, feature, bytesFreed, errMsg)
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, eventName string, payload any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, string(encoded))
	flusher.Flush()
}

func trimNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func strconvParseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, errors.New("invalid bool")
	}
}
