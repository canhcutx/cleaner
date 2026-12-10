package api

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/security"
)

func (s *Server) registerCoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/info", s.handleAppInfo)
	mux.HandleFunc("POST /api/app/relaunch-admin", s.handleRelaunchAdmin)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("GET /api/whitelist", s.handleGetWhitelist)
	mux.HandleFunc("POST /api/whitelist", s.handleAddWhitelist)
	mux.HandleFunc("DELETE /api/whitelist", s.handleDeleteWhitelist)
	mux.HandleFunc("GET /api/purge-paths", s.handleGetPurgePaths)
	mux.HandleFunc("PUT /api/purge-paths", s.handlePutPurgePaths)
	mux.HandleFunc("GET /api/history", s.handleHistory)
	mux.HandleFunc("POST /api/pick-folder", s.handlePickFolder)
	mux.HandleFunc("GET /api/security/status", s.handleSecurityStatus)
}

type appInfoResponse struct {
	Version           string                   `json:"version"`
	IsAdmin           bool                     `json:"is_admin"`
	IsInstalledMode   bool                     `json:"is_installed_mode"`
	GitHubRepo        string                   `json:"github_repo"`
	DevBuild          bool                     `json:"dev_build"`
	Integrity         security.IntegrityReport `json:"integrity"`
	ActiveMutatingJob *jobs.JobSnapshot        `json:"active_mutating_job"`
}

func (s *Server) handleAppInfo(w http.ResponseWriter, r *http.Request) {
	installed := false
	if s.updater != nil {
		installed = s.updater.IsInstalledMode()
	} else if strings.TrimSpace(s.paths.InstalledMarker) != "" {
		if info, err := os.Stat(s.paths.InstalledMarker); err == nil && !info.IsDir() {
			installed = true
		}
	}

	var integrity security.IntegrityReport
	if s.verifier != nil {
		integrity, _ = s.verifier.VerifyAll()
	}

	var activeJob *jobs.JobSnapshot
	if s.jobs != nil {
		activeJob = s.jobs.ActiveMutating()
	}

	writeJSON(w, http.StatusOK, appInfoResponse{
		Version:           s.buildInfo.Version,
		IsAdmin:           s.isAdmin,
		IsInstalledMode:   installed,
		GitHubRepo:        s.buildInfo.GitHubRepo,
		DevBuild:          security.IsDevBuild(),
		Integrity:         integrity,
		ActiveMutatingJob: activeJob,
	})
}

// ErrRelaunchInProgress indicates an elevated UAC relaunch is already underway or awaiting exit.
var ErrRelaunchInProgress = errors.New("admin relaunch is already in progress")

func (s *Server) handleRelaunchAdmin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tab string `json:"tab"`
	}
	if !decodeJSONBody(w, r, &req, false) {
		return
	}

	tab := strings.TrimSpace(req.Tab)
	if tab == "" {
		tab = "status"
	}
	if !isSafeTabSlug(tab) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid tab slug")
		return
	}

	if s.isAdmin {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"already_admin": true,
			"tab":           tab,
		})
		return
	}
	if s.jobs != nil {
		if active := s.jobs.ActiveMutating(); active != nil {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      "mutating_job_active",
				"message":    "cannot relaunch as admin while a mutating job is running",
				"active_job": active,
			})
			return
		}
	}
	if s.relaunchAdmin == nil {
		writeError(w, http.StatusInternalServerError, "relaunch_unavailable", "admin relaunch handler is not configured")
		return
	}

	if err := s.relaunchAdmin(tab); err != nil {
		if errors.Is(err, ErrRelaunchInProgress) {
			writeError(w, http.StatusConflict, "relaunch_in_progress", err.Error())
			return
		}
		if errors.Is(err, jobs.ErrMutatingJobActive) {
			var active *jobs.JobSnapshot
			if s.jobs != nil {
				active = s.jobs.ActiveMutating()
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      "mutating_job_active",
				"message":    err.Error(),
				"active_job": active,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, "relaunch_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"tab": tab,
	})
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func isSafeTabSlug(tab string) bool {
	if tab == "" || len(tab) > 40 {
		return false
	}
	for i := 0; i < len(tab); i++ {
		c := tab[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := config.LoadSettings(s.paths.DesktopJSON)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings_load_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	prev, err := config.LoadSettings(s.paths.DesktopJSON)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings_load_failed", err.Error())
		return
	}

	next := prev
	if !decodeJSONBody(w, r, &next, true) {
		return
	}
	// Unconditionally preserve the server-managed scheduler timestamp so a stale UI payload
	// cannot overwrite a newer timestamp written by the background scheduler.
	next.LastScheduledRun = prev.LastScheduledRun

	validated, err := validateAndNormalizeSettings(next)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	if err := config.SaveSettings(s.paths.DesktopJSON, validated); err != nil {
		writeError(w, http.StatusInternalServerError, "settings_save_failed", err.Error())
		return
	}

	if validated.StartWithWindows != prev.StartWithWindows && s.syncStartup != nil {
		if err := s.syncStartup(validated.StartWithWindows); err != nil {
			_ = config.SaveSettings(s.paths.DesktopJSON, prev)
			writeError(w, http.StatusInternalServerError, "startup_sync_failed", err.Error())
			return
		}
	}

	if s.scheduler != nil {
		s.scheduler.Reload(validated)
	}
	if s.telemetry != nil {
		s.telemetry.UpdateSettings(validated)
	}

	writeJSON(w, http.StatusOK, validated)
}

func validateAndNormalizeSettings(s config.DesktopSettings) (config.DesktopSettings, error) {
	lang := strings.ToLower(strings.TrimSpace(s.Language))
	if lang == "" {
		lang = "vi"
	}
	if lang != "vi" && lang != "en" {
		return s, errors.New("language must be 'vi' or 'en'")
	}
	s.Language = lang

	theme := strings.ToLower(strings.TrimSpace(s.Theme))
	if theme == "" {
		theme = "dark"
	}
	if theme != "dark" && theme != "light" {
		return s, errors.New("theme must be 'dark' or 'light'")
	}
	s.Theme = theme

	freq := strings.ToLower(strings.TrimSpace(s.ScheduleFrequency))
	if freq == "" {
		freq = "weekly"
	}
	if freq != "daily" && freq != "weekly" {
		return s, errors.New("schedule_frequency must be 'daily' or 'weekly'")
	}
	s.ScheduleFrequency = freq

	if s.ScheduleWeekday < 0 || s.ScheduleWeekday > 6 {
		return s, errors.New("schedule_weekday must be between 0 and 6")
	}

	schedTime := strings.TrimSpace(s.ScheduleTime)
	if schedTime == "" {
		schedTime = "10:00"
	}
	if !isValidHHMM(schedTime) {
		return s, errors.New("schedule_time must be in HH:MM format (00:00-23:59)")
	}
	s.ScheduleTime = schedTime

	s.WebhookURL = strings.TrimSpace(s.WebhookURL)
	if s.WebhookEnabled {
		u, err := url.Parse(s.WebhookURL)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
			return s, errors.New("webhook_url must be a valid https:// URL when webhook_enabled is true")
		}
	}
	return s, nil
}

func isValidHHMM(raw string) bool {
	parts := strings.Split(raw, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return false
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	return errH == nil && errM == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59
}

func (s *Server) handleGetWhitelist(w http.ResponseWriter, r *http.Request) {
	s.whitelistMu.Lock()
	entries, err := config.ReadWhitelist(s.paths.WhitelistTxt)
	s.whitelistMu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_read_failed", err.Error())
		return
	}
	if entries == nil {
		entries = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleAddWhitelist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entry string `json:"entry"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	entry := strings.TrimSpace(req.Entry)
	if entry == "" || strings.HasPrefix(entry, "#") || strings.ContainsAny(entry, "\r\n") {
		writeError(w, http.StatusBadRequest, "bad_request", "whitelist entry is empty or invalid")
		return
	}

	s.whitelistMu.Lock()
	defer s.whitelistMu.Unlock()

	if err := config.AppendWhitelist(s.paths.WhitelistTxt, entry); err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_write_failed", err.Error())
		return
	}
	entries, err := config.ReadWhitelist(s.paths.WhitelistTxt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_read_failed", err.Error())
		return
	}
	if entries == nil {
		entries = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDeleteWhitelist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entry string `json:"entry"`
	}
	if !decodeJSONBody(w, r, &req, false) {
		return
	}
	entry := strings.TrimSpace(req.Entry)
	if entry == "" {
		entry = strings.TrimSpace(r.URL.Query().Get("entry"))
	}
	if entry == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "whitelist entry is required")
		return
	}

	s.whitelistMu.Lock()
	defer s.whitelistMu.Unlock()

	existing, err := config.ReadWhitelist(s.paths.WhitelistTxt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_read_failed", err.Error())
		return
	}

	targetNorm := normalizeWhitelistEntry(entry)
	filtered := make([]string, 0, len(existing))
	removed := 0
	for _, item := range existing {
		if strings.EqualFold(normalizeWhitelistEntry(item), targetNorm) {
			removed++
			continue
		}
		filtered = append(filtered, item)
	}

	if err := config.WriteWhitelist(s.paths.WhitelistTxt, filtered); err != nil {
		writeError(w, http.StatusInternalServerError, "whitelist_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": filtered,
		"removed": removed,
	})
}

func normalizeWhitelistEntry(entry string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(entry), "/", `\`)
	if len(cleaned) > 3 {
		cleaned = strings.TrimRight(cleaned, `\`)
	}
	return cleaned
}

func (s *Server) handleGetPurgePaths(w http.ResponseWriter, r *http.Request) {
	s.purgePathsMu.Lock()
	paths, err := config.ReadPurgePaths(s.paths.PurgePathsTxt)
	s.purgePathsMu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "purge_paths_read_failed", err.Error())
		return
	}
	if paths == nil {
		paths = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handlePutPurgePaths(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if !decodeJSONBody(w, r, &req, true) {
		return
	}
	if req.Paths == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "paths array is required")
		return
	}

	cleaned := make([]string, 0, len(req.Paths))
	seen := make(map[string]struct{}, len(req.Paths))
	for _, p := range req.Paths {
		if strings.ContainsAny(p, "\r\n") {
			writeError(w, http.StatusBadRequest, "bad_request", "purge path must not contain newlines")
			return
		}
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key := strings.ToLower(normalizeWhitelistEntry(trimmed))
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}

	s.purgePathsMu.Lock()
	defer s.purgePathsMu.Unlock()

	if err := config.WritePurgePaths(s.paths.PurgePathsTxt, cleaned); err != nil {
		writeError(w, http.StatusInternalServerError, "purge_paths_write_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": cleaned})
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "limit must be a non-negative integer")
			return
		}
		limit = parsed
	}

	rawJSON, err := s.mole.History(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "history_failed", err.Error())
		return
	}
	writeRawJSON(w, http.StatusOK, rawJSON)
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if s.mole == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "mole service is not configured")
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if !decodeJSONBody(w, r, &req, false) {
		return
	}

	selected, err := s.mole.PickFolder(r.Context(), req.Title)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "pick_folder_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      selected,
		"cancelled": selected == "",
	})
}

func (s *Server) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	if s.verifier == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "integrity verifier is not configured")
		return
	}
	report, _ := s.verifier.VerifyAll()
	writeJSON(w, http.StatusOK, report)
}
