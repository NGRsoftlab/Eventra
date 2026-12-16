package script

import (
	"strings"
	"testing"
)

func newScript(files []File, mutate func(*Script)) (Script, error) {
	item := Script{Name: "ok", Files: files}
	if mutate != nil {
		mutate(&item)
	}
	return New(item)
}

func mainFile() []File {
	return []File{{Name: "main.py", Content: []byte("print(1)")}}
}

func TestNewRejectsEmptyName(t *testing.T) {
	_, err := New(Script{Files: mainFile()})
	if err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("expected name error, got %v", err)
	}
}

func TestNewRejectsBadNameChars(t *testing.T) {
	_, err := newScript(mainFile(), func(item *Script) { item.Name = "bad name with spaces" })
	if err == nil {
		t.Fatal("expected error for bad name")
	}
}

func TestNewRejectsUnsupportedPython(t *testing.T) {
	_, err := newScript(mainFile(), func(item *Script) { item.PythonVersion = "2.7" })
	if err == nil || !strings.Contains(err.Error(), "python_version") {
		t.Fatalf("expected python_version error, got %v", err)
	}
}

func TestNewAllowsScriptWithoutFiles(t *testing.T) {
	item, err := newScript(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(item.Files) != 0 || item.Entrypoint != "" {
		t.Fatalf("empty script = %+v", item)
	}
}

func TestPickEntrypointPrefersMainPy(t *testing.T) {
	files := []File{
		{Name: "src/worker.py", Content: []byte("print(1)")},
		{Name: "src/main.py", Content: []byte("print(2)")},
		{Name: "notes.txt", Content: []byte("text")},
	}
	if name := PickEntrypoint(files); name != "src/main.py" {
		t.Fatalf("entrypoint = %q", name)
	}
	files = append(files, File{Name: "main.py", Content: []byte("print(3)")})
	if name := PickEntrypoint(files); name != "main.py" {
		t.Fatalf("entrypoint = %q", name)
	}
	if name := PickEntrypoint([]File{{Name: "client.crt", Content: []byte{0, 1}}}); name != "" {
		t.Fatalf("entrypoint = %q, want empty", name)
	}
}

func TestNewAllowsScriptWithoutFilesKeepsEntrypointEmpty(t *testing.T) {
	item, err := newScript(nil, func(script *Script) { script.Entrypoint = "main.py" })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.Entrypoint != "" {
		t.Fatalf("entrypoint = %q, want empty", item.Entrypoint)
	}
}

func TestNewAllowsMoreThanFiveFiles(t *testing.T) {
	files := mainFile()
	for index := 0; index < 10; index++ {
		files = append(files, File{Name: "f" + string(rune('a'+index)) + ".xml"})
	}
	if _, err := newScript(files, nil); err != nil {
		t.Fatalf("unexpected file count error: %v", err)
	}
}

func TestNewRejectsDuplicateFile(t *testing.T) {
	_, err := newScript([]File{{Name: "main.py"}, {Name: "main.py", Content: []byte("print(2)")}}, nil)
	if err == nil || !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestNewRejectsEntrypointMissingFromFiles(t *testing.T) {
	_, err := newScript(mainFile(), func(item *Script) { item.Entrypoint = "other.py" })
	if err == nil || !strings.Contains(err.Error(), "not among") {
		t.Fatalf("expected entrypoint error, got %v", err)
	}
}

func TestNewAllowsArbitrarySupportingFile(t *testing.T) {
	_, err := newScript(append(mainFile(), File{Name: "client.crt", Content: []byte{0, 1, 2}}), nil)
	if err != nil {
		t.Fatalf("unexpected supporting file error: %v", err)
	}
}

func TestNewAllowsNestedFilesAndEntrypoint(t *testing.T) {
	_, err := newScript([]File{
		{Name: "src/main.py", Content: []byte("from lib.value import VALUE")},
		{Name: "src/lib/value.py", Content: []byte("VALUE = 42")},
	}, func(item *Script) { item.Entrypoint = "src/main.py" })
	if err != nil {
		t.Fatalf("unexpected nested file error: %v", err)
	}
}

func TestNewRejectsUnsafeFilePaths(t *testing.T) {
	for _, name := range []string{"../main.py", "/main.py", "src//main.py", "src/../main.py", `src\\main.py`} {
		_, err := newScript([]File{{Name: name, Content: []byte("print(1)")}}, func(item *Script) { item.Entrypoint = name })
		if err == nil {
			t.Errorf("expected %q to be rejected", name)
		}
	}
}

func TestNewRejectsFileDirectoryConflict(t *testing.T) {
	_, err := newScript([]File{
		{Name: "main.py", Content: []byte("print(1)")},
		{Name: "src", Content: []byte("file")},
		{Name: "src/value.py", Content: []byte("VALUE = 1")},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected file-directory conflict, got %v", err)
	}
}

func TestNewPreservesEmptyFileContent(t *testing.T) {
	item, err := newScript(append(mainFile(), File{Name: "empty.txt", Content: []byte{}}), nil)
	if err != nil {
		t.Fatalf("unexpected empty file error: %v", err)
	}
	if item.Files[1].Content == nil || len(item.Files[1].Content) != 0 {
		t.Fatalf("empty content = %#v", item.Files[1].Content)
	}
}

func TestNewRejectsBinaryEntrypoint(t *testing.T) {
	_, err := newScript([]File{{Name: "main.py", Content: []byte{0, 1, 2}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("expected text entrypoint error, got %v", err)
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	item, err := newScript(mainFile(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.PythonVersion != DefaultPython {
		t.Errorf("default python_version = %q, want %s", item.PythonVersion, DefaultPython)
	}
	if item.Entrypoint != DefaultEntrypoint {
		t.Errorf("default entrypoint = %q, want %s", item.Entrypoint, DefaultEntrypoint)
	}
	if item.CPUCores != DefaultCPUCores {
		t.Errorf("default cpu_cores = %v, want %d", item.CPUCores, DefaultCPUCores)
	}
	if item.MemMB != DefaultMemMB {
		t.Errorf("default mem_mb = %d, want %d", item.MemMB, DefaultMemMB)
	}
}

func TestNewRejectsCPUOverLimit(t *testing.T) {
	_, err := newScript(mainFile(), func(item *Script) { item.CPUCores = 64 })
	if err == nil || !strings.Contains(err.Error(), "cpu_cores") {
		t.Fatalf("expected cpu_cores error, got %v", err)
	}
}

func TestNewRejectsRequirementsTooLarge(t *testing.T) {
	huge := strings.Repeat("requests==2.31.0\n", MaxRequirements/16+5)
	_, err := newScript(mainFile(), func(item *Script) { item.Requirements = huge })
	if err == nil || !strings.Contains(err.Error(), "requirements") {
		t.Fatalf("expected requirements size error, got %v", err)
	}
}

func TestNewNormalizesEnvironment(t *testing.T) {
	item, err := newScript(mainFile(), func(item *Script) {
		item.Environment = []EnvironmentVariable{
			{Enabled: true, Name: " PORT ", Value: "8443"},
			{Enabled: false, Name: "DEBUG", Value: "1"},
			{},
		}
	})
	if err != nil {
		t.Fatalf("unexpected environment error: %v", err)
	}
	if len(item.Environment) != 2 || item.Environment[0].Name != "PORT" || item.Environment[1].Enabled {
		t.Fatalf("environment = %+v", item.Environment)
	}
}

func TestNewRejectsInvalidEnvironment(t *testing.T) {
	for _, variables := range [][]EnvironmentVariable{
		{{Enabled: true, Name: "BAD-NAME", Value: "1"}},
		{{Enabled: true, Name: "PORT", Value: "1"}, {Enabled: true, Name: "PORT", Value: "2"}},
		{{Enabled: true, Name: "TERM", Value: "dumb"}},
	} {
		_, err := newScript(mainFile(), func(item *Script) { item.Environment = variables })
		if err == nil || !strings.Contains(err.Error(), "environment") {
			t.Fatalf("expected environment error for %+v, got %v", variables, err)
		}
	}
}

func TestParseArguments(t *testing.T) {
	arguments, err := ParseArguments(`--host 0.0.0.0 --title "hello world" 'empty value' "" escaped\ value`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := []string{"--host", "0.0.0.0", "--title", "hello world", "empty value", "", "escaped value"}
	if len(arguments) != len(want) {
		t.Fatalf("arguments = %#v", arguments)
	}
	for index := range want {
		if arguments[index] != want[index] {
			t.Fatalf("arguments[%d] = %q, want %q", index, arguments[index], want[index])
		}
	}
}

func TestParseArgumentsRejectsUnclosedQuote(t *testing.T) {
	_, err := ParseArguments(`--title "unfinished`)
	if err == nil || !strings.Contains(err.Error(), "arguments") {
		t.Fatalf("expected arguments error, got %v", err)
	}
}

func TestTruncateLogTailKeepsSuffix(t *testing.T) {
	value := strings.Repeat("a", 100) + "tail"
	got := TruncateLogTail(value, 50)
	if len(got) != 50 {
		t.Fatalf("len = %d, want 50", len(got))
	}
	if !strings.HasSuffix(got, "tail") {
		t.Fatalf("suffix lost: %q", got)
	}
}

func TestRunApplyMergesStatus(t *testing.T) {
	exit := 0
	run := Run{ID: "run-1", Status: StatusQueued}
	updated := run.Apply(RunStatus{Status: StatusSucceeded, ExitCode: &exit, LogTail: "done"})
	if updated.Status != StatusSucceeded || updated.ExitCode == nil || updated.LogTail != "done" {
		t.Fatalf("unexpected run: %+v", updated)
	}
	if !IsTerminal(updated.Status) {
		t.Fatal("succeeded run should be terminal")
	}
}
