package telemetry

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

// BuildGitHubIssueURL builds a pre-filled GitHub new-issue URL containing ONLY
// sanitized diagnostics (app version, Windows OS info, summary stats, and recent sanitized errors).
func (t *Tracker) BuildGitHubIssueURL(repo, appVersion string) string {
	cleanRepo := normalizeGitHubRepo(repo)
	if cleanRepo == "" {
		return ""
	}
	if strings.TrimSpace(appVersion) == "" {
		appVersion = t.buildInfo.Version
	}

	summary := t.Summary()
	recentErrs := t.RecentErrors(5)

	var body strings.Builder
	body.WriteString("## Environment\n")
	body.WriteString(fmt.Sprintf("- **App Version:** %s\n", Sanitize(appVersion)))
	body.WriteString(fmt.Sprintf("- **OS:** %s\n\n", Sanitize(windowsOSInfo())))

	body.WriteString("## Telemetry Summary\n")
	body.WriteString(fmt.Sprintf("- **Total Events:** %d\n", summary.TotalEvents))
	body.WriteString(fmt.Sprintf("- **Total Freed:** %d bytes\n", summary.TotalBytesFreed))
	body.WriteString(fmt.Sprintf("- **Errors Recorded:** %d\n", summary.ErrorCount))

	if len(recentErrs) > 0 {
		body.WriteString("\n## Recent Sanitized Errors\n")
		for _, ev := range recentErrs {
			body.WriteString(fmt.Sprintf("- [%s] `%s`: %s\n", ev.Timestamp, Sanitize(ev.Feature), Sanitize(ev.Error)))
		}
	}

	body.WriteString("\n## Steps to Reproduce\n1. \n2. \n")

	title := Sanitize(fmt.Sprintf("[Bug] Mole Desktop %s", appVersion))
	sanitizedBody := Sanitize(body.String())

	q := url.Values{}
	q.Set("title", title)
	q.Set("body", sanitizedBody)

	return fmt.Sprintf("https://github.com/%s/issues/new?%s", cleanRepo, q.Encode())
}

func normalizeGitHubRepo(repo string) string {
	r := strings.TrimSpace(repo)
	r = strings.TrimPrefix(r, "https://github.com/")
	r = strings.TrimPrefix(r, "http://github.com/")
	r = strings.Trim(r, "/")
	parts := strings.Split(r, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

func windowsOSInfo() string {
	v := windows.RtlGetVersion()
	if v != nil && v.MajorVersion > 0 {
		return fmt.Sprintf("Windows %d.%d.%d (%s)", v.MajorVersion, v.MinorVersion, v.BuildNumber, runtime.GOARCH)
	}
	return fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH)
}
