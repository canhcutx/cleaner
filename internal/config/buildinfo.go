package config

// Build-time metadata injected via -ldflags "-X mole-desktop/internal/config.<var>=..."
// Unexported vars ensure identical symbol paths under both `go build` and `garble build`.
var (
	version           = "1.0.0-dev"
	githubRepo        = ""
	defaultWebhookURL = ""
)

// BuildInfo exposes release metadata compiled into the executable.
type BuildInfo struct {
	Version           string `json:"version"`
	GitHubRepo        string `json:"github_repo"`
	DefaultWebhookURL string `json:"default_webhook_url"`
}

// GetBuildInfo returns the compiled build metadata with safe fallbacks.
func GetBuildInfo() BuildInfo {
	v := version
	if v == "" {
		v = "1.0.0-dev"
	}
	return BuildInfo{
		Version:           v,
		GitHubRepo:        githubRepo,
		DefaultWebhookURL: defaultWebhookURL,
	}
}
