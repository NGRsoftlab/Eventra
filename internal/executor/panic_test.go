package executor

import (
	"context"
	"errors"
	"io"
	"log"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
	"epsgen/internal/safego"
)

func mutePanicLog(t *testing.T) {
	t.Helper()
	previous := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(previous) })
}

func TestRunSurvivesPanickingRender(t *testing.T) {
	mutePanicLog(t)

	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error { return nil }}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	reported := make(chan error, 1)
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "panicky", Protocol: "syslog", Transport: "udp"},
		Sources:     []SourceConfig{runnerTestSource("boom", "syslog", "udp", 100, 0)},
		Workers:     1,
		SendTimeout: time.Millisecond,
		Stats:       NewStats(),
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string { panic("render exploded") },
		Error: func(err error, _ SourceConfig, _ int) {
			select {
			case reported <- err:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	select {
	case got := <-reported:
		var panicErr *safego.PanicError
		if !errors.As(got, &panicErr) {
			t.Fatalf("reported error = %v (%T), want *safego.PanicError", got, got)
		}
	default:
		t.Fatal("panicking render was not reported through the Error hook")
	}
}

func TestAssignmentPanicIsRecordedAndReleasesStop(t *testing.T) {
	mutePanicLog(t)

	assignment := &Assignment{
		id:        "panicky",
		name:      "panicky",
		stats:     NewStats(),
		startedAt: time.Now().UTC(),
		cancel:    func() {},
		done:      make(chan struct{}),
	}

	var recorded atomic.Bool
	safego.GoWith("test assignment", func() {
		defer close(assignment.done)
		panic("assignment exploded")
	}, func(err error) {
		assignment.recordError(err, SourceConfig{}, 0)
		recorded.Store(true)
	})

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		assignment.stop(context.Background())
	}()

	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not return after the assignment goroutine panicked")
	}

	deadline := time.Now().Add(time.Second)
	for !recorded.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !recorded.Load() {
		t.Fatal("panic was not recorded on the assignment")
	}
	if assignment.errors.Total() == 0 {
		t.Fatal("assignment error tracker did not see the panic")
	}
}

func TestStopGivesUpOnCancelledContext(t *testing.T) {
	mutePanicLog(t)

	assignment := &Assignment{
		id:        "stuck",
		name:      "stuck",
		stats:     NewStats(),
		startedAt: time.Now().UTC(),
		cancel:    func() {},
		done:      make(chan struct{}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		assignment.stop(ctx)
	}()

	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("stop blocked on an assignment that never drains")
	}
}

func TestStopWaitsForCleanDrain(t *testing.T) {
	mutePanicLog(t)

	cancelled := make(chan struct{})
	assignment := &Assignment{
		id:        "clean",
		name:      "clean",
		stats:     NewStats(),
		startedAt: time.Now().UTC(),
		cancel:    func() { close(cancelled) },
		done:      make(chan struct{}),
	}

	go func() {
		<-cancelled
		time.Sleep(20 * time.Millisecond)
		close(assignment.done)
	}()

	assignment.stop(context.Background())

	select {
	case <-assignment.done:
	default:
		t.Fatal("stop returned before the assignment finished draining")
	}
}
