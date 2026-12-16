package playbook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"epsgen/internal/sshclient"
)

type refusingDialer struct {
	err   error
	calls int
}

func (d *refusingDialer) Dial(context.Context, sshclient.Target, sshclient.Actor) (*sshclient.Connection, error) {
	d.calls++
	return nil, d.err
}

func waitForTerminal(t *testing.T, runner *Runner, runID string) RunStatus {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		status, ok := runner.Status(runID)
		if ok && IsTerminal(status.Status) {
			return status
		}
		select {
		case <-deadline:
			t.Fatalf("run %s never reached a terminal status (last: %q)", runID, status.Status)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestRunFailsOnTheFirstStepAndSkipsTheRest(t *testing.T) {
	dialer := &refusingDialer{err: errors.New("connection refused")}
	runner := NewRunner(dialer, Options{})

	updates := make(chan RunStatus, 64)
	started, err := runner.Start(RunRequest{
		RunID:    "run-1",
		HostID:   7,
		HostName: "gen-1",
		Action:   ActionInstall,
		Target:   sshclient.Target{Host: "10.0.0.7", Port: 22, Username: "deploy"},
		Instance: Instance{ConsoleURL: "https://10.0.0.1:8443"},
		OnUpdate: func(status RunStatus) { updates <- status },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.Status != StatusQueued {
		t.Fatalf("initial status = %q", started.Status)
	}
	if len(started.Steps) != len(planFor(ActionInstall)) {
		t.Fatalf("steps = %d", len(started.Steps))
	}

	final := waitForTerminal(t, runner, "run-1")
	if final.Status != StatusFailed {
		t.Fatalf("final status = %q, want failed", final.Status)
	}
	if !strings.Contains(final.Error, "connection refused") {
		t.Fatalf("final error = %q", final.Error)
	}
	if final.Steps[0].Status != StatusFailed {
		t.Fatalf("connect step = %q, want failed", final.Steps[0].Status)
	}
	for _, step := range final.Steps[1:] {
		if step.Status != StatusSkipped {
			t.Fatalf("step %q = %q, want skipped", step.Name, step.Status)
		}
	}
	if final.FinishedAt == nil {
		t.Fatal("finished_at must be set")
	}
	if dialer.calls != 1 {
		t.Fatalf("dialer called %d times, want 1", dialer.calls)
	}
	if len(updates) == 0 {
		t.Fatal("OnUpdate was never called")
	}
}

func TestRunIDsAreNotReusedWhileActive(t *testing.T) {
	runner := NewRunner(&refusingDialer{err: errors.New("nope")}, Options{})
	request := RunRequest{
		RunID:    "run-dup",
		Action:   ActionStop,
		HostName: "gen-1",
		Target:   sshclient.Target{Host: "10.0.0.7", Port: 22, Username: "deploy"},
		Instance: Instance{ConsoleURL: "https://10.0.0.1:8443"},
	}
	if _, err := runner.Start(request); err != nil {
		t.Fatalf("first start: %v", err)
	}
	if _, err := runner.Start(request); err == nil {
		t.Fatal("the second start with the same run id must be refused")
	}
	waitForTerminal(t, runner, "run-dup")
}

func TestStartRejectsUnusableRequests(t *testing.T) {
	runner := NewRunner(&refusingDialer{err: errors.New("nope")}, Options{})
	if _, err := runner.Start(RunRequest{Action: ActionInstall}); err == nil {
		t.Fatal("a run without an id must be refused")
	}
	if _, err := runner.Start(RunRequest{RunID: "x", Action: "reboot"}); err == nil {
		t.Fatal("an unknown action must be refused")
	}

	var empty *Runner
	if empty.Ready() {
		t.Fatal("a nil runner is never ready")
	}
	if _, err := NewRunner(nil, Options{}).Start(RunRequest{RunID: "x", Action: ActionInstall}); err == nil {
		t.Fatal("a runner without a dialer must be refused")
	}
}

func TestSubscribeAndPruneFinished(t *testing.T) {
	runner := NewRunner(&refusingDialer{err: errors.New("nope")}, Options{})
	if _, err := runner.Start(RunRequest{
		RunID:    "run-sub",
		Action:   ActionStop,
		HostName: "gen-1",
		Target:   sshclient.Target{Host: "10.0.0.7", Port: 22, Username: "deploy"},
		Instance: Instance{ConsoleURL: "https://10.0.0.1:8443"},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitForTerminal(t, runner, "run-sub")

	subscription := runner.Subscribe("run-sub", 16)
	if !subscription.Found || !subscription.Terminal {
		t.Fatalf("subscription = %+v", subscription)
	}
	if subscription.Tail == "" {
		t.Fatal("a finished run must still carry its log tail")
	}
	subscription.Cancel()

	if missing := runner.Subscribe("nope", 16); missing.Found {
		t.Fatal("an unknown run must not be found")
	}
	if _, err := runner.Stop("nope"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("stop unknown = %v, want ErrRunNotFound", err)
	}

	runner.PruneFinished(0)
	if _, ok := runner.Status("run-sub"); ok {
		t.Fatal("the finished run should have been pruned")
	}
}

func TestBinarySourceReportsDigestAndSurvivesRewrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "epsgen-generator")
	if err := os.WriteFile(path, []byte("first"), 0o755); err != nil {
		t.Fatalf("write: %v", err)
	}
	source := NewBinarySource(path)
	if !source.Available() {
		t.Fatal("binary must be available")
	}
	first, err := source.Binary()
	if err != nil {
		t.Fatalf("binary: %v", err)
	}
	if first.SHA256 == "" || first.Size != 5 {
		t.Fatalf("binary = %+v", first)
	}
	reader, err := first.Open()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = reader.Close()

	if err := os.WriteFile(path, []byte("second-content"), 0o755); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	second, err := source.Binary()
	if err != nil {
		t.Fatalf("binary after rewrite: %v", err)
	}
	if second.SHA256 == first.SHA256 {
		t.Fatal("digest must follow the file content")
	}

	missing := NewBinarySource(filepath.Join(t.TempDir(), "absent"))
	if missing.Available() {
		t.Fatal("a missing binary is not available")
	}
	if _, err := missing.Binary(); !errors.Is(err, ErrBinaryUnavailable) {
		t.Fatalf("missing binary error = %v", err)
	}
	if NewBinarySource("").Path() != DefaultBinaryPath {
		t.Fatal("an empty path must fall back to the default")
	}
}
