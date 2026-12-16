package loadjob

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

type memoryRepo struct {
	jobs     map[int64]domainloadjob.Job
	runs     []domainloadjob.Run
	slices   map[int64][]domainloadjob.Slice
	events   []domainloadjob.PlacementEvent
	segments []domainloadjob.Segment
	drained  map[int64]time.Time
	folders  map[int64]domainloadjob.Folder
	nextID   int64
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{jobs: map[int64]domainloadjob.Job{}, slices: map[int64][]domainloadjob.Slice{}, nextID: 1}
}

func (m *memoryRepo) AllSlices(context.Context) ([]domainloadjob.Slice, error) {
	out := []domainloadjob.Slice{}
	for _, slices := range m.slices {
		out = append(out, slices...)
	}
	return out, nil
}

func (m *memoryRepo) SaveSlices(_ context.Context, jobID int64, slices []domainloadjob.Slice,
	events []domainloadjob.PlacementEvent, segments []domainloadjob.Segment) error {
	m.segments = append(m.segments, segments...)
	if len(slices) == 0 {
		delete(m.slices, jobID)
	} else {
		stored := make([]domainloadjob.Slice, 0, len(slices))
		for _, slice := range slices {
			slice.JobID = jobID
			stored = append(stored, slice)
		}
		m.slices[jobID] = stored
	}
	m.events = append(m.events, events...)
	return nil
}

func (m *memoryRepo) PlacementEvents(_ context.Context, jobID int64, _ int) ([]domainloadjob.PlacementEvent, error) {
	out := []domainloadjob.PlacementEvent{}
	for index := len(m.events) - 1; index >= 0; index-- {
		if m.events[index].JobID == jobID {
			out = append(out, m.events[index])
		}
	}
	return out, nil
}

func (m *memoryRepo) DeletePlacementEventsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (m *memoryRepo) DeleteSegmentsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (m *memoryRepo) DrainedNodes(context.Context) (map[int64]time.Time, error) {
	out := map[int64]time.Time{}
	for id, at := range m.drained {
		out[id] = at
	}
	return out, nil
}

func (m *memoryRepo) SetNodeDrained(_ context.Context, hostID int64, drained bool, _ string) error {
	if m.drained == nil {
		m.drained = map[int64]time.Time{}
	}
	if drained {
		m.drained[hostID] = time.Now().UTC()
	} else {
		delete(m.drained, hostID)
	}
	return nil
}

func (m *memoryRepo) SegmentTotals(_ context.Context, ids []string) (map[string]domainloadjob.SegmentTotals, error) {
	out := map[string]domainloadjob.SegmentTotals{}
	for _, id := range ids {
		totals := domainloadjob.SegmentTotals{}
		names := []string{}
		for _, segment := range m.segments {
			if segment.RuntimeJobID != id {
				continue
			}
			totals.Generated += segment.Generated
			totals.Sent += segment.Sent
			totals.Dropped += segment.Dropped
			totals.Errors += segment.Errors
			names = append(names, segment.HostName)
		}
		totals.Hosts = domainloadjob.MergeHostNames(names)
		out[id] = totals
	}
	return out, nil
}

func (m *memoryRepo) eventKinds(jobID int64) []string {
	kinds := []string{}
	for _, event := range m.events {
		if event.JobID == jobID {
			kinds = append(kinds, event.Kind)
		}
	}
	return kinds
}

func (m *memoryRepo) List(context.Context) ([]domainloadjob.Job, error) {
	items := make([]domainloadjob.Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		items = append(items, job)
	}
	return items, nil
}

func (m *memoryRepo) ByID(_ context.Context, id int64) (domainloadjob.Job, error) {
	job, ok := m.jobs[id]
	if !ok {
		return domainloadjob.Job{}, domain.ErrNotFound
	}
	return job, nil
}

func (m *memoryRepo) Insert(_ context.Context, job domainloadjob.Job) (domainloadjob.Job, error) {
	job.ID = m.nextID
	m.nextID++
	now := time.Now().UTC()
	job.CreatedAt = now
	job.UpdatedAt = now
	m.jobs[job.ID] = job
	return job, nil
}

func (m *memoryRepo) Update(_ context.Context, id int64, job domainloadjob.Job) (domainloadjob.Job, error) {
	existing, ok := m.jobs[id]
	if !ok {
		return domainloadjob.Job{}, domain.ErrNotFound
	}
	job.ID = id
	job.CreatedAt = existing.CreatedAt
	job.RuntimeJobID = existing.RuntimeJobID
	job.FolderID = existing.FolderID
	job.UpdatedAt = time.Now().UTC()
	m.jobs[id] = job
	return job, nil
}

func (m *memoryRepo) SetState(_ context.Context, id int64, state string, runtimeJobID string, at time.Time) (domainloadjob.Job, error) {
	job, ok := m.jobs[id]
	if !ok {
		return domainloadjob.Job{}, domain.ErrNotFound
	}
	job.State = state
	job.RuntimeJobID = runtimeJobID
	moment := at
	if state == domainloadjob.StateRunning {
		job.StartedAt = &moment
	} else {
		job.StoppedAt = &moment
	}
	job.UpdatedAt = at
	m.jobs[id] = job
	return job, nil
}

func (m *memoryRepo) Delete(_ context.Context, id int64) error {
	if _, ok := m.jobs[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.jobs, id)
	delete(m.slices, id)
	return nil
}

func (m *memoryRepo) Folders(context.Context) ([]domainloadjob.Folder, error) {
	items := make([]domainloadjob.Folder, 0, len(m.folders))
	for _, folder := range m.folders {
		items = append(items, folder)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (m *memoryRepo) folderNameTaken(id int64, name string) bool {
	for _, folder := range m.folders {
		if folder.ID != id && strings.EqualFold(folder.Name, name) {
			return true
		}
	}
	return false
}

func (m *memoryRepo) InsertFolder(_ context.Context, folder domainloadjob.Folder) (domainloadjob.Folder, error) {
	if m.folders == nil {
		m.folders = map[int64]domainloadjob.Folder{}
	}
	if m.folderNameTaken(0, folder.Name) {
		return domainloadjob.Folder{}, domain.ErrAlreadyExists
	}
	folder.ID = m.nextID
	m.nextID++
	m.folders[folder.ID] = folder
	return folder, nil
}

func (m *memoryRepo) RenameFolder(_ context.Context, id int64, name string) (domainloadjob.Folder, error) {
	folder, ok := m.folders[id]
	if !ok {
		return domainloadjob.Folder{}, domain.ErrNotFound
	}
	if m.folderNameTaken(id, name) {
		return domainloadjob.Folder{}, domain.ErrAlreadyExists
	}
	folder.Name = name
	m.folders[id] = folder
	return folder, nil
}

func (m *memoryRepo) DeleteFolder(_ context.Context, id int64) error {
	if _, ok := m.folders[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.folders, id)
	for jobID, job := range m.jobs {
		if job.FolderID == id {
			job.FolderID = 0
			m.jobs[jobID] = job
		}
	}
	return nil
}

func (m *memoryRepo) MoveJobs(_ context.Context, folderID int64, jobIDs []int64) (int64, error) {
	if _, ok := m.folders[folderID]; folderID > 0 && !ok {
		return 0, domain.ErrNotFound
	}
	moved := int64(0)
	for _, id := range jobIDs {
		job, ok := m.jobs[id]
		if !ok || job.FolderID == folderID {
			continue
		}
		job.FolderID = folderID
		m.jobs[id] = job
		moved++
	}
	return moved, nil
}

func (m *memoryRepo) InsertRun(_ context.Context, run domainloadjob.Run) (domainloadjob.Run, error) {
	run.ID = int64(len(m.runs) + 1)
	m.runs = append(m.runs, run)
	return run, nil
}

func (m *memoryRepo) ListRuns(_ context.Context, jobID int64, _ int) ([]domainloadjob.Run, error) {
	items := []domainloadjob.Run{}
	for index := len(m.runs) - 1; index >= 0; index-- {
		if m.runs[index].LoadJobID == jobID {
			items = append(items, m.runs[index])
		}
	}
	return items, nil
}

func (m *memoryRepo) LatestRun(_ context.Context, jobID int64) (domainloadjob.Run, error) {
	for index := len(m.runs) - 1; index >= 0; index-- {
		if m.runs[index].LoadJobID == jobID {
			return m.runs[index], nil
		}
	}
	return domainloadjob.Run{}, domain.ErrNotFound
}

func (m *memoryRepo) ListRunErrors(context.Context, int64) ([]domainloadjob.RunError, error) {
	return nil, nil
}

func (m *memoryRepo) AggregateErrors(context.Context, int64, time.Time) ([]domainloadjob.ErrorStat, error) {
	return nil, nil
}

func (m *memoryRepo) DeleteRunsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (m *memoryRepo) DeleteRunErrorsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeRuntime struct {
	statuses    map[string]executor.Status
	started     []string
	stopped     []string
	stopErr     error
	stopAll     int
	sentConfig  executor.Config
	adopted     map[string]executor.Config
	startOpts   executor.StartOptions
	sentTo      int64
	unreachable bool
	down        map[int64]bool
	names       map[int64]string
	startErr    map[int64]error
	fenced      map[int64]time.Time
	resizeErr   map[int64]error
	resized     []string
	hang        map[int64]bool
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{
		statuses: map[string]executor.Status{},
		down:     map[int64]bool{},
		names:    map[int64]string{},
		fenced:   map[int64]time.Time{},
	}
}

func (f *fakeRuntime) Start(_ context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error) {
	if f.startErr != nil && f.startErr[opts.ExecutorHostID] != nil {
		return executor.Status{}, f.startErr[opts.ExecutorHostID]
	}
	f.started = append(f.started, opts.RuntimeID)
	f.startOpts = opts
	status := executor.Status{
		ID:               opts.RuntimeID,
		Name:             cfg.Name,
		Config:           cfg,
		Running:          true,
		Workers:          1,
		PlannedRate:      executor.PlannedRate(cfg),
		ExecutorHostID:   opts.ExecutorHostID,
		ExecutorHostName: f.names[opts.ExecutorHostID],
		StartedAt:        time.Now().UTC(),
	}
	f.statuses[opts.RuntimeID] = status
	return status, nil
}

func (f *fakeRuntime) Stop(_ context.Context, runtimeID string) (executor.Status, error) {
	f.stopped = append(f.stopped, runtimeID)
	if f.stopErr != nil {
		return executor.Status{}, f.stopErr
	}
	status, ok := f.statuses[runtimeID]
	if !ok {
		return executor.Status{}, executor.ErrAssignmentNotFound
	}
	status.Running = false
	status.StoppedAt = time.Now().UTC()
	delete(f.statuses, runtimeID)
	return status, nil
}

func (f *fakeRuntime) StopOn(ctx context.Context, executorHostID int64, runtimeID string) (executor.Status, error) {
	if f.hang[executorHostID] {
		<-ctx.Done()
		return executor.Status{}, ctx.Err()
	}
	f.stopped = append(f.stopped, runtimeID)
	if f.stopErr != nil {
		return executor.Status{}, f.stopErr
	}
	if f.unreachable || f.down[executorHostID] {
		return executor.Status{}, errors.New("connection refused")
	}
	status, ok := f.statuses[runtimeID]
	if !ok || status.ExecutorHostID != executorHostID {
		return executor.Status{}, executor.ErrAssignmentNotFound
	}
	status.Running = false
	status.StoppedAt = time.Now().UTC()
	delete(f.statuses, runtimeID)
	return status, nil
}

func (f *fakeRuntime) FencedAt(executorHostID int64) time.Time { return f.fenced[executorHostID] }

func (f *fakeRuntime) ResizeOn(_ context.Context, executorHostID int64, runtimeID string, eps float64,
	_ int64) (executor.Status, error) {
	if f.down[executorHostID] {
		return executor.Status{}, errors.New("connection refused")
	}
	if f.resizeErr[executorHostID] != nil {
		return executor.Status{}, f.resizeErr[executorHostID]
	}
	status, ok := f.statuses[runtimeID]
	if !ok || status.ExecutorHostID != executorHostID {
		return executor.Status{}, executor.ErrAssignmentNotFound
	}
	status.PlannedRate = eps
	f.statuses[runtimeID] = status
	f.resized = append(f.resized, runtimeID)
	return status, nil
}

func (f *fakeRuntime) StopAll() { f.stopAll++ }

func (f *fakeRuntime) Statuses() []executor.Status {
	items := make([]executor.Status, 0, len(f.statuses))
	for _, status := range f.statuses {
		items = append(items, status)
	}
	return items
}

func (f *fakeRuntime) ByID(runtimeID string) (executor.Status, bool) {
	status, ok := f.statuses[runtimeID]
	return status, ok
}

func (f *fakeRuntime) Available() bool { return !f.unreachable }

func (f *fakeRuntime) AvailableFor(executorHostID int64) bool {
	if f.unreachable {
		return false
	}
	return !f.down[executorHostID]
}

func (f *fakeRuntime) ExecutorName(executorHostID int64) string { return f.names[executorHostID] }

func (f *fakeRuntime) Executors() []domainloadjob.ExecutorOption {
	options := make([]domainloadjob.ExecutorOption, 0, len(f.names))
	for id, name := range f.names {
		options = append(options, domainloadjob.ExecutorOption{ID: id, Name: name, Available: !f.down[id]})
	}
	return options
}

func (f *fakeRuntime) Nodes() []domainloadjob.NodeHealth {
	nodes := []domainloadjob.NodeHealth{{HostID: 0, Healthy: f.AvailableFor(0), Fenceable: true, Resizable: true}}
	for id, name := range f.names {
		nodes = append(nodes, domainloadjob.NodeHealth{HostID: id, Name: name, Healthy: f.AvailableFor(id), Fenceable: true, Resizable: true})
	}
	return nodes
}

func (f *fakeRuntime) Adopt(runtimeID string, cfg executor.Config) {
	if f.adopted == nil {
		f.adopted = map[string]executor.Config{}
	}
	f.adopted[runtimeID] = cfg
}

func (f *fakeRuntime) SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error {
	f.sentConfig = cfg
	f.sentTo = executorHostID
	return executor.SendOne(ctx, cfg, sourceIndex)
}

func (f *fakeRuntime) SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int,
	executorHostID int64) (int, error) {
	f.sentConfig = cfg
	f.sentTo = executorHostID
	return executor.SendBatch(ctx, cfg, sourceIndex, count)
}

type fakePlanner struct{}

func (p fakePlanner) WithAdmissionPlan(_ []executor.Status, request orchestrator.Request, run func(orchestrator.Request) error) error {
	return run(request)
}

func (p fakePlanner) Status([]executor.Status) orchestrator.Status {
	return orchestrator.Status{}
}

func (p fakePlanner) Settings() orchestrator.Settings {
	return orchestrator.Settings{}
}

func (p fakePlanner) UpdateSettings(settings orchestrator.Settings) (orchestrator.Settings, error) {
	return settings, nil
}

type fakeCatalog map[string]domaintemplate.Template

func (c fakeCatalog) List(context.Context) ([]domaintemplate.Template, error) {
	items := make([]domaintemplate.Template, 0, len(c))
	for _, item := range c {
		items = append(items, item)
	}
	return items, nil
}

func (c fakeCatalog) ByName(_ context.Context, name string) (domaintemplate.Template, error) {
	item, ok := c[name]
	if !ok {
		return domaintemplate.Template{}, domain.ErrNotFound
	}
	return item, nil
}

type fakeOverrides map[string]any

func (f fakeOverrides) Overrides(context.Context) (map[string]any, error) {
	return f, nil
}

func restartedConsole(repo *memoryRepo, runtime domainloadjob.Runtime) *Service {
	return New(repo, runtime, fakePlanner{}, NewTemplateResolver(fakeCatalog{}), NewOverridesApplier(fakeOverrides{}), nil)
}

func newService(t *testing.T, catalog fakeCatalog) (*Service, *memoryRepo, *fakeRuntime) {
	t.Helper()
	repo := newMemoryRepo()
	runtime := newFakeRuntime()
	service := New(repo, runtime, fakePlanner{}, NewTemplateResolver(catalog),
		NewOverridesApplier(fakeOverrides{}), nil)
	return service, repo, runtime
}

func jobConfig(t *testing.T, name string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"duration": "1s",
		"sources": []any{map[string]any{
			"name": name,
			"type": "syslog",
			"receiver": map[string]any{
				"host":      "127.0.0.1",
				"port":      514,
				"transport": "udp",
			},
			"generation": map[string]any{
				"eps":      100,
				"template": map[string]any{"body": "host={hostname}"},
			},
		}},
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	return raw
}

func saveJob(t *testing.T, service *Service, name string) domainloadjob.View {
	t.Helper()
	view, err := service.Create(context.Background(), domainloadjob.Job{
		Name:    name,
		Config:  jobConfig(t, name),
		Enabled: true,
		State:   domainloadjob.StateStopped,
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	return view
}

func TestStartUsesStableRuntimePrefix(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "stable")

	started, err := service.Start(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	prefix := domainloadjob.RuntimePrefix(domainloadjob.Job{ID: saved.ID, Name: saved.Name})
	if !strings.HasPrefix(started.RuntimeJobID, prefix+"-run-") {
		t.Fatalf("runtime id %q does not use the %q prefix", started.RuntimeJobID, prefix)
	}
	if !started.Running || started.State != domainloadjob.StateRunning {
		t.Fatalf("job is not running: %+v", started)
	}
	if len(runtime.started) != 1 {
		t.Fatalf("runtime started %d times", len(runtime.started))
	}
}

func TestStartIsIdempotentWhileRunning(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "idempotent")

	first, err := service.Start(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	second, err := service.Start(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if second.RuntimeJobID != first.RuntimeJobID {
		t.Fatalf("second start created a new runtime id: %q vs %q", second.RuntimeJobID, first.RuntimeJobID)
	}
	if len(runtime.started) != 1 {
		t.Fatalf("runtime started %d times, want 1", len(runtime.started))
	}
}

func TestRestartAllocatesNewRuntimeID(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "restartable")

	started, err := service.Start(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	restarted, err := service.Restart(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if restarted.RuntimeJobID == started.RuntimeJobID {
		t.Fatalf("restart reused runtime id %q", restarted.RuntimeJobID)
	}
	if !restarted.Running {
		t.Fatalf("restarted job is not running: %+v", restarted)
	}
}

func TestSaveRunningJobRequiresExplicitStop(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "busy")
	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("start: %v", err)
	}

	update := domainloadjob.Job{Name: "busy", Config: jobConfig(t, "busy"), Enabled: true}
	_, err := service.Save(context.Background(), saved.ID, update, false)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
	if _, err := service.Save(context.Background(), saved.ID, update, true); err != nil {
		t.Fatalf("save with stop_running: %v", err)
	}
	if len(runtime.stopped) != 1 {
		t.Fatalf("runtime was not stopped before saving: %+v", runtime.stopped)
	}
}

func TestStopPersistsRunAndClearsState(t *testing.T) {
	service, repo, _ := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "stoppable")
	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("start: %v", err)
	}

	stopped, err := service.Stop(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.Running || stopped.State != domainloadjob.StateStopped {
		t.Fatalf("job is still running: %+v", stopped)
	}
	if len(repo.runs) != 1 || repo.runs[0].LoadJobID != saved.ID {
		t.Fatalf("run was not persisted: %+v", repo.runs)
	}
}

func TestStopAllIgnoresMissingRuntime(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "stale")
	if _, err := repo.SetState(context.Background(), saved.ID, domainloadjob.StateRunning, "loadjob-1-run-stale", time.Now().UTC()); err != nil {
		t.Fatalf("set state: %v", err)
	}
	runtime.stopErr = executor.ErrAssignmentNotFound

	stopped, errs := service.StopAll(context.Background())
	if stopped != 1 {
		t.Fatalf("stopped = %d, want 1", stopped)
	}
	if len(errs) != 0 {
		t.Fatalf("stop-all reported errors for a stale runtime: %+v", errs)
	}
}

func TestPreviewResolvesTemplateByName(t *testing.T) {
	catalog := fakeCatalog{"named_json": {
		Name:        "named_json",
		Group:       "windows-events",
		Description: "вход пользователя",
		Body:        `{"message":"named-template","source":"{src_type}"}`,
	}}
	service, _, _ := newService(t, catalog)

	var cfg executor.Config
	if err := json.Unmarshal(jobConfig(t, "preview"), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	cfg.Sources[0].Generation.Template.Body = ""
	cfg.Sources[0].Generation.Template.Name = "named_json"

	payloads, err := service.Preview(context.Background(), cfg, 1)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(payloads) == 0 || !strings.Contains(payloads[0].Payload, "named-template") {
		t.Fatalf("preview payloads = %+v", payloads)
	}
	if !strings.Contains(payloads[0].Payload, `"source":"windows-events"`) {
		t.Fatalf("src_type should fall back to the template group: %+v", payloads)
	}
}

func TestPreviewPrefersTheSourceGroupOverTheTemplateGroup(t *testing.T) {
	catalog := fakeCatalog{"named_json": {
		Name:  "named_json",
		Group: "windows-events",
		Body:  `{"message":"named-template","source":"{src_type}"}`,
	}}
	service, _, _ := newService(t, catalog)

	var cfg executor.Config
	if err := json.Unmarshal(jobConfig(t, "preview"), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	cfg.Sources[0].Generation.Template.Body = ""
	cfg.Sources[0].Generation.Template.Name = "named_json"
	cfg.Sources[0].SourceGroup = "dc-01"

	payloads, err := service.Preview(context.Background(), cfg, 1)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(payloads) == 0 || !strings.Contains(payloads[0].Payload, `"source":"dc-01"`) {
		t.Fatalf("source group should win over the template group: %+v", payloads)
	}
}

func TestPreviewPicksBodiesFromTheTemplateGroup(t *testing.T) {
	catalog := fakeCatalog{
		"win-logon":  {Name: "win-logon", Group: "windows-events", Body: `{"event":"logon"}`},
		"win-logoff": {Name: "win-logoff", Group: "windows-events", Body: `{"event":"logoff"}`},
		"asa-deny":   {Name: "asa-deny", Group: "cisco-asa", Body: `{"event":"deny"}`},
	}
	service, _, _ := newService(t, catalog)

	var cfg executor.Config
	if err := json.Unmarshal(jobConfig(t, "preview"), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	cfg.Sources[0].Generation.Template.Body = ""
	cfg.Sources[0].Generation.Template.Group = "windows-events"

	payloads, err := service.Preview(context.Background(), cfg, 24)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(payloads) == 0 {
		t.Fatal("preview returned no payloads")
	}
	seen := map[string]int{}
	for _, item := range payloads {
		payload := item.Payload
		if strings.Contains(payload, "deny") {
			t.Fatalf("payload leaked from another group: %q", payload)
		}
		switch {
		case strings.Contains(payload, "logon"):
			seen["logon"]++
		case strings.Contains(payload, "logoff"):
			seen["logoff"]++
		default:
			t.Fatalf("payload came from outside the group: %q", payload)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("group pool should mix both templates, got %+v", seen)
	}
}

func TestPreviewRequiresATemplate(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})

	var cfg executor.Config
	if err := json.Unmarshal(jobConfig(t, "preview"), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	cfg.Sources[0].Generation.Template.Body = ""

	_, err := service.Preview(context.Background(), cfg, 1)
	if err == nil || !strings.Contains(err.Error(), "template") {
		t.Fatalf("expected a template error, got %v", err)
	}
}

func TestSummariesReportRuntimeCounters(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "counters")
	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("start: %v", err)
	}

	summaries, err := service.Summaries(context.Background())
	if err != nil {
		t.Fatalf("summaries: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("summaries = %+v", summaries)
	}
	if !summaries[0].Running || summaries[0].PlannedRate != 100 {
		t.Fatalf("unexpected summary: %+v", summaries[0])
	}
}

func TestReconcileClosesJobsMissingFromGenerator(t *testing.T) {
	service, repo, _ := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "orphan")
	if _, err := repo.SetState(context.Background(), saved.ID, domainloadjob.StateRunning, "loadjob-1-run-orphan", time.Now().UTC()); err != nil {
		t.Fatalf("set state: %v", err)
	}

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateStopped || job.RuntimeJobID != "" {
		t.Fatalf("orphan job was not reset: %+v", job)
	}
}
