package playbook

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"epsgen/internal/logbuf"
	"epsgen/internal/safego"
)

const (
	DefaultLogCapacity   = 256 << 10
	MaxLogTailBytes      = 256 << 10
	DefaultCommandWait   = 5 * time.Minute
	DefaultHealthWait    = 60 * time.Second
	DefaultHealthPoll    = 2 * time.Second
	DefaultConcurrency   = 4
	stopGracePeriod      = 15 * time.Second
	remoteTempPathPrefix = "/tmp/epsgen-deploy-"
)

var ErrRunNotFound = errors.New("playbook: run not found")

type Options struct {
	Concurrency  int
	CommandWait  time.Duration
	HealthWait   time.Duration
	HealthPoll   time.Duration
	LogCapacity  int
	SkipUserStep bool
	Presence     func(component string, hostID int64) bool
}

func (o Options) normalized() Options {
	if o.Concurrency <= 0 {
		o.Concurrency = DefaultConcurrency
	}
	if o.CommandWait <= 0 {
		o.CommandWait = DefaultCommandWait
	}
	if o.HealthWait <= 0 {
		o.HealthWait = DefaultHealthWait
	}
	if o.HealthPoll <= 0 {
		o.HealthPoll = DefaultHealthPoll
	}
	if o.LogCapacity <= 0 {
		o.LogCapacity = DefaultLogCapacity
	}
	return o
}

type run struct {
	mu       sync.Mutex
	status   RunStatus
	log      *logbuf.Buffer
	cancel   context.CancelFunc
	onUpdate func(RunStatus)
	done     chan struct{}
}

type Runner struct {
	mu     sync.Mutex
	runs   map[string]*run
	opts   Options
	dialer Dialer
	sem    chan struct{}
}

func NewRunner(dialer Dialer, opts Options) *Runner {
	opts = opts.normalized()
	runner := &Runner{
		runs:   map[string]*run{},
		opts:   opts,
		dialer: dialer,
	}
	runner.sem = make(chan struct{}, opts.Concurrency)
	return runner
}

func (r *Runner) Ready() bool {
	return r != nil && r.dialer != nil
}

func (r *Runner) acquire(ctx context.Context) (func(), bool) {
	select {
	case r.sem <- struct{}{}:
		return func() { <-r.sem }, true
	case <-ctx.Done():
		return func() {}, false
	}
}

func (r *Runner) Start(req RunRequest) (RunStatus, error) {
	if !r.Ready() {
		return RunStatus{}, errors.New("playbook: runner is not initialised")
	}
	if strings.TrimSpace(req.RunID) == "" {
		return RunStatus{}, errors.New("playbook: run_id is required")
	}
	if req.Component == "" {
		req.Component = "generator"
	}
	plan := planFor(req.Action)
	if len(plan) == 0 {
		return RunStatus{}, fmt.Errorf("playbook: unknown action %q", req.Action)
	}

	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	entry := &run{
		log:      logbuf.New(r.opts.LogCapacity),
		cancel:   cancel,
		onUpdate: req.OnUpdate,
		done:     make(chan struct{}),
	}
	entry.status = RunStatus{
		RunID:     req.RunID,
		HostID:    req.HostID,
		HostName:  req.HostName,
		Action:    req.Action,
		Component: req.Component,
		Status:    StatusQueued,
		Steps:     make([]StepStatus, 0, len(plan)),
		StartedAt: &now,
		UpdatedAt: now,
	}
	for _, step := range plan {
		entry.status.Steps = append(entry.status.Steps, StepStatus{
			Name:   step.name,
			Title:  step.title,
			Status: StatusQueued,
		})
	}

	r.mu.Lock()
	if _, exists := r.runs[req.RunID]; exists {
		r.mu.Unlock()
		cancel()
		return RunStatus{}, fmt.Errorf("playbook: run %s is already active", req.RunID)
	}
	r.runs[req.RunID] = entry
	r.mu.Unlock()

	safego.Go("executor deploy "+req.RunID, func() { r.execute(ctx, entry, req, plan) })

	return entry.snapshot(), nil
}

func (r *Runner) Status(runID string) (RunStatus, bool) {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, false
	}
	return entry.snapshot(), true
}

func (r *Runner) Stop(runID string) (RunStatus, error) {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	entry.markCancelling()
	entry.cancel()
	select {
	case <-entry.done:
	case <-time.After(stopGracePeriod):
	}
	return entry.snapshot(), nil
}

func (r *Runner) StopAll() {
	r.mu.Lock()
	entries := make([]*run, 0, len(r.runs))
	for _, entry := range r.runs {
		entries = append(entries, entry)
	}
	r.mu.Unlock()
	for _, entry := range entries {
		entry.markCancelling()
		entry.cancel()
	}
	for _, entry := range entries {
		select {
		case <-entry.done:
		case <-time.After(stopGracePeriod):
		}
	}
}

func (r *Runner) ActiveRuns() []RunStatus {
	r.mu.Lock()
	entries := make([]*run, 0, len(r.runs))
	for _, entry := range r.runs {
		entries = append(entries, entry)
	}
	r.mu.Unlock()
	out := make([]RunStatus, 0, len(entries))
	for _, entry := range entries {
		status := entry.snapshot()
		if !IsTerminal(status.Status) {
			out = append(out, status)
		}
	}
	return out
}

func (r *Runner) Subscribe(runID string, buffer int) Subscription {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return Subscription{Cancel: func() {}}
	}
	lines, cancel := entry.log.Subscribe(buffer)
	status := entry.snapshot()
	return Subscription{
		Tail:     entry.log.Tail(MaxLogTailBytes),
		Lines:    lines,
		Cancel:   cancel,
		Terminal: IsTerminal(status.Status),
		Found:    true,
	}
}

func (r *Runner) PruneFinished(olderThan time.Duration) {
	threshold := time.Now().UTC().Add(-olderThan)
	r.mu.Lock()
	stale := make([]*run, 0)
	for id, entry := range r.runs {
		status := entry.snapshot()
		if !IsTerminal(status.Status) {
			continue
		}
		if status.FinishedAt != nil && status.FinishedAt.After(threshold) {
			continue
		}
		stale = append(stale, entry)
		delete(r.runs, id)
	}
	r.mu.Unlock()
	for _, entry := range stale {
		entry.log.CloseSubscribers()
	}
}

func (e *run) snapshot() RunStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	status := e.status.clone()
	status.LogTail = e.log.Tail(MaxLogTailBytes)
	return status
}

func (e *run) update(mutate func(*RunStatus)) {
	e.mu.Lock()
	mutate(&e.status)
	e.status.UpdatedAt = time.Now().UTC()
	snapshot := e.status.clone()
	e.mu.Unlock()
	snapshot.LogTail = e.log.Tail(MaxLogTailBytes)
	if e.onUpdate != nil {
		e.onUpdate(snapshot)
	}
}

func (e *run) updateStep(index int, mutate func(*StepStatus)) {
	e.update(func(status *RunStatus) {
		if index < 0 || index >= len(status.Steps) {
			return
		}
		mutate(&status.Steps[index])
	})
}

func (e *run) markCancelling() {
	e.update(func(status *RunStatus) {
		if IsTerminal(status.Status) {
			return
		}
		status.Error = "остановлено пользователем"
	})
}

func (e *run) finalize() {
	now := time.Now().UTC()
	e.update(func(status *RunStatus) {
		failed := 0
		cancelled := 0
		for i := range status.Steps {
			switch status.Steps[i].Status {
			case StatusFailed:
				failed++
			case StatusCancelled:
				cancelled++
			case StatusQueued, StatusRunning:
				status.Steps[i].Status = StatusCancelled
				finishStep(&status.Steps[i])
				cancelled++
			}
		}
		switch {
		case failed > 0:
			status.Status = StatusFailed
		case cancelled > 0:
			status.Status = StatusCancelled
		default:
			status.Status = StatusSucceeded
		}
		status.FinishedAt = &now
	})
	summary := e.snapshot()
	e.logf("итог: %s", summary.Status)
	e.log.CloseSubscribers()
}

func (e *run) logf(format string, args ...any) {
	line := fmt.Sprintf("%s %s", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
	e.log.WriteLine(line)
}

func finishStep(step *StepStatus) {
	if step.FinishedAt == nil {
		now := time.Now().UTC()
		step.FinishedAt = &now
	}
}

func sleepCtx(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
