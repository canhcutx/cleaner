package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"mole-desktop/internal/security"
)

const testPowerShellExe = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`

func isProcessAlive(t *testing.T, pid int) bool {
	t.Helper()
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)

	var exitCode uint32
	if err := windows.GetExitCodeProcess(h, &exitCode); err != nil {
		return false
	}
	if exitCode != processStillActive {
		return false
	}
	ev, waitErr := windows.WaitForSingleObject(h, 0)
	return waitErr == nil && ev == uint32(windows.WAIT_TIMEOUT)
}

func TestManagerStoresVerifierAndAllowsNil(t *testing.T) {
	v := security.NewVerifier(t.TempDir(), security.Manifest{})
	m1 := NewManager(v)
	if m1.Verifier() != v {
		t.Fatalf("expected Verifier() to return injected verifier")
	}

	m2 := NewManager(nil)
	if m2.Verifier() != nil {
		t.Fatalf("expected nil Verifier(), got %v", m2.Verifier())
	}
}

func TestJobManagerMutatingLockBlocksConcurrentMutating(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	startedA := make(chan struct{})
	releaseA := make(chan struct{})

	snapA, err := m.Start("clean", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		close(startedA)
		<-releaseA
		return "done-a", nil
	})
	if err != nil {
		t.Fatalf("start mutating job A failed: %v", err)
	}
	if snapA.State != StateRunning {
		t.Fatalf("expected StateRunning, got %s", snapA.State)
	}

	<-startedA

	active := m.ActiveMutating()
	if active == nil || active.ID != snapA.ID {
		t.Fatalf("expected ActiveMutating() to return job A (%s), got %+v", snapA.ID, active)
	}

	// Starting a second mutating job B must fail with ErrMutatingJobActive.
	snapB, err := m.Start("purge", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return "should-not-run", nil
	})
	if !errors.Is(err, ErrMutatingJobActive) {
		t.Fatalf("expected ErrMutatingJobActive, got snap=%+v err=%v", snapB, err)
	}

	// Starting a read-only job C must succeed concurrently while A is running.
	snapC, err := m.Start("analyze", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		if cancelFile != "" {
			return nil, fmt.Errorf("expected empty cancelFile for read-only job, got %q", cancelFile)
		}
		return "done-c", nil
	})
	if err != nil {
		t.Fatalf("start concurrent read-only job C failed: %v", err)
	}

	chC, _, unsubC := m.Subscribe(snapC.ID)
	defer unsubC()
	for range chC {
	}

	gotC := m.Get(snapC.ID)
	if gotC == nil || gotC.State != StateCompleted || gotC.Result != "done-c" {
		t.Fatalf("expected job C completed with done-c, got %+v", gotC)
	}

	// Release A and confirm mutating lock clears.
	chA, _, unsubA := m.Subscribe(snapA.ID)
	defer unsubA()
	close(releaseA)
	for range chA {
	}

	gotA := m.Get(snapA.ID)
	if gotA == nil || gotA.State != StateCompleted || gotA.Result != "done-a" {
		t.Fatalf("expected job A completed with done-a, got %+v", gotA)
	}
	if activeAfter := m.ActiveMutating(); activeAfter != nil {
		t.Fatalf("expected ActiveMutating() == nil after completion, got %+v", activeAfter)
	}

	// Starting mutating job D after A finishes must now succeed.
	snapD, err := m.Start("purge", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return "done-d", nil
	})
	if err != nil {
		t.Fatalf("expected mutating job D after lock release to succeed, got %v", err)
	}
	chD, _, unsubD := m.Subscribe(snapD.ID)
	defer unsubD()
	for range chD {
	}
	if gotD := m.Get(snapD.ID); gotD == nil || gotD.State != StateCompleted {
		t.Fatalf("expected job D completed, got %+v", gotD)
	}
}

func TestJobManagerCooperativeCancelAndMutatingLock(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	step1Started := make(chan struct{})
	allowStep1Finish := make(chan struct{})

	var capturedCancelFile string
	var ctxErrDuringStep1 error
	step2Executed := false

	snap, err := m.Start("clean", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		capturedCancelFile = cancelFile
		if cancelFile == "" {
			return nil, errors.New("expected non-empty cancelFile for mutating job")
		}
		if _, statErr := os.Stat(cancelFile); !os.IsNotExist(statErr) {
			return nil, fmt.Errorf("expected cancelFile %q not to exist before Cancel()", cancelFile)
		}

		emit(Event{Type: "step", Message: "step 1 started"})
		close(step1Started)
		<-allowStep1Finish

		// Context must NOT be cancelled mid-step for mutating jobs.
		ctxErrDuringStep1 = ctx.Err()

		// Check cooperative cancel sentinel between step 1 and step 2.
		if _, statErr := os.Stat(cancelFile); statErr == nil {
			emit(Event{Type: "cancelled_remaining", Message: "stopped cleanly after step 1"})
			return map[string]int{"steps_done": 1}, nil
		}

		step2Executed = true
		return map[string]int{"steps_done": 2}, nil
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	<-step1Started

	if err := m.Cancel(snap.ID); err != nil {
		t.Fatalf("Cancel(%s) failed: %v", snap.ID, err)
	}

	// Cancel file must now exist on disk, and CancelRequested must be true while job is still running step 1.
	if _, statErr := os.Stat(capturedCancelFile); statErr != nil {
		t.Fatalf("expected cancelFile %q to be created on disk, stat err: %v", capturedCancelFile, statErr)
	}
	mid := m.Get(snap.ID)
	if mid == nil || !mid.CancelRequested || mid.State != StateRunning {
		t.Fatalf("expected running job with CancelRequested=true, got %+v", mid)
	}

	ch, _, unsub := m.Subscribe(snap.ID)
	defer unsub()
	close(allowStep1Finish)
	for range ch {
	}

	if ctxErrDuringStep1 != nil {
		t.Fatalf("mutating job ctx was cancelled mid-step: %v", ctxErrDuringStep1)
	}
	if step2Executed {
		t.Fatalf("step 2 must be skipped after cooperative cancel")
	}

	finalSnap := m.Get(snap.ID)
	if finalSnap == nil {
		t.Fatalf("Get(%s) returned nil", snap.ID)
	}
	if finalSnap.State != StateCancelledRemaining {
		t.Fatalf("expected StateCancelledRemaining, got %s (err=%q)", finalSnap.State, finalSnap.Error)
	}
	if !finalSnap.CancelRequested {
		t.Fatalf("expected CancelRequested=true on final snapshot")
	}
	if finalSnap.Error != "" {
		t.Fatalf("expected empty Error on clean cooperative cancel, got %q", finalSnap.Error)
	}
	if finalSnap.FinishedAt == "" {
		t.Fatalf("expected FinishedAt to be set")
	}

	// Temp cancelFile must be removed after job finishes.
	if _, statErr := os.Stat(capturedCancelFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected cancelFile %q to be cleaned up, stat err=%v", capturedCancelFile, statErr)
	}

	// LastResult(module) must retain the snapshot across "tab switches".
	last := m.LastResult("clean")
	if last == nil || last.ID != snap.ID || last.State != StateCancelledRemaining {
		t.Fatalf("expected LastResult(clean) to retain cancelled_remaining snapshot, got %+v", last)
	}
	resMap, ok := last.Result.(map[string]int)
	if !ok || resMap["steps_done"] != 1 {
		t.Fatalf("expected partial result steps_done=1 in LastResult, got %#v", last.Result)
	}
	if m.ActiveMutating() != nil {
		t.Fatalf("expected mutating lock to be released after cooperative cancel")
	}
}

func TestJobManagerCooperativeCancelSentinelErrorAndFailureStates(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	// Case 1: Returning ErrCooperativeCancel produces StateCancelledRemaining.
	s1, err := m.Start("uninstall", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return "partial-uninstall", ErrCooperativeCancel
	})
	if err != nil {
		t.Fatalf("start uninstall job failed: %v", err)
	}
	ch1, _, unsub1 := m.Subscribe(s1.ID)
	defer unsub1()
	for range ch1 {
	}
	got1 := m.Get(s1.ID)
	if got1 == nil || got1.State != StateCancelledRemaining || got1.Error != "" || got1.Result != "partial-uninstall" {
		t.Fatalf("expected StateCancelledRemaining with partial result, got %+v", got1)
	}

	// Case 2: Returning a real error produces StateFailed and releases lock.
	s2, err := m.Start("optimize", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return nil, errors.New("dism exit 87")
	})
	if err != nil {
		t.Fatalf("start optimize job failed: %v", err)
	}
	ch2, _, unsub2 := m.Subscribe(s2.ID)
	defer unsub2()
	for range ch2 {
	}
	got2 := m.Get(s2.ID)
	if got2 == nil || got2.State != StateFailed || !strings.Contains(got2.Error, "dism exit 87") {
		t.Fatalf("expected StateFailed with error, got %+v", got2)
	}
	if m.ActiveMutating() != nil {
		t.Fatalf("expected ActiveMutating() == nil after failure")
	}

	// Case 3: Panic inside job recovers cleanly to StateFailed and releases lock.
	s3, err := m.Start("purge", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		panic("boom")
	})
	if err != nil {
		t.Fatalf("start panic job failed: %v", err)
	}
	ch3, _, unsub3 := m.Subscribe(s3.ID)
	defer unsub3()
	for range ch3 {
	}
	got3 := m.Get(s3.ID)
	if got3 == nil || got3.State != StateFailed || !strings.Contains(got3.Error, "boom") {
		t.Fatalf("expected StateFailed after panic recovery, got %+v", got3)
	}
	if m.ActiveMutating() != nil {
		t.Fatalf("expected ActiveMutating() == nil after panic")
	}
}

func TestJobManagerReadOnlyHardCancelViaJobObject(t *testing.T) {
	if _, err := os.Stat(testPowerShellExe); err != nil {
		t.Skipf("powershell.exe not available at %s: %v", testPowerShellExe, err)
	}

	m := NewManager(nil)
	defer m.Shutdown()

	// Spawn a PowerShell child that itself starts a PowerShell grandchild inheriting stdout,
	// prints READY:<grandchildPID>, and sleeps 30s.
	psScript := `$psi = New-Object System.Diagnostics.ProcessStartInfo
$psi.FileName = 'C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
$psi.Arguments = '-NoLogo -NoProfile -NonInteractive -Command "Start-Sleep -Seconds 30"'
$psi.UseShellExecute = $false
$psi.CreateNoWindow = $true
$child = [System.Diagnostics.Process]::Start($psi)
Write-Output ("READY:" + $child.Id)
[Console]::Out.Flush()
Start-Sleep -Seconds 30`

	readyPIDCh := make(chan int, 1)

	snap, err := m.Start("analyze", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		args := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", psScript}
		_, _, exitCode, runErr := RunHiddenCommand(ctx, true, testPowerShellExe, args, nil, nil, func(line string) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "READY:") {
				var pid int
				_, _ = fmt.Sscanf(line, "READY:%d", &pid)
				select {
				case readyPIDCh <- pid:
				default:
				}
				emit(Event{Type: "ready", Message: line, Data: pid})
			}
		})
		return map[string]int{"exit_code": exitCode}, runErr
	})
	if err != nil {
		t.Fatalf("start read-only powershell job failed: %v", err)
	}

	var grandchildPID int
	select {
	case grandchildPID = <-readyPIDCh:
	case <-time.After(10 * time.Second):
		_ = m.Cancel(snap.ID)
		t.Fatalf("timed out waiting for PowerShell child+grandchild to become READY")
	}
	if grandchildPID <= 0 {
		_ = m.Cancel(snap.ID)
		t.Fatalf("invalid grandchild PID %d", grandchildPID)
	}
	if !isProcessAlive(t, grandchildPID) {
		_ = m.Cancel(snap.ID)
		t.Fatalf("expected grandchild PID %d to be alive before Cancel", grandchildPID)
	}

	ch, _, unsub := m.Subscribe(snap.ID)
	defer unsub()

	cancelStart := time.Now()
	if err := m.Cancel(snap.ID); err != nil {
		t.Fatalf("Cancel(%s) failed: %v", snap.ID, err)
	}

	select {
	case _, ok := <-ch:
		for ok {
			_, ok = <-ch
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("read-only job did not terminate within 2s after Cancel")
	}
	elapsed := time.Since(cancelStart)
	if elapsed >= 2*time.Second {
		t.Fatalf("expected hard cancel in <2s, took %v", elapsed)
	}

	got := m.Get(snap.ID)
	if got == nil || got.State != StateCancelled || !got.CancelRequested {
		t.Fatalf("expected StateCancelled with CancelRequested=true, got %+v", got)
	}

	// Give OS a tiny moment if needed, then verify grandchild process was killed (zero orphans).
	deadline := time.Now().Add(500 * time.Millisecond)
	for isProcessAlive(t, grandchildPID) && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if isProcessAlive(t, grandchildPID) {
		t.Fatalf("grandchild PID %d survived Win32 Job Object termination", grandchildPID)
	}
}

func TestJobManagerLastResultPreservedAndNeverClobberedByBlockedStart(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	if got := m.LastResult("clean"); got != nil {
		t.Fatalf("expected nil LastResult before any job ran, got %+v", got)
	}

	sClean, err := m.Start("clean", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return "clean-preview-v1", nil
	})
	if err != nil {
		t.Fatalf("start clean preview failed: %v", err)
	}
	ch1, _, unsub1 := m.Subscribe(sClean.ID)
	defer unsub1()
	for range ch1 {
	}

	// Start active mutating job in "purge".
	started := make(chan struct{})
	release := make(chan struct{})
	sPurge, err := m.Start("purge", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		close(started)
		<-release
		return "purge-done", nil
	})
	if err != nil {
		t.Fatalf("start purge failed: %v", err)
	}
	<-started

	// Attempt blocked mutating start in "clean"; must fail and MUST NOT overwrite clean's LastResult.
	if _, err := m.Start("clean", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return "clobber", nil
	}); !errors.Is(err, ErrMutatingJobActive) {
		t.Fatalf("expected ErrMutatingJobActive, got %v", err)
	}

	cleanLast := m.LastResult("clean")
	if cleanLast == nil || cleanLast.ID != sClean.ID || cleanLast.Result != "clean-preview-v1" {
		t.Fatalf("clean LastResult was lost or clobbered: %+v", cleanLast)
	}

	close(release)
	ch2, _, unsub2 := m.Subscribe(sPurge.ID)
	defer unsub2()
	for range ch2 {
	}

	if purgeLast := m.LastResult("purge"); purgeLast == nil || purgeLast.Result != "purge-done" {
		t.Fatalf("expected purge LastResult = purge-done, got %+v", purgeLast)
	}
	if cleanLast2 := m.LastResult("clean"); cleanLast2 == nil || cleanLast2.Result != "clean-preview-v1" {
		t.Fatalf("clean LastResult changed after purge ran: %+v", cleanLast2)
	}
}

func TestJobManagerSubscribeReplayAndSlowSubscriber(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	phase1Done := make(chan struct{})
	allowPhase2 := make(chan struct{})

	snap, err := m.Start("clean", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		emit(Event{Type: "log", Message: "init-1"})
		emit(Event{Type: "log", Message: "init-2"})
		close(phase1Done)
		<-allowPhase2

		// Emit high volume to stress slow subscriber without blocking.
		for i := 0; i < 400; i++ {
			emit(Event{Type: "progress", Message: fmt.Sprintf("item-%d", i)})
		}
		return "ok", nil
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	<-phase1Done

	// Slow subscriber that never drains its channel.
	slowCh, slowReplay, slowUnsub := m.Subscribe(snap.ID)
	if len(slowReplay) != 2 {
		t.Fatalf("expected 2 replay events for slow subscriber, got %d", len(slowReplay))
	}
	_ = slowCh // intentionally never read until unsub/finish

	// Healthy subscriber.
	ch, replay, unsub := m.Subscribe(snap.ID)
	if len(replay) != 2 || replay[0].Message != "init-1" || replay[1].Message != "init-2" {
		t.Fatalf("unexpected replay events: %+v", replay)
	}
	for _, ev := range replay {
		if ev.Timestamp == "" {
			t.Fatalf("expected auto-populated Timestamp on %+v", ev)
		}
	}

	var received []Event
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ev := range ch {
			received = append(received, ev)
		}
	}()

	close(allowPhase2)

	doneWait := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneWait)
	}()

	select {
	case <-doneWait:
	case <-time.After(3 * time.Second):
		t.Fatalf("healthy subscriber timed out; slow subscriber may have deadlocked emit")
	}

	// Idempotent unsub calls must never panic.
	unsub()
	unsub()
	slowUnsub()
	slowUnsub()

	if len(received) == 0 {
		t.Fatalf("expected live events after replay")
	}
	if received[0].Message != "item-0" {
		t.Fatalf("expected first live event after replay to be item-0, got %+v", received[0])
	}

	// Subscribing after completion returns full replay and an already-closed channel.
	postCh, postReplay, postUnsub := m.Subscribe(snap.ID)
	defer postUnsub()
	if len(postReplay) != 402 {
		t.Fatalf("expected 402 buffered Logs on completed job, got %d", len(postReplay))
	}
	if _, ok := <-postCh; ok {
		t.Fatalf("expected closed channel when subscribing to completed job")
	}

	// Subscribing to unknown job returns closed channel and nil replay.
	unkCh, unkReplay, unkUnsub := m.Subscribe("does-not-exist")
	defer unkUnsub()
	if len(unkReplay) != 0 {
		t.Fatalf("expected empty replay for unknown job, got %+v", unkReplay)
	}
	if _, ok := <-unkCh; ok {
		t.Fatalf("expected closed channel for unknown job")
	}

	if err := m.Cancel("does-not-exist"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expected ErrJobNotFound, got %v", err)
	}
}

func TestJobManagerShutdownClosesReadOnlyJobsOnly(t *testing.T) {
	if _, err := os.Stat(testPowerShellExe); err != nil {
		t.Skipf("powershell.exe not available at %s: %v", testPowerShellExe, err)
	}

	m := NewManager(nil)

	roStarted := make(chan struct{})
	roSnap, err := m.Start("status", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		close(roStarted)
		_, _, _, runErr := RunHiddenCommand(ctx, true, testPowerShellExe, []string{
			"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 30",
		}, nil, nil, nil)
		return nil, runErr
	})
	if err != nil {
		t.Fatalf("start read-only job failed: %v", err)
	}
	<-roStarted

	mutStarted := make(chan struct{})
	allowMutFinish := make(chan struct{})
	var mutCtxErr error
	mutSnap, err := m.Start("clean", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		close(mutStarted)
		<-allowMutFinish
		mutCtxErr = ctx.Err()
		return "mut-finished", nil
	})
	if err != nil {
		t.Fatalf("start mutating job failed: %v", err)
	}
	<-mutStarted

	// Allow mutating job to finish shortly after Shutdown starts, while read-only job is terminated by Shutdown.
	time.AfterFunc(150*time.Millisecond, func() {
		close(allowMutFinish)
	})

	shutdownStart := time.Now()
	m.Shutdown()
	if time.Since(shutdownStart) >= 3*time.Second {
		t.Fatalf("Shutdown took too long (%v)", time.Since(shutdownStart))
	}

	gotRO := m.Get(roSnap.ID)
	if gotRO == nil || gotRO.State != StateCancelled {
		t.Fatalf("expected read-only job to be StateCancelled on Shutdown, got %+v", gotRO)
	}

	// Wait briefly for mutating job goroutine to finish cleanly.
	mutCh, _, mutUnsub := m.Subscribe(mutSnap.ID)
	defer mutUnsub()
	for range mutCh {
	}
	gotMut := m.Get(mutSnap.ID)
	if gotMut == nil || gotMut.State != StateCompleted || mutCtxErr != nil {
		t.Fatalf("expected mutating job not to be killed on Shutdown, got snap=%+v ctxErr=%v", gotMut, mutCtxErr)
	}

	// New starts after Shutdown must fail cleanly.
	if _, err := m.Start("analyze", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		return nil, nil
	}); !errors.Is(err, ErrManagerShuttingDown) {
		t.Fatalf("expected ErrManagerShuttingDown after Shutdown, got %v", err)
	}
}

func TestRunHiddenCommandStreamsUTF8LongLineStdinEnvAndExitCode(t *testing.T) {
	if _, err := os.Stat(testPowerShellExe); err != nil {
		t.Skipf("powershell.exe not available at %s: %v", testPowerShellExe, err)
	}

	// Verify CREATE_NO_WINDOW (0x08000000) is always configured on the underlying exec.Cmd.
	cmd := buildHiddenCmd(context.Background(), testPowerShellExe, []string{"-NoLogo"}, nil, []string{"MOLE_TEST_ENV=1"})
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags != createNoWindow {
		t.Fatalf("expected CreationFlags=0x%08x (CREATE_NO_WINDOW), got %+v", createNoWindow, cmd.SysProcAttr)
	}

	// Verify UTF-8 Vietnamese path round-trip via stdin, env override (keeping SystemRoot/PATH),
	// long >100KB stdout line, stderr capture, and explicit exit code.
	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "echo_test.ps1")
	psBody := `[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$inText = [Console]::In.ReadToEnd().Trim()
Write-Output ("ENV=" + $env:MOLE_TEST_ENV)
Write-Output ("STDIN=" + $inText)
Write-Output ("LONG=" + ('x' * 90000))
[Console]::Error.WriteLine("ERR_LINE")
exit 7
`
	if err := os.WriteFile(scriptPath, []byte(psBody), 0o600); err != nil {
		t.Fatalf("write temp script: %v", err)
	}

	vietnamesePath := `C:\Users\Nguyễn Văn A\Tài liệu\Dự án`
	var lines []string
	var linesMu sync.Mutex

	stdout, stderr, exitCode, err := RunHiddenCommand(
		context.Background(),
		true,
		testPowerShellExe,
		[]string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath},
		[]byte(vietnamesePath),
		[]string{"MOLE_TEST_ENV=việt_nam_ok"},
		func(line string) {
			linesMu.Lock()
			lines = append(lines, line)
			linesMu.Unlock()
		},
	)

	if err == nil {
		t.Fatalf("expected non-nil error for exit code 7")
	}
	if exitCode != 7 {
		t.Fatalf("expected exitCode=7, got %d (err=%v, stderr=%s)", exitCode, err, string(stderr))
	}
	if !strings.Contains(string(stderr), "ERR_LINE") {
		t.Fatalf("expected stderr to contain ERR_LINE, got %q", string(stderr))
	}
	if !strings.Contains(string(stdout), "STDIN="+vietnamesePath) {
		t.Fatalf("expected stdout to preserve Vietnamese UTF-8 path, got %q", string(stdout))
	}

	linesMu.Lock()
	defer linesMu.Unlock()
	if len(lines) != 3 {
		t.Fatalf("expected 3 streamed lines, got %d: %v", len(lines), lines)
	}
	if lines[0] != "ENV=việt_nam_ok" {
		t.Fatalf("unexpected line[0]: %q", lines[0])
	}
	if lines[1] != "STDIN="+vietnamesePath {
		t.Fatalf("unexpected line[1]: %q", lines[1])
	}
	if len(lines[2]) != len("LONG=")+90000 {
		t.Fatalf("expected 90005-byte long line without Scanner truncation, got len=%d", len(lines[2]))
	}
}

func TestJobManagerListIsolationAndIdempotentCancelAfterFinish(t *testing.T) {
	m := NewManager(nil)
	defer m.Shutdown()

	s1, err := m.Start("analyze", KindReadOnly, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		emit(Event{Type: "info", Message: "scan-1"})
		return "r1", nil
	})
	if err != nil {
		t.Fatalf("start s1 failed: %v", err)
	}
	ch1, _, unsub1 := m.Subscribe(s1.ID)
	defer unsub1()
	for range ch1 {
	}

	s2, err := m.Start("clean", KindMutating, func(ctx context.Context, cancelFile string, emit func(Event)) (any, error) {
		emit(Event{Type: "info", Message: "clean-1"})
		return "r2", nil
	})
	if err != nil {
		t.Fatalf("start s2 failed: %v", err)
	}
	ch2, _, unsub2 := m.Subscribe(s2.ID)
	defer unsub2()
	for range ch2 {
	}

	// Cancelling already-completed jobs must be a no-op and preserve StateCompleted.
	if err := m.Cancel(s1.ID); err != nil {
		t.Fatalf("cancel completed s1 failed: %v", err)
	}
	if err := m.Cancel(s2.ID); err != nil {
		t.Fatalf("cancel completed s2 failed: %v", err)
	}

	listed := m.List()
	if len(listed) != 2 || listed[0].ID != s1.ID || listed[1].ID != s2.ID {
		t.Fatalf("unexpected List() output: %+v", listed)
	}
	if listed[0].State != StateCompleted || listed[1].State != StateCompleted {
		t.Fatalf("expected StateCompleted preserved after post-finish Cancel, got %+v", listed)
	}

	// Mutating returned snapshot slice must not affect manager's stored logs.
	listed[0].Logs[0].Message = "mutated-externally"
	if got := m.Get(s1.ID); got == nil || len(got.Logs) != 1 || got.Logs[0].Message != "scan-1" {
		t.Fatalf("manager internal logs were mutated via snapshot: %+v", got)
	}
}

func TestRunHiddenCommandPreCancelledAndEnvMerge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, code, err := RunHiddenCommand(ctx, true, testPowerShellExe, []string{"-Command", "exit 0"}, nil, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for pre-cancelled ctx, got %v", err)
	}
	if code != -1 {
		t.Fatalf("expected exitCode=-1 for pre-cancelled ctx, got %d", code)
	}

	if _, _, _, err := RunHiddenCommand(context.Background(), false, "   ", nil, nil, nil, nil); err == nil {
		t.Fatalf("expected error for empty exe path")
	}

	merged := mergeEnv([]string{"=C:=C:\\", "Path=C:\\Windows", "MOLE_KEY=old"}, []string{"path=D:\\Bin", "mole_key=new", "EXTRA=1"})
	var pathCount, keyCount int
	var gotKey, gotPath, gotDrive, gotExtra string
	for _, entry := range merged {
		if entry == "=C:=C:\\" {
			gotDrive = entry
		}
		eq := strings.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToUpper(entry[:eq])
		switch k {
		case "PATH":
			pathCount++
			gotPath = entry[eq+1:]
		case "MOLE_KEY":
			keyCount++
			gotKey = entry[eq+1:]
		case "EXTRA":
			gotExtra = entry[eq+1:]
		}
	}
	if gotDrive != "=C:=C:\\" {
		t.Fatalf("expected Windows drive entry preserved, got %v", merged)
	}
	if pathCount != 1 || gotPath != `D:\Bin` {
		t.Fatalf("expected single case-insensitive Path override, got count=%d val=%q", pathCount, gotPath)
	}
	if keyCount != 1 || gotKey != "new" {
		t.Fatalf("expected single case-insensitive MOLE_KEY override, got count=%d val=%q", keyCount, gotKey)
	}
	if gotExtra != "1" {
		t.Fatalf("expected EXTRA=1, got %q", gotExtra)
	}
}
