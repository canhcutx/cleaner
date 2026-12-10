package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"mole-desktop/internal/api"
	"mole-desktop/internal/config"
	"mole-desktop/internal/scheduler"
	"mole-desktop/internal/security"
)

func TestParseLaunchFlags(t *testing.T) {
	t.Run("defaults on empty args", func(t *testing.T) {
		got := parseLaunchFlags(nil)
		if got.Tab != "status" || got.Minimized || got.Elevating {
			t.Fatalf("unexpected default flags: %+v", got)
		}
	})

	t.Run("parses tab minimized and elevating", func(t *testing.T) {
		got := parseLaunchFlags([]string{"--tab=clean", "--minimized", "--elevating"})
		if got.Tab != "clean" || !got.Minimized || !got.Elevating {
			t.Fatalf("unexpected parsed flags: %+v", got)
		}
	})

	t.Run("parses space-separated tab and normalizes case", func(t *testing.T) {
		got := parseLaunchFlags([]string{"--tab", "  Optimize  "})
		if got.Tab != "optimize" {
			t.Fatalf("got tab %q, want %q", got.Tab, "optimize")
		}
	})

	t.Run("accepts all known tab slugs", func(t *testing.T) {
		known := []string{
			"status", "clean", "uninstall", "analyze", "optimize",
			"purge", "installer", "whitelist", "history", "whitelist_history", "settings",
		}
		for _, slug := range known {
			got := parseLaunchFlags([]string{"--tab=" + slug})
			if got.Tab != slug {
				t.Fatalf("slug %q -> got %q", slug, got.Tab)
			}
		}
	})

	t.Run("unknown or unsafe tab falls back to status", func(t *testing.T) {
		for _, raw := range []string{"unknown", "../secrets", "clean?x=1", ""} {
			got := parseLaunchFlags([]string{"--tab=" + raw})
			if got.Tab != "status" {
				t.Fatalf("tab %q -> got %q, want status", raw, got.Tab)
			}
		}
	})
}

func TestSingleInstanceMutexAcquisitionAndRelease(t *testing.T) {
	mutexName := fmt.Sprintf(`Local\MoleDesktop_Test_%d`, time.Now().UnixNano())

	first, acquired, err := acquireSingleInstance(mutexName, 0)
	if err != nil {
		t.Fatalf("first acquire error: %v", err)
	}
	if !acquired || first == nil {
		t.Fatalf("expected first acquire to succeed, got acquired=%v guard=%v", acquired, first)
	}
	defer first.Release()

	second, acquired2, err := acquireSingleInstance(mutexName, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("second acquire error: %v", err)
	}
	if acquired2 || second != nil {
		if second != nil {
			second.Release()
		}
		t.Fatalf("expected second acquire to fail while first holds mutex")
	}

	first.Release()
	// Idempotent second Release call must be safe.
	first.Release()

	third, acquired3, err := acquireSingleInstance(mutexName, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("third acquire after Release error: %v", err)
	}
	if !acquired3 || third == nil {
		t.Fatalf("expected acquire to succeed after first released mutex")
	}
	defer third.Release()

	// Verify Reacquire succeeds after releasing, and fails while another holds the mutex.
	reacqBlocked, err := first.Reacquire()
	if err != nil {
		t.Fatalf("Reacquire while third holds mutex error: %v", err)
	}
	if reacqBlocked {
		t.Fatalf("expected Reacquire to return false while third holds mutex")
	}

	third.Release()
	reacqOK, err := first.Reacquire()
	if err != nil {
		t.Fatalf("Reacquire after third released mutex error: %v", err)
	}
	if !reacqOK {
		t.Fatalf("expected Reacquire to succeed after third released mutex")
	}
}

func TestClosePolicyAdminAlwaysExits(t *testing.T) {
	cases := []struct {
		name            string
		isAdmin         bool
		minimizeSetting bool
		trayAvailable   bool
		want            bool
	}{
		{name: "admin with minimize enabled always exits", isAdmin: true, minimizeSetting: true, trayAvailable: true, want: false},
		{name: "admin with minimize disabled exits", isAdmin: true, minimizeSetting: false, trayAvailable: true, want: false},
		{name: "user with minimize enabled and tray hides to tray", isAdmin: false, minimizeSetting: true, trayAvailable: true, want: true},
		{name: "user with minimize disabled exits", isAdmin: false, minimizeSetting: false, trayAvailable: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldMinimizeOnClose(tc.isAdmin, tc.minimizeSetting, tc.trayAvailable); got != tc.want {
				t.Fatalf("shouldMinimizeOnClose(%v, %v, %v) = %v, want %v", tc.isAdmin, tc.minimizeSetting, tc.trayAvailable, got, tc.want)
			}
		})
	}
}

func TestClosePolicyTrayUnavailableAlwaysExits(t *testing.T) {
	cases := []struct {
		name            string
		isAdmin         bool
		minimizeSetting bool
	}{
		{name: "user with minimize enabled but tray unavailable exits", isAdmin: false, minimizeSetting: true},
		{name: "user with minimize disabled and tray unavailable exits", isAdmin: false, minimizeSetting: false},
		{name: "admin with minimize enabled and tray unavailable exits", isAdmin: true, minimizeSetting: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldMinimizeOnClose(tc.isAdmin, tc.minimizeSetting, false); got {
				t.Fatalf("expected false when trayAvailable=false for (%v, %v)", tc.isAdmin, tc.minimizeSetting)
			}
		})
	}
}

func TestSystemTrayIsAddedState(t *testing.T) {
	var nilTray *SystemTray
	if nilTray.IsAdded() {
		t.Fatalf("nil SystemTray must report IsAdded() == false")
	}

	tray := &SystemTray{}
	if tray.IsAdded() {
		t.Fatalf("unadded SystemTray must report IsAdded() == false")
	}

	tray.added = true
	if !tray.IsAdded() {
		t.Fatalf("added non-removed SystemTray must report IsAdded() == true")
	}

	tray.Remove()
	if tray.IsAdded() {
		t.Fatalf("removed SystemTray must report IsAdded() == false")
	}
}

func TestShouldAutoElevateOnColdLaunch(t *testing.T) {
	enabled := config.DefaultSettings()
	enabled.AutoElevateOnManualLaunch = true
	disabled := config.DefaultSettings()
	disabled.AutoElevateOnManualLaunch = false

	if !shouldAutoElevate(false, LaunchFlags{Tab: "status"}, enabled, true) {
		t.Fatalf("expected manual cold launch in User Mode with setting enabled to auto-elevate")
	}
	if shouldAutoElevate(false, LaunchFlags{Tab: "status", Minimized: true}, enabled, true) {
		t.Fatalf("never auto-elevate on --minimized startup")
	}
	if shouldAutoElevate(false, LaunchFlags{Tab: "status", Elevating: true}, enabled, true) {
		t.Fatalf("never auto-elevate when already --elevating")
	}
	if shouldAutoElevate(true, LaunchFlags{Tab: "status"}, enabled, true) {
		t.Fatalf("never auto-elevate when already Admin")
	}
	if shouldAutoElevate(false, LaunchFlags{Tab: "status"}, enabled, false) {
		t.Fatalf("never auto-elevate when another instance holds mutex")
	}
	if shouldAutoElevate(false, LaunchFlags{Tab: "status"}, disabled, true) {
		t.Fatalf("never auto-elevate when setting is disabled")
	}
}

func TestFormatIntegrityFailureMessage(t *testing.T) {
	report := security.IntegrityReport{
		OK:         false,
		Missing:    []string{"bin/analyze.exe"},
		Mismatched: []string{"engine/clean.ps1"},
	}
	msg := formatIntegrityFailureMessage(report, nil)
	for _, want := range []string{"SHA-256", "bin/analyze.exe", "engine/clean.ps1"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("expected %q in integrity message: %s", want, msg)
		}
	}
}

func TestFormatTrayLabels(t *testing.T) {
	openVI, quickVI, schedOffVI, exitVI := formatTrayLabels("vi", scheduler.ScheduleStatus{Enabled: false})
	if openVI != "Mở Mole Desktop" || quickVI != "Quét dọn nhanh (Xem trước)" || exitVI != "Thoát hoàn toàn" {
		t.Fatalf("unexpected VI tray labels: %q, %q, %q", openVI, quickVI, exitVI)
	}
	if !strings.Contains(schedOffVI, "Lịch tự động") {
		t.Fatalf("unexpected VI disabled schedule label: %q", schedOffVI)
	}

	_, _, schedPausedVI, _ := formatTrayLabels("vi", scheduler.ScheduleStatus{Enabled: true, Paused: true})
	if !strings.Contains(schedPausedVI, "tạm dừng") {
		t.Fatalf("expected paused VI label, got %q", schedPausedVI)
	}

	nextTime := time.Now().Add(2 * time.Hour).Format(time.RFC3339)
	_, _, schedActiveVI, _ := formatTrayLabels("vi", scheduler.ScheduleStatus{Enabled: true, Paused: false, NextRun: nextTime})
	if !strings.Contains(schedActiveVI, "Tạm dừng") {
		t.Fatalf("expected active VI label with pause action, got %q", schedActiveVI)
	}

	openEN, quickEN, schedPausedEN, exitEN := formatTrayLabels("en", scheduler.ScheduleStatus{Enabled: true, Paused: true})
	if openEN != "Open Mole Desktop" || quickEN != "Quick Clean (Preview)" || exitEN != "Exit Mole Desktop" {
		t.Fatalf("unexpected EN tray labels: %q, %q, %q", openEN, quickEN, exitEN)
	}
	if !strings.Contains(schedPausedEN, "Paused") {
		t.Fatalf("expected paused EN label, got %q", schedPausedEN)
	}
}

func TestNotifyIconDataABISize(t *testing.T) {
	if runtime.GOARCH == "amd64" {
		if got := unsafe.Sizeof(notifyIconDataW{}); got != 976 {
			t.Fatalf("notifyIconDataW size on amd64 = %d, want 976", got)
		}
	}
}

func TestHandleRelaunchAdminConcurrencyAndReacquire(t *testing.T) {
	t.Run("concurrent and rapid calls rejected while elevating and during quit window", func(t *testing.T) {
		mutexName := fmt.Sprintf(`Local\MoleDesktop_RelaunchTest_Conc_%d`, time.Now().UnixNano())
		guard, acquired, err := acquireSingleInstance(mutexName, 0)
		if err != nil || !acquired {
			t.Fatalf("acquireSingleInstance failed: acquired=%v err=%v", acquired, err)
		}
		defer guard.Release()

		elevateStarted := make(chan struct{})
		releaseElevate := make(chan struct{})
		quitCh := make(chan bool, 4)
		var elevateCalls atomic.Int32

		app := &desktopShell{
			guard:     guard,
			quitDelay: 20 * time.Millisecond,
			elevateFn: func(exePath, tab string) error {
				elevateCalls.Add(1)
				close(elevateStarted)
				<-releaseElevate
				return nil
			},
			quitFn: func(prompt bool) {
				quitCh <- prompt
			},
		}

		firstErrCh := make(chan error, 1)
		go func() {
			firstErrCh <- app.handleRelaunchAdmin("clean")
		}()

		<-elevateStarted

		// Concurrent call while UAC prompt is active must fail fast without calling elevateFn again.
		if err := app.handleRelaunchAdmin("optimize"); !errors.Is(err, api.ErrRelaunchInProgress) {
			close(releaseElevate)
			t.Fatalf("concurrent handleRelaunchAdmin err=%v, want api.ErrRelaunchInProgress", err)
		}

		close(releaseElevate)
		if err := <-firstErrCh; err != nil {
			t.Fatalf("first handleRelaunchAdmin failed: %v", err)
		}
		if !app.elevating.Load() {
			t.Fatal("expected elevating to stay true after successful relaunch during quit window")
		}

		// Rapid second call during the shutdown window must also be rejected.
		if err := app.handleRelaunchAdmin("clean"); !errors.Is(err, api.ErrRelaunchInProgress) {
			t.Fatalf("rapid second handleRelaunchAdmin err=%v, want api.ErrRelaunchInProgress", err)
		}
		if got := elevateCalls.Load(); got != 1 {
			t.Fatalf("elevateFn called %d times, want 1", got)
		}

		select {
		case prompt := <-quitCh:
			if prompt {
				t.Fatal("expected postQuit(false) after admin relaunch")
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for scheduled quit after admin relaunch")
		}
	})

	t.Run("UAC cancel resets elevating and reacquires mutex when free", func(t *testing.T) {
		mutexName := fmt.Sprintf(`Local\MoleDesktop_RelaunchTest_Cancel_%d`, time.Now().UnixNano())
		guard, acquired, err := acquireSingleInstance(mutexName, 0)
		if err != nil || !acquired {
			t.Fatalf("acquireSingleInstance failed: acquired=%v err=%v", acquired, err)
		}
		defer guard.Release()

		var wakeCalled atomic.Bool
		var quitCalled atomic.Bool
		var failNext atomic.Bool
		failNext.Store(true)

		app := &desktopShell{
			guard:     guard,
			quitDelay: 10 * time.Millisecond,
			elevateFn: func(exePath, tab string) error {
				// Mutex must be released while elevateFn runs so child process could take it.
				probe, ok, err := acquireSingleInstance(mutexName, 0)
				if err != nil || !ok {
					t.Fatalf("expected mutex to be released during elevateFn, ok=%v err=%v", ok, err)
				}
				probe.Release()
				if failNext.Load() {
					return windows.ERROR_CANCELLED
				}
				return nil
			},
			wakeOtherFn: func() error {
				wakeCalled.Store(true)
				return nil
			},
			quitFn: func(prompt bool) {
				quitCalled.Store(true)
			},
		}

		if err := app.handleRelaunchAdmin("clean"); !errors.Is(err, windows.ERROR_CANCELLED) {
			t.Fatalf("expected ERROR_CANCELLED, got %v", err)
		}
		if app.elevating.Load() {
			t.Fatal("expected elevating to reset to false after UAC cancel")
		}
		if wakeCalled.Load() || quitCalled.Load() {
			t.Fatalf("unexpected wake=%v quit=%v when mutex was reacquired", wakeCalled.Load(), quitCalled.Load())
		}

		// Verify mutex is actually held again by this instance.
		other, ok, err := acquireSingleInstance(mutexName, 0)
		if err != nil {
			t.Fatalf("probe mutex after reacquire: %v", err)
		}
		if ok {
			other.Release()
			t.Fatal("expected single-instance mutex to be reacquired after UAC cancel")
		}

		// Subsequent retry must succeed now that elevating was reset.
		failNext.Store(false)
		if err := app.handleRelaunchAdmin("optimize"); err != nil {
			t.Fatalf("retry handleRelaunchAdmin after UAC cancel failed: %v", err)
		}
	})

	t.Run("UAC cancel when another instance took mutex wakes other and quits", func(t *testing.T) {
		mutexName := fmt.Sprintf(`Local\MoleDesktop_RelaunchTest_Lost_%d`, time.Now().UnixNano())
		guard, acquired, err := acquireSingleInstance(mutexName, 0)
		if err != nil || !acquired {
			t.Fatalf("acquireSingleInstance failed: acquired=%v err=%v", acquired, err)
		}
		defer guard.Release()

		var competitor *SingleInstanceGuard
		var compMu sync.Mutex
		defer func() {
			compMu.Lock()
			if competitor != nil {
				competitor.Release()
			}
			compMu.Unlock()
		}()

		var wakeCalled atomic.Bool
		quitDone := make(chan struct{})

		app := &desktopShell{
			guard:     guard,
			quitDelay: 15 * time.Millisecond,
			elevateFn: func(exePath, tab string) error {
				other, ok, err := acquireSingleInstance(mutexName, 0)
				if err != nil || !ok {
					t.Fatalf("competitor failed to acquire mutex while UAC open: ok=%v err=%v", ok, err)
				}
				compMu.Lock()
				competitor = other
				compMu.Unlock()
				return windows.ERROR_CANCELLED
			},
			wakeOtherFn: func() error {
				wakeCalled.Store(true)
				return nil
			},
			quitFn: func(prompt bool) {
				close(quitDone)
			},
		}

		if err := app.handleRelaunchAdmin("clean"); !errors.Is(err, windows.ERROR_CANCELLED) {
			t.Fatalf("expected ERROR_CANCELLED, got %v", err)
		}
		if !wakeCalled.Load() {
			t.Fatal("expected wakeOtherFn to be called when mutex reacquire fails")
		}
		select {
		case <-quitDone:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for clean quit when mutex reacquire failed")
		}
	})
}
