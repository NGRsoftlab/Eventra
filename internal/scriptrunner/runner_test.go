package scriptrunner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func dockerAvailable() bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}").Run() == nil
}

func TestContainerNameForRunSanitizesInput(t *testing.T) {
	got := containerNameForRun("run-abc/123 weird:id")
	if !strings.HasPrefix(got, containerNamePrefix) {
		t.Fatalf("expected prefix %q in %q", containerNamePrefix, got)
	}
	if strings.ContainsAny(got, "/: ") {
		t.Fatalf("name should not contain shell-unsafe chars: %q", got)
	}
}

func TestContainerNameForRunPrefixMatchesCleanupFilter(t *testing.T) {
	name := containerNameForRun("run-deadbeef")
	if !strings.HasPrefix(name, containerNamePrefix) {
		t.Fatalf("container name %q must start with %q", name, containerNamePrefix)
	}
}

func TestRunnerMultiFileImport(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping docker integration test in -short mode")
	}
	if !dockerAvailable() {
		t.Skip("docker daemon not reachable")
	}

	runner := NewRunner()
	if !runner.Enabled() {
		t.Skip("runner reports docker unavailable")
	}

	runID := "test-" + randomToken(t)
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerNameForRun(runID)).Run()
	})

	done := make(chan RunStatus, 1)
	_, err := runner.Start(RunRequest{
		RunID:          runID,
		ScriptName:     "multi-file-test",
		PythonVersion:  "3.12",
		CPUCores:       0.5,
		MemMB:          128,
		TimeoutMinutes: 2,
		Entrypoint:     "src/main.py",
		Files: []ScriptFile{
			{
				Name: "src/main.py",
				Content: []byte(`from util import greet
print(greet("scriptrunner"))
`),
			},
			{
				Name: "src/util.py",
				Content: []byte(`def greet(name: str) -> str:
    return f"hello, {name}"
`),
			},
		},
		OnFinish: func(s RunStatus) { done <- s },
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	select {
	case finalStatus := <-done:
		if finalStatus.Status != StatusSucceeded {
			t.Fatalf("status = %q (exit=%v, err=%q), want %q\nlog tail:\n%s",
				finalStatus.Status,
				exitOrNil(finalStatus.ExitCode),
				finalStatus.Error,
				StatusSucceeded,
				finalStatus.LogTail,
			)
		}
		if !strings.Contains(finalStatus.LogTail, "hello, scriptrunner") {
			t.Fatalf("expected greeting in log, got: %q", finalStatus.LogTail)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("timed out waiting for multi-file run to finish (image pull may have stalled)")
	}
}

func TestRunnerThreeFileImportChain(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping docker integration test in -short mode")
	}
	if !dockerAvailable() {
		t.Skip("docker daemon not reachable")
	}

	runner := NewRunner()
	if !runner.Enabled() {
		t.Skip("runner reports docker unavailable")
	}

	runID := "test-" + randomToken(t)
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerNameForRun(runID)).Run()
	})

	done := make(chan RunStatus, 1)
	_, err := runner.Start(RunRequest{
		RunID:         runID,
		ScriptName:    "chain-test",
		PythonVersion: "3.12",
		CPUCores:      0.5,
		MemMB:         128,
		Entrypoint:    "main.py",
		Files: []ScriptFile{
			{Name: "main.py", Content: []byte("from a import answer\nprint(answer())\n")},
			{Name: "a.py", Content: []byte("from b import deeper\ndef answer():\n    return deeper() + 1\n")},
			{Name: "b.py", Content: []byte("def deeper():\n    return 41\n")},
		},
		OnFinish: func(s RunStatus) { done <- s },
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	select {
	case finalStatus := <-done:
		if finalStatus.Status != StatusSucceeded {
			t.Fatalf("status = %q, log:\n%s", finalStatus.Status, finalStatus.LogTail)
		}
		if !strings.Contains(finalStatus.LogTail, "42") {
			t.Fatalf("expected '42' in log, got: %q", finalStatus.LogTail)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("timed out waiting for chain run to finish")
	}
}

func TestRunnerInteractiveInput(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping docker integration test in -short mode")
	}
	if !dockerAvailable() {
		t.Skip("docker daemon not reachable")
	}

	runner := NewRunner()
	runID := "test-" + randomToken(t)
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerNameForRun(runID)).Run()
	})
	done := make(chan RunStatus, 1)
	_, err := runner.Start(RunRequest{
		RunID:         runID,
		ScriptName:    "interactive-test",
		PythonVersion: "3.12",
		CPUCores:      0.5,
		MemMB:         128,
		Entrypoint:    "main.py",
		Files: []ScriptFile{{
			Name:    "main.py",
			Content: []byte("value = input('value: ')\nprint('got:' + value)\n"),
		}},
		OnFinish: func(status RunStatus) { done <- status },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := runner.Write(runID, []byte("hello\r")); err != nil {
		t.Fatalf("write: %v", err)
	}

	select {
	case status := <-done:
		if status.Status != StatusSucceeded || !strings.Contains(status.LogTail, "got:hello") {
			t.Fatalf("status = %s, error = %q, log = %q", status.Status, status.Error, status.LogTail)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("interactive run timed out")
	}
}

func randomToken(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(buf)
}

func exitOrNil(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
