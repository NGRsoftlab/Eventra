package script

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainscript "epsgen/internal/domain/script"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "script_runs", "scripts")
	return NewRepository(db)
}

func sampleScript(name string) domainscript.Script {
	return domainscript.Script{
		Name:           name,
		Description:    "нагрузочный сценарий",
		PythonVersion:  "3.12",
		CPUCores:       1.5,
		MemMB:          512,
		TimeoutMinutes: 10,
		Entrypoint:     "main.py",
		Files: []domainscript.File{
			{Name: "main.py", Content: []byte("print('hi')")},
			{Name: "helper.py", Content: []byte("VALUE = 1")},
		},
		Requirements: "requests==2.31.0",
		Environment: []domainscript.EnvironmentVariable{
			{Enabled: true, Name: "PORT", Value: "8443"},
			{Enabled: false, Name: "DEBUG", Value: "1"},
		},
		Arguments: `--host 0.0.0.0 --title "hello world"`,
	}
}

func TestScriptsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	item, err := repo.Insert(ctx, sampleScript("smoke"))
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if item.ID == 0 || len(item.Files) != 2 || item.CPUCores != 1.5 {
		t.Fatalf("inserted script = %+v", item)
	}

	if _, err := repo.Insert(ctx, sampleScript("smoke")); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected a name conflict, got %v", err)
	}

	loaded, err := repo.ByID(ctx, item.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if len(loaded.Files) != 2 || string(fileContent(loaded.Files, "main.py")) != "print('hi')" {
		t.Fatalf("files did not survive the round trip: %+v", loaded.Files)
	}
	if loaded.Requirements != "requests==2.31.0" || loaded.MemMB != 512 || len(loaded.Environment) != 2 || loaded.Arguments == "" {
		t.Fatalf("loaded script = %+v", loaded)
	}
	if _, err := repo.ByID(ctx, item.ID+1000); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing script: %v", err)
	}

	changed := sampleScript("smoke-2")
	changed.MemMB = 1024
	changed.Files = []domainscript.File{{Name: "main.py", Content: []byte("print('bye')")}}
	updated, err := repo.Update(ctx, item.ID, changed)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "smoke-2" || updated.MemMB != 1024 || len(updated.Files) != 2 {
		t.Fatalf("updated script = %+v", updated)
	}
	updated, err = repo.PutFiles(ctx, item.ID, []domainscript.File{{Name: "client.crt", Content: []byte{0, 1, 2}}}, "main.py")
	if err != nil {
		t.Fatalf("put file: %v", err)
	}
	if len(updated.Files) != 3 || len(fileContent(updated.Files, "client.crt")) != 3 {
		t.Fatalf("uploaded file = %+v", updated.Files)
	}
	updated, err = repo.PutFiles(ctx, item.ID, []domainscript.File{{Name: "empty.txt", Content: []byte{}}}, "main.py")
	if err != nil {
		t.Fatalf("put empty file: %v", err)
	}
	empty := fileContent(updated.Files, "empty.txt")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty file = %#v", empty)
	}

	items, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("listed scripts = %d", len(items))
	}
	listed := items[0].FileInfos()
	if len(listed) != len(updated.Files) {
		t.Fatalf("listed files = %+v, want %d", listed, len(updated.Files))
	}
	for _, info := range listed {
		want := fileInfo(updated.Files, info.Name)
		if info != want {
			t.Fatalf("listed file = %+v, want %+v", info, want)
		}
	}

	if err := repo.Delete(ctx, item.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.Delete(ctx, item.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestScriptDirectoriesRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	item := sampleScript("nested")
	item.Entrypoint = "src/main.py"
	item.Files = []domainscript.File{
		{Name: "src/main.py", Content: []byte("print('hi')")},
		{Name: "src/lib/value.py", Content: []byte("VALUE = 1")},
		{Name: "README.md", Content: []byte("demo")},
	}
	created, err := repo.Insert(ctx, item)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	updated, err := repo.RenameDirectory(ctx, created.ID, "src", "app")
	if err != nil {
		t.Fatalf("rename directory: %v", err)
	}
	if updated.Entrypoint != "app/main.py" || fileContent(updated.Files, "app/lib/value.py") == nil {
		t.Fatalf("renamed script = %+v", updated)
	}
	updated, err = repo.DeleteDirectory(ctx, created.ID, "app/lib")
	if err != nil {
		t.Fatalf("delete directory: %v", err)
	}
	if fileContent(updated.Files, "app/lib/value.py") != nil || len(updated.Files) != 2 {
		t.Fatalf("files after delete = %+v", updated.Files)
	}
	updated, err = repo.DeleteDirectory(ctx, created.ID, "app")
	if err != nil {
		t.Fatalf("delete entrypoint directory: %v", err)
	}
	if updated.Entrypoint != "app/main.py" {
		t.Fatalf("entrypoint with files left = %q", updated.Entrypoint)
	}
	updated, err = repo.DeleteFile(ctx, created.ID, "README.md")
	if err != nil {
		t.Fatalf("delete last file: %v", err)
	}
	if len(updated.Files) != 0 || updated.Entrypoint != "" {
		t.Fatalf("emptied script = %+v", updated)
	}
	updated, err = repo.PutFiles(ctx, created.ID, []domainscript.File{{Name: "main.py", Content: []byte("print(1)")}}, "main.py")
	if err != nil {
		t.Fatalf("put files into empty script: %v", err)
	}
	if updated.Entrypoint != "main.py" || len(updated.Files) != 1 {
		t.Fatalf("refilled script = %+v", updated)
	}
}

func fileContent(files []domainscript.File, name string) []byte {
	for _, file := range files {
		if file.Name == name {
			return file.Content
		}
	}
	return nil
}

func TestScriptRunsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	item, err := repo.Insert(ctx, sampleScript("runs"))
	if err != nil {
		t.Fatalf("insert script: %v", err)
	}

	started := time.Now().UTC().Truncate(time.Millisecond)
	run, err := repo.InsertRun(ctx, domainscript.Run{
		ID:         "run-1",
		ScriptID:   item.ID,
		ScriptName: item.Name,
		Status:     domainscript.StatusQueued,
		StartedAt:  &started,
	})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if run.Status != domainscript.StatusQueued || run.ExitCode != nil {
		t.Fatalf("inserted run = %+v", run)
	}

	exitCode := 0
	finished := started.Add(time.Minute)
	updated, err := repo.UpdateRun(ctx, domainscript.Run{
		ID:         "run-1",
		Status:     domainscript.StatusSucceeded,
		ExitCode:   &exitCode,
		LogTail:    "готово",
		StartedAt:  &started,
		FinishedAt: &finished,
	})
	if err != nil {
		t.Fatalf("update run: %v", err)
	}
	if updated.Status != domainscript.StatusSucceeded || updated.ExitCode == nil || *updated.ExitCode != 0 {
		t.Fatalf("updated run = %+v", updated)
	}
	if updated.LogTail != "готово" || updated.FinishedAt == nil {
		t.Fatalf("updated run = %+v", updated)
	}

	active, err := repo.InsertRun(ctx, domainscript.Run{
		ID:         "run-2",
		ScriptID:   item.ID,
		ScriptName: item.Name,
		Status:     domainscript.StatusRunning,
		StartedAt:  &started,
	})
	if err != nil {
		t.Fatalf("insert active run: %v", err)
	}

	running, err := repo.ListActiveRuns(ctx, item.ID)
	if err != nil {
		t.Fatalf("list active runs: %v", err)
	}
	if len(running) != 1 || running[0].ID != active.ID {
		t.Fatalf("active runs = %+v", running)
	}
	everywhere, err := repo.ListAllActiveRuns(ctx)
	if err != nil {
		t.Fatalf("list all active runs: %v", err)
	}
	if len(everywhere) != 1 || everywhere[0].ID != active.ID {
		t.Fatalf("all active runs = %+v", everywhere)
	}

	runs, err := repo.ListRuns(ctx, item.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("listed runs = %d", len(runs))
	}

	if _, err := repo.GetRun(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}

	failed, err := repo.MarkActiveRunsFailed(ctx, "рестарт сервиса", time.Now().UTC())
	if err != nil {
		t.Fatalf("mark active failed: %v", err)
	}
	if failed != 1 {
		t.Fatalf("expected one active run to be failed, got %d", failed)
	}
	stale, err := repo.GetRun(ctx, "run-2")
	if err != nil {
		t.Fatalf("load recovered run: %v", err)
	}
	if !domainscript.IsTerminal(stale.Status) || stale.Error != "рестарт сервиса" {
		t.Fatalf("recovered run = %+v", stale)
	}

	deleted, err := repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("delete old runs: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected both runs to be pruned, got %d", deleted)
	}
}

func TestDeletingAScriptTakesItsRuns(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	item, err := repo.Insert(ctx, sampleScript("cascade"))
	if err != nil {
		t.Fatalf("insert script: %v", err)
	}
	if _, err := repo.InsertRun(ctx, domainscript.Run{
		ID:         "run-cascade",
		ScriptID:   item.ID,
		ScriptName: item.Name,
		Status:     domainscript.StatusQueued,
	}); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	if err := repo.Delete(ctx, item.ID); err != nil {
		t.Fatalf("delete script: %v", err)
	}
	if _, err := repo.GetRun(ctx, "run-cascade"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("run outlived its script: %v", err)
	}
}

func fileInfo(files []domainscript.File, name string) domainscript.FileInfo {
	for _, file := range files {
		if file.Name == name {
			return file.Info()
		}
	}
	return domainscript.FileInfo{}
}
