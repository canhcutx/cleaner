package telemetry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"mole-desktop/internal/config"
)

func newTestPaths(t *testing.T) config.Paths {
	t.Helper()
	tmp := t.TempDir()
	return config.Paths{
		ConfigDir:       tmp,
		TelemetryJSONL:  filepath.Join(tmp, "telemetry.jsonl"),
		AppRoot:         tmp,
		InstalledMarker: filepath.Join(tmp, ".installed"),
	}
}

func TestSanitizeStripsUserProfileAndHostname(t *testing.T) {
	unicodeProfile := `C:\Users\Nguyễn Văn A`
	t.Setenv("USERPROFILE", unicodeProfile)

	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "WORKSTATION-TEST"
	}
	t.Setenv("COMPUTERNAME", "WORKSTATION-TEST")

	raw := fmt.Sprintf(
		"failed reading %s\\Tài liệu\\secret.txt and %s/Desktop/a.log on host %s (%s) and D:\\Users\\OtherUser\\AppData\\Local\\temp.dat",
		unicodeProfile,
		`c:/users/nguyễn văn a`,
		strings.ToLower(host),
		"workstation-test",
	)

	got := Sanitize(raw)

	if strings.Contains(strings.ToLower(got), "nguyễn văn a") {
		t.Fatalf("Sanitize leaked Unicode username: %q", got)
	}
	if strings.Contains(strings.ToLower(got), "otheruser") {
		t.Fatalf("Sanitize leaked bare Windows user path: %q", got)
	}
	if strings.Contains(strings.ToLower(got), strings.ToLower(host)) {
		t.Fatalf("Sanitize leaked hostname %q: %q", host, got)
	}
	if strings.Contains(strings.ToLower(got), "workstation-test") {
		t.Fatalf("Sanitize leaked COMPUTERNAME: %q", got)
	}
	if !strings.Contains(got, "<USER>") {
		t.Fatalf("Sanitize did not insert <USER> placeholder: %q", got)
	}
	if !strings.Contains(got, "<HOST>") {
		t.Fatalf("Sanitize did not insert <HOST> placeholder: %q", got)
	}
}

func TestStoreRotatesAtLimitAndRespectsDisabledFlag(t *testing.T) {
	t.Setenv("USERPROFILE", `C:\Users\Nguyễn Văn A`)

	// 1. Disabled local telemetry must write nothing.
	disabledPaths := newTestPaths(t)
	disabledTracker := NewTracker(disabledPaths, config.DesktopSettings{
		LocalTelemetryEnabled: false,
		WebhookEnabled:        false,
	})
	disabledTracker.Record("clean", "CleanCache", 1024, `C:\Users\Nguyễn Văn A\err.log`)
	if _, err := os.Stat(disabledPaths.TelemetryJSONL); !os.IsNotExist(err) {
		t.Fatalf("expected no telemetry.jsonl when LocalTelemetryEnabled=false, got err=%v", err)
	}
	if got := disabledTracker.Summary().TotalEvents; got != 0 {
		t.Fatalf("TotalEvents = %d, want 0 when disabled", got)
	}

	// 2. Enabled local telemetry records, summarizes, sanitizes, and clears.
	paths := newTestPaths(t)
	tracker := NewTracker(paths, config.DesktopSettings{
		LocalTelemetryEnabled: true,
		WebhookEnabled:        false,
	})
	tracker.Record("clean", "TempFiles", 4096, "")
	tracker.Record("optimize", "FlushDNS", 0, `permission denied at C:\Users\Nguyễn Văn A\secret.txt`)

	sum := tracker.Summary()
	if sum.TotalEvents != 2 {
		t.Fatalf("TotalEvents = %d, want 2", sum.TotalEvents)
	}
	if sum.TotalBytesFreed != 4096 {
		t.Fatalf("TotalBytesFreed = %d, want 4096", sum.TotalBytesFreed)
	}
	if sum.ErrorCount != 1 {
		t.Fatalf("ErrorCount = %d, want 1", sum.ErrorCount)
	}
	if sum.FeatureCounts["TempFiles"] != 1 || sum.FeatureCounts["FlushDNS"] != 1 {
		t.Fatalf("unexpected FeatureCounts: %#v", sum.FeatureCounts)
	}

	errs := tracker.RecentErrors(5)
	if len(errs) != 1 {
		t.Fatalf("RecentErrors len = %d, want 1", len(errs))
	}
	if strings.Contains(errs[0].Error, "Nguyễn Văn A") || !strings.Contains(errs[0].Error, "<USER>") {
		t.Fatalf("stored error was not sanitized: %q", errs[0].Error)
	}

	// 3. Line limit rotation (> 2,000 lines).
	for i := 0; i < MaxStoreLines+50; i++ {
		tracker.Record("clean", "BatchItem", int64(i), "")
	}
	rawBytes, err := os.ReadFile(paths.TelemetryJSONL)
	if err != nil {
		t.Fatalf("ReadFile telemetry.jsonl: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawBytes)), "\n")
	if len(lines) > MaxStoreLines {
		t.Fatalf("line count after rotation = %d, exceeds MaxStoreLines=%d", len(lines), MaxStoreLines)
	}
	if len(lines) == 0 {
		t.Fatalf("line count after rotation is 0")
	}

	// Verify latest line is valid JSON.
	var lastEvent Event
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &lastEvent); err != nil {
		t.Fatalf("last line invalid JSON: %v", err)
	}

	// 4. Byte size limit rotation (> 2 MB).
	bigErr := strings.Repeat("E", 4096)
	for i := 0; i < 650; i++ {
		tracker.Record("error", "BigErr", 0, bigErr)
	}
	info, err := os.Stat(paths.TelemetryJSONL)
	if err != nil {
		t.Fatalf("Stat telemetry.jsonl: %v", err)
	}
	if info.Size() > MaxStoreBytes {
		t.Fatalf("file size after rotation = %d, exceeds MaxStoreBytes=%d", info.Size(), MaxStoreBytes)
	}

	// 5. Thread-safe concurrent writes.
	if err := tracker.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				tracker.Record("analyze", "DiskScan", 10, "")
			}
		}()
	}
	wg.Wait()
	if got := tracker.Summary().TotalEvents; got != 200 {
		t.Fatalf("concurrent TotalEvents = %d, want 200", got)
	}

	// 6. Clear removes telemetry.jsonl.
	if err := tracker.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if _, err := os.Stat(paths.TelemetryJSONL); !os.IsNotExist(err) {
		t.Fatalf("expected telemetry.jsonl removed after Clear, got err=%v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newMockHTTPSClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler(rec, r)
			res := rec.Result()
			res.Request = r
			return res, nil
		}),
	}
}

func TestWebhookNeverSendsWhenOptInDisabled(t *testing.T) {
	t.Setenv("USERPROFILE", `C:\Users\Nguyễn Văn A`)

	var reqCount atomic.Int32
	var mu sync.Mutex
	var capturedBody []byte
	var capturedAuth string

	mockClient := newMockHTTPSClient(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		capturedBody = body
		capturedAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})

	webhookHTTPSURL := "https://telemetry.example.com/ingest"

	// WebhookEnabled = false with valid HTTPS URL must send 0 HTTP requests.
	paths := newTestPaths(t)
	disabledWebhook := NewTracker(paths, config.DesktopSettings{
		LocalTelemetryEnabled: true,
		WebhookEnabled:        false,
		WebhookURL:            webhookHTTPSURL,
	}, WithHTTPClient(mockClient))

	disabledWebhook.Record("clean", "TempFiles", 512, "")
	disabledWebhook.Wait()
	if err := disabledWebhook.SendWebhook(t.Context(), Event{EventType: "clean", Feature: "TempFiles"}); err != nil {
		t.Fatalf("SendWebhook when disabled returned err: %v", err)
	}
	if got := reqCount.Load(); got != 0 {
		t.Fatalf("requests sent when WebhookEnabled=false: got %d, want 0", got)
	}

	// WebhookEnabled = true with insecure http:// URL must be rejected and send 0 requests.
	insecureTracker := NewTracker(newTestPaths(t), config.DesktopSettings{
		LocalTelemetryEnabled: true,
		WebhookEnabled:        true,
		WebhookURL:            "http://telemetry.example.com/ingest",
	}, WithHTTPClient(mockClient))
	if err := insecureTracker.SendWebhook(t.Context(), Event{EventType: "clean", Feature: "TempFiles"}); err == nil {
		t.Fatalf("expected error for non-HTTPS webhook URL")
	}
	if got := reqCount.Load(); got != 0 {
		t.Fatalf("requests sent to http:// webhook: got %d, want 0", got)
	}

	// WebhookEnabled = true with valid HTTPS URL sends sanitized payload and zero auth tokens.
	enabledTracker := NewTracker(newTestPaths(t), config.DesktopSettings{
		LocalTelemetryEnabled: true,
		WebhookEnabled:        true,
		WebhookURL:            webhookHTTPSURL,
	}, WithHTTPClient(mockClient))

	enabledTracker.Record("error", "Purge", 0, `failed at C:\Users\Nguyễn Văn A\node_modules`)
	enabledTracker.Wait()

	if got := reqCount.Load(); got != 1 {
		t.Fatalf("requests sent when WebhookEnabled=true: got %d, want 1", got)
	}
	mu.Lock()
	bodyStr := string(capturedBody)
	auth := capturedAuth
	mu.Unlock()

	if auth != "" {
		t.Fatalf("expected empty Authorization header, got %q", auth)
	}
	if strings.Contains(bodyStr, "Nguyễn Văn A") {
		t.Fatalf("webhook payload leaked username: %s", bodyStr)
	}
	var sent webhookPayload
	if err := json.Unmarshal([]byte(bodyStr), &sent); err != nil {
		t.Fatalf("unmarshal webhook payload: %v (%s)", err, bodyStr)
	}
	if !strings.Contains(sent.Error, "<USER>") {
		t.Fatalf("webhook payload missing sanitized <USER>: %s", sent.Error)
	}
}

func TestWebhookRejectsRedirectToNonHTTPS(t *testing.T) {
	defaultTracker := NewTracker(newTestPaths(t), config.DesktopSettings{
		WebhookEnabled: true,
		WebhookURL:     "https://telemetry.example.com/ingest",
	})
	if defaultTracker.httpClient == nil || defaultTracker.httpClient.CheckRedirect == nil {
		t.Fatal("expected default telemetry HTTP client to configure CheckRedirect")
	}

	var visited []string
	var mu sync.Mutex
	mockClient := newMockHTTPSClient(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		visited = append(visited, r.URL.String())
		mu.Unlock()

		switch r.URL.String() {
		case "https://telemetry.example.com/to-http":
			http.Redirect(w, r, "http://insecure.example.com/ingest", http.StatusFound)
		case "https://telemetry.example.com/to-https":
			http.Redirect(w, r, "https://redirected.example.com/ingest", http.StatusTemporaryRedirect)
		case "https://redirected.example.com/ingest":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	downgradeTracker := NewTracker(newTestPaths(t), config.DesktopSettings{
		WebhookEnabled: true,
		WebhookURL:     "https://telemetry.example.com/to-http",
	}, WithHTTPClient(mockClient))

	if err := downgradeTracker.SendWebhook(t.Context(), Event{EventType: "clean", Feature: "TempFiles"}); err == nil {
		t.Fatal("expected redirect from https:// to http:// to be rejected")
	}
	mu.Lock()
	for _, u := range visited {
		if strings.HasPrefix(u, "http://") {
			mu.Unlock()
			t.Fatalf("client followed disallowed http:// redirect: %v", visited)
		}
	}
	visited = nil
	mu.Unlock()

	httpsTracker := NewTracker(newTestPaths(t), config.DesktopSettings{
		WebhookEnabled: true,
		WebhookURL:     "https://telemetry.example.com/to-https",
	}, WithHTTPClient(mockClient))

	if err := httpsTracker.SendWebhook(t.Context(), Event{EventType: "clean", Feature: "TempFiles"}); err != nil {
		t.Fatalf("expected https:// -> https:// redirect to succeed, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(visited) != 2 || visited[1] != "https://redirected.example.com/ingest" {
		t.Fatalf("expected redirect to https://redirected.example.com/ingest, got %v", visited)
	}
}

func TestBuildGitHubIssueURLContainsSanitizedInfoOnly(t *testing.T) {
	t.Setenv("USERPROFILE", `C:\Users\Nguyễn Văn A`)
	host, _ := os.Hostname()

	paths := newTestPaths(t)
	tracker := NewTracker(paths, config.DesktopSettings{
		LocalTelemetryEnabled: true,
		WebhookEnabled:        false,
	})
	tracker.Record("clean", "TempFiles", 2048, "")
	tracker.Record("error", "Installer", 0, fmt.Sprintf(`cannot remove C:\Users\Nguyễn Văn A\foo.msi on %s`, host))

	if empty := tracker.BuildGitHubIssueURL("", "1.2.3"); empty != "" {
		t.Fatalf("expected empty URL when repo is empty, got %q", empty)
	}

	issueURL := tracker.BuildGitHubIssueURL("tw93/mole-desktop", "1.2.3")
	parsed, err := url.Parse(issueURL)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", issueURL, err)
	}
	if parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.Path != "/tw93/mole-desktop/issues/new" {
		t.Fatalf("unexpected issue URL target: %s", issueURL)
	}

	q := parsed.Query()
	title := q.Get("title")
	body := q.Get("body")
	if title == "" || body == "" {
		t.Fatalf("expected non-empty title and body in query: %q", issueURL)
	}
	if !strings.Contains(body, "1.2.3") {
		t.Fatalf("issue body missing app version: %s", body)
	}
	if !strings.Contains(body, "Windows") {
		t.Fatalf("issue body missing Windows OS info: %s", body)
	}
	if !strings.Contains(body, "<USER>") {
		t.Fatalf("issue body missing sanitized <USER> error: %s", body)
	}
	if strings.Contains(strings.ToLower(body), "nguyễn văn a") {
		t.Fatalf("issue body leaked username: %s", body)
	}
	if host != "" && strings.Contains(strings.ToLower(body), strings.ToLower(host)) {
		t.Fatalf("issue body leaked hostname %q: %s", host, body)
	}
}
