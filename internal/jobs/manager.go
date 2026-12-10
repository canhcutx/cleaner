package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mole-desktop/internal/security"
)

// JobKind distinguishes cancellable read-only scans from lock-protected mutating operations.
type JobKind string

const (
	KindReadOnly JobKind = "read_only"
	KindMutating JobKind = "mutating"
)

// JobState represents the lifecycle state of an async job.
type JobState string

const (
	StateRunning            JobState = "running"
	StateCompleted          JobState = "completed"
	StateFailed             JobState = "failed"
	StateCancelled          JobState = "cancelled"
	StateCancelledRemaining JobState = "cancelled_remaining"
)

// Event represents a single streamed progress or log entry emitted by a job.
type Event struct {
	Type      string `json:"type"`
	Message   string `json:"message,omitempty"`
	Data      any    `json:"data,omitempty"`
	Timestamp string `json:"timestamp"`
}

// JobSnapshot captures a point-in-time view of a job's state, logs, and result.
type JobSnapshot struct {
	ID              string   `json:"id"`
	Module          string   `json:"module"`
	Kind            JobKind  `json:"kind"`
	State           JobState `json:"state"`
	StartedAt       string   `json:"started_at"`
	FinishedAt      string   `json:"finished_at,omitempty"`
	CancelRequested bool     `json:"cancel_requested"`
	Result          any      `json:"result,omitempty"`
	Error           string   `json:"error,omitempty"`
	Logs            []Event  `json:"logs,omitempty"`
}

var (
	ErrMutatingJobActive   = errors.New("a mutating job is already running")
	ErrJobNotFound         = errors.New("job not found")
	ErrCooperativeCancel   = errors.New("job cancelled cooperatively")
	ErrManagerShuttingDown = errors.New("job manager is shutting down")
)

const (
	subscriberBufferSize = 128
	shutdownWaitTimeout  = 5 * time.Second
)

type subscriber struct {
	ch chan Event
}

type managedJob struct {
	snapshot    JobSnapshot
	cancel      context.CancelFunc // non-nil only for KindReadOnly
	cancelFile  string             // non-empty only for KindMutating
	subscribers map[*subscriber]struct{}

	cancelMu sync.Mutex
	finished bool
}

// Manager coordinates async read-only and mutating jobs, preserving per-module results
// and enforcing single-mutating exclusivity plus safe cancellation semantics.
type Manager struct {
	verifier *security.Verifier

	mu               sync.Mutex
	jobs             map[string]*managedJob
	order            []string
	lastByModule     map[string]*managedJob
	activeMutatingID string
	shuttingDown     bool
	seq              atomic.Uint64
	readOnlyWG       sync.WaitGroup
}

// NewManager creates a Manager backed by an optional security.Verifier.
func NewManager(verifier *security.Verifier) *Manager {
	return &Manager{
		verifier:     verifier,
		jobs:         make(map[string]*managedJob),
		lastByModule: make(map[string]*managedJob),
	}
}

// Verifier returns the security.Verifier attached to this Manager.
func (m *Manager) Verifier() *security.Verifier {
	return m.verifier
}

// Start launches an asynchronous job for module. Only one KindMutating job may run at once;
// concurrent KindMutating starts fail with ErrMutatingJobActive.
func (m *Manager) Start(
	module string,
	kind JobKind,
	fn func(ctx context.Context, cancelFile string, emit func(Event)) (any, error),
) (*JobSnapshot, error) {
	module = strings.TrimSpace(module)
	if module == "" {
		return nil, errors.New("job module is empty")
	}
	if fn == nil {
		return nil, errors.New("job function is nil")
	}
	if kind != KindReadOnly && kind != KindMutating {
		return nil, fmt.Errorf("unsupported job kind %q", kind)
	}

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, ErrManagerShuttingDown
	}
	if kind == KindMutating && m.activeMutatingID != "" {
		m.mu.Unlock()
		return nil, ErrMutatingJobActive
	}

	id := m.nextJobID(module)
	var ctx context.Context
	var cancel context.CancelFunc
	var cancelFile string

	if kind == KindReadOnly {
		ctx, cancel = context.WithCancel(context.Background())
		m.readOnlyWG.Add(1)
	} else {
		ctx = context.Background()
		cancelFile = filepath.Join(os.TempDir(), fmt.Sprintf("mole-cancel-%s.flag", id))
		_ = os.Remove(cancelFile)
		m.activeMutatingID = id
	}

	job := &managedJob{
		snapshot: JobSnapshot{
			ID:        id,
			Module:    module,
			Kind:      kind,
			State:     StateRunning,
			StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		},
		cancel:      cancel,
		cancelFile:  cancelFile,
		subscribers: make(map[*subscriber]struct{}),
	}

	m.jobs[id] = job
	m.order = append(m.order, id)
	m.lastByModule[module] = job
	initial := cloneSnapshot(job.snapshot)
	m.mu.Unlock()

	go m.runJob(job, ctx, fn)
	return &initial, nil
}

func (m *Manager) runJob(
	job *managedJob,
	ctx context.Context,
	fn func(ctx context.Context, cancelFile string, emit func(Event)) (any, error),
) {
	if job.snapshot.Kind == KindReadOnly {
		defer m.readOnlyWG.Done()
	}

	emit := func(ev Event) {
		if ev.Timestamp == "" {
			ev.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
		}
		m.mu.Lock()
		if job.snapshot.State != StateRunning {
			m.mu.Unlock()
			return
		}
		job.snapshot.Logs = append(job.snapshot.Logs, ev)
		for sub := range job.subscribers {
			deliverEventNonBlocking(sub.ch, ev)
		}
		m.mu.Unlock()
	}

	var result any
	var runErr error
	var panicVal any

	func() {
		defer func() {
			if r := recover(); r != nil {
				panicVal = r
			}
		}()
		result, runErr = fn(ctx, job.cancelFile, emit)
	}()

	if job.cancelFile != "" {
		job.cancelMu.Lock()
		job.finished = true
		_ = os.Remove(job.cancelFile)
		job.cancelMu.Unlock()
	}

	m.mu.Lock()
	job.snapshot.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	job.snapshot.Result = result

	state, errMsg := resolveTerminalState(job.snapshot.Kind, job.snapshot.CancelRequested, runErr, panicVal)
	job.snapshot.State = state
	job.snapshot.Error = errMsg

	if m.activeMutatingID == job.snapshot.ID {
		m.activeMutatingID = ""
	}
	for sub := range job.subscribers {
		delete(job.subscribers, sub)
		close(sub.ch)
	}
	cancelFn := job.cancel
	m.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
}

func resolveTerminalState(kind JobKind, cancelRequested bool, runErr error, panicVal any) (JobState, string) {
	if panicVal != nil {
		return StateFailed, fmt.Sprintf("job panicked: %v", panicVal)
	}
	if kind == KindReadOnly {
		if cancelRequested || errors.Is(runErr, context.Canceled) {
			return StateCancelled, ""
		}
		if runErr != nil {
			return StateFailed, runErr.Error()
		}
		return StateCompleted, ""
	}

	// KindMutating: cooperative cancellation finishes cleanly into StateCancelledRemaining.
	if cancelRequested {
		if runErr == nil || errors.Is(runErr, ErrCooperativeCancel) {
			return StateCancelledRemaining, ""
		}
		return StateFailed, runErr.Error()
	}
	if errors.Is(runErr, ErrCooperativeCancel) {
		return StateCancelledRemaining, ""
	}
	if runErr != nil {
		return StateFailed, runErr.Error()
	}
	return StateCompleted, ""
}

// Cancel cancels a running job: hard-kills KindReadOnly via ctx/Win32 Job Object,
// or creates the cooperative cancelFile sentinel for KindMutating without cancelling ctx.
func (m *Manager) Cancel(jobID string) error {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return ErrJobNotFound
	}
	if job.snapshot.State != StateRunning {
		m.mu.Unlock()
		return nil
	}
	job.snapshot.CancelRequested = true
	kind := job.snapshot.Kind
	cancelFn := job.cancel
	m.mu.Unlock()

	if kind == KindReadOnly {
		if cancelFn != nil {
			cancelFn()
		}
		return nil
	}

	job.cancelMu.Lock()
	defer job.cancelMu.Unlock()
	if job.finished || job.cancelFile == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(job.cancelFile), 0o755); err != nil {
		return fmt.Errorf("prepare cancel dir: %w", err)
	}
	if err := os.WriteFile(job.cancelFile, []byte("cancel\n"), 0o600); err != nil {
		return fmt.Errorf("write cancel sentinel: %w", err)
	}
	return nil
}

// Subscribe returns a live event channel, a replay slice of buffered logs up to subscription time,
// and an idempotent unsubscribe callback. Completed or unknown jobs return a closed channel.
func (m *Manager) Subscribe(jobID string) (ch <-chan Event, replay []Event, unsub func()) {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return closedEventChan(), nil, func() {}
	}
	replay = cloneEvents(job.snapshot.Logs)
	if job.snapshot.State != StateRunning {
		m.mu.Unlock()
		return closedEventChan(), replay, func() {}
	}

	sub := &subscriber{
		ch: make(chan Event, subscriberBufferSize),
	}
	job.subscribers[sub] = struct{}{}
	m.mu.Unlock()

	unsub = func() {
		m.mu.Lock()
		if _, exists := job.subscribers[sub]; exists {
			delete(job.subscribers, sub)
			close(sub.ch)
		}
		m.mu.Unlock()
	}
	return sub.ch, replay, unsub
}

// ActiveMutating returns a snapshot of the currently running KindMutating job, or nil if idle.
func (m *Manager) ActiveMutating() *JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeMutatingID == "" {
		return nil
	}
	job := m.jobs[m.activeMutatingID]
	if job == nil || job.snapshot.State != StateRunning {
		return nil
	}
	snap := cloneSnapshot(job.snapshot)
	return &snap
}

// LastResult returns the latest job snapshot retained for module, or nil if none has run.
func (m *Manager) LastResult(module string) *JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.lastByModule[strings.TrimSpace(module)]
	if job == nil {
		return nil
	}
	snap := cloneSnapshot(job.snapshot)
	return &snap
}

// Get returns a snapshot for jobID, or nil if jobID does not exist.
func (m *Manager) Get(jobID string) *JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[jobID]
	if job == nil {
		return nil
	}
	snap := cloneSnapshot(job.snapshot)
	return &snap
}

// List returns snapshots for all tracked jobs in start order.
func (m *Manager) List() []JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]JobSnapshot, 0, len(m.order))
	for _, id := range m.order {
		if job := m.jobs[id]; job != nil {
			out = append(out, cloneSnapshot(job.snapshot))
		}
	}
	return out
}

// Shutdown cancels all running KindReadOnly jobs (closing their Win32 Job Objects)
// and waits briefly for them to exit without hard-killing running KindMutating jobs.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.shuttingDown = true
	cancels := make([]context.CancelFunc, 0)
	for _, id := range m.order {
		job := m.jobs[id]
		if job == nil || job.snapshot.State != StateRunning || job.snapshot.Kind != KindReadOnly {
			continue
		}
		job.snapshot.CancelRequested = true
		if job.cancel != nil {
			cancels = append(cancels, job.cancel)
		}
	}
	m.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		m.readOnlyWG.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(shutdownWaitTimeout):
	}
}

func (m *Manager) nextJobID(module string) string {
	n := m.seq.Add(1)
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	safeMod := strings.Map(func(r rune) rune {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			return r
		default:
			return '_'
		}
	}, module)
	if len(safeMod) > 32 {
		safeMod = safeMod[:32]
	}
	return fmt.Sprintf("%s-%d-%s", safeMod, n, hex.EncodeToString(buf[:]))
}

func deliverEventNonBlocking(ch chan Event, ev Event) {
	select {
	case ch <- ev:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- ev:
		default:
		}
	}
}

func closedEventChan() <-chan Event {
	ch := make(chan Event)
	close(ch)
	return ch
}

func cloneEvents(src []Event) []Event {
	if len(src) == 0 {
		return nil
	}
	dst := make([]Event, len(src))
	copy(dst, src)
	return dst
}

func cloneSnapshot(src JobSnapshot) JobSnapshot {
	src.Logs = cloneEvents(src.Logs)
	return src
}
