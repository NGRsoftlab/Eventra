package gitlab

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domaingitlab "epsgen/internal/domain/gitlab"
	"epsgen/internal/domain/identity"
	"epsgen/internal/gitlab"
)

type memoryRepo struct {
	settings  domaingitlab.Settings
	tokens    map[int64]string
	projects  map[int64]domaingitlab.Project
	groups    map[int64]domaingitlab.Group
	runs      map[string]domaingitlab.Run
	nextID    int64
	updates   int
	failNames map[string]struct{}
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		tokens:    map[int64]string{},
		projects:  map[int64]domaingitlab.Project{},
		groups:    map[int64]domaingitlab.Group{},
		runs:      map[string]domaingitlab.Run{},
		nextID:    1,
		failNames: map[string]struct{}{},
	}
}

func (m *memoryRepo) Settings(context.Context) (domaingitlab.Settings, error) {
	if m.settings.BaseURL == "" {
		return domaingitlab.Settings{}, domain.ErrNotFound
	}
	return m.settings, nil
}

func (m *memoryRepo) SaveSettings(_ context.Context, settings domaingitlab.Settings) (domaingitlab.Settings, error) {
	m.settings = settings
	return settings, nil
}

func (m *memoryRepo) UserToken(_ context.Context, userID int64) (domaingitlab.UserToken, error) {
	_, ok := m.tokens[userID]
	return domaingitlab.UserToken{HasToken: ok}, nil
}

func (m *memoryRepo) UserTokenSecret(_ context.Context, userID int64) (string, error) {
	token, ok := m.tokens[userID]
	if !ok {
		return "", domaingitlab.ErrTokenNotSet
	}
	return token, nil
}

func (m *memoryRepo) SaveUserToken(_ context.Context, userID int64, token string) (domaingitlab.UserToken, error) {
	m.tokens[userID] = token
	return domaingitlab.UserToken{HasToken: true}, nil
}

func (m *memoryRepo) DeleteUserToken(_ context.Context, userID int64) error {
	delete(m.tokens, userID)
	return nil
}

func (m *memoryRepo) ListProjects(context.Context) ([]domaingitlab.Project, error) {
	items := []domaingitlab.Project{}
	for _, project := range m.projects {
		items = append(items, project)
	}
	return items, nil
}

func (m *memoryRepo) Project(_ context.Context, id int64) (domaingitlab.Project, error) {
	project, ok := m.projects[id]
	if !ok {
		return domaingitlab.Project{}, domain.ErrNotFound
	}
	return project, nil
}

func (m *memoryRepo) InsertProject(_ context.Context, project domaingitlab.Project) (domaingitlab.Project, error) {
	if _, taken := m.failNames[project.Name]; taken {
		return domaingitlab.Project{}, domain.ErrAlreadyExists
	}
	project.ID = m.nextID
	m.nextID++
	m.projects[project.ID] = project
	m.failNames[project.Name] = struct{}{}
	return project, nil
}

func (m *memoryRepo) UpdateProject(_ context.Context, id int64, project domaingitlab.Project) (domaingitlab.Project, error) {
	if _, ok := m.projects[id]; !ok {
		return domaingitlab.Project{}, domain.ErrNotFound
	}
	project.ID = id
	m.projects[id] = project
	return project, nil
}

func (m *memoryRepo) DeleteProject(_ context.Context, id int64) error {
	if _, ok := m.projects[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.projects, id)
	return nil
}

func (m *memoryRepo) ListGroups(context.Context) ([]domaingitlab.Group, error) {
	items := []domaingitlab.Group{}
	for _, group := range m.groups {
		items = append(items, group)
	}
	return items, nil
}

func (m *memoryRepo) Group(_ context.Context, id int64) (domaingitlab.Group, error) {
	group, ok := m.groups[id]
	if !ok {
		return domaingitlab.Group{}, domain.ErrNotFound
	}
	return group, nil
}

func (m *memoryRepo) InsertGroup(_ context.Context, group domaingitlab.Group) (domaingitlab.Group, error) {
	group.ID = m.nextID
	m.nextID++
	m.groups[group.ID] = group
	return group, nil
}

func (m *memoryRepo) UpdateGroup(_ context.Context, id int64, group domaingitlab.Group) (domaingitlab.Group, error) {
	if _, ok := m.groups[id]; !ok {
		return domaingitlab.Group{}, domain.ErrNotFound
	}
	group.ID = id
	m.groups[id] = group
	return group, nil
}

func (m *memoryRepo) DeleteGroup(_ context.Context, id int64) error {
	if _, ok := m.groups[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.groups, id)
	return nil
}

func (m *memoryRepo) ListRuns(_ context.Context, limit int) ([]domaingitlab.Run, error) {
	items := []domaingitlab.Run{}
	for _, run := range m.runs {
		items = append(items, run)
		if len(items) == limit {
			break
		}
	}
	return items, nil
}

func (m *memoryRepo) Run(_ context.Context, id string) (domaingitlab.Run, error) {
	run, ok := m.runs[id]
	if !ok {
		return domaingitlab.Run{}, domain.ErrNotFound
	}
	return run, nil
}

func (m *memoryRepo) InsertRun(_ context.Context, run domaingitlab.Run) (domaingitlab.Run, error) {
	m.runs[run.ID] = run
	return run, nil
}

func (m *memoryRepo) UpdateRun(_ context.Context, run domaingitlab.Run) (domaingitlab.Run, error) {
	existing, ok := m.runs[run.ID]
	if !ok {
		return domaingitlab.Run{}, domain.ErrNotFound
	}
	m.updates++
	run.Kind = existing.Kind
	run.TargetID = existing.TargetID
	run.TargetName = existing.TargetName
	run.StartedByUsername = existing.StartedByUsername
	m.runs[run.ID] = run
	return run, nil
}

func (m *memoryRepo) MarkActiveRunsFailed(context.Context, string, time.Time) (int64, error) {
	return 0, nil
}

func (m *memoryRepo) DeleteRunsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeClient struct {
	baseURL       string
	token         string
	branches      []string
	pipelines     map[string]gitlab.Pipeline
	jobs          map[int64][]gitlab.Job
	pipelineCalls []string
	err           error
}

func (c *fakeClient) BaseURL() string { return c.baseURL }

func (c *fakeClient) Identity(context.Context) (gitlab.Identity, error) {
	if c.err != nil {
		return gitlab.Identity{}, c.err
	}
	return gitlab.Identity{Version: "17.0", Username: "bot"}, nil
}

func (c *fakeClient) Project(context.Context, string) (gitlab.Project, error) {
	if c.err != nil {
		return gitlab.Project{}, c.err
	}
	return gitlab.Project{Name: "api", PathWithNamespace: "team/api", DefaultBranch: "main"}, nil
}

func (c *fakeClient) BranchExists(context.Context, string, string) (bool, error) {
	if c.err != nil {
		return false, c.err
	}
	return true, nil
}

func (c *fakeClient) Branches(_ context.Context, _ string, search string, _ int) ([]string, error) {
	if c.err != nil {
		return nil, c.err
	}
	if search == "" {
		return c.branches, nil
	}
	filtered := []string{}
	for _, branch := range c.branches {
		if strings.Contains(branch, search) {
			filtered = append(filtered, branch)
		}
	}
	return filtered, nil
}

func (c *fakeClient) LatestPipeline(_ context.Context, _ string, branch string) (gitlab.Pipeline, bool, error) {
	c.pipelineCalls = append(c.pipelineCalls, branch)
	if c.err != nil {
		return gitlab.Pipeline{}, false, c.err
	}
	pipeline, ok := c.pipelines[branch]
	return pipeline, ok, nil
}

func (c *fakeClient) PipelineJobs(_ context.Context, _ string, pipelineID int64) ([]gitlab.Job, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.jobs[pipelineID], nil
}

type fakeClients struct {
	client *fakeClient
}

func (f *fakeClients) Client(baseURL string, token string) domaingitlab.Client {
	if f.client == nil {
		f.client = &fakeClient{}
	}
	f.client.baseURL = baseURL
	f.client.token = token
	return f.client
}

type fakeRunner struct {
	active   []gitlab.RunStatus
	started  []gitlab.RunRequest
	startErr error
}

func (f *fakeRunner) Start(request gitlab.RunRequest) (gitlab.RunStatus, error) {
	if f.startErr != nil {
		return gitlab.RunStatus{}, f.startErr
	}
	f.started = append(f.started, request)
	return gitlab.RunStatus{RunID: request.RunID, Status: gitlab.StatusRunning}, nil
}

func (f *fakeRunner) Stop(runID string) (gitlab.RunStatus, error) {
	return gitlab.RunStatus{RunID: runID, Status: gitlab.StatusCancelled}, nil
}

func (f *fakeRunner) Status(string) (gitlab.RunStatus, bool) { return gitlab.RunStatus{}, false }

func (f *fakeRunner) ActiveRuns() []gitlab.RunStatus { return f.active }

func (f *fakeRunner) Subscribe(string, int) gitlab.Subscription {
	return gitlab.Subscription{Cancel: func() {}}
}

func (f *fakeRunner) StopAll() {}

func (f *fakeRunner) PruneFinished(time.Duration) {}

func newService(repo *memoryRepo, runner *fakeRunner) *Service {
	return New(repo, &fakeClients{}, runner, nil, Options{RequestTimeout: time.Second})
}

func newServiceWithClient(repo *memoryRepo, runner *fakeRunner, client *fakeClient) *Service {
	return New(repo, &fakeClients{client: client}, runner, nil, Options{RequestTimeout: time.Second})
}

func userContext(id int64, username string) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: id, Username: username, Roles: []string{"gitlab"}, Active: true},
	})
}

func configuredRepo() *memoryRepo {
	repo := newMemoryRepo()
	repo.tokens[1] = "token"
	repo.settings = domaingitlab.Settings{BaseURL: "https://gitlab.example.com", SourceBranch: "master"}
	return repo
}

func TestSettingsValidation(t *testing.T) {
	service := newService(newMemoryRepo(), &fakeRunner{})
	ctx := userContext(1, "alice")

	if _, err := service.SaveSettings(ctx, "  ", ""); !errors.Is(err, domaingitlab.ErrBaseURLNeeded) {
		t.Fatalf("empty base url: %v", err)
	}
	if _, err := service.SaveSettings(ctx, "gitlab.example.com", ""); !errors.Is(err, domaingitlab.ErrBaseURLInvalid) {
		t.Fatalf("relative base url: %v", err)
	}
	saved, err := service.SaveSettings(ctx, "https://gitlab.example.com/", "")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.BaseURL != "https://gitlab.example.com" || saved.SourceBranch != domaingitlab.DefaultBranch {
		t.Fatalf("saved settings = %+v", saved)
	}
}

func TestPersonalTokenLifecycle(t *testing.T) {
	repo := newMemoryRepo()
	repo.settings = domaingitlab.Settings{BaseURL: "https://gitlab.example.com"}
	service := newService(repo, &fakeRunner{})
	ctx := userContext(7, "bob")

	if _, err := service.SaveToken(ctx, "  "); !errors.Is(err, domaingitlab.ErrTokenEmpty) {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := service.SaveToken(context.Background(), "glpat-x"); domain.KindOf(err) != domain.KindUnauthorized {
		t.Fatalf("anonymous save: %v", err)
	}
	if _, err := service.SaveToken(ctx, " glpat-bob "); err != nil {
		t.Fatalf("save: %v", err)
	}
	if repo.tokens[7] != "glpat-bob" {
		t.Fatalf("stored tokens = %v", repo.tokens)
	}
	state, settings, err := service.Token(ctx)
	if err != nil || !state.HasToken || settings.BaseURL != "https://gitlab.example.com" {
		t.Fatalf("token state = %+v %+v %v", state, settings, err)
	}
	if err := service.DeleteToken(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if state, _, _ := service.Token(ctx); state.HasToken {
		t.Fatalf("token survived delete")
	}
}

func TestRunUsesTheCallersOwnToken(t *testing.T) {
	repo := configuredRepo()
	repo.tokens[2] = "glpat-bob"
	runner := &fakeRunner{}
	service := newService(repo, runner)
	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	created, _, err := service.CreateProject(userContext(1, "alice"), project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	run, err := service.RunProject(userContext(2, "bob"), created.ID)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if runner.started[0].Connection.Token != "glpat-bob" || run.StartedByUsername != "bob" {
		t.Fatalf("run = %+v, connection = %+v", run, runner.started[0].Connection)
	}

	if _, err := service.RunProject(userContext(3, "carol"), created.ID); !errors.Is(err, domaingitlab.ErrTokenNotSet) {
		t.Fatalf("expected gitlab_token_not_set, got %v", err)
	}
}

func TestProjectNameConflict(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, &fakeRunner{})
	ctx := userContext(1, "alice")
	project, err := domaingitlab.NewProject("api", "42", "", []string{"deploy"}, false)
	if err != nil {
		t.Fatalf("build project: %v", err)
	}
	if _, _, err := service.CreateProject(ctx, project); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, _, err = service.CreateProject(ctx, project)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
}

func TestRunRequiresConfiguredGitLab(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, &fakeRunner{})
	ctx := userContext(1, "alice")
	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	created, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := service.RunProject(ctx, created.ID); !errors.Is(err, domaingitlab.ErrNotConfigured) {
		t.Fatalf("expected gitlab_not_configured, got %v", err)
	}
}

func TestBranchesRequireProjectID(t *testing.T) {
	service := newService(configuredRepo(), &fakeRunner{})
	if _, err := service.Branches(userContext(1, "alice"), "  ", ""); !errors.Is(err, domaingitlab.ErrProjectIDRequired) {
		t.Fatalf("expected project_id to be required, got %v", err)
	}
}

func TestJobsComeFromTheLatestPipelineOfTheBranch(t *testing.T) {
	client := &fakeClient{
		pipelines: map[string]gitlab.Pipeline{
			"master":       {ID: 77},
			"feature/beta": {ID: 91},
		},
		jobs: map[int64][]gitlab.Job{
			77: {
				{ID: 3, Name: "deploy", Status: "manual"},
				{ID: 2, Name: "build-binary", Status: "success"},
				{ID: 1, Name: "build-binary", Status: "failed"},
			},
			91: {{ID: 9, Name: "smoke", Status: "manual"}},
		},
	}
	service := newServiceWithClient(configuredRepo(), &fakeRunner{}, client)
	ctx := userContext(1, "alice")

	names, err := service.Jobs(ctx, "1038", "feature/beta")
	if err != nil {
		t.Fatalf("jobs: %v", err)
	}
	if len(names) != 1 || names[0] != "smoke" {
		t.Fatalf("jobs = %v", names)
	}

	names, err = service.Jobs(ctx, "1038", "  ")
	if err != nil {
		t.Fatalf("jobs on default branch: %v", err)
	}
	if len(names) != 2 || names[0] != "build-binary" || names[1] != "deploy" {
		t.Fatalf("jobs on default branch = %v, want deduplicated and sorted", names)
	}
	if len(client.pipelineCalls) != 2 || client.pipelineCalls[1] != "master" {
		t.Fatalf("pipeline lookups = %v, want the configured source branch as fallback", client.pipelineCalls)
	}
}

func TestJobsAreEmptyWhenTheBranchHasNoPipeline(t *testing.T) {
	client := &fakeClient{pipelines: map[string]gitlab.Pipeline{}}
	service := newServiceWithClient(configuredRepo(), &fakeRunner{}, client)

	names, err := service.Jobs(userContext(1, "alice"), "1038", "fresh-branch")
	if err != nil {
		t.Fatalf("jobs: %v", err)
	}
	if names == nil || len(names) != 0 {
		t.Fatalf("jobs = %v, want an empty list without an error", names)
	}
}

func TestJobsRequireProjectID(t *testing.T) {
	service := newService(configuredRepo(), &fakeRunner{})
	if _, err := service.Jobs(userContext(1, "alice"), "  ", "master"); !errors.Is(err, domaingitlab.ErrProjectIDRequired) {
		t.Fatalf("expected project_id to be required, got %v", err)
	}
}

func TestBranchesComeFromGitLab(t *testing.T) {
	client := &fakeClient{branches: []string{"master", "release-9000", "feature/login"}}
	service := newServiceWithClient(configuredRepo(), &fakeRunner{}, client)
	ctx := userContext(1, "alice")

	all, err := service.Branches(ctx, "1038", "")
	if err != nil {
		t.Fatalf("branches: %v", err)
	}
	if len(all) != 3 || all[0] != "master" {
		t.Fatalf("branches = %v", all)
	}
	if client.baseURL != "https://gitlab.example.com" || client.token != "token" {
		t.Fatalf("client built from %q with token %q", client.baseURL, client.token)
	}

	filtered, err := service.Branches(ctx, "1038", "release")
	if err != nil {
		t.Fatalf("filtered branches: %v", err)
	}
	if len(filtered) != 1 || filtered[0] != "release-9000" {
		t.Fatalf("filtered = %v", filtered)
	}
}

func TestBranchesNeedConfiguredGitLab(t *testing.T) {
	service := newService(newMemoryRepo(), &fakeRunner{})
	if _, err := service.Branches(userContext(1, "alice"), "1038", ""); !errors.Is(err, domaingitlab.ErrNotConfigured) {
		t.Fatalf("expected gitlab_not_configured, got %v", err)
	}
}

func TestRunPassesTheConnectionToTheRunner(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")
	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	created, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := service.RunProject(ctx, created.ID); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(runner.started) != 1 {
		t.Fatalf("runner started %d runs", len(runner.started))
	}
	connection := runner.started[0].Connection
	if connection.BaseURL != "https://gitlab.example.com" || connection.Token != "token" {
		t.Fatalf("connection = %+v", connection)
	}
}

func TestPersistThrottlesRunningUpdatesButAlwaysKeepsTheFinalOne(t *testing.T) {
	repo := configuredRepo()
	service := New(repo, &fakeClients{}, &fakeRunner{}, nil,
		Options{RequestTimeout: time.Second, PersistPeriod: time.Hour})
	ctx := userContext(1, "alice")
	if _, err := repo.InsertRun(ctx, domaingitlab.Run{ID: "glrun-1", Status: gitlab.StatusQueued}); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	service.persist(gitlab.RunStatus{RunID: "glrun-1", Status: gitlab.StatusRunning, LogTail: "first"})
	service.persist(gitlab.RunStatus{RunID: "glrun-1", Status: gitlab.StatusRunning, LogTail: "second"})
	if repo.runs["glrun-1"].LogTail != "first" {
		t.Fatalf("second running update should have been throttled: %+v", repo.runs["glrun-1"])
	}

	service.persist(gitlab.RunStatus{RunID: "glrun-1", Status: gitlab.StatusSucceeded, LogTail: "final"})
	stored := repo.runs["glrun-1"]
	if stored.Status != gitlab.StatusSucceeded || stored.LogTail != "final" {
		t.Fatalf("terminal update was dropped: %+v", stored)
	}
	if repo.updates != 2 {
		t.Fatalf("expected 2 writes, got %d", repo.updates)
	}
}

func TestRunRejectsASecondRunOfTheSameTarget(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")
	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	created, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	run, err := service.RunProject(ctx, created.ID)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != gitlab.StatusRunning {
		t.Fatalf("run = %+v", run)
	}

	runner.active = []gitlab.RunStatus{{RunID: run.ID, Kind: gitlab.KindProject, TargetID: created.ID}}
	_, err = service.RunProject(ctx, created.ID)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict for a second run, got %v", err)
	}
}

func TestRetryRunUsesCurrentConfigurationAndStartsANewRun(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")
	project, _ := domaingitlab.NewProject("api", "42", "master", []string{"build"}, false)
	created, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	initial, err := service.RunProject(ctx, created.ID)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	stored := repo.runs[initial.ID]
	stored.Status = gitlab.StatusSucceeded
	repo.runs[initial.ID] = stored
	updated, _ := domaingitlab.NewProject("api", "42", "release", []string{"deploy"}, true)
	if _, _, err := service.UpdateProject(ctx, created.ID, updated); err != nil {
		t.Fatalf("update: %v", err)
	}

	retried, err := service.RetryRun(ctx, initial.ID)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.ID == initial.ID || len(runner.started) != 2 {
		t.Fatalf("retry did not create a new run: %+v", retried)
	}
	request := runner.started[1]
	if request.Targets[0].SourceBranch != "release" || request.Targets[0].Steps[0] != "deploy" ||
		!request.Targets[0].Artifact {
		t.Fatalf("retry targets = %+v, want current project configuration", request.Targets)
	}
}

func TestRetryRunRejectsAnActiveRun(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")
	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	created, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	initial, err := service.RunProject(ctx, created.ID)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if _, err := service.RetryRun(ctx, initial.ID); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
}

func TestEmptyGroupCannotRun(t *testing.T) {
	repo := newMemoryRepo()
	repo.tokens[1] = "token"
	repo.settings = domaingitlab.Settings{BaseURL: "https://gitlab.example.com"}
	service := newService(repo, &fakeRunner{})
	ctx := userContext(1, "alice")
	group, err := domaingitlab.NewGroup("empty", "", false, nil)
	if err != nil {
		t.Fatalf("build group: %v", err)
	}
	created, err := service.CreateGroup(ctx, group)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if _, err := service.RunGroup(ctx, created.ID); !errors.Is(err, domaingitlab.ErrEmptyGroup) {
		t.Fatalf("expected an empty group error, got %v", err)
	}
}

func TestSequentialGroupKeepsTheItemOrderAndTellsTheRunner(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")

	executor, _ := domaingitlab.NewProject("script-executor", "10", "", nil, false)
	createdExecutor, _, err := service.CreateProject(ctx, executor)
	if err != nil {
		t.Fatalf("create executor: %v", err)
	}
	runnerProject, _ := domaingitlab.NewProject("script-runner", "11", "", nil, false)
	createdRunner, _, err := service.CreateProject(ctx, runnerProject)
	if err != nil {
		t.Fatalf("create runner: %v", err)
	}

	group, err := domaingitlab.NewGroup("deploy", "", true, []domaingitlab.GroupItem{
		{ProjectID: createdExecutor.ID},
		{ProjectID: createdRunner.ID},
	})
	if err != nil {
		t.Fatalf("build group: %v", err)
	}
	created, err := service.CreateGroup(ctx, group)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if _, err := service.RunGroup(ctx, created.ID); err != nil {
		t.Fatalf("run group: %v", err)
	}
	if len(runner.started) != 1 {
		t.Fatalf("runner started %d runs", len(runner.started))
	}
	request := runner.started[0]
	if !request.Sequential {
		t.Fatal("expected a sequential run request")
	}
	if len(request.Targets) != 2 ||
		request.Targets[0].Name != "script-executor" ||
		request.Targets[1].Name != "script-runner" {
		t.Fatalf("targets = %+v", request.Targets)
	}
}

func TestGroupItemBranchOverridesTheProjectBranch(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")

	overridden, _ := domaingitlab.NewProject("script-executor", "10", "develop", nil, false)
	createdOverridden, _, err := service.CreateProject(ctx, overridden)
	if err != nil {
		t.Fatalf("create first project: %v", err)
	}
	untouched, _ := domaingitlab.NewProject("script-runner", "11", "develop", nil, false)
	createdUntouched, _, err := service.CreateProject(ctx, untouched)
	if err != nil {
		t.Fatalf("create second project: %v", err)
	}

	group, err := domaingitlab.NewGroup("deploy", "", false, []domaingitlab.GroupItem{
		{ProjectID: createdOverridden.ID, BranchOverride: "release-9000"},
		{ProjectID: createdUntouched.ID},
	})
	if err != nil {
		t.Fatalf("build group: %v", err)
	}
	created, err := service.CreateGroup(ctx, group)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if _, err := service.RunGroup(ctx, created.ID); err != nil {
		t.Fatalf("run group: %v", err)
	}
	targets := runner.started[0].Targets
	if len(targets) != 2 {
		t.Fatalf("targets = %+v", targets)
	}
	if targets[0].SourceBranch != "release-9000" {
		t.Fatalf("first target branch = %q, want release-9000", targets[0].SourceBranch)
	}
	if targets[1].SourceBranch != "develop" {
		t.Fatalf("second target branch = %q, want the project branch develop", targets[1].SourceBranch)
	}
}

func TestGroupItemBranchIsValidated(t *testing.T) {
	if _, err := domaingitlab.NewGroup("deploy", "", false,
		[]domaingitlab.GroupItem{{ProjectID: 1, BranchOverride: "release 9000"}}); err == nil {
		t.Fatal("expected a branch with a space to be rejected")
	}
	group, err := domaingitlab.NewGroup("deploy", "", false,
		[]domaingitlab.GroupItem{{ProjectID: 1, BranchOverride: "  release-9000  "}})
	if err != nil {
		t.Fatalf("build group: %v", err)
	}
	if group.Items[0].BranchOverride != "release-9000" {
		t.Fatalf("branch = %q, want it trimmed", group.Items[0].BranchOverride)
	}
}

func TestParallelGroupDoesNotAskForSequentialRun(t *testing.T) {
	repo := configuredRepo()
	runner := &fakeRunner{}
	service := newService(repo, runner)
	ctx := userContext(1, "alice")

	project, _ := domaingitlab.NewProject("api", "42", "", nil, false)
	createdProject, _, err := service.CreateProject(ctx, project)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	group, err := domaingitlab.NewGroup("deploy", "", false, []domaingitlab.GroupItem{{ProjectID: createdProject.ID}})
	if err != nil {
		t.Fatalf("build group: %v", err)
	}
	created, err := service.CreateGroup(ctx, group)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if _, err := service.RunGroup(ctx, created.ID); err != nil {
		t.Fatalf("run group: %v", err)
	}
	if len(runner.started) != 1 || runner.started[0].Sequential {
		t.Fatalf("started = %+v", runner.started)
	}
}

func TestGroupDependenciesRejectUnknownProjectsAndCycles(t *testing.T) {
	if _, err := domaingitlab.NewGroup("deploy", "", false, []domaingitlab.GroupItem{
		{ProjectID: 1, DependsOn: []int64{2}},
	}); err == nil {
		t.Fatal("expected an unknown dependency to be rejected")
	}
	if _, err := domaingitlab.NewGroup("deploy", "", false, []domaingitlab.GroupItem{
		{ProjectID: 1, DependsOn: []int64{2}},
		{ProjectID: 2, DependsOn: []int64{3}},
		{ProjectID: 3, DependsOn: []int64{1}},
	}); err == nil {
		t.Fatal("expected a dependency cycle to be rejected")
	}
	group, err := domaingitlab.NewGroup("deploy", "", false, []domaingitlab.GroupItem{
		{ProjectID: 1},
		{ProjectID: 2, DependsOn: []int64{1}},
		{ProjectID: 3, DependsOn: []int64{1, 2}},
	})
	if err != nil {
		t.Fatalf("valid dependency graph: %v", err)
	}
	if len(group.Items[2].DependsOn) != 2 {
		t.Fatalf("dependencies = %+v", group.Items[2].DependsOn)
	}
}

func TestStepNormalizationRejectsDuplicates(t *testing.T) {
	if _, err := domaingitlab.NewProject("api", "42", "", []string{"deploy", "deploy"}, false); err == nil {
		t.Fatal("expected a duplicate step error")
	}
	if _, err := domaingitlab.NewGroup("group", "", false, []domaingitlab.GroupItem{{ProjectID: 1}, {ProjectID: 1}}); err == nil {
		t.Fatal("expected a duplicate project error")
	}
}
