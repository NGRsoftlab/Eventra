package script

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/safego"
)

type Service struct {
	repo    domainscript.Repository
	runner  domainscript.Runner
	audit   audit.Recorder
	changed atomic.Pointer[func()]
}

func New(repo domainscript.Repository, runner domainscript.Runner, recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, runner: runner, audit: recorder}
}

func (s *Service) OnChange(fn func()) {
	s.changed.Store(&fn)
}

func (s *Service) notify() {
	if fn := s.changed.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

func (s *Service) List(ctx context.Context) ([]domainscript.Script, error) {
	return s.repo.List(ctx)
}

func (s *Service) Get(ctx context.Context, id int64) (domainscript.Script, error) {
	return s.repo.ByID(ctx, id)
}

func (s *Service) Create(ctx context.Context, item domainscript.Script) (domainscript.Script, error) {
	created, err := s.repo.Insert(ctx, item)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "script.create",
			EntityType: "script",
			EntityName: item.Name,
			Details:    domainscript.AuditDetails(item),
		}, err)
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.create",
		EntityType: "script",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Name,
		Details:    domainscript.AuditDetails(created),
	})
	return created, nil
}

func (s *Service) Update(ctx context.Context, id int64, item domainscript.Script) (domainscript.Script, error) {
	existing, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainscript.Script{}, err
	}
	item.Files = existing.Files
	if len(existing.Files) == 0 {
		item.Entrypoint = ""
	} else if item.Entrypoint == "" {
		item.Entrypoint = domainscript.PickEntrypoint(existing.Files)
	}
	if item.Entrypoint != "" {
		entrypoint, ok := fileByName(existing.Files, item.Entrypoint)
		if !ok {
			return domainscript.Script{}, domain.Invalid("entrypoint %q is not among the files", item.Entrypoint)
		}
		if !entrypoint.Text() {
			return domainscript.Script{}, domain.Invalid("entrypoint %q must be a UTF-8 text file", item.Entrypoint)
		}
	}
	s.stopActiveRuns(ctx, id)
	updated, err := s.repo.Update(ctx, id, item)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "script.update",
			EntityType: "script",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: item.Name,
			Details:    domainscript.AuditDetails(item),
		}, err)
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.update",
		EntityType: "script",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Name,
		Details:    domainscript.AuditDetails(updated),
	})
	return updated, nil
}

func (s *Service) File(ctx context.Context, scriptID int64, name string) (domainscript.File, error) {
	if err := domainscript.ValidateFileName(name); err != nil {
		return domainscript.File{}, err
	}
	return s.repo.File(ctx, scriptID, strings.TrimSpace(name))
}

func (s *Service) PutFiles(ctx context.Context, scriptID int64, files []domainscript.File) (domainscript.Script, error) {
	normalized, err := domainscript.NormalizeFiles(files)
	if err != nil {
		return domainscript.Script{}, err
	}
	if len(normalized) == 0 {
		return domainscript.Script{}, domain.Invalid("at least one file is required")
	}
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	merged := make(map[string]domainscript.File, len(item.Files)+len(normalized))
	for _, file := range item.Files {
		merged[file.Name] = file
	}
	for _, file := range normalized {
		merged[file.Name] = file
	}
	all := make([]domainscript.File, 0, len(merged))
	for _, file := range merged {
		all = append(all, file)
	}
	if _, err := domainscript.NormalizeFiles(all); err != nil {
		return domainscript.Script{}, err
	}
	entrypoint := item.Entrypoint
	if entrypoint == "" {
		entrypoint = domainscript.PickEntrypoint(all)
	} else if file, ok := merged[entrypoint]; !ok || !file.Text() {
		return domainscript.Script{}, domain.Invalid("entrypoint %q must be a UTF-8 text file", entrypoint)
	}
	s.stopActiveRuns(ctx, scriptID)
	updated, err := s.repo.PutFiles(ctx, scriptID, normalized, entrypoint)
	if err != nil {
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.files.upload",
		EntityType: "script",
		EntityID:   strconv.FormatInt(scriptID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"files": len(normalized), "bytes": domainscript.TotalFileBytes(normalized)},
	})
	return updated, nil
}

func (s *Service) DeleteFile(ctx context.Context, scriptID int64, name string) (domainscript.Script, error) {
	if err := domainscript.ValidateFileName(name); err != nil {
		return domainscript.Script{}, err
	}
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	name = strings.TrimSpace(name)
	if item.Entrypoint == name && len(item.Files) > 1 {
		return domainscript.Script{}, domain.Invalid("entrypoint file cannot be deleted")
	}
	s.stopActiveRuns(ctx, scriptID)
	updated, err := s.repo.DeleteFile(ctx, scriptID, name)
	if err != nil {
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.file.delete",
		EntityType: "script",
		EntityID:   strconv.FormatInt(scriptID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"file": name},
	})
	return updated, nil
}

func (s *Service) RenameFile(ctx context.Context, scriptID int64, oldName, newName string) (domainscript.Script, error) {
	if err := domainscript.ValidateFileName(oldName); err != nil {
		return domainscript.Script{}, err
	}
	if err := domainscript.ValidateFileName(newName); err != nil {
		return domainscript.Script{}, err
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == newName {
		return s.repo.ByID(ctx, scriptID)
	}
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if !hasFile(item.Files, oldName) {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if hasFile(item.Files, newName) {
		return domainscript.Script{}, domain.ErrAlreadyExists
	}
	updateEntrypoint := item.Entrypoint == oldName
	if updateEntrypoint && !strings.HasSuffix(strings.ToLower(newName), ".py") {
		return domainscript.Script{}, domain.Invalid("entrypoint must be a *.py filename")
	}
	candidate := make([]domainscript.File, len(item.Files))
	copy(candidate, item.Files)
	for index := range candidate {
		if candidate[index].Name == oldName {
			candidate[index].Name = newName
		}
	}
	if _, err := domainscript.NormalizeFiles(candidate); err != nil {
		return domainscript.Script{}, err
	}
	s.stopActiveRuns(ctx, scriptID)
	updated, err := s.repo.RenameFile(ctx, scriptID, oldName, newName, updateEntrypoint)
	if err != nil {
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.file.rename",
		EntityType: "script",
		EntityID:   strconv.FormatInt(scriptID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"old_name": oldName, "new_name": newName},
	})
	return updated, nil
}

func (s *Service) DeleteDirectory(ctx context.Context, scriptID int64, directory string) (domainscript.Script, error) {
	if err := domainscript.ValidateDirectoryPath(directory); err != nil {
		return domainscript.Script{}, err
	}
	directory = strings.TrimSpace(directory)
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	count := 0
	for _, file := range item.Files {
		if domainscript.PathInDirectory(file.Name, directory) {
			count++
		}
	}
	if count == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if domainscript.PathInDirectory(item.Entrypoint, directory) && len(item.Files) > count {
		return domainscript.Script{}, domain.Invalid("directory containing the entrypoint cannot be deleted")
	}
	s.stopActiveRuns(ctx, scriptID)
	updated, err := s.repo.DeleteDirectory(ctx, scriptID, directory)
	if err != nil {
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.directory.delete",
		EntityType: "script",
		EntityID:   strconv.FormatInt(scriptID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"path": directory, "files": count},
	})
	return updated, nil
}

func (s *Service) RenameDirectory(ctx context.Context, scriptID int64, oldPath, newPath string) (domainscript.Script, error) {
	if err := domainscript.ValidateDirectoryPath(oldPath); err != nil {
		return domainscript.Script{}, err
	}
	if err := domainscript.ValidateDirectoryPath(newPath); err != nil {
		return domainscript.Script{}, err
	}
	oldPath = strings.TrimSpace(oldPath)
	newPath = strings.TrimSpace(newPath)
	if oldPath == newPath {
		return s.repo.ByID(ctx, scriptID)
	}
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	count := 0
	candidate := make([]domainscript.File, len(item.Files))
	copy(candidate, item.Files)
	for index := range candidate {
		if domainscript.PathInDirectory(candidate[index].Name, oldPath) {
			candidate[index].Name = domainscript.MoveDirectoryPath(candidate[index].Name, oldPath, newPath)
			count++
		}
	}
	if count == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if _, err := domainscript.NormalizeFiles(candidate); err != nil {
		return domainscript.Script{}, err
	}
	s.stopActiveRuns(ctx, scriptID)
	updated, err := s.repo.RenameDirectory(ctx, scriptID, oldPath, newPath)
	if err != nil {
		return domainscript.Script{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.directory.rename",
		EntityType: "script",
		EntityID:   strconv.FormatInt(scriptID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"old_path": oldPath, "new_path": newPath, "files": count},
	})
	return updated, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	s.stopActiveRuns(ctx, id)
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "script.delete",
			EntityType: "script",
			EntityID:   strconv.FormatInt(id, 10),
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.delete",
		EntityType: "script",
		EntityID:   strconv.FormatInt(id, 10),
	})
	return nil
}

func (s *Service) ListRuns(ctx context.Context, scriptID int64, limit int) ([]domainscript.Run, error) {
	return s.repo.ListRuns(ctx, scriptID, limit)
}

func (s *Service) ActiveRuns(ctx context.Context) ([]domainscript.Run, error) {
	runs, err := s.repo.ListAllActiveRuns(ctx)
	if err != nil {
		return nil, err
	}
	active := make([]domainscript.Run, 0, len(runs))
	for _, run := range runs {
		if s.runner != nil {
			if status, ok := s.runner.Status(run.ID); ok {
				run = run.Apply(status)
			}
		}
		if !domainscript.IsTerminal(run.Status) {
			active = append(active, run)
		}
	}
	return active, nil
}

func (s *Service) Start(ctx context.Context, scriptID int64) (domainscript.Run, error) {
	if s.runner == nil || !s.runner.Enabled() {
		return domainscript.Run{}, domainscript.ErrRunnerOff
	}
	item, err := s.repo.ByID(ctx, scriptID)
	if err != nil {
		return domainscript.Run{}, err
	}
	if len(item.Files) == 0 {
		return domainscript.Run{}, domain.Invalid("script has no files")
	}
	if item.Entrypoint == "" {
		return domainscript.Run{}, domain.Invalid("script has no entrypoint")
	}
	arguments, err := domainscript.ParseArguments(item.Arguments)
	if err != nil {
		return domainscript.Run{}, err
	}
	runID, err := newRunID()
	if err != nil {
		return domainscript.Run{}, domain.Internal(err)
	}
	now := time.Now().UTC()
	runnerName := "epsgen"
	if catalog, ok := s.runner.(domainscript.RunnerCatalog); ok {
		runnerName, err = catalog.RunnerName(ctx, item.RunnerHostID)
		if err != nil {
			return domainscript.Run{}, err
		}
	}
	run := domainscript.Run{
		ID:             runID,
		ScriptID:       item.ID,
		ScriptName:     item.Name,
		RunnerHostID:   item.RunnerHostID,
		RunnerHostName: runnerName,
		Status:         domainscript.StatusQueued,
		StartedAt:      &now,
	}
	if _, err := s.repo.InsertRun(ctx, run); err != nil {
		return domainscript.Run{}, err
	}
	defer s.notify()
	status, err := s.runner.Start(domainscript.RunRequest{
		RunID:          runID,
		ScriptName:     item.Name,
		RunnerHostID:   item.RunnerHostID,
		PythonVersion:  item.PythonVersion,
		CPUCores:       item.CPUCores,
		MemMB:          item.MemMB,
		TimeoutMinutes: item.TimeoutMinutes,
		Entrypoint:     item.Entrypoint,
		Files:          item.Files,
		Requirements:   effectiveRequirements(item),
		Environment:    item.Environment,
		Arguments:      arguments,
		OnFinish:       s.onRunFinished(runID),
	})
	if err != nil {
		finished := time.Now().UTC()
		run.Status = domainscript.StatusFailed
		run.Error = err.Error()
		run.FinishedAt = &finished
		_, _ = s.repo.UpdateRun(context.Background(), run)
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "script.start",
			EntityType: "script",
			EntityID:   strconv.FormatInt(item.ID, 10),
			EntityName: item.Name,
			Details:    map[string]any{"run_id": runID},
		}, err)
		return domainscript.Run{}, domain.New(domain.KindInvalid, "runner_error", err.Error())
	}
	updated, err := s.repo.UpdateRun(ctx, run.Apply(status))
	if err != nil {
		return domainscript.Run{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.start",
		EntityType: "script",
		EntityID:   strconv.FormatInt(item.ID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"run_id": runID},
	})
	return updated, nil
}

func (s *Service) Stop(ctx context.Context, runID string) (domainscript.Run, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return domainscript.Run{}, domainscript.ErrRunRequired
	}
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		return domainscript.Run{}, err
	}
	if domainscript.IsTerminal(run.Status) {
		return run, nil
	}
	if s.runner == nil {
		return domainscript.Run{}, domainscript.ErrRunnerGone
	}
	status, err := s.runner.Stop(runID)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "script.stop",
			EntityType: "script",
			EntityID:   strconv.FormatInt(run.ScriptID, 10),
			EntityName: run.ScriptName,
			Details:    map[string]any{"run_id": runID},
		}, err)
		return domainscript.Run{}, domain.Internal(err)
	}
	updated, err := s.repo.UpdateRun(ctx, run.Apply(status))
	s.notify()
	if err != nil {
		return domainscript.Run{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "script.stop",
		EntityType: "script",
		EntityID:   strconv.FormatInt(run.ScriptID, 10),
		EntityName: run.ScriptName,
		Details:    map[string]any{"run_id": runID},
	})
	return updated, nil
}

func (s *Service) GetRun(ctx context.Context, runID string) (domainscript.Run, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return domainscript.Run{}, domainscript.ErrRunRequired
	}
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		return domainscript.Run{}, err
	}
	if s.runner == nil {
		return run, nil
	}
	status, ok := s.runner.Status(runID)
	if !ok {
		return run, nil
	}
	run = run.Apply(status)
	if updated, err := s.repo.UpdateRun(ctx, run); err == nil {
		return updated, nil
	}
	return run, nil
}

func (s *Service) Subscribe(ctx context.Context, runID string, buffer int) (domainscript.Run, domainscript.Subscription, error) {
	run, err := s.repo.GetRun(ctx, strings.TrimSpace(runID))
	if err != nil {
		return domainscript.Run{}, domainscript.Subscription{}, err
	}
	if s.runner == nil {
		return run, domainscript.Subscription{Cancel: func() {}}, nil
	}
	return run, s.runner.Subscribe(run.ID, buffer), nil
}

func (s *Service) RunnerStatus(runID string) (domainscript.RunStatus, bool) {
	if s.runner == nil {
		return domainscript.RunStatus{}, false
	}
	return s.runner.Status(runID)
}

func (s *Service) Attach(runID string, buffer int) domainscript.TerminalAttachment {
	if s.runner == nil {
		return domainscript.TerminalAttachment{Cancel: func() {}}
	}
	return s.runner.Attach(strings.TrimSpace(runID), buffer)
}

func (s *Service) Write(runID string, data []byte) error {
	if s.runner == nil {
		return domainscript.ErrRunnerGone
	}
	if err := s.runner.Write(strings.TrimSpace(runID), data); err != nil {
		return domainscript.TerminalUnavailable(err)
	}
	return nil
}

func (s *Service) Resize(runID string, cols, rows int) error {
	if s.runner == nil {
		return domainscript.ErrRunnerGone
	}
	if err := s.runner.Resize(strings.TrimSpace(runID), cols, rows); err != nil {
		return domainscript.TerminalUnavailable(err)
	}
	return nil
}

func (s *Service) Recover(ctx context.Context) error {
	if s.runner != nil {
		s.runner.CleanupOrphans(ctx)
		s.PruneVenvs(ctx)
	}
	affected, err := s.repo.MarkActiveRunsFailed(ctx, "interrupted by epsgen restart", time.Now().UTC())
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return err
	}
	if affected > 0 {
		log.Printf("script-runner: marked %d active runs as failed after restart", affected)
	}
	return nil
}

func (s *Service) StopAll(ctx context.Context) {
	if s.runner != nil {
		s.runner.StopAll()
	}
	affected, err := s.repo.MarkActiveRunsFailed(ctx, "stopped by epsgen shutdown", time.Now().UTC())
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: mark active script runs stopped: %v", err)
		}
		return
	}
	if affected > 0 {
		log.Printf("api: marked %d active script run(s) as stopped", affected)
	}
}

func (s *Service) StartRunCleanup(ctx context.Context, source cleanup.Source) {
	cleanup.Start(ctx, source, s.PruneRuns)
}

func (s *Service) StartVenvCleanup(ctx context.Context, interval time.Duration) {
	if s.runner == nil || !s.runner.Enabled() || interval <= 0 {
		return
	}
	prune := func() { safego.Run("script venv prune", func() { s.PruneVenvs(ctx) }) }
	safego.Go("script venv cleanup", func() {
		prune()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				prune()
			}
		}
	})
}

func (s *Service) PruneRuns(ctx context.Context, retention time.Duration) {
	threshold := time.Now().UTC().Add(-retention)
	deleted, err := s.repo.DeleteRunsOlderThan(ctx, threshold)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: prune script runs: %v", err)
		}
		return
	}
	if deleted > 0 {
		log.Printf("api: pruned %d script run(s) older than %s", deleted, threshold.Format(time.RFC3339))
	}
}

func (s *Service) PruneVenvs(ctx context.Context) {
	if s.runner == nil || !s.runner.Enabled() {
		return
	}
	scripts, err := s.repo.List(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: list scripts for venv prune: %v", err)
		}
		return
	}
	keep := make([]domainscript.CacheKey, 0, len(scripts))
	for _, item := range scripts {
		requirements := item.Requirements
		file, fileErr := s.repo.File(ctx, item.ID, "requirements.txt")
		if fileErr == nil {
			requirements = string(file.Content)
		} else if !errors.Is(fileErr, domain.ErrNotFound) {
			log.Printf("api: read script requirements for venv prune: %v", fileErr)
			return
		}
		keep = append(keep, domainscript.CacheKey{PythonVersion: item.PythonVersion, Requirements: requirements})
	}
	removed, err := s.runner.PruneVenvCache(ctx, keep)
	if err != nil {
		log.Printf("api: prune venv cache: %v", err)
		return
	}
	if removed > 0 {
		log.Printf("api: pruned %d unreferenced venv cache volume(s)", removed)
	}
}

func effectiveRequirements(item domainscript.Script) string {
	for _, file := range item.Files {
		if file.Name == "requirements.txt" {
			return string(file.Content)
		}
	}
	return item.Requirements
}

func (s *Service) stopActiveRuns(ctx context.Context, scriptID int64) {
	runs, err := s.repo.ListActiveRuns(ctx, scriptID)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: list active script runs for %d: %v", scriptID, err)
		}
		return
	}
	if len(runs) > 0 {
		defer s.notify()
	}
	for _, run := range runs {
		if s.runner == nil {
			return
		}
		status, err := s.runner.Stop(run.ID)
		if err != nil {
			log.Printf("api: stop script run %s: %v", run.ID, err)
			continue
		}
		if _, err := s.repo.UpdateRun(ctx, run.Apply(status)); err != nil {
			log.Printf("api: persist stopped run %s: %v", run.ID, err)
		}
	}
}

func (s *Service) onRunFinished(runID string) func(domainscript.RunStatus) {
	return func(status domainscript.RunStatus) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.notify()
		run, err := s.repo.GetRun(ctx, runID)
		if err != nil {
			return
		}
		_, _ = s.repo.UpdateRun(ctx, run.Apply(status))
	}
}

func newRunID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "run-" + hex.EncodeToString(buf), nil
}

func hasFile(files []domainscript.File, name string) bool {
	_, ok := fileByName(files, name)
	return ok
}

func fileByName(files []domainscript.File, name string) (domainscript.File, bool) {
	for _, file := range files {
		if file.Name == name {
			return file, true
		}
	}
	return domainscript.File{}, false
}
