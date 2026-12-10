package telemetry

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var bareWindowsUserPathRe = regexp.MustCompile(`(?i)[a-z]:(?:\\\\|\\|/)users(?:\\\\|\\|/)+[^\\/\r\n:"*?<>|]+`)

// Sanitize strips local user paths (%USERPROFILE%, os.UserHomeDir(), bare C:\Users\<name>)
// and hostnames from input, replacing them with <USER> and <HOST>.
func Sanitize(input string) string {
	if input == "" {
		return ""
	}

	out := input

	// 1. Replace %USERPROFILE% and os.UserHomeDir() (including Unicode usernames) longest-first.
	for _, variant := range collectUserProfileVariants() {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(variant))
		if err != nil {
			continue
		}
		out = re.ReplaceAllString(out, "<USER>")
	}

	// 2. Replace any remaining bare Windows user profile paths (e.g. D:\Users\Someone).
	out = bareWindowsUserPathRe.ReplaceAllString(out, "<USER>")

	// 3. Replace machine hostname / COMPUTERNAME.
	for _, host := range collectHostnames() {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(host))
		if err != nil {
			continue
		}
		out = re.ReplaceAllString(out, "<HOST>")
	}

	return out
}

func collectUserProfileVariants() []string {
	seen := make(map[string]struct{})
	addRoot := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		cleaned := filepath.Clean(raw)
		variants := []string{
			cleaned,
			filepath.ToSlash(cleaned),
			strings.ReplaceAll(cleaned, `\`, `\\`),
		}
		for _, v := range variants {
			if v != "" {
				seen[v] = struct{}{}
			}
		}
	}

	addRoot(os.Getenv("USERPROFILE"))
	if home, err := os.UserHomeDir(); err == nil {
		addRoot(home)
	}

	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out
}

func collectHostnames() []string {
	seen := make(map[string]struct{})
	addHost := func(raw string) {
		h := strings.TrimSpace(raw)
		if len(h) < 2 {
			return
		}
		seen[h] = struct{}{}
		if idx := strings.IndexByte(h, '.'); idx >= 2 {
			seen[h[:idx]] = struct{}{}
		}
	}

	if host, err := os.Hostname(); err == nil {
		addHost(host)
	}
	addHost(os.Getenv("COMPUTERNAME"))

	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out
}
