package api

import (
	"errors"
	"net/http"

	"mole-desktop/internal/scheduler"
	"mole-desktop/internal/telemetry"
	"mole-desktop/internal/updater"
)

func (s *Server) registerSystemRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scheduler/status", s.handleSchedulerStatus)
	mux.HandleFunc("POST /api/scheduler/pause", s.handleSchedulerPause)
	mux.HandleFunc("GET /api/updater/check", s.handleUpdaterCheck)
	mux.HandleFunc("POST /api/updater/apply", s.handleUpdaterApply)
	mux.HandleFunc("GET /api/telemetry/summary", s.handleTelemetrySummary)
	mux.HandleFunc("DELETE /api/telemetry", s.handleTelemetryClear)
	mux.HandleFunc("GET /api/telemetry/issue-url", s.handleTelemetryIssueURL)
}

func (s *Server) handleSchedulerStatus(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		writeJSON(w, http.StatusOK, scheduler.ScheduleStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.scheduler.Status())
}

func (s *Server) handleSchedulerPause(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "scheduler is not configured")
		return
	}
	var req struct {
		Paused *bool `json:"paused"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	if req.Paused == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "paused boolean is required")
		return
	}
	s.scheduler.SetPaused(*req.Paused)
	writeJSON(w, http.StatusOK, s.scheduler.Status())
}

func (s *Server) handleUpdaterCheck(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "updater is not configured")
		return
	}
	res, err := s.updater.CheckLatest(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "update_check_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdaterApply(w http.ResponseWriter, r *http.Request) {
	if s.isAdmin {
		writeError(w, http.StatusForbidden, "admin_not_allowed", "auto-update apply is only permitted in User Mode")
		return
	}
	if !s.updaterApplying.CompareAndSwap(false, true) {
		writeError(w, http.StatusConflict, "update_in_progress", "an update apply is already in progress")
		return
	}
	defer s.updaterApplying.Store(false)
	if s.jobs != nil && s.jobs.ActiveMutating() != nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":      "mutating_job_active",
			"message":    "cannot apply update while a mutating job is running",
			"active_job": s.jobs.ActiveMutating(),
		})
		return
	}
	if s.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "updater is not configured")
		return
	}
	if !s.updater.IsInstalledMode() {
		writeError(w, http.StatusBadRequest, "portable_mode", updater.ErrPortableMode.Error())
		return
	}

	var emptyReq struct{}
	if !decodeJSONBody(w, r, &emptyReq, false) {
		return
	}

	info, err := s.updater.CheckLatest(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "update_check_failed", err.Error())
		return
	}
	if !info.Configured || !info.UpdateAvailable {
		writeError(w, http.StatusConflict, "no_update_available", "no newer release is currently available")
		return
	}

	installerPath, err := s.updater.DownloadAndVerify(r.Context(), info, nil)
	if err != nil {
		code := "update_download_failed"
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, updater.ErrPortableMode):
			code = "portable_mode"
			status = http.StatusBadRequest
		case errors.Is(err, updater.ErrUntrustedHost), errors.Is(err, updater.ErrInsecureScheme):
			code = "untrusted_update_url"
			status = http.StatusBadGateway
		case errors.Is(err, updater.ErrChecksumMismatch), errors.Is(err, updater.ErrChecksumNotFound):
			code = "checksum_verification_failed"
			status = http.StatusBadGateway
		}
		writeError(w, status, code, err.Error())
		return
	}

	if s.jobs != nil && s.jobs.ActiveMutating() != nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":      "mutating_job_active",
			"message":    "cannot apply update while a mutating job is running",
			"active_job": s.jobs.ActiveMutating(),
		})
		return
	}
	if err := s.updater.LaunchSilentUpdate(installerPath); err != nil {
		if errors.Is(err, updater.ErrPortableMode) {
			writeError(w, http.StatusBadRequest, "portable_mode", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "update_launch_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"version":        info.LatestVersion,
		"installer_path": installerPath,
	})
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	if s.exitApp != nil {
		s.exitApp()
	}
}

func (s *Server) handleTelemetrySummary(w http.ResponseWriter, r *http.Request) {
	if s.telemetry == nil {
		writeJSON(w, http.StatusOK, telemetry.TelemetrySummary{
			FeatureCounts:   map[string]int{},
			EventTypeCounts: map[string]int{},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.telemetry.Summary())
}

func (s *Server) handleTelemetryClear(w http.ResponseWriter, r *http.Request) {
	if s.telemetry == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if err := s.telemetry.Clear(); err != nil {
		writeError(w, http.StatusInternalServerError, "telemetry_clear_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTelemetryIssueURL(w http.ResponseWriter, r *http.Request) {
	if s.telemetry == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"url":        "",
			"configured": false,
		})
		return
	}
	issueURL := s.telemetry.BuildGitHubIssueURL(s.buildInfo.GitHubRepo, s.buildInfo.Version)
	writeJSON(w, http.StatusOK, map[string]any{
		"url":        issueURL,
		"configured": issueURL != "",
	})
}
