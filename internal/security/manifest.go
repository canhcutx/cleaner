package security

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Manifest lists relative forward-slash paths and their expected lowercase hex SHA-256 digests.
type Manifest struct {
	GeneratedAt string            `json:"generated_at,omitempty"`
	Files       map[string]string `json:"files"`
}

// IntegrityReport summarizes the outcome of verifying all manifest entries on disk.
type IntegrityReport struct {
	OK           bool     `json:"ok"`
	DevBypass    bool     `json:"dev_bypass"`
	CheckedCount int      `json:"checked_count"`
	Missing      []string `json:"missing,omitempty"`
	Mismatched   []string `json:"mismatched,omitempty"`
}

type manifestEntry struct {
	key  string
	hash string
	err  error
}

// Verifier validates files under appRoot against a SHA-256 integrity manifest.
type Verifier struct {
	appRoot        string
	manifest       Manifest
	entries        []manifestEntry
	lookup         map[string]manifestEntry
	allowDevBypass bool
}

// NewVerifier creates a strict Verifier for appRoot using the provided manifest.
// Dev-mode bypass is never enabled by NewVerifier so explicit manifests are always verified.
func NewVerifier(appRoot string, manifest Manifest) *Verifier {
	cleanRoot := filepath.Clean(appRoot)
	if absRoot, err := filepath.Abs(cleanRoot); err == nil {
		cleanRoot = absRoot
	}

	keys := make([]string, 0, len(manifest.Files))
	for k := range manifest.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	entries := make([]manifestEntry, 0, len(keys))
	lookup := make(map[string]manifestEntry, len(keys))
	normalizedFiles := make(map[string]string, len(keys))

	for _, rawKey := range keys {
		normKey, keyErr := normalizeManifestKey(rawKey)
		normHash := strings.ToLower(strings.TrimSpace(manifest.Files[rawKey]))
		entry := manifestEntry{
			key:  normKey,
			hash: normHash,
			err:  keyErr,
		}
		entries = append(entries, entry)
		if keyErr == nil {
			normalizedFiles[normKey] = normHash
			lookup[lookupManifestKey(normKey)] = entry
		}
	}

	return &Verifier{
		appRoot: cleanRoot,
		manifest: Manifest{
			GeneratedAt: manifest.GeneratedAt,
			Files:       normalizedFiles,
		},
		entries: entries,
		lookup:  lookup,
	}
}

// NewVerifierFromEmbedded constructs a Verifier from the build's embedded manifest.
// Dev-mode bypass is enabled only when built with -tags dev and the embedded manifest is empty.
func NewVerifierFromEmbedded(appRoot string) (*Verifier, error) {
	manifest, err := LoadEmbeddedManifest()
	if err != nil {
		return nil, err
	}
	v := NewVerifier(appRoot, manifest)
	if IsDevBuild() && len(v.entries) == 0 {
		v.allowDevBypass = true
	}
	return v, nil
}

// VerifyFile checks that absPath resides inside appRoot, exists as a regular file,
// and matches its expected SHA-256 digest in the manifest (unless dev-mode bypass applies).
func (v *Verifier) VerifyFile(absPath string) error {
	if strings.TrimSpace(absPath) == "" {
		return errors.New("file path is empty")
	}
	absTarget, err := filepath.Abs(filepath.Clean(absPath))
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", absPath, err)
	}

	rel, err := filepath.Rel(v.appRoot, absTarget)
	if err != nil || isEscapingRelPath(rel) {
		return fmt.Errorf("path %q is outside application root %q", absPath, v.appRoot)
	}
	relSlash := filepath.ToSlash(rel)

	if v.allowDevBypass {
		info, statErr := os.Stat(absTarget)
		if statErr != nil {
			return fmt.Errorf("stat %q in dev mode: %w", relSlash, statErr)
		}
		if info.IsDir() {
			return fmt.Errorf("expected file at %q, got directory", relSlash)
		}
		return nil
	}

	if len(v.entries) == 0 {
		return errors.New("integrity manifest contains no tracked files")
	}

	entry, ok := v.lookup[lookupManifestKey(relSlash)]
	if !ok {
		return fmt.Errorf("untracked file %q is not in integrity manifest", relSlash)
	}

	actualHash, err := hashFileSHA256(absTarget)
	if err != nil {
		return fmt.Errorf("hash %q: %w", relSlash, err)
	}
	if actualHash != entry.hash {
		return fmt.Errorf("integrity mismatch for %q: got %s, want %s", relSlash, actualHash, entry.hash)
	}
	return nil
}

// VerifyPrefix checks every manifest entry whose normalized forward-slash key starts
// with relPrefix, respecting the same dev-mode bypass semantics as VerifyFile and VerifyAll.
func (v *Verifier) VerifyPrefix(relPrefix string) error {
	if v == nil {
		return errors.New("integrity verifier is nil")
	}
	normPrefix, err := normalizeManifestPrefix(relPrefix)
	if err != nil {
		return err
	}
	if v.allowDevBypass {
		return nil
	}
	if len(v.entries) == 0 {
		return errors.New("integrity manifest contains no tracked files")
	}

	prefixLookup := lookupManifestKey(normPrefix)
	matched := 0
	for _, entry := range v.entries {
		if entry.err != nil {
			rawLookup := lookupManifestKey(strings.ReplaceAll(strings.TrimSpace(entry.key), "\\", "/"))
			if strings.HasPrefix(rawLookup, prefixLookup) {
				return fmt.Errorf("invalid manifest entry %q: %w", entry.key, entry.err)
			}
			continue
		}
		if !strings.HasPrefix(lookupManifestKey(entry.key), prefixLookup) {
			continue
		}
		matched++
		if err := v.checkEntry(entry); err != nil {
			return err
		}
	}
	if matched == 0 {
		return fmt.Errorf("integrity manifest contains no tracked files under prefix %q", normPrefix)
	}
	return nil
}

// VerifyAll verifies every file listed in the manifest against the files under appRoot.
func (v *Verifier) VerifyAll() (IntegrityReport, error) {
	if v.allowDevBypass {
		return IntegrityReport{
			OK:           true,
			DevBypass:    true,
			CheckedCount: 0,
		}, nil
	}

	if len(v.entries) == 0 {
		return IntegrityReport{
			OK:           false,
			DevBypass:    false,
			CheckedCount: 0,
		}, errors.New("integrity manifest contains no tracked files")
	}

	report := IntegrityReport{
		CheckedCount: len(v.entries),
	}

	for _, entry := range v.entries {
		if err := v.checkEntry(entry); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				report.Missing = append(report.Missing, entry.key)
			} else {
				report.Mismatched = append(report.Mismatched, entry.key)
			}
		}
	}

	if len(report.Missing) == 0 && len(report.Mismatched) == 0 {
		report.OK = true
		return report, nil
	}

	report.OK = false
	return report, fmt.Errorf(
		"integrity verification failed: %d missing, %d mismatched",
		len(report.Missing),
		len(report.Mismatched),
	)
}

func (v *Verifier) checkEntry(entry manifestEntry) error {
	if entry.err != nil {
		return fmt.Errorf("invalid manifest entry %q: %w", entry.key, entry.err)
	}

	target := filepath.Join(v.appRoot, filepath.FromSlash(entry.key))
	rel, err := filepath.Rel(v.appRoot, target)
	if err != nil || isEscapingRelPath(rel) {
		return fmt.Errorf("manifest entry %q escapes application root %q", entry.key, v.appRoot)
	}

	actualHash, err := hashFileSHA256(target)
	if err != nil {
		return fmt.Errorf("hash %q: %w", entry.key, err)
	}
	if actualHash != entry.hash {
		return fmt.Errorf("integrity mismatch for %q: got %s, want %s", entry.key, actualHash, entry.hash)
	}
	return nil
}

func normalizeManifestPrefix(raw string) (string, error) {
	trimmed := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	hadSlash := strings.HasSuffix(trimmed, "/")
	cleaned, err := normalizeManifestKey(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid manifest prefix %q: %w", raw, err)
	}
	if hadSlash && !strings.HasSuffix(cleaned, "/") {
		cleaned += "/"
	}
	return cleaned, nil
}

func normalizeManifestKey(raw string) (string, error) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	cleaned = path.Clean(cleaned)
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." ||
		strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") ||
		(len(cleaned) >= 2 && cleaned[1] == ':') {
		return raw, fmt.Errorf("invalid manifest key %q", raw)
	}
	return cleaned, nil
}

func lookupManifestKey(relSlash string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(relSlash)
	}
	return relSlash
}

func isEscapingRelPath(rel string) bool {
	return rel == "" || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(rel)
}

func hashFileSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory", filePath)
	}

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
