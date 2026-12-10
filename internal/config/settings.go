package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// DesktopSettings stores persistent user preferences for Mole Desktop.
type DesktopSettings struct {
	Language                  string `json:"language"`
	Theme                     string `json:"theme"`
	MinimizeToTray            bool   `json:"minimize_to_tray"`
	StartWithWindows          bool   `json:"start_with_windows"`
	AutoElevateOnManualLaunch bool   `json:"auto_elevate_on_manual_launch"`
	AutoCheckUpdates          bool   `json:"auto_check_updates"`
	ScheduleEnabled           bool   `json:"schedule_enabled"`
	ScheduleFrequency         string `json:"schedule_frequency"`
	ScheduleWeekday           int    `json:"schedule_weekday"`
	ScheduleTime              string `json:"schedule_time"`
	LastScheduledRun          string `json:"last_scheduled_run"`
	LocalTelemetryEnabled     bool   `json:"local_telemetry_enabled"`
	WebhookEnabled            bool   `json:"webhook_enabled"`
	WebhookURL                string `json:"webhook_url"`
}

// DefaultSettings returns the safe initial configuration for Mole Desktop.
func DefaultSettings() DesktopSettings {
	return DesktopSettings{
		Language:                  "vi",
		Theme:                     "dark",
		MinimizeToTray:            true,
		StartWithWindows:          false,
		AutoElevateOnManualLaunch: false,
		AutoCheckUpdates:          true,
		ScheduleEnabled:           false,
		ScheduleFrequency:         "weekly",
		ScheduleWeekday:           0,
		ScheduleTime:              "10:00",
		LastScheduledRun:          "",
		LocalTelemetryEnabled:     true,
		WebhookEnabled:            false,
		WebhookURL:                GetBuildInfo().DefaultWebhookURL,
	}
}

// LoadSettings reads desktop.json, returning DefaultSettings when the file does not exist.
func LoadSettings(path string) (DesktopSettings, error) {
	settings := DefaultSettings()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settings, nil
		}
		return settings, err
	}

	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if err := json.Unmarshal(data, &settings); err != nil {
		return DesktopSettings{}, err
	}

	if settings.Language == "" {
		settings.Language = "vi"
	}
	if settings.Theme == "" {
		settings.Theme = "dark"
	}
	if settings.ScheduleFrequency == "" {
		settings.ScheduleFrequency = "weekly"
	}
	if settings.ScheduleTime == "" {
		settings.ScheduleTime = "10:00"
	}
	return settings, nil
}

// SaveSettings atomically persists settings as formatted JSON.
func SaveSettings(path string, s DesktopSettings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".mole-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
