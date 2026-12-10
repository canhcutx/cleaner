package telemetry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mole-desktop/internal/config"
)

const (
	// MaxStoreBytes bounds telemetry.jsonl to 2 MB before rotation/truncation.
	MaxStoreBytes int64 = 2 * 1024 * 1024
	// MaxStoreLines bounds telemetry.jsonl to 2,000 lines before rotation/truncation.
	MaxStoreLines = 2000
)

// Event represents a single sanitized local telemetry entry.
type Event struct {
	Timestamp  string `json:"timestamp"`
	EventType  string `json:"event_type"`
	Feature    string `json:"feature"`
	BytesFreed int64  `json:"bytes_freed,omitempty"`
	Error      string `json:"error,omitempty"`
}

// TelemetrySummary aggregates counts and freed bytes from local telemetry events.
type TelemetrySummary struct {
	TotalEvents     int            `json:"total_events"`
	TotalBytesFreed int64          `json:"total_bytes_freed"`
	ErrorCount      int            `json:"error_count"`
	FeatureCounts   map[string]int `json:"feature_counts"`
	EventTypeCounts map[string]int `json:"event_type_counts"`
	LastEventAt     string         `json:"last_event_at,omitempty"`
}

// Option configures optional Tracker behavior.
type Option func(*Tracker)

// WithHTTPClient overrides the HTTP client used for optional opt-in webhooks.
func WithHTTPClient(client *http.Client) Option {
	return func(t *Tracker) {
		if client != nil {
			clone := *client
			if clone.CheckRedirect == nil {
				clone.CheckRedirect = webhookCheckRedirect
			}
			t.httpClient = &clone
		}
	}
}

// Tracker records sanitized local telemetry events and optional opt-in webhook pings.
type Tracker struct {
	mu              sync.Mutex
	paths           config.Paths
	settings        config.DesktopSettings
	buildInfo       config.BuildInfo
	httpClient      *http.Client
	wg              sync.WaitGroup
	lineCount       int
	lineCountLoaded bool
}

// NewTracker constructs a privacy-first telemetry Tracker.
func NewTracker(paths config.Paths, settings config.DesktopSettings, opts ...Option) *Tracker {
	t := &Tracker{
		paths:     paths,
		settings:  settings,
		buildInfo: config.GetBuildInfo(),
		httpClient: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: webhookCheckRedirect,
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(t)
		}
	}
	return t
}

// UpdateSettings updates the runtime settings (e.g. after the user edits preferences).
func (t *Tracker) UpdateSettings(settings config.DesktopSettings) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.settings = settings
}

// Record sanitizes and records a telemetry event locally (when LocalTelemetryEnabled is true)
// and dispatches an opt-in webhook ping ONLY when WebhookEnabled is true with a valid HTTPS URL.
func (t *Tracker) Record(eventType, feature string, bytesFreed int64, errMsg string) {
	ev := sanitizeEvent(Event{
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		EventType:  eventType,
		Feature:    feature,
		BytesFreed: bytesFreed,
		Error:      errMsg,
	})

	t.mu.Lock()
	localEnabled := t.settings.LocalTelemetryEnabled
	webhookEnabled := t.settings.WebhookEnabled
	webhookURL := strings.TrimSpace(t.settings.WebhookURL)
	if localEnabled && strings.TrimSpace(t.paths.TelemetryJSONL) != "" {
		_ = t.appendLocked(ev)
	}
	t.mu.Unlock()

	if webhookEnabled && isValidHTTPSWebhookURL(webhookURL) {
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = t.sendEventHTTP(ctx, webhookURL, ev)
		}()
	}
}

// Wait blocks until any asynchronous webhook deliveries finish.
func (t *Tracker) Wait() {
	t.wg.Wait()
}

// Summary aggregates all events currently stored in telemetry.jsonl.
func (t *Tracker) Summary() TelemetrySummary {
	summary := TelemetrySummary{
		FeatureCounts:   make(map[string]int),
		EventTypeCounts: make(map[string]int),
	}

	t.mu.Lock()
	events := t.readEventsLocked()
	t.mu.Unlock()

	for _, ev := range events {
		summary.TotalEvents++
		summary.TotalBytesFreed += ev.BytesFreed
		if ev.Error != "" {
			summary.ErrorCount++
		}
		if ev.Feature != "" {
			summary.FeatureCounts[ev.Feature]++
		}
		if ev.EventType != "" {
			summary.EventTypeCounts[ev.EventType]++
		}
		if ev.Timestamp != "" {
			summary.LastEventAt = ev.Timestamp
		}
	}
	return summary
}

// RecentErrors returns up to limit most recent sanitized error events, newest first.
func (t *Tracker) RecentErrors(limit int) []Event {
	if limit <= 0 {
		return nil
	}

	t.mu.Lock()
	events := t.readEventsLocked()
	t.mu.Unlock()

	var errs []Event
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Error != "" {
			errs = append(errs, events[i])
			if len(errs) >= limit {
				break
			}
		}
	}
	return errs
}

// Clear removes telemetry.jsonl from disk.
func (t *Tracker) Clear() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.lineCount = 0
	t.lineCountLoaded = true

	if strings.TrimSpace(t.paths.TelemetryJSONL) == "" {
		return nil
	}
	if err := os.Remove(t.paths.TelemetryJSONL); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func sanitizeEvent(ev Event) Event {
	ev.EventType = Sanitize(strings.TrimSpace(ev.EventType))
	ev.Feature = Sanitize(strings.TrimSpace(ev.Feature))
	ev.Error = Sanitize(strings.TrimSpace(ev.Error))
	return ev
}

func (t *Tracker) appendLocked(ev Event) error {
	path := t.paths.TelemetryJSONL
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	if !t.lineCountLoaded {
		t.lineCount = countLinesInFile(path)
		t.lineCountLoaded = true
	}

	lineBytes, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	lineBytes = append(lineBytes, '\n')

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(lineBytes)
	statInfo, statErr := f.Stat()
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}

	t.lineCount++

	needRotate := t.lineCount > MaxStoreLines
	if statErr == nil && statInfo.Size() > MaxStoreBytes {
		needRotate = true
	}
	if !needRotate {
		return nil
	}
	return t.rotateIfNeededLocked(path)
}

func countLinesInFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return len(splitNonEmptyLines(data))
}

func (t *Tracker) rotateIfNeededLocked(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	lines := splitNonEmptyLines(data)
	t.lineCount = len(lines)
	if info.Size() <= MaxStoreBytes && len(lines) <= MaxStoreLines {
		return nil
	}

	targetLines := MaxStoreLines / 2
	targetBytes := MaxStoreBytes / 2

	if len(lines) > targetLines {
		lines = lines[len(lines)-targetLines:]
	}

	kept := trimLinesToByteBudget(lines, targetBytes, MaxStoreBytes)

	var buf bytes.Buffer
	for _, l := range kept {
		buf.Write(l)
		buf.WriteByte('\n')
	}

	if err := writeFileAtomic(path, buf.Bytes()); err != nil {
		return err
	}
	t.lineCount = len(kept)
	return nil
}

func splitNonEmptyLines(data []byte) [][]byte {
	rawLines := bytes.Split(data, []byte("\n"))
	out := make([][]byte, 0, len(rawLines))
	for _, l := range rawLines {
		trimmed := bytes.TrimSpace(l)
		if len(trimmed) > 0 {
			out = append(out, trimmed)
		}
	}
	return out
}

func trimLinesToByteBudget(lines [][]byte, targetBytes, hardMaxBytes int64) [][]byte {
	if len(lines) == 0 {
		return nil
	}
	var total int64
	start := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		lineLen := int64(len(lines[i]) + 1)
		if total+lineLen > targetBytes && i < len(lines)-1 {
			break
		}
		if total+lineLen > hardMaxBytes {
			break
		}
		total += lineLen
		start = i
	}
	return lines[start:]
}

func (t *Tracker) readEventsLocked() []Event {
	path := strings.TrimSpace(t.paths.TelemetryJSONL)
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var events []Event
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), int(MaxStoreBytes))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
			events = append(events, ev)
		}
	}
	return events
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".telemetry-*.tmp")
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
