package security

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"mole-desktop/internal/config"
)

type whitelistRule struct {
	raw              string
	norm             string
	isWildcard       bool
	regex            *regexp.Regexp
	literalDirPrefix string
}

// WhitelistMatcher evaluates whether a filesystem path is protected by Mole's whitelist.
// It enforces exact matches, case-insensitive PowerShell-style (* and ?) wildcards,
// ancestor protection (children of whitelisted folders), and descendant protection
// (parents containing whitelisted items).
type WhitelistMatcher struct {
	rules []whitelistRule
}

// NewWhitelistMatcher compiles whitelist entries into a matcher.
func NewWhitelistMatcher(entries []string) *WhitelistMatcher {
	rules := make([]whitelistRule, 0, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		norm := normalizeWindowsPath(trimmed)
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
	return &WhitelistMatcher{rules: rules}
}

// NewWhitelistMatcherFromFile reads whitelist entries via config.ReadWhitelist and builds a matcher.
func NewWhitelistMatcherFromFile(path string) (*WhitelistMatcher, error) {
	entries, err := config.ReadWhitelist(path)
	if err != nil {
		return nil, err
	}
	return NewWhitelistMatcher(entries), nil
}

// IsProtected reports whether absPath must not be deleted or modified because it matches
// a whitelist rule, lies beneath a whitelisted path, or contains a whitelisted descendant.
func (m *WhitelistMatcher) IsProtected(absPath string) (bool, string) {
	if m == nil || len(m.rules) == 0 {
		return false, ""
	}

	normTarget := normalizeWindowsPath(absPath)
	if normTarget == "" {
		return false, ""
	}

	ancestors := pathAndAncestors(normTarget)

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
			if isStrictDescendant(normTarget, rule.norm) {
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
		if rule.literalDirPrefix != "" && isEqualOrAncestor(normTarget, rule.literalDirPrefix) {
			return true, fmt.Sprintf("contains whitelisted pattern %q", rule.raw)
		}
	}

	return false, ""
}

func normalizeWindowsPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	slashed := strings.ReplaceAll(trimmed, "/", `\`)
	if len(slashed) == 2 && slashed[1] == ':' {
		slashed += `\`
	}
	cleaned := filepath.Clean(slashed)
	return strings.ToLower(cleaned)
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

func pathAndAncestors(normPath string) []string {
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

func isStrictDescendant(parent, child string) bool {
	if parent == child {
		return false
	}
	return isEqualOrAncestor(parent, child)
}

func isEqualOrAncestor(ancestor, path string) bool {
	if ancestor == path {
		return true
	}
	if strings.HasSuffix(ancestor, `\`) {
		return strings.HasPrefix(path, ancestor)
	}
	return strings.HasPrefix(path, ancestor+`\`)
}
