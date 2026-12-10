package mole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// StatusSnapshot collects a one-shot JSON system status snapshot via status.exe --json.
func (s *Service) StatusSnapshot(ctx context.Context) (json.RawMessage, error) {
	statusExe := filepath.Join(s.paths.BinDir, "status.exe")
	if err := s.verifyFile(statusExe); err != nil {
		return nil, fmt.Errorf("verify status binary: %w", err)
	}

	stdout, stderr, exitCode, err := s.runner(ctx, true, statusExe, []string{"--json"}, nil, nil, nil)
	if err != nil {
		return nil, formatCommandError("status.exe --json", stderr, exitCode, err)
	}

	trimmed := bytes.TrimSpace(bytes.TrimPrefix(stdout, []byte{0xEF, 0xBB, 0xBF}))
	if !json.Valid(trimmed) {
		return nil, errors.New("status.exe --json returned invalid JSON")
	}
	return json.RawMessage(trimmed), nil
}

// StreamStatus continuously streams NDJSON metrics from status.exe --watch until ctx is cancelled.
func (s *Service) StreamStatus(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error {
	statusExe := filepath.Join(s.paths.BinDir, "status.exe")
	if err := s.verifyFile(statusExe); err != nil {
		return fmt.Errorf("verify status binary: %w", err)
	}

	interval = strings.TrimSpace(interval)
	if interval == "" {
		interval = "1s"
	}
	dur, err := time.ParseDuration(interval)
	if err != nil || dur <= 0 {
		return fmt.Errorf("invalid status interval %q", interval)
	}

	args := []string{"--watch", "--interval=" + interval}
	_, stderr, exitCode, runErr := s.runner(ctx, true, statusExe, args, nil, nil, func(line string) {
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		if trimmed == "" || !json.Valid([]byte(trimmed)) {
			return
		}
		if onSnapshot != nil {
			onSnapshot(json.RawMessage(trimmed))
		}
	})
	if runErr != nil {
		return formatCommandError("status.exe --watch", stderr, exitCode, runErr)
	}
	return nil
}
