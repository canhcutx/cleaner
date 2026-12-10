package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestResolvePathsAndBuildInfo(t *testing.T) {
	fakeHome := filepath.Join(t.TempDir(), "Users", "Nguyễn Văn A")
	t.Setenv("USERPROFILE", fakeHome)

	appRoot := filepath.Join(t.TempDir(), "MoleDesktop")
	paths := ResolvePaths(appRoot)

	wantConfigDir := filepath.Join(fakeHome, ".config", "mole")
	if paths.ConfigDir != wantConfigDir {
		t.Fatalf("ConfigDir = %q, want %q", paths.ConfigDir, wantConfigDir)
	}
	if paths.DesktopJSON != filepath.Join(wantConfigDir, "desktop.json") {
		t.Fatalf("DesktopJSON = %q", paths.DesktopJSON)
	}
	if paths.WhitelistTxt != filepath.Join(wantConfigDir, "whitelist.txt") {
		t.Fatalf("WhitelistTxt = %q", paths.WhitelistTxt)
	}
	if paths.PurgePathsTxt != filepath.Join(wantConfigDir, "purge_paths.txt") {
		t.Fatalf("PurgePathsTxt = %q", paths.PurgePathsTxt)
	}
	if paths.OperationsLog != filepath.Join(wantConfigDir, "operations.log") {
		t.Fatalf("OperationsLog = %q", paths.OperationsLog)
	}
	if paths.CleanListTxt != filepath.Join(wantConfigDir, "clean-list.txt") {
		t.Fatalf("CleanListTxt = %q", paths.CleanListTxt)
	}
	if paths.TelemetryJSONL != filepath.Join(wantConfigDir, "telemetry.jsonl") {
		t.Fatalf("TelemetryJSONL = %q", paths.TelemetryJSONL)
	}
	if paths.AppRoot != appRoot {
		t.Fatalf("AppRoot = %q, want %q", paths.AppRoot, appRoot)
	}
	if paths.BinDir != filepath.Join(appRoot, "bin") {
		t.Fatalf("BinDir = %q", paths.BinDir)
	}
	if paths.EngineDir != filepath.Join(appRoot, "engine") {
		t.Fatalf("EngineDir = %q", paths.EngineDir)
	}
	if paths.BridgeDir != filepath.Join(appRoot, "engine", "bridge") {
		t.Fatalf("BridgeDir = %q", paths.BridgeDir)
	}
	if paths.InstalledMarker != filepath.Join(appRoot, ".installed") {
		t.Fatalf("InstalledMarker = %q", paths.InstalledMarker)
	}

	bi := GetBuildInfo()
	if bi.Version != "1.0.0-dev" {
		t.Fatalf("BuildInfo.Version = %q, want %q", bi.Version, "1.0.0-dev")
	}
	if bi.GitHubRepo != "" || bi.DefaultWebhookURL != "" {
		t.Fatalf("unexpected default BuildInfo: %+v", bi)
	}
}

func TestDefaultSettingsSafetyDefaults(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "nonexistent", "desktop.json")
	s, err := LoadSettings(missingPath)
	if err != nil {
		t.Fatalf("LoadSettings on missing file failed: %v", err)
	}

	if s.Language != "vi" {
		t.Errorf("Language = %q, want %q", s.Language, "vi")
	}
	if s.Theme != "dark" {
		t.Errorf("Theme = %q, want %q", s.Theme, "dark")
	}
	if !s.MinimizeToTray {
		t.Errorf("MinimizeToTray = false, want true")
	}
	if s.AutoElevateOnManualLaunch {
		t.Errorf("AutoElevateOnManualLaunch = true, want false")
	}
	if s.ScheduleEnabled {
		t.Errorf("ScheduleEnabled = true, want false")
	}
	if !s.LocalTelemetryEnabled {
		t.Errorf("LocalTelemetryEnabled = false, want true")
	}
	if s.WebhookEnabled {
		t.Errorf("WebhookEnabled = true, want false")
	}
}

func TestSettingsRoundTripAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "desktop.json")

	want := DesktopSettings{
		Language:                  "en",
		Theme:                     "light",
		MinimizeToTray:            false,
		StartWithWindows:          true,
		AutoElevateOnManualLaunch: true,
		AutoCheckUpdates:          false,
		ScheduleEnabled:           true,
		ScheduleFrequency:         "daily",
		ScheduleWeekday:           3,
		ScheduleTime:              "22:30",
		LastScheduledRun:          "2026-12-10T10:00:00Z",
		LocalTelemetryEnabled:     false,
		WebhookEnabled:            true,
		WebhookURL:                "https://telemetry.example.com/events",
	}

	if err := SaveSettings(path, want); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	// Ensure no leftover temp files remain in the target directory.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("leftover temp file found after atomic SaveSettings: %s", entry.Name())
		}
	}

	got, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadSettings round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestLoadSettingsStripsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.json")
	payload := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"language":"en","theme":"light","schedule_enabled":true,"schedule_time":"08:15"}`)...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("WriteFile desktop.json with BOM: %v", err)
	}

	got, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings failed on UTF-8 BOM file: %v", err)
	}
	if got.Language != "en" || got.Theme != "light" || !got.ScheduleEnabled || got.ScheduleTime != "08:15" {
		t.Fatalf("unexpected decoded settings from BOM JSON: %+v", got)
	}
}

func TestWhitelistRoundTripUnicodeBOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mole", "whitelist.txt")
	input := []string{
		`C:\Users\Nguyễn Văn A\Tài liệu\*`,
		`# comment`,
	}

	if err := WriteWhitelist(path, input); err != nil {
		t.Fatalf("WriteWhitelist failed: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	bom := []byte{0xEF, 0xBB, 0xBF}
	if !bytes.HasPrefix(raw, bom) {
		t.Fatalf("whitelist.txt missing UTF-8 BOM prefix: got %x", raw[:min(len(raw), 6)])
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Fatalf("whitelist.txt must end with newline, got %q", raw)
	}

	got, err := ReadWhitelist(path)
	if err != nil {
		t.Fatalf("ReadWhitelist failed: %v", err)
	}
	want := []string{`C:\Users\Nguyễn Văn A\Tài liệu\*`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadWhitelist = %#v, want %#v", got, want)
	}
	if strings.HasPrefix(got[0], "\uFEFF") {
		t.Fatalf("ReadWhitelist returned entry with leading BOM char: %q", got[0])
	}
}

func TestAppendWhitelistDeduplicatesCaseInsensitive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "whitelist.txt")
	if err := WriteWhitelist(path, []string{`# header`, `C:\Work\Secret`}); err != nil {
		t.Fatalf("WriteWhitelist failed: %v", err)
	}

	if err := AppendWhitelist(path, `c:\work\secret`); err != nil {
		t.Fatalf("AppendWhitelist failed: %v", err)
	}
	if err := AppendWhitelist(path, `D:\Dự án\Quan trọng`); err != nil {
		t.Fatalf("AppendWhitelist new entry failed: %v", err)
	}

	got, err := ReadWhitelist(path)
	if err != nil {
		t.Fatalf("ReadWhitelist failed: %v", err)
	}
	want := []string{`C:\Work\Secret`, `D:\Dự án\Quan trọng`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadWhitelist = %#v, want %#v", got, want)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if !strings.Contains(string(raw), "# header") {
		t.Fatalf("AppendWhitelist dropped existing comment header: %q", string(raw))
	}
}

func TestPurgePathsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "purge_paths.txt")
	gotMissing, err := ReadPurgePaths(path)
	if err != nil {
		t.Fatalf("ReadPurgePaths missing file failed: %v", err)
	}
	if len(gotMissing) != 0 {
		t.Fatalf("expected empty slice for missing purge_paths.txt, got %#v", gotMissing)
	}

	want := []string{`D:\Dự án`, `E:\Code\Go`}
	if err := WritePurgePaths(path, want); err != nil {
		t.Fatalf("WritePurgePaths failed: %v", err)
	}
	got, err := ReadPurgePaths(path)
	if err != nil {
		t.Fatalf("ReadPurgePaths failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadPurgePaths = %#v, want %#v", got, want)
	}
}
