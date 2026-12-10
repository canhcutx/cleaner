package jobs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const createNoWindow uint32 = 0x08000000

// RunHiddenCommand executes exe hidden (CREATE_NO_WINDOW = 0x08000000) with optional
// Win32 Job Object containment, stdin input, environment overrides, and streaming stdout lines.
func RunHiddenCommand(
	ctx context.Context,
	useJobObject bool,
	exe string,
	args []string,
	stdin []byte,
	env []string,
	onLine func(string),
) (stdout []byte, stderr []byte, exitCode int, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(exe) == "" {
		return nil, nil, -1, errors.New("executable path is empty")
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, -1, ctxErr
	}

	cmd := buildHiddenCmd(ctx, exe, args, stdin, env)

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	var lw *lineEmitter
	if onLine != nil {
		lw = newLineEmitter(&stdoutBuf, onLine)
		cmd.Stdout = lw
	} else {
		cmd.Stdout = &stdoutBuf
	}

	// Bound pipe wait if a non-JobObject child spawns an orphan holding stdio open.
	cmd.WaitDelay = 2 * time.Second

	var job *winJobObject
	var assignMu sync.Mutex
	var cancelTriggered atomic.Bool

	if useJobObject {
		job, err = newKillOnCloseJobObject()
		if err != nil {
			return nil, nil, -1, err
		}
		defer func() { _ = job.Close() }()

		cmd.Cancel = func() error {
			cancelTriggered.Store(true)
			assignMu.Lock()
			defer assignMu.Unlock()

			termErr := job.TerminateAndClose(1)
			if cmd.Process != nil {
				if killErr := cmd.Process.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) && termErr == nil {
					termErr = killErr
				}
			}
			return termErr
		}
	} else {
		cmd.Cancel = func() error {
			cancelTriggered.Store(true)
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return nil
		}
	}

	assignMu.Lock()
	startErr := cmd.Start()
	if startErr != nil {
		assignMu.Unlock()
		return nil, nil, -1, startErr
	}
	var assignErr error
	if job != nil && cmd.Process != nil {
		assignErr = job.AssignProcess(cmd.Process.Pid)
	}
	assignMu.Unlock()

	if assignErr != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), -1, assignErr
	}

	waitErr := cmd.Wait()
	if lw != nil {
		lw.Flush()
	}

	exitCode = 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	} else if waitErr != nil {
		exitCode = -1
	}

	if cancelTriggered.Load() && ctx.Err() != nil {
		if exitCode == 0 {
			exitCode = -1
		}
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), exitCode, ctx.Err()
	}
	if waitErr != nil {
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), exitCode, waitErr
	}
	return stdoutBuf.Bytes(), stderrBuf.Bytes(), exitCode, nil
}

func buildHiddenCmd(ctx context.Context, exe string, args []string, stdin []byte, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
	}
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if len(env) > 0 {
		cmd.Env = mergeEnv(os.Environ(), env)
	}
	return cmd
}

func mergeEnv(base, overrides []string) []string {
	merged := make([]string, 0, len(base)+len(overrides))
	index := make(map[string]int, len(base)+len(overrides))

	add := func(entry string) {
		eq := strings.IndexByte(entry, '=')
		if eq <= 0 {
			merged = append(merged, entry)
			return
		}
		key := strings.ToUpper(entry[:eq])
		if pos, exists := index[key]; exists {
			merged[pos] = entry
			return
		}
		index[key] = len(merged)
		merged = append(merged, entry)
	}

	for _, e := range base {
		add(e)
	}
	for _, e := range overrides {
		add(e)
	}
	return merged
}

// lineEmitter captures raw stdout bytes into rawBuf while streaming arbitrarily long
// '\n'-delimited lines to onLine without Scanner token size limits.
type lineEmitter struct {
	rawBuf  *bytes.Buffer
	lineBuf []byte
	onLine  func(string)
}

func newLineEmitter(rawBuf *bytes.Buffer, onLine func(string)) *lineEmitter {
	return &lineEmitter{
		rawBuf: rawBuf,
		onLine: onLine,
	}
}

func (l *lineEmitter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	_, _ = l.rawBuf.Write(p)

	start := 0
	for i, b := range p {
		if b == '\n' {
			l.lineBuf = append(l.lineBuf, p[start:i]...)
			line := strings.TrimRight(string(l.lineBuf), "\r")
			l.lineBuf = l.lineBuf[:0]
			l.onLine(line)
			start = i + 1
		}
	}
	if start < len(p) {
		l.lineBuf = append(l.lineBuf, p[start:]...)
	}
	return len(p), nil
}

func (l *lineEmitter) Flush() {
	if len(l.lineBuf) == 0 {
		return
	}
	line := strings.TrimRight(string(l.lineBuf), "\r")
	l.lineBuf = l.lineBuf[:0]
	l.onLine(line)
}
