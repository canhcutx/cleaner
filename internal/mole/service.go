package mole

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/security"
)

const (
	defaultPowerShellExe = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	bridgeEventPrefix    = "@@MOLE_EVENT@@"
	bridgeResultPrefix   = "@@MOLE_RESULT@@"
)

type cmdRunnerFunc func(
	ctx context.Context,
	useJobObject bool,
	exe string,
	args []string,
	stdin []byte,
	env []string,
	onLine func(string),
) (stdout []byte, stderr []byte, exitCode int, err error)

// Service wraps verified execution of Mole's PowerShell bridges and Go CLI binaries.
type Service struct {
	paths         config.Paths
	verifier      *security.Verifier
	powershellExe string
	runner        cmdRunnerFunc
	startExplorer func(path string) error
}

// NewService constructs a Mole Service using paths and an integrity verifier.
func NewService(paths config.Paths, verifier *security.Verifier) *Service {
	return &Service{
		paths:         paths,
		verifier:      verifier,
		powershellExe: defaultPowerShellExe,
		runner:        jobs.RunHiddenCommand,
		startExplorer: defaultRevealInExplorer,
	}
}

func (s *Service) verifyFile(absPath string) error {
	if s == nil || s.verifier == nil {
		return errors.New("integrity verifier is not configured")
	}
	return s.verifier.VerifyFile(absPath)
}

// verifyEngineScript verifies both the entry script and every manifest-tracked
// script under engine/ so dot-sourced helpers cannot be tampered after startup.
func (s *Service) verifyEngineScript(scriptPath string) error {
	if err := s.verifyFile(scriptPath); err != nil {
		return err
	}
	if s.verifier != nil {
		if err := s.verifier.VerifyPrefix("engine/"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resolveEngineDir() string {
	candidates := []string{
		s.paths.EngineDir,
		filepath.Join(s.paths.AppRoot, "upstream", "mole-windows"),
	}
	for _, dir := range candidates {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, "lib", "core", "base.ps1")); err == nil && !info.IsDir() {
			return dir
		}
	}
	return s.paths.EngineDir
}

func (s *Service) bridgeScriptPath(name string) string {
	return filepath.Join(s.paths.BridgeDir, name)
}

func formatCommandError(label string, stderr []byte, exitCode int, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	errDetail := strings.TrimSpace(string(stderr))
	if errDetail != "" {
		return fmt.Errorf("%s failed (exit %d): %s: %w", label, exitCode, errDetail, err)
	}
	return fmt.Errorf("%s failed (exit %d): %w", label, exitCode, err)
}

func (s *Service) runPowerShellBridge(
	ctx context.Context,
	useJobObject bool,
	sta bool,
	bridgeName string,
	bridgeArgs []string,
	emit func(jobs.Event),
	out any,
) error {
	scriptPath := s.bridgeScriptPath(bridgeName)
	if err := s.verifyEngineScript(scriptPath); err != nil {
		return fmt.Errorf("verify bridge %s: %w", bridgeName, err)
	}

	psArgs := make([]string, 0, 7+len(bridgeArgs))
	psArgs = append(psArgs, "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass")
	if sta {
		psArgs = append(psArgs, "-STA")
	}
	psArgs = append(psArgs, "-File", scriptPath)
	psArgs = append(psArgs, bridgeArgs...)

	parser := newBridgeStreamParser(emit)
	_, stderr, exitCode, runErr := s.runner(ctx, useJobObject, s.powershellExe, psArgs, nil, nil, parser.Feed)
	if runErr != nil {
		return formatCommandError(bridgeName, stderr, exitCode, runErr)
	}

	if err := parser.Decode(out); err != nil {
		return fmt.Errorf("%s result decode: %w", bridgeName, err)
	}
	return nil
}

func (s *Service) runMutatingBridgeWithItemsFile(
	ctx context.Context,
	bridgeName string,
	action string,
	fileFlag string,
	tempPrefix string,
	items []string,
	cancelFile string,
	emit func(jobs.Event),
	out any,
) (ran bool, err error) {
	return s.runBridgeWithItemsFile(
		ctx,
		false,
		bridgeName,
		action,
		fileFlag,
		tempPrefix,
		items,
		nil,
		cancelFile,
		emit,
		out,
	)
}

func (s *Service) runBridgeWithItemsFile(
	ctx context.Context,
	useJobObject bool,
	bridgeName string,
	action string,
	fileFlag string,
	tempPrefix string,
	items []string,
	extraArgs []string,
	cancelFile string,
	emit func(jobs.Event),
	out any,
) (ran bool, err error) {
	if len(items) == 0 {
		return false, nil
	}

	itemsFile, cleanup, err := writeTempJSON(tempPrefix, items)
	if err != nil {
		return false, err
	}
	defer cleanup()

	args := []string{
		"-Action", action,
		fileFlag, itemsFile,
		"-EngineDir", s.resolveEngineDir(),
	}
	args = append(args, extraArgs...)
	if strings.TrimSpace(cancelFile) != "" {
		args = append(args, "-CancelFile", cancelFile)
	}

	if err := s.runPowerShellBridge(ctx, useJobObject, false, bridgeName, args, emit, out); err != nil {
		return false, err
	}
	return true, nil
}

// PickFolder opens a native STA Windows FolderBrowserDialog and returns the selected path,
// or an empty string with nil error if the user cancelled.
func (s *Service) PickFolder(ctx context.Context, title string) (string, error) {
	if strings.TrimSpace(title) == "" {
		title = "Select folder"
	}
	var res struct {
		Path      string `json:"path"`
		Cancelled bool   `json:"cancelled"`
	}
	if err := s.runPowerShellBridge(
		ctx,
		true,
		true,
		"pick_folder.ps1",
		[]string{"-Title", title},
		nil,
		&res,
	); err != nil {
		return "", err
	}
	if res.Cancelled {
		return "", nil
	}
	return res.Path, nil
}

type bridgeStreamParser struct {
	mu        sync.Mutex
	emit      func(jobs.Event)
	resultRaw string
	hasResult bool
}

func newBridgeStreamParser(emit func(jobs.Event)) *bridgeStreamParser {
	return &bridgeStreamParser{emit: emit}
}

func (p *bridgeStreamParser) Feed(line string) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
	if trimmed == "" {
		return
	}
	if strings.HasPrefix(trimmed, bridgeEventPrefix) {
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, bridgeEventPrefix))
		if ev, ok := parseBridgeEvent(payload); ok && p.emit != nil {
			p.emit(ev)
		}
		return
	}
	if strings.HasPrefix(trimmed, bridgeResultPrefix) {
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, bridgeResultPrefix))
		p.mu.Lock()
		p.resultRaw = payload
		p.hasResult = true
		p.mu.Unlock()
	}
}

func (p *bridgeStreamParser) Decode(out any) error {
	p.mu.Lock()
	raw := p.resultRaw
	hasResult := p.hasResult
	p.mu.Unlock()

	if !hasResult || strings.TrimSpace(raw) == "" {
		return errors.New("bridge exited without @@MOLE_RESULT@@ payload")
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(raw), out)
}

func parseBridgeLines(lines []string, emit func(jobs.Event), out any) error {
	parser := newBridgeStreamParser(emit)
	for _, line := range lines {
		parser.Feed(line)
	}
	return parser.Decode(out)
}

func parseBridgeEvent(payload string) (jobs.Event, bool) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(payload), &raw); err != nil {
		return jobs.Event{}, false
	}

	var ev jobs.Event
	if t, ok := raw["type"].(string); ok {
		ev.Type = t
	}
	if ev.Type == "" {
		ev.Type = "progress"
	}
	if msg, ok := raw["message"].(string); ok {
		ev.Message = msg
	}
	if ts, ok := raw["timestamp"].(string); ok {
		ev.Timestamp = ts
	}
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if data, ok := raw["data"]; ok && data != nil {
		ev.Data = data
	} else {
		extra := make(map[string]any)
		for k, v := range raw {
			if k != "type" && k != "message" && k != "timestamp" && k != "data" {
				extra[k] = v
			}
		}
		if len(extra) > 0 {
			ev.Data = extra
		}
	}
	return ev, true
}

func writeTempJSON(prefix string, payload any) (string, func(), error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return "", func() {}, fmt.Errorf("encode %s JSON: %w", prefix, err)
	}
	f, err := os.CreateTemp("", prefix+"-*.json")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temp file for %s: %w", prefix, err)
	}
	path := f.Name()
	cleanup := func() {
		_ = os.Remove(path)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("write temp file for %s: %w", prefix, err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("close temp file for %s: %w", prefix, err)
	}
	return path, cleanup, nil
}
