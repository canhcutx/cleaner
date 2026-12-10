package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// SemVer represents a strict Semantic Versioning 2.0.0 version.
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease []string
	Build      string
}

// ParseSemVer parses a SemVer 2.0.0 string (with optional leading 'v' or 'V').
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SemVer{}, fmt.Errorf("empty version string")
	}
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}

	var build string
	if plusIdx := strings.IndexByte(s, '+'); plusIdx >= 0 {
		build = s[plusIdx+1:]
		if build == "" {
			return SemVer{}, fmt.Errorf("empty build metadata in %q", raw)
		}
		s = s[:plusIdx]
	}

	var preParts []string
	if dashIdx := strings.IndexByte(s, '-'); dashIdx >= 0 {
		preStr := s[dashIdx+1:]
		if preStr == "" {
			return SemVer{}, fmt.Errorf("empty pre-release in %q", raw)
		}
		preParts = strings.Split(preStr, ".")
		for _, p := range preParts {
			if !isValidPreReleaseIdent(p) {
				return SemVer{}, fmt.Errorf("invalid pre-release identifier %q in %q", p, raw)
			}
		}
		s = s[:dashIdx]
	}

	core := strings.Split(s, ".")
	if len(core) != 3 {
		return SemVer{}, fmt.Errorf("version %q must have MAJOR.MINOR.PATCH", raw)
	}

	maj, err := parseStrictUint(core[0])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid major version in %q: %w", raw, err)
	}
	min, err := parseStrictUint(core[1])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid minor version in %q: %w", raw, err)
	}
	pat, err := parseStrictUint(core[2])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid patch version in %q: %w", raw, err)
	}

	return SemVer{
		Major:      maj,
		Minor:      min,
		Patch:      pat,
		PreRelease: preParts,
		Build:      build,
	}, nil
}

// CompareSemVer returns -1 if a < b, 0 if a == b, and +1 if a > b per SemVer 2.0.0 precedence.
func CompareSemVer(a, b SemVer) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}

	// Normal version > pre-release version.
	if len(a.PreRelease) == 0 && len(b.PreRelease) == 0 {
		return 0
	}
	if len(a.PreRelease) == 0 {
		return 1
	}
	if len(b.PreRelease) == 0 {
		return -1
	}

	limit := len(a.PreRelease)
	if len(b.PreRelease) < limit {
		limit = len(b.PreRelease)
	}
	for i := 0; i < limit; i++ {
		if cmp := comparePreReleaseIdent(a.PreRelease[i], b.PreRelease[i]); cmp != 0 {
			return cmp
		}
	}
	if len(a.PreRelease) < len(b.PreRelease) {
		return -1
	}
	if len(a.PreRelease) > len(b.PreRelease) {
		return 1
	}
	return 0
}

// IsNewerVersion returns true ONLY when candidate is strictly newer than current.
// Equal versions and downgrades return false, nil.
func IsNewerVersion(current, candidate string) (bool, error) {
	cur, err := ParseSemVer(current)
	if err != nil {
		return false, err
	}
	cand, err := ParseSemVer(candidate)
	if err != nil {
		return false, err
	}
	return CompareSemVer(cand, cur) > 0, nil
}

func parseStrictUint(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric component")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("leading zero in %q", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("non-digit character in %q", s)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("integer overflow in %q", s)
	}
	return n, nil
}

func isValidPreReleaseIdent(s string) bool {
	if s == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-'
		if !isDigit && !isAlpha {
			return false
		}
		if !isDigit {
			allDigits = false
		}
	}
	if allDigits && len(s) > 1 && s[0] == '0' {
		return false
	}
	return true
}

func comparePreReleaseIdent(a, b string) int {
	aNum, aIsNum := parsePreReleaseNumeric(a)
	bNum, bIsNum := parsePreReleaseNumeric(b)
	switch {
	case aIsNum && bIsNum:
		if aNum < bNum {
			return -1
		}
		if aNum > bNum {
			return 1
		}
		return 0
	case aIsNum && !bIsNum:
		return -1
	case !aIsNum && bIsNum:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func parsePreReleaseNumeric(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}
