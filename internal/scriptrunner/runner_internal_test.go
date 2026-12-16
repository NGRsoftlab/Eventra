package scriptrunner

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"

	"epsgen/internal/logbuf"
)

func TestVenvVolumeNameStableAndDistinct(t *testing.T) {
	a := venvVolumeName("3.12", "requests==2.31.0")
	b := venvVolumeName("3.12", "requests==2.31.0")
	if a != b {
		t.Fatalf("hash should be deterministic: %q vs %q", a, b)
	}
	if c := venvVolumeName("3.13", "requests==2.31.0"); c == a {
		t.Fatal("different python versions must produce different volumes")
	}
	if c := venvVolumeName("3.12", "requests==2.32.0"); c == a {
		t.Fatal("different requirements must produce different volumes")
	}
	if !strings.HasPrefix(a, "script-venv-") {
		t.Fatalf("unexpected prefix in %q", a)
	}
}

func TestContainerCreateArgsSeparatesEnvironmentAndArguments(t *testing.T) {
	arguments := containerCreateArgs(RunRequest{
		PythonVersion: "3.12",
		CPUCores:      0.5,
		MemMB:         128,
		Entrypoint:    "src/main.py",
		Environment:   []EnvironmentVariable{{Name: "GREETING", Value: "hello world"}},
		Arguments:     []string{"--title", "hello; rm -rf /"},
	}, "script-test")
	joined := strings.Join(arguments, "\x00")
	if !strings.Contains(joined, "-e\x00GREETING=hello world") {
		t.Fatalf("environment is missing: %#v", arguments)
	}
	if len(arguments) < 4 || arguments[len(arguments)-4] != "epsgen-script" || arguments[len(arguments)-3] != "src/main.py" || arguments[len(arguments)-2] != "--title" || arguments[len(arguments)-1] != "hello; rm -rf /" {
		t.Fatalf("entrypoint arguments are not separate: %#v", arguments)
	}
	for _, argument := range arguments {
		if strings.Contains(argument, "hello; rm -rf /") && argument != "hello; rm -rf /" {
			t.Fatalf("user argument was embedded into shell command: %q", argument)
		}
	}
}

func TestBuildWorkdirTarCreatesNestedDirectories(t *testing.T) {
	archive, err := buildWorkdirTar(RunRequest{Files: []ScriptFile{
		{Name: "src/main.py", Content: []byte("print(1)")},
		{Name: "src/lib/value.py", Content: []byte("VALUE = 1")},
	}})
	if err != nil {
		t.Fatalf("build tar: %v", err)
	}
	reader := tar.NewReader(bytes.NewReader(archive.Bytes()))
	entries := map[string]byte{}
	for {
		header, nextErr := reader.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatalf("read tar: %v", nextErr)
		}
		entries[header.Name] = header.Typeflag
	}
	for _, name := range []string{"work/", "work/src/", "work/src/lib/", "work/src/main.py", "work/src/lib/value.py"} {
		if _, ok := entries[name]; !ok {
			t.Errorf("missing tar entry %q: %#v", name, entries)
		}
	}
}

func TestBuildWorkdirTarRejectsTraversal(t *testing.T) {
	_, err := buildWorkdirTar(RunRequest{Files: []ScriptFile{{Name: "../main.py"}}})
	if err == nil {
		t.Fatal("expected traversal path to fail")
	}
}

func TestBuildWorkdirTarKeepsRootRequirementsFile(t *testing.T) {
	archive, err := buildWorkdirTar(RunRequest{
		Files: []ScriptFile{
			{Name: "main.py", Content: []byte("print(1)")},
			{Name: "requirements.txt", Content: []byte("requests==2.32.0\n")},
		},
		Requirements: "requests==2.32.0\n",
	})
	if err != nil {
		t.Fatalf("build tar: %v", err)
	}
	reader := tar.NewReader(bytes.NewReader(archive.Bytes()))
	count := 0
	var content []byte
	for {
		header, nextErr := reader.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatalf("read tar: %v", nextErr)
		}
		if header.Name != "work/requirements.txt" {
			continue
		}
		count++
		content, err = io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read requirements: %v", err)
		}
	}
	if count != 1 || string(content) != "requests==2.32.0\n" {
		t.Fatalf("requirements entries = %d, content = %q", count, content)
	}
}

func TestIsTerminal(t *testing.T) {
	for _, s := range []string{StatusSucceeded, StatusFailed, StatusTimeout, StatusCancelled} {
		if !IsTerminal(s) {
			t.Errorf("%s must be terminal", s)
		}
	}
	for _, s := range []string{StatusQueued, StatusPreparing, StatusRunning, ""} {
		if IsTerminal(s) {
			t.Errorf("%s must not be terminal", s)
		}
	}
}

func TestTerminalAttachmentReceivesOutputAndBuffersInput(t *testing.T) {
	state := &runState{
		status:      StatusRunning,
		done:        make(chan struct{}),
		logBuf:      logbuf.New(1024),
		subscribers: map[uint64]chan []byte{},
	}
	runner := &Runner{runs: map[string]*runState{"run-1": state}}
	attachment := runner.Attach("run-1", 1)
	defer attachment.Cancel()

	state.writeOutput([]byte("prompt: "))
	select {
	case output := <-attachment.Output:
		if string(output) != "prompt: " {
			t.Fatalf("output = %q", output)
		}
	default:
		t.Fatal("terminal output was not delivered")
	}
	if err := runner.Write("run-1", []byte("answer\r")); err != nil {
		t.Fatalf("write: %v", err)
	}
	state.mu.Lock()
	pending := append([]byte(nil), state.pendingInput...)
	state.mu.Unlock()
	if !bytes.Equal(pending, []byte("answer\r")) {
		t.Fatalf("pending input = %q", pending)
	}
}
