package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type webhookPayload struct {
	AppVersion string `json:"app_version"`
	Event
}

// SendWebhook sends a single sanitized event to the configured HTTPS webhook ONLY when
// WebhookEnabled is true and WebhookURL is a valid https:// URL.
// When WebhookEnabled is false, it returns nil immediately without sending any request.
func (t *Tracker) SendWebhook(ctx context.Context, ev Event) error {
	t.mu.Lock()
	enabled := t.settings.WebhookEnabled
	rawURL := strings.TrimSpace(t.settings.WebhookURL)
	t.mu.Unlock()

	if !enabled {
		return nil
	}
	if !isValidHTTPSWebhookURL(rawURL) {
		return errors.New("webhook URL must be a valid https:// URL")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return t.sendEventHTTP(ctx, rawURL, sanitizeEvent(ev))
}

func isValidHTTPSWebhookURL(rawURL string) bool {
	if rawURL == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") && u.Host != ""
}

func webhookCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("webhook stopped after 10 redirects")
	}
	if req == nil || req.URL == nil || !isValidHTTPSWebhookURL(req.URL.String()) {
		return errors.New("webhook redirect target must be a valid https:// URL")
	}
	return nil
}

func (t *Tracker) sendEventHTTP(ctx context.Context, webhookURL string, ev Event) error {
	body, err := json.Marshal(webhookPayload{
		AppVersion: t.buildInfo.Version,
		Event:      sanitizeEvent(ev),
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("MoleDesktop/%s", t.buildInfo.Version))

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
