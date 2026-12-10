package main

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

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
