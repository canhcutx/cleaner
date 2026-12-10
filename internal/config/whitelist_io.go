package config

import (
	"bytes"
	"errors"
	"os"
	"strings"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ReadWhitelist reads non-empty, non-comment entries from Mole's whitelist.txt.
func ReadWhitelist(path string) ([]string, error) {
	return readLineEntries(path)
}

// WriteWhitelist writes entries to whitelist.txt with UTF-8 BOM and trailing CRLF.
func WriteWhitelist(path string, entries []string) error {
	return writeLineEntriesBOM(path, entries)
}

// AppendWhitelist adds entry to whitelist.txt if an equivalent entry does not already exist (case-insensitive).
func AppendWhitelist(path, entry string) error {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return nil
	}

	existing, err := ReadWhitelist(path)
	if err != nil {
		return err
	}
	normNew := normalizeEntryForDedup(trimmed)
	for _, item := range existing {
		if strings.EqualFold(normalizeEntryForDedup(item), normNew) {
			return nil
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WriteWhitelist(path, []string{trimmed})
		}
		return err
	}

	// Preserve existing comments and entries when appending to an existing file.
	body := strings.TrimPrefix(string(raw), "\uFEFF")
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += trimmed + "\n"
	crlfBody := strings.ReplaceAll(body, "\n", "\r\n")

	out := make([]byte, 0, len(utf8BOM)+len(crlfBody))
	out = append(out, utf8BOM...)
	out = append(out, crlfBody...)
	return writeFileAtomic(path, out)
}

// ReadPurgePaths reads configured project scan root paths from purge_paths.txt.
func ReadPurgePaths(path string) ([]string, error) {
	return readLineEntries(path)
}

// WritePurgePaths writes project scan root paths to purge_paths.txt with UTF-8 BOM and trailing CRLF.
func WritePurgePaths(path string, paths []string) error {
	return writeLineEntriesBOM(path, paths)
}

func readLineEntries(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}

	// Strip UTF-8 BOM so PowerShell 5.1 BOM files decode cleanly without a leading U+FEFF.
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
	return entries, nil
}

func writeLineEntriesBOM(path string, entries []string) error {
	var buf bytes.Buffer
	// UTF-8 BOM is required by Windows PowerShell 5.1 Get-Content to read Vietnamese paths without mojibake.
	buf.Write(utf8BOM)
	wroteLine := false
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		buf.WriteString(trimmed)
		buf.WriteString("\r\n")
		wroteLine = true
	}
	if !wroteLine {
		buf.WriteString("\r\n")
	}
	return writeFileAtomic(path, buf.Bytes())
}

func normalizeEntryForDedup(entry string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(entry), "/", `\`)
	if len(cleaned) > 3 {
		cleaned = strings.TrimRight(cleaned, `\`)
	}
	return cleaned
}
