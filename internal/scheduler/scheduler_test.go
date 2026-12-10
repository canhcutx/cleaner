package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/telemetry"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestComputeNextRunDailyAndWeekly(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)

	t.Run("disabled returns zero", func(t *testing.T) {
		s := config.DefaultSettings()
		s.ScheduleEnabled = false
		now := time.Date(2026, 5, 1, 9, 0, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, now)
		if !next.IsZero() || catchUp {
			t.Fatalf("got (%v, %v), want (zero, false)", next, catchUp)
		}
	})

	t.Run("daily before target time", func(t *testing.T) {
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "daily",
			ScheduleTime:      "10:30",
		}
		now := time.Date(2026, 5, 1, 8, 15, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, now)
		want := time.Date(2026, 5, 1, 10, 30, 0, 0, loc)
		if catchUp || !next.Equal(want) {
			t.Fatalf("got (%v, %v), want (%v, false)", next, catchUp, want)
		}
	})

	t.Run("daily after target time with matching last run", func(t *testing.T) {
		todaySlot := time.Date(2026, 5, 1, 10, 30, 0, 0, loc)
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "daily",
			ScheduleTime:      "10:30",
			LastScheduledRun:  todaySlot.Format(time.RFC3339),
		}
		now := time.Date(2026, 5, 1, 14, 0, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, now)
		want := time.Date(2026, 5, 2, 10, 30, 0, 0, loc)
		if catchUp || !next.Equal(want) {
			t.Fatalf("got (%v, %v), want (%v, false)", next, catchUp, want)
		}
	})

	t.Run("daily at exact target time with matching last run avoids spin", func(t *testing.T) {
		now := time.Date(2026, 5, 1, 10, 30, 0, 0, loc)
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "daily",
			ScheduleTime:      "10:30",
			LastScheduledRun:  now.Format(time.RFC3339),
		}
		next, catchUp := ComputeNextRun(s, now)
		want := time.Date(2026, 5, 2, 10, 30, 0, 0, loc)
		if catchUp || !next.Equal(want) {
			t.Fatalf("got (%v, %v), want (%v, false)", next, catchUp, want)
		}
	})

	t.Run("weekly earlier weekday in week", func(t *testing.T) {
		// 2026-05-01 is Friday (5). Target Sunday (0) at 10:00 -> 2026-05-03 10:00.
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "weekly",
			ScheduleWeekday:   int(time.Sunday),
			ScheduleTime:      "10:00",
		}
		now := time.Date(2026, 5, 1, 9, 0, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, now)
		want := time.Date(2026, 5, 3, 10, 0, 0, 0, loc)
		if catchUp || !next.Equal(want) {
			t.Fatalf("got (%v, %v), want (%v, false)", next, catchUp, want)
		}
	})

	t.Run("weekly same weekday before and after target time", func(t *testing.T) {
		// 2026-05-03 is Sunday (0).
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "weekly",
			ScheduleWeekday:   int(time.Sunday),
			ScheduleTime:      "10:00",
		}
		before := time.Date(2026, 5, 3, 9, 59, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, before)
		wantToday := time.Date(2026, 5, 3, 10, 0, 0, 0, loc)
		if catchUp || !next.Equal(wantToday) {
			t.Fatalf("before: got (%v, %v), want (%v, false)", next, catchUp, wantToday)
		}

		s.LastScheduledRun = wantToday.Format(time.RFC3339)
		after := time.Date(2026, 5, 3, 10, 5, 0, 0, loc)
		next, catchUp = ComputeNextRun(s, after)
		wantNextWeek := time.Date(2026, 5, 10, 10, 0, 0, 0, loc)
		if catchUp || !next.Equal(wantNextWeek) {
			t.Fatalf("after: got (%v, %v), want (%v, false)", next, catchUp, wantNextWeek)
		}
	})

	t.Run("invalid time and weekday fall back safely", func(t *testing.T) {
		s := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "weekly",
			ScheduleWeekday:   99,
			ScheduleTime:      "99:99",
		}
		// 2026-05-01 is Friday -> falls back to Sunday 2026-05-03 10:00.
		now := time.Date(2026, 5, 1, 9, 0, 0, 0, loc)
		next, catchUp := ComputeNextRun(s, now)
		want := time.Date(2026, 5, 3, 10, 0, 0, 0, loc)
		if catchUp || !next.Equal(want) {
			t.Fatalf("got (%v, %v), want (%v, false)", next, catchUp, want)
		}
	})
}

func TestComputeNextRunMissedWindowTriggersCatchUpOnce(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	now := time.Date(2026, 5, 10, 14, 20, 0, 0, loc)

	// LastScheduledRun was 2 days ago on a daily schedule -> dueCatchUp == true (+5m startup grace).
	twoDaysAgo := time.Date(2026, 5, 8, 10, 0, 0, 0, loc)
	s := config.DesktopSettings{
		ScheduleEnabled:   true,
		ScheduleFrequency: "daily",
		ScheduleTime:      "10:00",
		LastScheduledRun:  twoDaysAgo.Format(time.RFC3339),
	}

	next, catchUp := ComputeNextRun(s, now)
	wantGrace := now.Add(5 * time.Minute)
	if !catchUp || !next.Equal(wantGrace) {
		t.Fatalf("missed daily: got (%v, %v), want (%v, true)", next, catchUp, wantGrace)
	}

	// Once catch-up finishes at now+5m and LastScheduledRun is recorded, next run is tomorrow 10:00 (not another catch-up).
	afterCatchUp := wantGrace
	s.LastScheduledRun = afterCatchUp.UTC().Format(time.RFC3339)
	next, catchUp = ComputeNextRun(s, afterCatchUp)
	wantTomorrow := time.Date(2026, 5, 11, 10, 0, 0, 0, loc)
	if catchUp || !next.Equal(wantTomorrow) {
		t.Fatalf("after catch-up: got (%v, %v), want (%v, false)", next, catchUp, wantTomorrow)
	}

	// Missed weekly window (10 days ago on Sunday 10:00) also triggers catch-up once.
	sWeekly := config.DesktopSettings{
		ScheduleEnabled:   true,
		ScheduleFrequency: "weekly",
		ScheduleWeekday:   int(time.Sunday),
		ScheduleTime:      "10:00",
		LastScheduledRun:  time.Date(2026, 4, 30, 10, 0, 0, 0, loc).Format(time.RFC3339),
	}
	next, catchUp = ComputeNextRun(sWeekly, now)
	if !catchUp || !next.Equal(wantGrace) {
		t.Fatalf("missed weekly: got (%v, %v), want (%v, true)", next, catchUp, wantGrace)
	}
}

func TestRunnerDefersWhenMutatingJobActive(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	startTime := time.Date(2026, 5, 1, 9, 59, 0, 0, loc)
	clock := newFakeClock(startTime)

	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:      tmp,
		DesktopJSON:    filepath.Join(tmp, "desktop.json"),
		TelemetryJSONL: filepath.Join(tmp, "telemetry.jsonl"),
	}
	settings := config.DesktopSettings{
		Language:          "en",
		ScheduleEnabled:   true,
		ScheduleFrequency: "daily",
		ScheduleTime:      "10:00",
		LastScheduledRun:  time.Date(2026, 4, 30, 10, 0, 0, 0, loc).Format(time.RFC3339),
	}

	jobMgr := jobs.NewManager(nil)
	defer jobMgr.Shutdown()

	// Hold the mutating lock with an active job.
	blockJob := make(chan struct{})
	jobStarted := make(chan struct{})
	if _, err := jobMgr.Start("optimize", jobs.KindMutating, func(ctx context.Context, cancelFile string, emit func(jobs.Event)) (any, error) {
		close(jobStarted)
		<-blockJob
		return nil, nil
	}); err != nil {
		t.Fatalf("start blocking mutating job: %v", err)
	}
	<-jobStarted

	var cleanCalls atomic.Int32
	cleanDone := make(chan struct{}, 1)

	runner := NewRunner(Deps{
		Paths:        paths,
		Settings:     settings,
		IsAdmin:      false,
		Jobs:         jobMgr,
		NowFn:        clock.Now,
		PollInterval: 5 * time.Millisecond,
		CleanFn: func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
			cleanCalls.Add(1)
			select {
			case cleanDone <- struct{}{}:
			default:
			}
			return mole.CleanResult{TotalBytes: 1024, TotalHuman: "1 KB"}, nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Start(ctx)

	// Advance clock to 10:00:05 while mutating job is active -> must defer by 10m!
	fireTime := time.Date(2026, 5, 1, 10, 0, 5, 0, loc)
	clock.Advance(fireTime.Sub(startTime))

	wantDeferred := fireTime.Add(10 * time.Minute).Format(time.RFC3339)
	deadline := time.Now().Add(2 * time.Second)
	deferred := false
	for time.Now().Before(deadline) {
		if runner.Status().NextRun == wantDeferred {
			deferred = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !deferred {
		t.Fatalf("expected NextRun deferred to %q, got %q", wantDeferred, runner.Status().NextRun)
	}
	if cleanCalls.Load() != 0 {
		t.Fatalf("expected 0 clean calls while mutating job active, got %d", cleanCalls.Load())
	}

	// Release blocking mutating job, then advance clock past the 10m deferral window.
	close(blockJob)
	waitUntil(t, 2*time.Second, func() bool {
		return jobMgr.ActiveMutating() == nil
	}, "blocking mutating job to finish")

	clock.Advance(10*time.Minute + time.Second)

	select {
	case <-cleanDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for deferred scheduled clean to execute")
	}
	if cleanCalls.Load() != 1 {
		t.Fatalf("cleanCalls = %d, want 1", cleanCalls.Load())
	}
}

func TestRunnerOnlyExecutesSafeUserClean(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	base := time.Date(2026, 5, 2, 10, 0, 0, 0, loc)

	t.Run("never runs when isAdmin is true", func(t *testing.T) {
		clock := newFakeClock(base.Add(10 * time.Minute))
		tmp := t.TempDir()
		paths := config.Paths{
			ConfigDir:      tmp,
			DesktopJSON:    filepath.Join(tmp, "desktop.json"),
			TelemetryJSONL: filepath.Join(tmp, "telemetry.jsonl"),
		}
		settings := config.DesktopSettings{
			ScheduleEnabled:   true,
			ScheduleFrequency: "daily",
			ScheduleTime:      "10:00",
			LastScheduledRun:  base.Add(-48 * time.Hour).Format(time.RFC3339),
		}

		var calls atomic.Int32
		runner := NewRunner(Deps{
			Paths:        paths,
			Settings:     settings,
			IsAdmin:      true,
			Jobs:         jobs.NewManager(nil),
			NowFn:        clock.Now,
			PollInterval: 5 * time.Millisecond,
			CleanFn: func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
				calls.Add(1)
				return mole.CleanResult{}, nil
			},
		})

		st := runner.Status()
		if st.Enabled || st.NextRun != "" {
			t.Fatalf("admin mode status should be disabled with empty NextRun, got %+v", st)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		runner.Start(ctx)

		if calls.Load() != 0 {
			t.Fatalf("admin mode executed %d scheduled cleans, want 0", calls.Load())
		}
	})

	t.Run("user mode executes safe categories only, saves settings, records telemetry, and notifies", func(t *testing.T) {
		// Start with missed daily run -> catch-up scheduled at +5m startup grace.
		start := base
		clock := newFakeClock(start)
		tmp := t.TempDir()
		paths := config.Paths{
			ConfigDir:      tmp,
			DesktopJSON:    filepath.Join(tmp, "desktop.json"),
			TelemetryJSONL: filepath.Join(tmp, "telemetry.jsonl"),
		}
		settings := config.DesktopSettings{
			Language:              "vi",
			ScheduleEnabled:       true,
			ScheduleFrequency:     "daily",
			ScheduleTime:          "09:00",
			LastScheduledRun:      base.Add(-48 * time.Hour).Format(time.RFC3339),
			LocalTelemetryEnabled: true,
			WebhookEnabled:        false,
		}
		tracker := telemetry.NewTracker(paths, settings)
		jobMgr := jobs.NewManager(nil)
		defer jobMgr.Shutdown()

		var (
			mu          sync.Mutex
			gotOpts     mole.CleanOptions
			gotTitle    string
			gotMessage  string
			savedCount  int
			notifyCount int
		)
		notified := make(chan struct{}, 1)

		runner := NewRunner(Deps{
			Paths:        paths,
			Settings:     settings,
			IsAdmin:      false,
			Jobs:         jobMgr,
			Telemetry:    tracker,
			NowFn:        clock.Now,
			PollInterval: 5 * time.Millisecond,
			SaveSettings: func(path string, s config.DesktopSettings) error {
				mu.Lock()
				savedCount++
				mu.Unlock()
				return config.SaveSettings(path, s)
			},
			OnNotify: func(title, message string) {
				mu.Lock()
				notifyCount++
				gotTitle = title
				gotMessage = message
				mu.Unlock()
				select {
				case notified <- struct{}{}:
				default:
				}
			},
			CleanFn: func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
				mu.Lock()
				gotOpts = opts
				mu.Unlock()
				return mole.CleanResult{
					TotalItems: 42,
					TotalBytes: 256 * 1024 * 1024,
					TotalHuman: "256 MB",
				}, nil
			},
		})

		// Verify startup grace scheduled at +5m and does NOT slide forward before firing.
		wantCatchUp := start.Add(5 * time.Minute).Format(time.RFC3339)
		if got := runner.Status().NextRun; got != wantCatchUp {
			t.Fatalf("initial catch-up NextRun = %q, want %q", got, wantCatchUp)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go runner.Start(ctx)

		// Advance only +2m: must NOT run yet and must NOT slide NextRun forward.
		clock.Advance(2 * time.Minute)
		time.Sleep(25 * time.Millisecond)
		if got := runner.Status().NextRun; got != wantCatchUp {
			t.Fatalf("NextRun slid while waiting for startup grace: got %q, want %q", got, wantCatchUp)
		}

		// Advance +3m more (total +5m): catch-up fires!
		clock.Advance(3 * time.Minute)
		select {
		case <-notified:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for scheduled clean notification")
		}

		mu.Lock()
		optsCopy := gotOpts
		titleCopy := gotTitle
		msgCopy := gotMessage
		saves := savedCount
		notifies := notifyCount
		mu.Unlock()

		if optsCopy.DryRun || optsCopy.System || optsCopy.GameMedia || optsCopy.GpuShaders {
			t.Fatalf("unsafe CleanOptions used in scheduled clean: %+v", optsCopy)
		}
		wantCats := []string{"user", "browsers", "apps_cache", "dev", "apps"}
		if !reflect.DeepEqual(optsCopy.Categories, wantCats) {
			t.Fatalf("Categories = %v, want %v", optsCopy.Categories, wantCats)
		}
		if saves != 1 || notifies != 1 {
			t.Fatalf("saves=%d, notifies=%d, want 1 each", saves, notifies)
		}
		if !strings.Contains(msgCopy, "256 MB") || strings.TrimSpace(titleCopy) == "" {
			t.Fatalf("unexpected notification (%q, %q)", titleCopy, msgCopy)
		}

		// Verify desktop.json persisted updated LastScheduledRun.
		rawSettings, err := os.ReadFile(paths.DesktopJSON)
		if err != nil {
			t.Fatalf("read persisted desktop.json: %v", err)
		}
		var persisted config.DesktopSettings
		if err := json.Unmarshal(rawSettings, &persisted); err != nil {
			t.Fatalf("decode desktop.json: %v", err)
		}
		wantLast := start.Add(5 * time.Minute).UTC().Format(time.RFC3339)
		if persisted.LastScheduledRun != wantLast {
			t.Fatalf("persisted LastScheduledRun = %q, want %q", persisted.LastScheduledRun, wantLast)
		}
		if runner.Status().LastRun != wantLast {
			t.Fatalf("Status().LastRun = %q, want %q", runner.Status().LastRun, wantLast)
		}

		// Verify telemetry recorded scheduled_clean.
		sum := tracker.Summary()
		if sum.EventTypeCounts["scheduled_clean"] != 1 || sum.TotalBytesFreed != 256*1024*1024 {
			t.Fatalf("unexpected telemetry summary: %+v", sum)
		}
	})
}

func TestRunnerPauseAndReload(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	now := time.Date(2026, 5, 1, 9, 59, 0, 0, loc)
	clock := newFakeClock(now)

	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:   tmp,
		DesktopJSON: filepath.Join(tmp, "desktop.json"),
	}
	settings := config.DesktopSettings{
		ScheduleEnabled:   true,
		ScheduleFrequency: "daily",
		ScheduleTime:      "10:00",
		LastScheduledRun:  time.Date(2026, 4, 30, 10, 0, 0, 0, loc).Format(time.RFC3339),
	}

	var calls atomic.Int32
	ran := make(chan struct{}, 2)
	jobMgr := jobs.NewManager(nil)
	defer jobMgr.Shutdown()

	runner := NewRunner(Deps{
		Paths:        paths,
		Settings:     settings,
		IsAdmin:      false,
		Jobs:         jobMgr,
		NowFn:        clock.Now,
		PollInterval: 5 * time.Millisecond,
		CleanFn: func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
			calls.Add(1)
			ran <- struct{}{}
			return mole.CleanResult{TotalBytes: 2048}, nil
		},
	})

	runner.SetPaused(true)
	if !runner.Status().Paused {
		t.Fatal("expected Status().Paused == true")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Start(ctx)

	// Advance past 10:00 while paused -> must NOT run.
	clock.Advance(2 * time.Minute)
	time.Sleep(30 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("paused runner executed %d cleans, want 0", calls.Load())
	}

	// Reload disabling schedule -> NextRun becomes empty even if unpaused.
	disabled := settings
	disabled.ScheduleEnabled = false
	runner.Reload(disabled)
	if runner.Status().Enabled || runner.Status().NextRun != "" {
		t.Fatalf("expected disabled status after Reload, got %+v", runner.Status())
	}

	// Unpause and re-enable for 10:05 -> runs at 10:05 (last run matches yesterday 10:05 so not overdue).
	runner.SetPaused(false)
	enabled := settings
	enabled.ScheduleTime = "10:05"
	enabled.LastScheduledRun = time.Date(2026, 4, 30, 10, 5, 0, 0, loc).Format(time.RFC3339)
	runner.Reload(enabled)

	clock.Advance(4 * time.Minute) // 10:05:00
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reloaded schedule to run")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

type memStartupStore struct {
	mu   sync.Mutex
	keys map[string]map[string]string
}

func newMemStartupStore() *memStartupStore {
	return &memStartupStore{
		keys: make(map[string]map[string]string),
	}
}

func (s *memStartupStore) OpenKey(path string, access uint32) (startupKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vals, ok := s.keys[path]
	if !ok {
		return nil, registry.ErrNotExist
	}
	return &memStartupKey{store: s, path: path, vals: vals}, nil
}

func (s *memStartupStore) CreateKey(path string, access uint32) (startupKey, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vals, ok := s.keys[path]
	if !ok {
		vals = make(map[string]string)
		s.keys[path] = vals
		return &memStartupKey{store: s, path: path, vals: vals}, false, nil
	}
	return &memStartupKey{store: s, path: path, vals: vals}, true, nil
}

type memStartupKey struct {
	store *memStartupStore
	path  string
	vals  map[string]string
}

func (k *memStartupKey) GetStringValue(name string) (string, uint32, error) {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	val, ok := k.vals[name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	return val, registry.SZ, nil
}

func (k *memStartupKey) SetStringValue(name, value string) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	k.vals[name] = value
	return nil
}

func (k *memStartupKey) DeleteValue(name string) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	if _, ok := k.vals[name]; !ok {
		return registry.ErrNotExist
	}
	delete(k.vals, name)
	return nil
}

func (k *memStartupKey) Close() error { return nil }

func TestStartupWindowsRegistry(t *testing.T) {
	store := newMemStartupStore()

	enabled, err := getStartWithWindows(store, runRegistryKeyPath, startupValueName)
	if err != nil {
		t.Fatalf("initial getStartWithWindows error: %v", err)
	}
	if enabled {
		t.Fatal("expected initial startup status to be false")
	}

	exePath := `C:\Users\Nguyễn Văn A\AppData\Local\Programs\MoleDesktop\MoleDesktop.exe`
	if err := setStartWithWindows(store, runRegistryKeyPath, startupValueName, true, exePath); err != nil {
		t.Fatalf("setStartWithWindows(true) error: %v", err)
	}

	enabled, err = getStartWithWindows(store, runRegistryKeyPath, startupValueName)
	if err != nil {
		t.Fatalf("getStartWithWindows after enable error: %v", err)
	}
	if !enabled {
		t.Fatal("expected startup status to be true after enable")
	}

	k, err := store.OpenKey(runRegistryKeyPath, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("open startup key: %v", err)
	}
	rawVal, _, err := k.GetStringValue(startupValueName)
	_ = k.Close()
	if err != nil {
		t.Fatalf("read startup value: %v", err)
	}
	wantVal := `"` + exePath + `" --minimized`
	if rawVal != wantVal {
		t.Fatalf("registry value = %q, want %q", rawVal, wantVal)
	}

	// Empty exePath falls back to os.Executable().
	if err := setStartWithWindows(store, runRegistryKeyPath, startupValueName, true, ""); err != nil {
		t.Fatalf("setStartWithWindows(true, empty) error: %v", err)
	}
	fallbackVal, _, err := k.GetStringValue(startupValueName)
	if err != nil {
		t.Fatalf("read fallback startup value: %v", err)
	}
	selfExe, err := os.Executable()
	if err == nil && selfExe != "" {
		wantFallback := `"` + filepath.Clean(selfExe) + `" --minimized`
		if fallbackVal != wantFallback {
			t.Fatalf("fallback registry value = %q, want %q", fallbackVal, wantFallback)
		}
	}

	if err := setStartWithWindows(store, runRegistryKeyPath, startupValueName, false, ""); err != nil {
		t.Fatalf("setStartWithWindows(false) error: %v", err)
	}
	// Disabling twice must stay idempotent.
	if err := setStartWithWindows(store, runRegistryKeyPath, startupValueName, false, ""); err != nil {
		t.Fatalf("idempotent setStartWithWindows(false) error: %v", err)
	}

	enabled, err = getStartWithWindows(store, runRegistryKeyPath, startupValueName)
	if err != nil {
		t.Fatalf("getStartWithWindows after disable error: %v", err)
	}
	if enabled {
		t.Fatal("expected startup status to be false after disable")
	}
}

func TestRunnerErrorDefersAndRecordsTelemetry(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, loc)
	clock := newFakeClock(now)

	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:      tmp,
		DesktopJSON:    filepath.Join(tmp, "desktop.json"),
		TelemetryJSONL: filepath.Join(tmp, "telemetry.jsonl"),
	}
	settings := config.DesktopSettings{
		Language:              "en",
		ScheduleEnabled:       true,
		ScheduleFrequency:     "daily",
		ScheduleTime:          "10:00",
		LocalTelemetryEnabled: true,
	}
	tracker := telemetry.NewTracker(paths, settings)
	jobMgr := jobs.NewManager(nil)
	defer jobMgr.Shutdown()

	var cleanCalls atomic.Int32
	failed := make(chan struct{}, 1)
	runner := NewRunner(Deps{
		Paths:        paths,
		Settings:     settings,
		IsAdmin:      false,
		Jobs:         jobMgr,
		Telemetry:    tracker,
		NowFn:        clock.Now,
		PollInterval: 5 * time.Millisecond,
		CleanFn: func(ctx context.Context, opts mole.CleanOptions, cancelFile string, emit func(jobs.Event)) (mole.CleanResult, error) {
			cleanCalls.Add(1)
			select {
			case failed <- struct{}{}:
			default:
			}
			return mole.CleanResult{}, errors.New("clean failed on temp")
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Start(ctx)

	// Schedule is daily 10:00 and now is 10:00 -> ComputeNextRun picks next day unless missed.
	// Advance to tomorrow 10:00 to trigger the run.
	clock.Advance(24 * time.Hour)
	select {
	case <-failed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled clean failure")
	}

	// Wait for outcome handling and verify 10m deferral instead of tight retry loop.
	wantDeferred := clock.Now().Add(10 * time.Minute).Format(time.RFC3339)
	waitUntil(t, 2*time.Second, func() bool {
		return runner.Status().NextRun == wantDeferred
	}, "error deferral NextRun")

	if cleanCalls.Load() != 1 {
		t.Fatalf("cleanCalls = %d, want 1", cleanCalls.Load())
	}
	sum := tracker.Summary()
	if sum.ErrorCount != 1 || sum.EventTypeCounts["scheduled_clean"] != 1 {
		t.Fatalf("unexpected telemetry summary after failure: %+v", sum)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}
