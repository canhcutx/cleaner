package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/telemetry"
)

const (
	defaultPollInterval   = 60 * time.Second
	conflictDeferDuration = 10 * time.Minute
)

var safeUserCleanCategories = []string{"user", "browsers", "apps_cache", "dev", "apps"}

// CleanFunc executes a safe user-level clean operation.
type CleanFunc func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error)

// SaveSettingsFunc persists updated desktop settings to disk.
type SaveSettingsFunc func(path string, s config.DesktopSettings) error

// NotifyFunc delivers a user-facing notification (e.g. tray balloon).
type NotifyFunc func(title, message string)

// ScheduleStatus describes the current runtime state of the background scheduler.
type ScheduleStatus struct {
	Enabled bool   `json:"enabled"`
	Paused  bool   `json:"paused"`
	NextRun string `json:"next_run"`
	LastRun string `json:"last_run"`
}

// Deps configures dependencies for a background scheduler Runner.
type Deps struct {
	Paths        config.Paths
	Settings     config.DesktopSettings
	IsAdmin      bool
	Jobs         *jobs.Manager
	Mole         *mole.Service
	Telemetry    *telemetry.Tracker
	OnNotify     NotifyFunc
	CleanFn      CleanFunc
	SaveSettings SaveSettingsFunc
	NowFn        func() time.Time
	PollInterval time.Duration
}

// Runner periodically evaluates scheduled clean windows in non-Admin sessions.
type Runner struct {
	mu             sync.Mutex
	paths          config.Paths
	settings       config.DesktopSettings
	isAdmin        bool
	paused         bool
	nextRun        time.Time
	inFlight       bool
	jobs           *jobs.Manager
	cleanFn        CleanFunc
	saveSettingsFn SaveSettingsFunc
	telemetry      *telemetry.Tracker
	onNotify       NotifyFunc
	nowFn          func() time.Time
	pollInterval   time.Duration
	wakeCh         chan struct{}
}

// NewRunner constructs a background scheduler Runner. Elevated Admin sessions never run scheduled cleans.
func NewRunner(deps Deps) *Runner {
	cleanFn := deps.CleanFn
	if cleanFn == nil && deps.Mole != nil {
		cleanFn = deps.Mole.Clean
	}
	saveFn := deps.SaveSettings
	if saveFn == nil {
		saveFn = config.SaveSettings
	}
	nowFn := deps.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	pollInterval := deps.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}

	r := &Runner{
		paths:          deps.Paths,
		settings:       deps.Settings,
		isAdmin:        deps.IsAdmin,
		jobs:           deps.Jobs,
		cleanFn:        cleanFn,
		saveSettingsFn: saveFn,
		telemetry:      deps.Telemetry,
		onNotify:       deps.OnNotify,
		nowFn:          nowFn,
		pollInterval:   pollInterval,
		wakeCh:         make(chan struct{}, 1),
	}

	if !r.isAdmin && r.settings.ScheduleEnabled {
		next, _ := ComputeNextRun(r.settings, r.nowFn())
		r.nextRun = next
	}

	return r
}

// Start runs the background polling loop until ctx is cancelled.
// It returns immediately without scheduling anything when running in elevated Admin mode.
func (r *Runner) Start(ctx context.Context) {
	if r.isAdmin {
		return
	}

	r.step(ctx)

	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.step(ctx)
		case <-r.wakeCh:
			r.step(ctx)
		}
	}
}

// Reload applies updated desktop settings and recalculates the next scheduled run.
func (r *Runner) Reload(s config.DesktopSettings) {
	r.mu.Lock()
	r.settings = s
	if r.isAdmin || !s.ScheduleEnabled {
		r.nextRun = time.Time{}
	} else {
		next, _ := ComputeNextRun(s, r.nowFn())
		r.nextRun = next
	}
	r.mu.Unlock()
	r.signalWake()
}

// SetPaused pauses or resumes scheduled executions without modifying persisted settings.
func (r *Runner) SetPaused(paused bool) {
	r.mu.Lock()
	wasPaused := r.paused
	r.paused = paused
	if wasPaused && !paused && !r.isAdmin && r.settings.ScheduleEnabled {
		now := r.nowFn()
		if r.nextRun.IsZero() || !now.Before(r.nextRun) {
			next, _ := ComputeNextRun(r.settings, now)
			r.nextRun = next
		}
	}
	r.mu.Unlock()
	if !paused {
		r.signalWake()
	}
}

// Status returns the current scheduler state for UI and tray reporting.
func (r *Runner) Status() ScheduleStatus {
	r.mu.Lock()
	defer r.mu.Unlock()

	enabled := r.settings.ScheduleEnabled && !r.isAdmin
	nextStr := ""
	if enabled && !r.nextRun.IsZero() {
		nextStr = r.nextRun.Format(time.RFC3339)
	}
	return ScheduleStatus{
		Enabled: enabled,
		Paused:  r.paused,
		NextRun: nextStr,
		LastRun: r.settings.LastScheduledRun,
	}
}

func (r *Runner) signalWake() {
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

func (r *Runner) step(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	if r.isAdmin || !r.settings.ScheduleEnabled || r.paused || r.inFlight {
		r.mu.Unlock()
		return
	}

	now := r.nowFn()
	if r.nextRun.IsZero() {
		next, _ := ComputeNextRun(r.settings, now)
		r.nextRun = next
		if r.nextRun.IsZero() {
			r.mu.Unlock()
			return
		}
	}

	if now.Before(r.nextRun) {
		r.mu.Unlock()
		return
	}

	if r.jobs != nil && r.jobs.ActiveMutating() != nil {
		r.nextRun = now.Add(conflictDeferDuration)
		r.mu.Unlock()
		return
	}

	if r.cleanFn == nil || r.jobs == nil {
		r.mu.Unlock()
		return
	}

	r.inFlight = true
	jobMgr := r.jobs
	cleanFn := r.cleanFn
	r.mu.Unlock()

	opts := safeUserCleanOptions()
	_, err := jobMgr.Start("clean", jobs.KindMutating, func(jobCtx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		defer r.finishInFlight()
		res, cleanErr := cleanFn(jobCtx, opts, cancelFile, emit)
		r.handleCleanOutcome(res, cleanErr)
		return res, cleanErr
	})
	if err != nil {
		r.mu.Lock()
		r.inFlight = false
		if errors.Is(err, jobs.ErrMutatingJobActive) {
			r.nextRun = r.nowFn().Add(conflictDeferDuration)
		}
		r.mu.Unlock()
	}
}

func (r *Runner) finishInFlight() {
	r.mu.Lock()
	r.inFlight = false
	r.mu.Unlock()
}

func (r *Runner) handleCleanOutcome(res mole.CleanResult, cleanErr error) {
	finishedAt := r.nowFn()

	if cleanErr != nil && !errors.Is(cleanErr, jobs.ErrCooperativeCancel) {
		r.mu.Lock()
		tracker := r.telemetry
		r.mu.Unlock()

		if tracker != nil {
			tracker.Record("scheduled_clean", "clean", 0, cleanErr.Error())
		}

		r.mu.Lock()
		if !r.isAdmin && r.settings.ScheduleEnabled {
			r.nextRun = finishedAt.Add(conflictDeferDuration)
		}
		r.mu.Unlock()
		return
	}

	lastRunStr := finishedAt.UTC().Format(time.RFC3339)

	r.mu.Lock()
	settingsCopy := r.settings
	settingsCopy.LastScheduledRun = lastRunStr
	paths := r.paths
	saveFn := r.saveSettingsFn
	tracker := r.telemetry
	notifyFn := r.onNotify
	r.mu.Unlock()

	if saveFn != nil && strings.TrimSpace(paths.DesktopJSON) != "" {
		_ = saveFn(paths.DesktopJSON, settingsCopy)
	}
	if tracker != nil {
		tracker.Record("scheduled_clean", "clean", res.TotalBytes, "")
	}

	r.mu.Lock()
	r.settings.LastScheduledRun = lastRunStr
	if !r.isAdmin && r.settings.ScheduleEnabled {
		next, _ := ComputeNextRun(r.settings, finishedAt)
		r.nextRun = next
	} else {
		r.nextRun = time.Time{}
	}
	r.mu.Unlock()

	if cleanErr == nil && notifyFn != nil {
		freed := strings.TrimSpace(res.TotalHuman)
		if freed == "" {
			freed = formatBytesHuman(res.TotalBytes)
		}
		title, msg := formatCleanNotification(settingsCopy.Language, freed)
		notifyFn(title, msg)
	}
}

func safeUserCleanOptions() mole.CleanOptions {
	cats := make([]string, len(safeUserCleanCategories))
	copy(cats, safeUserCleanCategories)
	return mole.CleanOptions{
		Categories: cats,
		DryRun:     false,
		System:     false,
		GameMedia:  false,
		GpuShaders: false,
	}
}

func formatCleanNotification(lang, freed string) (title, message string) {
	if strings.EqualFold(strings.TrimSpace(lang), "en") {
		return "Mole Desktop — Scheduled Clean",
			fmt.Sprintf("Scheduled cleanup finished. Freed %s.", freed)
	}
	return "Mole Desktop — Dọn dẹp tự động",
		fmt.Sprintf("Đã hoàn tất dọn dẹp tự động. Giải phóng %s.", freed)
}

func formatBytesHuman(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), suffixes[exp])
}
