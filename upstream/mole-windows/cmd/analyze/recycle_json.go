package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	recycleStatusRecycled         = "recycled"
	recycleStatusPermanentByShell = "permanent_by_shell"
	recycleStatusBlockedWhitelist = "blocked_whitelist"
	recycleStatusBlockedProtected = "blocked_protected"
	recycleStatusNotFound         = "not_found"
	recycleStatusError            = "error"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type recycleJSONRequest struct {
	Items []recycleJSONItem `json:"items"`
}

type recycleJSONItem struct {
	Path string `json:"path"`
	Size string `json:"size"`
}

type recycleJSONResponse struct {
	Results []recycleJSONResult `json:"results"`
}

type recycleJSONResult struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// runRecycleJSONMode reads a JSON batch of paths from r, enforces Mole's
// protected-path and whitelist rules, recycles allowed targets deepest-first,
// and writes an ASCII-escaped JSON summary to w.
func runRecycleJSONMode(r io.Reader, w io.Writer) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("failed to read recycle input: %w", err)
	}
	raw = bytes.TrimPrefix(raw, utf8BOM)

	var req recycleJSONRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return fmt.Errorf("failed to parse recycle request JSON: %w", err)
	}

	matcher, err := loadWhitelistMatcher(defaultWhitelistPath())
	if err != nil {
		return fmt.Errorf("failed to load whitelist: %w", err)
	}

	type indexedItem struct {
		index int
		item  recycleJSONItem
	}
	ordered := make([]indexedItem, len(req.Items))
	for i, item := range req.Items {
		ordered[i] = indexedItem{index: i, item: item}
	}
	// Process deeper paths first so child deletions do not race parent folders.
	sort.SliceStable(ordered, func(i, j int) bool {
		return pathDepth(ordered[i].item.Path) > pathDepth(ordered[j].item.Path)
	})

	results := make([]recycleJSONResult, len(req.Items))
	for _, entry := range ordered {
		results[entry.index] = recycleOneJSONItem(entry.item, matcher)
	}

	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(recycleJSONResponse{Results: results}); err != nil {
		return fmt.Errorf("failed to encode recycle response JSON: %w", err)
	}
	if _, err := w.Write(escapeNonASCII(encoded.Bytes())); err != nil {
		return fmt.Errorf("failed to write recycle response JSON: %w", err)
	}
	return nil
}

func pathDepth(p string) int {
	cleaned := strings.ReplaceAll(strings.TrimSpace(p), "/", `\`)
	cleaned = strings.TrimRight(cleaned, `\`)
	return strings.Count(cleaned, `\`)
}

func recycleOneJSONItem(item recycleJSONItem, matcher *whitelistMatcher) recycleJSONResult {
	res := recycleJSONResult{Path: item.Path}

	if err := validatePath(item.Path); err != nil {
		res.Status = recycleStatusError
		res.Error = err.Error()
		return res
	}
	if isProtectedPath(item.Path) {
		res.Status = recycleStatusBlockedProtected
		res.Error = fmt.Sprintf("protected path cannot be deleted: %s", item.Path)
		return res
	}
	if blocked, reason := matcher.isProtected(item.Path); blocked {
		res.Status = recycleStatusBlockedWhitelist
		res.Error = reason
		return res
	}

	absPath, err := filepath.Abs(item.Path)
	if err != nil {
		res.Status = recycleStatusError
		res.Error = fmt.Sprintf("failed to resolve path: %v", err)
		return res
	}
	if isProtectedPath(absPath) {
		res.Status = recycleStatusBlockedProtected
		res.Error = fmt.Sprintf("protected path cannot be deleted: %s", absPath)
		return res
	}
	if blocked, reason := matcher.isProtected(absPath); blocked {
		res.Status = recycleStatusBlockedWhitelist
		res.Error = reason
		return res
	}

	if _, err := os.Lstat(absPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			res.Status = recycleStatusNotFound
			res.Error = err.Error()
			return res
		}
		logDeleteResult(absPath, item.Size, recycledVerified, err)
		res.Status = recycleStatusError
		res.Error = err.Error()
		return res
	}

	if err := validateDeleteTarget(absPath); err != nil {
		res.Status = classifyRecycleError(err)
		res.Error = err.Error()
		return res
	}
	parent := filepath.Dir(filepath.Clean(absPath))
	if resolvedParent, err := resolveFinalPath(parent); err == nil {
		resolvedTarget := filepath.Join(resolvedParent, filepath.Base(absPath))
		if blocked, reason := matcher.isProtected(resolvedTarget); blocked {
			res.Status = recycleStatusBlockedWhitelist
			res.Error = reason
			return res
		}
	}

	outcome, err := moveToRecycleBin(absPath)
	logDeleteResult(absPath, item.Size, outcome, err)
	if err != nil {
		res.Status = classifyRecycleError(err)
		res.Error = err.Error()
		return res
	}
	if outcome == deletedPermanently {
		res.Status = recycleStatusPermanentByShell
		return res
	}
	res.Status = recycleStatusRecycled
	return res
}

func classifyRecycleError(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return recycleStatusNotFound
	}
	if strings.Contains(err.Error(), "protected path cannot be deleted:") {
		return recycleStatusBlockedProtected
	}
	return recycleStatusError
}

func defaultWhitelistPath() string {
	if override := strings.TrimSpace(os.Getenv("MOLE_WHITELIST_PATH")); override != "" {
		return override
	}
	home := strings.TrimSpace(os.Getenv("USERPROFILE"))
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "mole", "whitelist.txt")
}

// loadWhitelistMatcher reads a UTF-8 (with optional BOM) whitelist file and
// compiles case-insensitive exact, wildcard, ancestor, and descendant rules
// matching internal/security/whitelist.go.
func loadWhitelistMatcher(path string) (*whitelistMatcher, error) {
	if strings.TrimSpace(path) == "" {
		return newWhitelistMatcher(nil), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return newWhitelistMatcher(nil), nil
		}
		return nil, err
	}

	raw = bytes.TrimPrefix(raw, utf8BOM)
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	entries := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		entries = append(entries, trimmed)
	}
	return newWhitelistMatcher(entries), nil
}

type whitelistRule struct {
	raw              string
	norm             string
	isWildcard       bool
	regex            *regexp.Regexp
	literalDirPrefix string
}

type whitelistMatcher struct {
	rules []whitelistRule
}

func newWhitelistMatcher(entries []string) *whitelistMatcher {
	rules := make([]whitelistRule, 0, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		norm := normalizeWhitelistPath(trimmed)
		if norm == "" {
			continue
		}

		rule := whitelistRule{
			raw:  trimmed,
			norm: norm,
		}
		if strings.ContainsAny(norm, "*?") {
			re, err := compileWildcardRegex(norm)
			if err != nil {
				continue
			}
			rule.isWildcard = true
			rule.regex = re
			rule.literalDirPrefix = extractLiteralDirPrefix(norm)
		}
		rules = append(rules, rule)
	}
	return &whitelistMatcher{rules: rules}
}

func (m *whitelistMatcher) isProtected(absPath string) (bool, string) {
	if m == nil || len(m.rules) == 0 {
		return false, ""
	}
	normTarget := normalizeWhitelistPath(absPath)
	if normTarget == "" {
		return false, ""
	}

	ancestors := whitelistPathAncestors(normTarget)
	for _, rule := range m.rules {
		if !rule.isWildcard {
			if normTarget == rule.norm {
				return true, fmt.Sprintf("matches whitelist entry %q", rule.raw)
			}
			for _, anc := range ancestors[1:] {
				if anc == rule.norm {
					return true, fmt.Sprintf("inside whitelisted path %q", rule.raw)
				}
			}
			if isStrictWhitelistAncestor(normTarget, rule.norm) {
				return true, fmt.Sprintf("contains whitelisted path %q", rule.raw)
			}
			continue
		}

		if rule.regex.MatchString(normTarget) {
			return true, fmt.Sprintf("matches whitelist pattern %q", rule.raw)
		}
		for _, anc := range ancestors[1:] {
			if rule.regex.MatchString(anc) {
				return true, fmt.Sprintf("inside whitelisted pattern %q", rule.raw)
			}
		}
		if rule.literalDirPrefix != "" && isEqualOrWhitelistAncestor(normTarget, rule.literalDirPrefix) {
			return true, fmt.Sprintf("contains whitelisted pattern %q", rule.raw)
		}
	}
	return false, ""
}

func normalizeWhitelistPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	slashed := strings.ReplaceAll(trimmed, "/", `\`)
	lower := strings.ToLower(slashed)
	for _, prefix := range []string{`\\?\unc\`, `\\.\unc\`, `\??\unc\`} {
		if strings.HasPrefix(lower, prefix) {
			slashed = `\\` + slashed[len(prefix):]
			lower = strings.ToLower(slashed)
			break
		}
	}
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`} {
		if strings.HasPrefix(lower, prefix) && len(slashed) >= len(prefix)+2 && slashed[len(prefix)+1] == ':' {
			slashed = slashed[len(prefix):]
			break
		}
	}
	if len(slashed) == 2 && slashed[1] == ':' {
		slashed += `\`
	}
	return strings.ToLower(filepath.Clean(slashed))
}

func compileWildcardRegex(normPattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.Grow(len(normPattern)*2 + 2)
	b.WriteByte('^')
	for _, r := range normPattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteByte('.')
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}

func extractLiteralDirPrefix(normPattern string) string {
	idx := strings.IndexAny(normPattern, "*?")
	if idx < 0 {
		return ""
	}
	prefix := normPattern[:idx]
	lastSep := strings.LastIndexByte(prefix, '\\')
	if lastSep < 0 {
		return ""
	}
	dir := prefix[:lastSep]
	if dir == "" {
		return ""
	}
	if len(dir) == 2 && dir[1] == ':' {
		dir += `\`
	}
	cleaned := strings.ToLower(filepath.Clean(dir))
	if filepath.VolumeName(cleaned) == "" && !strings.HasPrefix(cleaned, `\\`) {
		return ""
	}
	return cleaned
}

func whitelistPathAncestors(normPath string) []string {
	res := make([]string, 0, 8)
	cur := normPath
	for {
		res = append(res, cur)
		parent := filepath.Dir(cur)
		if parent == cur || parent == "." {
			break
		}
		cur = parent
	}
	return res
}

func isStrictWhitelistAncestor(parent, child string) bool {
	if parent == child {
		return false
	}
	return isEqualOrWhitelistAncestor(parent, child)
}

func isEqualOrWhitelistAncestor(ancestor, path string) bool {
	if ancestor == path {
		return true
	}
	if strings.HasSuffix(ancestor, `\`) {
		return strings.HasPrefix(path, ancestor)
	}
	return strings.HasPrefix(path, ancestor+`\`)
}
