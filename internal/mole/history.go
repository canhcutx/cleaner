package mole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
)

const (
	defaultHistoryLimit = 20
	maxHistoryLimit     = 200
)

// History executes upstream `bin/history.ps1 -Json` with UTF-8 stdout encoding
// after verifying the script's SHA-256 digest.
func (s *Service) History(ctx context.Context, limit int) (json.RawMessage, error) {
	historyScript := filepath.Join(s.resolveEngineDir(), "bin", "history.ps1")
	if err := s.verifyEngineScript(historyScript); err != nil {
		return nil, fmt.Errorf("verify history script: %w", err)
	}

	if limit < 0 {
		return nil, fmt.Errorf("history limit must be >= 0, got %d", limit)
	}
	if limit == 0 {
		limit = defaultHistoryLimit
	}
	if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}

	// Pass historyScript and limit via environment variables into a constant,
	// argument-free script block so spaces or PowerShell metacharacters in
	// appRoot are never re-parsed as shell code by powershell.exe -Command.
	psArgs := []string{
		"-NoLogo",
		"-NoProfile",
		"-ExecutionPolicy", "Bypass",
		"-Command",
		`& { [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false); & $env:MOLE_HISTORY_SCRIPT -Json -Limit ([int]$env:MOLE_HISTORY_LIMIT) }`,
	}
	env := []string{
		"MOLE_HISTORY_SCRIPT=" + historyScript,
		"MOLE_HISTORY_LIMIT=" + strconv.Itoa(limit),
	}

	stdout, stderr, exitCode, err := s.runner(ctx, true, s.powershellExe, psArgs, nil, env, nil)
	if err != nil {
		return nil, formatCommandError("history.ps1", stderr, exitCode, err)
	}

	trimmed := bytes.TrimSpace(bytes.TrimPrefix(stdout, []byte{0xEF, 0xBB, 0xBF}))
	if !json.Valid(trimmed) {
		return nil, errors.New("history.ps1 returned invalid JSON")
	}
	return json.RawMessage(trimmed), nil
}
