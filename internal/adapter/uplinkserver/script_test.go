package uplinkserver_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/node"
	"epsgen/internal/node/scriptrun"
	"epsgen/internal/scriptrunner"
)

type fakeRun struct {
	request scriptrunner.RunRequest
	status  scriptrunner.RunStatus
	lines   chan string
	output  chan []byte
	done    chan struct{}
}

type fakeRunner struct {
	mu      sync.Mutex
	runs    map[string]*fakeRun
	input   bytes.Buffer
	resized [2]int
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{runs: map[string]*fakeRun{}}
}

func (f *fakeRunner) Enabled() bool { return true }

func (f *fakeRunner) Start(req scriptrunner.RunRequest) (scriptrunner.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run := &fakeRun{
		request: req,
		status:  scriptrunner.RunStatus{RunID: req.RunID, ScriptName: req.ScriptName, Status: scriptrunner.StatusRunning},
		lines:   make(chan string, 16),
		output:  make(chan []byte, 16),
		done:    make(chan struct{}),
	}
	f.runs[req.RunID] = run
	return run.status, nil
}

func (f *fakeRunner) run(id string) *fakeRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[id]
}

func (f *fakeRunner) finish(id string, notify bool) {
	f.mu.Lock()
	run := f.runs[id]
	run.status.Status = scriptrunner.StatusSucceeded
	status := run.status
	onFinish := run.request.OnFinish
	f.mu.Unlock()
	close(run.lines)
	close(run.done)
	if notify && onFinish != nil {
		onFinish(status)
	}
}

func (f *fakeRunner) Stop(id string) (scriptrunner.RunStatus, error) {
	run := f.run(id)
	if run == nil {
		return scriptrunner.RunStatus{}, errors.New("run not found")
	}
	return run.status, nil
}

func (f *fakeRunner) StopAll() {}

func (f *fakeRunner) Status(id string) (scriptrunner.RunStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run, ok := f.runs[id]
	if !ok {
		return scriptrunner.RunStatus{}, false
	}
	return run.status, true
}

func (f *fakeRunner) Subscribe(id string, _ int) (string, <-chan string, func(), bool, bool) {
	run := f.run(id)
	if run == nil {
		return "", nil, func() {}, false, false
	}
	return "tail line\n", run.lines, func() {}, false, true
}

func (f *fakeRunner) Attach(id string, _ int) scriptrunner.TerminalAttachment {
	run := f.run(id)
	if run == nil {
		return scriptrunner.TerminalAttachment{Cancel: func() {}}
	}
	return scriptrunner.TerminalAttachment{
		Scrollback: []byte("$ "),
		Output:     run.output,
		Done:       run.done,
		Cancel:     func() {},
		Found:      true,
	}
}

func (f *fakeRunner) Write(_ string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.input.Write(data)
	return nil
}

func (f *fakeRunner) Resize(_ string, cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resized = [2]int{cols, rows}
	return nil
}

func (f *fixture) runScriptRunner(t *testing.T, fake *fakeRunner) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		node.Run(ctx, node.Options{ConsoleURL: f.url, TLS: f.clientTLS(t, "epsgen-script-runner"), Label: "test-runner"},
			scriptrun.NewRole(fake))
	}()
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func receive[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
	var zero T
	return zero
}

func TestScriptRunsThroughUplink(t *testing.T) {
	f := newFixture(t)
	fake := newFakeRunner()
	f.runScriptRunner(t, fake)
	waitFor(t, "the runner to connect", func() bool { return f.scripts.Enabled() })

	finished := make(chan domainscript.RunStatus, 1)
	content := bytes.Repeat([]byte("print('x')\n"), 200_000)
	status, err := f.scripts.Start(domainscript.RunRequest{
		RunID:      "run-1",
		ScriptName: "demo",
		Entrypoint: "main.py",
		Files:      []domainscript.File{{Name: "main.py", Content: content}},
		OnFinish:   func(status domainscript.RunStatus) { finished <- status },
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if status.Status != scriptrunner.StatusRunning {
		t.Fatalf("Start() = %+v, want running", status)
	}
	if got := fake.run("run-1").request.Files; len(got) != 1 || !bytes.Equal(got[0].Content, content) {
		t.Fatal("script files did not reach the runner intact")
	}

	subscription := f.scripts.Subscribe("run-1", 16)
	if !subscription.Found || subscription.Tail != "tail line\n" {
		t.Fatalf("Subscribe() = %+v, want the tail of a live run", subscription)
	}
	fake.run("run-1").lines <- "hello from the script"
	if line := receive(t, "a log line", subscription.Lines); line != "hello from the script" {
		t.Fatalf("log line = %q", line)
	}

	attachment := f.scripts.Attach("run-1", 16)
	if !attachment.Found || string(attachment.Scrollback) != "$ " {
		t.Fatalf("Attach() = %+v, want the terminal scrollback", attachment)
	}
	fake.run("run-1").output <- []byte("prompt> ")
	if chunk := receive(t, "terminal output", attachment.Output); string(chunk) != "prompt> " {
		t.Fatalf("terminal output = %q", chunk)
	}
	if err := f.scripts.Write("run-1", []byte("yes\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := f.scripts.Resize("run-1", 120, 40); err != nil {
		t.Fatalf("Resize() error = %v", err)
	}
	fake.mu.Lock()
	input, resized := fake.input.String(), fake.resized
	fake.mu.Unlock()
	if input != "yes\n" || resized != [2]int{120, 40} {
		t.Fatalf("runner got input %q and size %v", input, resized)
	}

	fake.finish("run-1", true)
	if final := receive(t, "the finish notification", finished); final.Status != scriptrunner.StatusSucceeded {
		t.Fatalf("OnFinish status = %+v, want succeeded", final)
	}
	receive(t, "the terminal to close", attachment.Done)
	for range subscription.Lines {
	}
}

func TestMissedFinishIsRecoveredOnReconnect(t *testing.T) {
	f := newFixture(t)
	fake := newFakeRunner()
	stop := f.runScriptRunner(t, fake)
	waitFor(t, "the runner to connect", func() bool { return f.scripts.Enabled() })

	finished := make(chan domainscript.RunStatus, 1)
	if _, err := f.scripts.Start(domainscript.RunRequest{
		RunID:    "run-lost",
		OnFinish: func(status domainscript.RunStatus) { finished <- status },
	}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	stop()
	waitFor(t, "the console to notice the drop", func() bool { return !f.scripts.Enabled() })
	fake.finish("run-lost", false)

	f.runScriptRunner(t, fake)
	if final := receive(t, "the recovered finish", finished); final.Status != scriptrunner.StatusSucceeded {
		t.Fatalf("OnFinish status = %+v, want succeeded after the reconnect", final)
	}
}
