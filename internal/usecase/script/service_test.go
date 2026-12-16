package script

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	domainscript "epsgen/internal/domain/script"
)

type memoryRepo struct {
	scripts     map[int64]domainscript.Script
	runs        map[string]domainscript.Run
	activeRuns  []domainscript.Run
	markCalls   int
	markReason  string
	markErr     error
	markCount   int64
	deleteCalls int
	deleted     int64
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		scripts: map[int64]domainscript.Script{
			1: {ID: 1, Name: "demo", PythonVersion: "3.12", Entrypoint: "main.py", CPUCores: 1, MemMB: 256,
				Files: []domainscript.File{{Name: "main.py", Content: []byte("print(1)")}}},
		},
		runs: map[string]domainscript.Run{},
	}
}

func (m *memoryRepo) List(context.Context) ([]domainscript.Script, error) {
	items := make([]domainscript.Script, 0, len(m.scripts))
	for _, item := range m.scripts {
		items = append(items, item)
	}
	return items, nil
}

func (m *memoryRepo) ByID(_ context.Context, id int64) (domainscript.Script, error) {
	item, ok := m.scripts[id]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	return item, nil
}

func (m *memoryRepo) Insert(_ context.Context, item domainscript.Script) (domainscript.Script, error) {
	item.ID = int64(len(m.scripts) + 1)
	m.scripts[item.ID] = item
	return item, nil
}

func (m *memoryRepo) Update(_ context.Context, id int64, item domainscript.Script) (domainscript.Script, error) {
	if _, ok := m.scripts[id]; !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	item.ID = id
	m.scripts[id] = item
	return item, nil
}

func (m *memoryRepo) Delete(_ context.Context, id int64) error {
	if _, ok := m.scripts[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.scripts, id)
	return nil
}

func (m *memoryRepo) File(_ context.Context, scriptID int64, name string) (domainscript.File, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.File{}, domain.ErrNotFound
	}
	for _, file := range item.Files {
		if file.Name == name {
			return file, nil
		}
	}
	return domainscript.File{}, domain.ErrNotFound
}

func (m *memoryRepo) PutFiles(_ context.Context, scriptID int64, files []domainscript.File, entrypoint string) (domainscript.Script, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	for _, incoming := range files {
		replaced := false
		for index := range item.Files {
			if item.Files[index].Name == incoming.Name {
				item.Files[index] = incoming
				replaced = true
				break
			}
		}
		if !replaced {
			item.Files = append(item.Files, incoming)
		}
	}
	item.Entrypoint = entrypoint
	m.scripts[scriptID] = item
	return item, nil
}

func (m *memoryRepo) DeleteFile(_ context.Context, scriptID int64, name string) (domainscript.Script, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	for index, file := range item.Files {
		if file.Name == name {
			item.Files = append(item.Files[:index], item.Files[index+1:]...)
			if len(item.Files) == 0 {
				item.Entrypoint = ""
			}
			m.scripts[scriptID] = item
			return item, nil
		}
	}
	return domainscript.Script{}, domain.ErrNotFound
}

func (m *memoryRepo) RenameFile(_ context.Context, scriptID int64, oldName, newName string, updateEntrypoint bool) (domainscript.Script, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	for index := range item.Files {
		if item.Files[index].Name == oldName {
			item.Files[index].Name = newName
			if updateEntrypoint {
				item.Entrypoint = newName
			}
			m.scripts[scriptID] = item
			return item, nil
		}
	}
	return domainscript.Script{}, domain.ErrNotFound
}

func (m *memoryRepo) DeleteDirectory(_ context.Context, scriptID int64, directory string) (domainscript.Script, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	files := make([]domainscript.File, 0, len(item.Files))
	for _, file := range item.Files {
		if !domainscript.PathInDirectory(file.Name, directory) {
			files = append(files, file)
		}
	}
	if len(files) == len(item.Files) {
		return domainscript.Script{}, domain.ErrNotFound
	}
	item.Files = files
	if len(item.Files) == 0 {
		item.Entrypoint = ""
	}
	m.scripts[scriptID] = item
	return item, nil
}

func (m *memoryRepo) RenameDirectory(_ context.Context, scriptID int64, oldPath, newPath string) (domainscript.Script, error) {
	item, ok := m.scripts[scriptID]
	if !ok {
		return domainscript.Script{}, domain.ErrNotFound
	}
	found := false
	for index := range item.Files {
		if domainscript.PathInDirectory(item.Files[index].Name, oldPath) {
			item.Files[index].Name = domainscript.MoveDirectoryPath(item.Files[index].Name, oldPath, newPath)
			found = true
		}
	}
	if !found {
		return domainscript.Script{}, domain.ErrNotFound
	}
	item.Entrypoint = domainscript.MoveDirectoryPath(item.Entrypoint, oldPath, newPath)
	m.scripts[scriptID] = item
	return item, nil
}

func (m *memoryRepo) ListRuns(_ context.Context, scriptID int64, _ int) ([]domainscript.Run, error) {
	items := []domainscript.Run{}
	for _, run := range m.runs {
		if run.ScriptID == scriptID {
			items = append(items, run)
		}
	}
	return items, nil
}

func (m *memoryRepo) ListActiveRuns(context.Context, int64) ([]domainscript.Run, error) {
	return m.activeRuns, nil
}

func (m *memoryRepo) ListAllActiveRuns(context.Context) ([]domainscript.Run, error) {
	return m.activeRuns, nil
}

func (m *memoryRepo) GetRun(_ context.Context, id string) (domainscript.Run, error) {
	run, ok := m.runs[id]
	if !ok {
		return domainscript.Run{}, domain.ErrNotFound
	}
	return run, nil
}

func (m *memoryRepo) InsertRun(_ context.Context, run domainscript.Run) (domainscript.Run, error) {
	m.runs[run.ID] = run
	return run, nil
}

func (m *memoryRepo) UpdateRun(_ context.Context, run domainscript.Run) (domainscript.Run, error) {
	m.runs[run.ID] = run
	return run, nil
}

func (m *memoryRepo) MarkActiveRunsFailed(_ context.Context, message string, _ time.Time) (int64, error) {
	m.markCalls++
	m.markReason = message
	return m.markCount, m.markErr
}

func (m *memoryRepo) DeleteRunsOlderThan(context.Context, time.Time) (int64, error) {
	m.deleteCalls++
	return m.deleted, nil
}

type fakeRunner struct {
	enabled    bool
	startErr   error
	startState domainscript.RunStatus
	stopped    []string
	stopAll    int
	pruned     int
	prunedKeep []domainscript.CacheKey
	started    domainscript.RunRequest
	statuses   map[string]domainscript.RunStatus
}

func (f *fakeRunner) Enabled() bool { return f.enabled }

func (f *fakeRunner) Start(request domainscript.RunRequest) (domainscript.RunStatus, error) {
	f.started = request
	if f.startErr != nil {
		return domainscript.RunStatus{}, f.startErr
	}
	if f.startState.Status == "" {
		f.startState.Status = domainscript.StatusRunning
	}
	return f.startState, nil
}

func (f *fakeRunner) Stop(runID string) (domainscript.RunStatus, error) {
	f.stopped = append(f.stopped, runID)
	return domainscript.RunStatus{Status: domainscript.StatusCancelled}, nil
}

func (f *fakeRunner) Status(runID string) (domainscript.RunStatus, bool) {
	status, ok := f.statuses[runID]
	return status, ok
}

func (f *fakeRunner) Subscribe(string, int) domainscript.Subscription {
	return domainscript.Subscription{Cancel: func() {}}
}

func (f *fakeRunner) Attach(string, int) domainscript.TerminalAttachment {
	return domainscript.TerminalAttachment{Cancel: func() {}}
}

func (f *fakeRunner) Write(string, []byte) error { return nil }

func (f *fakeRunner) Resize(string, int, int) error { return nil }

func (f *fakeRunner) StopAll() { f.stopAll++ }

func (f *fakeRunner) CleanupOrphans(context.Context) {}

func (f *fakeRunner) PruneVenvCache(_ context.Context, keep []domainscript.CacheKey) (int, error) {
	f.prunedKeep = keep
	return f.pruned, nil
}

type recordingAudit struct {
	events []domainaudit.Event
}

func (r *recordingAudit) Record(_ context.Context, event domainaudit.Event) {
	r.events = append(r.events, event)
}

func (r *recordingAudit) RecordFailure(_ context.Context, event domainaudit.Event, err error) {
	if err == nil {
		return
	}
	event.Action += ".failed"
	r.events = append(r.events, event)
}

func TestStartRejectsDisabledRunner(t *testing.T) {
	service := New(newMemoryRepo(), &fakeRunner{enabled: false}, nil)

	_, err := service.Start(context.Background(), 1)
	if !errors.Is(err, domainscript.ErrRunnerOff) {
		t.Fatalf("expected runner unavailable, got %v", err)
	}
}

func TestStartPersistsRunAndAudits(t *testing.T) {
	repo := newMemoryRepo()
	item := repo.scripts[1]
	item.Environment = []domainscript.EnvironmentVariable{
		{Enabled: true, Name: "PORT", Value: "8443"},
		{Enabled: false, Name: "DEBUG", Value: "1"},
	}
	item.Arguments = `--title "hello world"`
	repo.scripts[1] = item
	recorder := &recordingAudit{}
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, recorder)

	run, err := service.Start(context.Background(), 1)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if run.ID == "" || run.Status != domainscript.StatusRunning {
		t.Fatalf("unexpected run: %+v", run)
	}
	if stored, ok := repo.runs[run.ID]; !ok || stored.ScriptName != "demo" {
		t.Fatalf("run was not persisted: %+v", repo.runs)
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != "script.start" {
		t.Fatalf("unexpected audit trail: %+v", recorder.events)
	}
	if runner.started.Requirements != "" {
		t.Fatalf("requirements = %q", runner.started.Requirements)
	}
	if len(runner.started.Environment) != 2 || len(runner.started.Arguments) != 2 || runner.started.Arguments[1] != "hello world" {
		t.Fatalf("run parameters = env=%+v args=%#v", runner.started.Environment, runner.started.Arguments)
	}
}

func TestStartUsesRootRequirementsFile(t *testing.T) {
	repo := newMemoryRepo()
	item := repo.scripts[1]
	item.Requirements = "legacy-package"
	item.Files = append(item.Files, domainscript.File{Name: "requirements.txt", Content: []byte("requests==2.32.0\n")})
	repo.scripts[1] = item
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, nil)

	if _, err := service.Start(context.Background(), 1); err != nil {
		t.Fatalf("start: %v", err)
	}
	if runner.started.Requirements != "requests==2.32.0\n" {
		t.Fatalf("requirements = %q", runner.started.Requirements)
	}
}

func TestStartMarksRunFailedWhenRunnerRejects(t *testing.T) {
	repo := newMemoryRepo()
	service := New(repo, &fakeRunner{enabled: true, startErr: errors.New("docker is busy")}, nil)

	_, err := service.Start(context.Background(), 1)
	if err == nil {
		t.Fatal("expected an error")
	}
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("expected invalid kind, got %s", domain.KindOf(err))
	}
	for _, run := range repo.runs {
		if run.Status != domainscript.StatusFailed || run.Error == "" {
			t.Fatalf("run was not marked failed: %+v", run)
		}
	}
}

func TestStopIsIdempotentForTerminalRuns(t *testing.T) {
	repo := newMemoryRepo()
	repo.runs["run-1"] = domainscript.Run{ID: "run-1", ScriptID: 1, Status: domainscript.StatusSucceeded}
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, nil)

	run, err := service.Stop(context.Background(), "run-1")
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if run.Status != domainscript.StatusSucceeded {
		t.Fatalf("unexpected run: %+v", run)
	}
	if len(runner.stopped) != 0 {
		t.Fatalf("terminal run should not reach the runner: %+v", runner.stopped)
	}
}

func TestUpdateStopsActiveRuns(t *testing.T) {
	repo := newMemoryRepo()
	repo.activeRuns = []domainscript.Run{{ID: "run-1", ScriptID: 1, Status: domainscript.StatusRunning}}
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, nil)

	updated, err := domainscript.New(domainscript.Script{
		Name:  "demo",
		Files: []domainscript.File{{Name: "main.py", Content: []byte("print(2)")}},
	})
	if err != nil {
		t.Fatalf("build script: %v", err)
	}
	if _, err := service.Update(context.Background(), 1, updated); err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(runner.stopped) != 1 || runner.stopped[0] != "run-1" {
		t.Fatalf("active run was not stopped: %+v", runner.stopped)
	}
	if repo.runs["run-1"].Status != domainscript.StatusCancelled {
		t.Fatalf("stopped run was not persisted: %+v", repo.runs["run-1"])
	}
}

func TestStopAllMarksActiveRunsInStorage(t *testing.T) {
	repo := newMemoryRepo()
	repo.markCount = 3
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, nil)

	service.StopAll(context.Background())

	if repo.markCalls != 1 {
		t.Fatalf("MarkActiveRunsFailed called %d times, want 1", repo.markCalls)
	}
	if repo.markReason == "" {
		t.Fatal("runs were marked without a reason")
	}
	if runner.stopAll != 1 {
		t.Fatalf("runner.StopAll called %d times, want 1", runner.stopAll)
	}
}

func TestStopAllSurvivesStorageErrors(t *testing.T) {
	repo := newMemoryRepo()
	repo.markErr = errors.New("database is down")
	service := New(repo, &fakeRunner{enabled: true}, nil)

	service.StopAll(context.Background())

	if repo.markCalls != 1 {
		t.Fatalf("MarkActiveRunsFailed called %d times, want 1", repo.markCalls)
	}
}

func TestPruneVenvsKeepsReferencedEnvironments(t *testing.T) {
	repo := newMemoryRepo()
	item := repo.scripts[1]
	item.Requirements = "legacy-package"
	item.Files = append(item.Files, domainscript.File{Name: "requirements.txt", Content: []byte("requests==2.32.0\n")})
	repo.scripts[1] = item
	runner := &fakeRunner{enabled: true}
	service := New(repo, runner, nil)

	service.PruneVenvs(context.Background())

	if len(runner.prunedKeep) != 1 || runner.prunedKeep[0].PythonVersion != "3.12" || runner.prunedKeep[0].Requirements != "requests==2.32.0\n" {
		t.Fatalf("unexpected keep list: %+v", runner.prunedKeep)
	}
}

func TestPutFilesAcceptsBinaryAndRenamesEntrypoint(t *testing.T) {
	repo := newMemoryRepo()
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.PutFiles(context.Background(), 1, []domainscript.File{
		{Name: "client.crt", Content: []byte{0, 1, 2}},
	})
	if err != nil {
		t.Fatalf("put files: %v", err)
	}
	if len(updated.Files) != 2 {
		t.Fatalf("files = %+v", updated.Files)
	}
	updated, err = service.RenameFile(context.Background(), 1, "main.py", "interactive.py")
	if err != nil {
		t.Fatalf("rename entrypoint: %v", err)
	}
	if updated.Entrypoint != "interactive.py" {
		t.Fatalf("entrypoint = %q", updated.Entrypoint)
	}
	if _, err := service.DeleteFile(context.Background(), 1, "interactive.py"); err == nil {
		t.Fatal("entrypoint deletion should fail")
	}
}

func TestDirectoryOperationsUpdateEntrypointAtomically(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", Entrypoint: "src/main.py", CPUCores: 1, MemMB: 256,
		Files: []domainscript.File{
			{Name: "src/main.py", Content: []byte("print(1)")},
			{Name: "src/lib/value.py", Content: []byte("VALUE = 1")},
			{Name: "README.md", Content: []byte("demo")},
		},
	}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.RenameDirectory(context.Background(), 1, "src", "app")
	if err != nil {
		t.Fatalf("rename directory: %v", err)
	}
	if updated.Entrypoint != "app/main.py" || !hasFile(updated.Files, "app/lib/value.py") {
		t.Fatalf("renamed script = %+v", updated)
	}
	if _, err := service.DeleteDirectory(context.Background(), 1, "app"); err == nil {
		t.Fatal("deleting the entrypoint directory should fail")
	}
	updated, err = service.DeleteDirectory(context.Background(), 1, "app/lib")
	if err != nil {
		t.Fatalf("delete directory: %v", err)
	}
	if hasFile(updated.Files, "app/lib/value.py") {
		t.Fatalf("directory file remains: %+v", updated.Files)
	}
}

func TestDeleteLastFileEmptiesScript(t *testing.T) {
	repo := newMemoryRepo()
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.DeleteFile(context.Background(), 1, "main.py")
	if err != nil {
		t.Fatalf("delete last file: %v", err)
	}
	if len(updated.Files) != 0 || updated.Entrypoint != "" {
		t.Fatalf("script = %+v", updated)
	}
	stored := repo.scripts[1]
	if len(stored.Files) != 0 || stored.Entrypoint != "" {
		t.Fatalf("stored script = %+v", stored)
	}
}

func TestDeleteDirectoryOfWholeScriptEmptiesIt(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", Entrypoint: "src/main.py", CPUCores: 1, MemMB: 256,
		Files: []domainscript.File{{Name: "src/main.py", Content: []byte("print(1)")}},
	}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.DeleteDirectory(context.Background(), 1, "src")
	if err != nil {
		t.Fatalf("delete directory: %v", err)
	}
	if len(updated.Files) != 0 || updated.Entrypoint != "" {
		t.Fatalf("script = %+v", updated)
	}
}

func TestDeleteAllFilesOneByOneWithEntrypointLast(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", Entrypoint: "src/main.py", CPUCores: 1, MemMB: 256,
		Files: []domainscript.File{
			{Name: "src/main.py", Content: []byte("print(1)")},
			{Name: "src/util.py", Content: []byte("VALUE = 1")},
		},
	}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.Update(context.Background(), 1, domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := service.DeleteFile(context.Background(), 1, "src/util.py"); err != nil {
		t.Fatalf("delete util: %v", err)
	}
	updated, err = service.DeleteFile(context.Background(), 1, updated.Entrypoint)
	if err != nil {
		t.Fatalf("delete entrypoint: %v", err)
	}
	if len(updated.Files) != 0 || updated.Entrypoint != "" {
		t.Fatalf("script = %+v", updated)
	}
}

func TestEmptyScriptAcceptsMetadataAndUpload(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	if _, err := service.Update(context.Background(), 1, domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256, Entrypoint: "main.py",
	}); err != nil {
		t.Fatalf("update empty script: %v", err)
	}
	if repo.scripts[1].Entrypoint != "" {
		t.Fatalf("stored entrypoint = %q", repo.scripts[1].Entrypoint)
	}
	updated, err := service.PutFiles(context.Background(), 1, []domainscript.File{
		{Name: "src/helpers.py", Content: []byte("VALUE = 1")},
		{Name: "main.py", Content: []byte("print(1)")},
	})
	if err != nil {
		t.Fatalf("put files: %v", err)
	}
	if updated.Entrypoint != "main.py" || len(updated.Files) != 2 {
		t.Fatalf("script = %+v", updated)
	}
	if repo.scripts[1].Entrypoint != "main.py" {
		t.Fatalf("stored entrypoint = %q", repo.scripts[1].Entrypoint)
	}
}

func TestUpdatePicksEntrypointWhenRequestHasNone(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", Entrypoint: "worker.py", CPUCores: 1, MemMB: 256,
		Files: []domainscript.File{{Name: "worker.py", Content: []byte("print(1)")}},
	}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.Update(context.Background(), 1, domainscript.Script{
		ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Entrypoint != "worker.py" {
		t.Fatalf("entrypoint = %q", updated.Entrypoint)
	}
}

func TestScriptWithoutPythonFilesHasNoEntrypoint(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	updated, err := service.PutFiles(context.Background(), 1, []domainscript.File{{Name: "client.crt", Content: []byte{0, 1}}})
	if err != nil {
		t.Fatalf("put files: %v", err)
	}
	if updated.Entrypoint != "" {
		t.Fatalf("entrypoint = %q, want empty", updated.Entrypoint)
	}
	if _, err := service.Update(context.Background(), 1, domainscript.Script{
		ID: 1, Name: "renamed", PythonVersion: "3.12", CPUCores: 1, MemMB: 256,
	}); err != nil {
		t.Fatalf("update script without python files: %v", err)
	}
	if _, err := service.Start(context.Background(), 1); err == nil {
		t.Fatal("expected error for a script without entrypoint")
	}
}

func TestStartRejectsScriptWithoutFiles(t *testing.T) {
	repo := newMemoryRepo()
	repo.scripts[1] = domainscript.Script{ID: 1, Name: "demo", PythonVersion: "3.12", CPUCores: 1, MemMB: 256}
	service := New(repo, &fakeRunner{enabled: true}, nil)

	if _, err := service.Start(context.Background(), 1); err == nil {
		t.Fatal("expected error for a script without files")
	}
}

func TestDirectoryRenameRejectsFileConflict(t *testing.T) {
	repo := newMemoryRepo()
	item := repo.scripts[1]
	item.Files = append(item.Files,
		domainscript.File{Name: "src/value.py", Content: []byte("VALUE = 1")},
		domainscript.File{Name: "target", Content: []byte("file")},
	)
	repo.scripts[1] = item
	service := New(repo, &fakeRunner{enabled: true}, nil)

	if _, err := service.RenameDirectory(context.Background(), 1, "src", "target"); err == nil {
		t.Fatal("expected file-directory conflict")
	}
}

func TestActiveRunsAppliesLiveStatusAndDropsFinished(t *testing.T) {
	repo := newMemoryRepo()
	repo.activeRuns = []domainscript.Run{
		{ID: "run-1", ScriptID: 1, Status: domainscript.StatusQueued},
		{ID: "run-2", ScriptID: 2, Status: domainscript.StatusRunning},
		{ID: "run-3", ScriptID: 3, Status: domainscript.StatusRunning},
	}
	runner := &fakeRunner{enabled: true, statuses: map[string]domainscript.RunStatus{
		"run-1": {Status: domainscript.StatusPreparing},
		"run-2": {Status: domainscript.StatusSucceeded},
	}}
	service := New(repo, runner, nil)
	changes := 0
	service.OnChange(func() { changes++ })

	active, err := service.ActiveRuns(context.Background())
	if err != nil {
		t.Fatalf("active runs: %v", err)
	}
	if len(active) != 2 || active[0].ID != "run-1" || active[0].Status != domainscript.StatusPreparing || active[1].ID != "run-3" {
		t.Fatalf("active = %+v", active)
	}

	if _, err := service.Stop(context.Background(), "missing"); err == nil {
		t.Fatal("stop of a missing run succeeded")
	}
	if changes != 0 {
		t.Fatalf("failed stop notified %d times", changes)
	}
	repo.runs["run-3"] = repo.activeRuns[2]
	if _, err := service.Stop(context.Background(), "run-3"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if changes != 1 {
		t.Fatalf("stop notified %d times", changes)
	}
}
