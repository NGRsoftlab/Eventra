package gitlab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domaingitlab "epsgen/internal/domain/gitlab"
	"epsgen/internal/domain/identity"
	"epsgen/internal/gitlab"
)

const (
	defaultPersistPeriod = 2 * time.Second
	persistTimeout       = 5 * time.Second
)

type Options struct {
	RequestTimeout time.Duration
	PersistPeriod  time.Duration
}

type Service struct {
	repo     domaingitlab.Repository
	clients  domaingitlab.Clients
	runner   domaingitlab.Runner
	audit    audit.Recorder
	options  Options
	persists sync.Map
	launchMu sync.Mutex
}

func New(repo domaingitlab.Repository, clients domaingitlab.Clients, runner domaingitlab.Runner,
	recorder audit.Recorder, options Options) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	if options.PersistPeriod <= 0 {
		options.PersistPeriod = defaultPersistPeriod
	}
	return &Service{repo: repo, clients: clients, runner: runner, audit: recorder, options: options}
}

func (s *Service) Settings(ctx context.Context) (domaingitlab.Settings, error) {
	settings, err := s.repo.Settings(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return domaingitlab.Settings{SourceBranch: domaingitlab.DefaultBranch}, nil
	}
	if err != nil {
		return domaingitlab.Settings{}, err
	}
	return settings, nil
}

func (s *Service) SaveSettings(ctx context.Context, baseURL string, sourceBranch string) (domaingitlab.Settings, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return domaingitlab.Settings{}, domaingitlab.ErrBaseURLNeeded
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return domaingitlab.Settings{}, domaingitlab.ErrBaseURLInvalid
	}
	sourceBranch = strings.TrimSpace(sourceBranch)
	if sourceBranch == "" {
		sourceBranch = domaingitlab.DefaultBranch
	}
	settings := domaingitlab.Settings{BaseURL: baseURL, SourceBranch: sourceBranch}
	actor, _ := identity.UserFrom(ctx)
	settings.UpdatedByUserID = actor.ID
	settings.UpdatedByUsername = actor.Username

	saved, err := s.repo.SaveSettings(ctx, settings)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.settings.update",
			EntityType: "gitlab_settings",
			EntityID:   "1",
			EntityName: baseURL,
		}, err)
		return domaingitlab.Settings{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.settings.update",
		EntityType: "gitlab_settings",
		EntityID:   "1",
		EntityName: saved.BaseURL,
		Details:    map[string]any{"source_branch": saved.SourceBranch},
	})
	return saved, nil
}

func (s *Service) Token(ctx context.Context) (domaingitlab.UserToken, domaingitlab.Settings, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return domaingitlab.UserToken{}, domaingitlab.Settings{}, err
	}
	settings, err := s.Settings(ctx)
	if err != nil {
		return domaingitlab.UserToken{}, domaingitlab.Settings{}, err
	}
	token, err := s.repo.UserToken(ctx, user.ID)
	if err != nil {
		return domaingitlab.UserToken{}, domaingitlab.Settings{}, err
	}
	return token, settings, nil
}

func (s *Service) SaveToken(ctx context.Context, token string) (domaingitlab.UserToken, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return domaingitlab.UserToken{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return domaingitlab.UserToken{}, domaingitlab.ErrTokenEmpty
	}
	event := audit.Event{
		Action:     "gitlab.token.update",
		EntityType: "gitlab_user_token",
		EntityID:   strconv.FormatInt(user.ID, 10),
		EntityName: user.Username,
	}
	saved, err := s.repo.SaveUserToken(ctx, user.ID, token)
	if err != nil {
		s.audit.RecordFailure(ctx, event, err)
		return domaingitlab.UserToken{}, err
	}
	s.audit.Record(ctx, event)
	return saved, nil
}

func (s *Service) DeleteToken(ctx context.Context) error {
	user, err := currentUser(ctx)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteUserToken(ctx, user.ID); err != nil {
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.token.delete",
		EntityType: "gitlab_user_token",
		EntityID:   strconv.FormatInt(user.ID, 10),
		EntityName: user.Username,
	})
	return nil
}

func (s *Service) TestToken(ctx context.Context) (domaingitlab.Connection, error) {
	client, _, err := s.client(ctx)
	if err != nil {
		return domaingitlab.Connection{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, s.options.RequestTimeout)
	defer cancel()
	who, err := client.Identity(callCtx)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.token.test",
			EntityType: "gitlab_settings",
			EntityID:   "1",
			EntityName: client.BaseURL(),
		}, err)
		return domaingitlab.Connection{}, clientError(err)
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.token.test",
		EntityType: "gitlab_settings",
		EntityID:   "1",
		EntityName: client.BaseURL(),
		Details:    map[string]any{"gitlab_user": who.Username},
	})
	return domaingitlab.Connection{BaseURL: client.BaseURL(), Version: who.Version, Username: who.Username}, nil
}

func (s *Service) Branches(ctx context.Context, projectID string, search string) ([]string, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, domaingitlab.ErrProjectIDRequired
	}
	client, _, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, s.options.RequestTimeout)
	defer cancel()
	branches, err := client.Branches(callCtx, projectID, search, gitlab.MaxBranchPageSize)
	if err != nil {
		return nil, clientError(err)
	}
	return branches, nil
}

func (s *Service) Jobs(ctx context.Context, projectID string, branch string) ([]string, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, domaingitlab.ErrProjectIDRequired
	}
	client, _, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = s.defaultBranch(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, s.options.RequestTimeout)
	defer cancel()
	pipeline, found, err := client.LatestPipeline(callCtx, projectID, branch)
	if err != nil {
		return nil, clientError(err)
	}
	if !found {
		return []string{}, nil
	}
	jobs, err := client.PipelineJobs(callCtx, projectID, pipeline.ID)
	if err != nil {
		return nil, clientError(err)
	}
	names := make([]string, 0, len(jobs))
	seen := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		name := strings.TrimSpace(job.Name)
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (s *Service) Projects(ctx context.Context) ([]domaingitlab.Project, string, error) {
	projects, err := s.repo.ListProjects(ctx)
	if err != nil {
		return nil, "", err
	}
	return projects, s.defaultBranch(ctx), nil
}

func (s *Service) CreateProject(ctx context.Context, project domaingitlab.Project) (domaingitlab.Project, string, error) {
	created, err := s.repo.InsertProject(ctx, project)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.project.create",
			EntityType: "gitlab_project",
			EntityName: project.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domaingitlab.Project{}, "", domaingitlab.NameConflict("проект", project.Name)
		}
		return domaingitlab.Project{}, "", err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.project.create",
		EntityType: "gitlab_project",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Name,
		Details:    projectDetails(created),
	})
	return created, s.defaultBranch(ctx), nil
}

func (s *Service) UpdateProject(ctx context.Context, id int64, project domaingitlab.Project) (domaingitlab.Project, string, error) {
	updated, err := s.repo.UpdateProject(ctx, id, project)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.project.update",
			EntityType: "gitlab_project",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: project.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domaingitlab.Project{}, "", domaingitlab.NameConflict("проект", project.Name)
		}
		return domaingitlab.Project{}, "", err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.project.update",
		EntityType: "gitlab_project",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Name,
		Details:    projectDetails(updated),
	})
	return updated, s.defaultBranch(ctx), nil
}

func (s *Service) DeleteProject(ctx context.Context, id int64) error {
	existing, err := s.repo.Project(ctx, id)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteProject(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.project.delete",
			EntityType: "gitlab_project",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: existing.Name,
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.project.delete",
		EntityType: "gitlab_project",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: existing.Name,
	})
	return nil
}

func (s *Service) CheckProject(ctx context.Context, id int64) (domaingitlab.ProjectCheck, error) {
	project, err := s.repo.Project(ctx, id)
	if err != nil {
		return domaingitlab.ProjectCheck{}, err
	}
	client, settings, err := s.client(ctx)
	if err != nil {
		return domaingitlab.ProjectCheck{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, s.options.RequestTimeout)
	defer cancel()
	remote, err := client.Project(callCtx, project.ProjectID)
	if err != nil {
		return domaingitlab.ProjectCheck{}, clientError(err)
	}
	branch := domaingitlab.EffectiveBranch(project.SourceBranch, settings.SourceBranch)
	found, err := client.BranchExists(callCtx, project.ProjectID, branch)
	if err != nil {
		return domaingitlab.ProjectCheck{}, clientError(err)
	}
	return domaingitlab.ProjectCheck{
		Name:              remote.Name,
		PathWithNamespace: remote.PathWithNamespace,
		WebURL:            remote.WebURL,
		DefaultBranch:     remote.DefaultBranch,
		SourceBranch:      branch,
		SourceBranchFound: found,
	}, nil
}

func (s *Service) Groups(ctx context.Context) ([]domaingitlab.Group, error) {
	return s.repo.ListGroups(ctx)
}

func (s *Service) CreateGroup(ctx context.Context, group domaingitlab.Group) (domaingitlab.Group, error) {
	created, err := s.repo.InsertGroup(ctx, group)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.group.create",
			EntityType: "gitlab_group",
			EntityName: group.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domaingitlab.Group{}, domaingitlab.NameConflict("группа", group.Name)
		}
		return domaingitlab.Group{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.group.create",
		EntityType: "gitlab_group",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Name,
		Details:    map[string]any{"projects": len(created.Items)},
	})
	return created, nil
}

func (s *Service) UpdateGroup(ctx context.Context, id int64, group domaingitlab.Group) (domaingitlab.Group, error) {
	updated, err := s.repo.UpdateGroup(ctx, id, group)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.group.update",
			EntityType: "gitlab_group",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: group.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domaingitlab.Group{}, domaingitlab.NameConflict("группа", group.Name)
		}
		return domaingitlab.Group{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.group.update",
		EntityType: "gitlab_group",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Name,
		Details:    map[string]any{"projects": len(updated.Items)},
	})
	return updated, nil
}

func (s *Service) DeleteGroup(ctx context.Context, id int64) error {
	existing, err := s.repo.Group(ctx, id)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteGroup(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.group.delete",
			EntityType: "gitlab_group",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: existing.Name,
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.group.delete",
		EntityType: "gitlab_group",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: existing.Name,
	})
	return nil
}

func (s *Service) RunProject(ctx context.Context, id int64) (domaingitlab.Run, error) {
	project, err := s.repo.Project(ctx, id)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	connection, settings, err := s.connection(ctx)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	target := gitlab.Target{
		ProjectRowID: project.ID,
		Name:         project.Name,
		ProjectID:    project.ProjectID,
		SourceBranch: domaingitlab.EffectiveBranch(project.SourceBranch, settings.SourceBranch),
		Steps:        append([]string(nil), project.Steps...),
		Artifact:     project.Artifact,
	}
	return s.launch(ctx, connection, gitlab.KindProject, project.ID, project.Name, []gitlab.Target{target}, false)
}

func (s *Service) RunGroup(ctx context.Context, id int64) (domaingitlab.Run, error) {
	group, err := s.repo.Group(ctx, id)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	if len(group.Items) == 0 {
		return domaingitlab.Run{}, domaingitlab.ErrEmptyGroup
	}
	connection, settings, err := s.connection(ctx)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	projects, err := s.repo.ListProjects(ctx)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	index := map[int64]domaingitlab.Project{}
	for _, project := range projects {
		index[project.ID] = project
	}
	targets := make([]gitlab.Target, 0, len(group.Items))
	for _, item := range group.Items {
		project, ok := index[item.ProjectID]
		if !ok {
			return domaingitlab.Run{}, domain.Invalid("проект #%d из группы больше не существует", item.ProjectID)
		}
		steps := project.Steps
		if item.StepsOverride != nil {
			steps = item.StepsOverride
		}
		artifact := project.Artifact
		if item.ArtifactOverride != nil {
			artifact = *item.ArtifactOverride
		}
		branch := domaingitlab.EffectiveBranch(item.BranchOverride,
			domaingitlab.EffectiveBranch(project.SourceBranch, settings.SourceBranch))
		targets = append(targets, gitlab.Target{
			ProjectRowID: project.ID,
			Name:         project.Name,
			ProjectID:    project.ProjectID,
			SourceBranch: branch,
			Steps:        append([]string(nil), steps...),
			Artifact:     artifact,
			DependsOn:    append([]int64(nil), item.DependsOn...),
		})
	}
	return s.launch(ctx, connection, gitlab.KindGroup, group.ID, group.Name, targets, group.Sequential)
}

func (s *Service) Runs(ctx context.Context, limit int) ([]domaingitlab.Run, error) {
	if limit <= 0 {
		limit = domaingitlab.RunsDefaultLimit
	}
	if limit > domaingitlab.RunsMaxLimit {
		limit = domaingitlab.RunsMaxLimit
	}
	runs, err := s.repo.ListRuns(ctx, limit)
	if err != nil {
		return nil, err
	}
	if s.runner == nil {
		return runs, nil
	}
	for index, run := range runs {
		if status, ok := s.runner.Status(run.ID); ok {
			runs[index] = applyStatus(run, status)
		}
	}
	return runs, nil
}

func (s *Service) Run(ctx context.Context, runID string) (domaingitlab.Run, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return domaingitlab.Run{}, domaingitlab.ErrRunIDRequired
	}
	run, err := s.repo.Run(ctx, runID)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	if s.runner == nil {
		return run, nil
	}
	if status, ok := s.runner.Status(runID); ok {
		run = applyStatus(run, status)
	}
	return run, nil
}

func (s *Service) StopRun(ctx context.Context, runID string) (domaingitlab.Run, error) {
	run, err := s.Run(ctx, runID)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	if gitlab.IsTerminal(run.Status) || s.runner == nil {
		return run, nil
	}
	status, err := s.runner.Stop(run.ID)
	if errors.Is(err, gitlab.ErrRunNotFound) {
		return run, nil
	}
	if err != nil {
		return domaingitlab.Run{}, domain.Internal(err)
	}
	run = applyStatus(run, status)
	if stored, updateErr := s.repo.UpdateRun(ctx, run); updateErr == nil {
		run = stored
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.run.stop",
		EntityType: "gitlab_" + run.Kind,
		EntityID:   strconv.FormatInt(run.TargetID, 10),
		EntityName: run.TargetName,
		Details:    map[string]any{"run_id": run.ID},
	})
	return run, nil
}

func (s *Service) RetryRun(ctx context.Context, runID string) (domaingitlab.Run, error) {
	run, err := s.Run(ctx, runID)
	if err != nil {
		return domaingitlab.Run{}, err
	}
	if !gitlab.IsTerminal(run.Status) {
		return domaingitlab.Run{}, domaingitlab.RunInProgress(run.TargetName, run.ID)
	}
	switch run.Kind {
	case gitlab.KindProject:
		return s.RunProject(ctx, run.TargetID)
	case gitlab.KindGroup:
		return s.RunGroup(ctx, run.TargetID)
	default:
		return domaingitlab.Run{}, domain.Invalid("неизвестный тип запуска %q", run.Kind)
	}
}

func (s *Service) Subscribe(ctx context.Context, runID string, buffer int) (domaingitlab.Run, gitlab.Subscription, error) {
	run, err := s.Run(ctx, runID)
	if err != nil {
		return domaingitlab.Run{}, gitlab.Subscription{}, err
	}
	if s.runner == nil {
		return run, gitlab.Subscription{Cancel: func() {}}, nil
	}
	return run, s.runner.Subscribe(run.ID, buffer), nil
}

func (s *Service) RunnerStatus(runID string) (gitlab.RunStatus, bool) {
	if s.runner == nil {
		return gitlab.RunStatus{}, false
	}
	return s.runner.Status(runID)
}

func (s *Service) Recover(ctx context.Context) error {
	affected, err := s.repo.MarkActiveRunsFailed(ctx, "interrupted by epsgen restart", time.Now().UTC())
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return err
	}
	if affected > 0 {
		log.Printf("gitlab: marked %d active run(s) as failed after restart", affected)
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
			log.Printf("api: mark active gitlab runs stopped: %v", err)
		}
		return
	}
	if affected > 0 {
		log.Printf("api: marked %d active gitlab run(s) as stopped", affected)
	}
}

func (s *Service) StartRunCleanup(ctx context.Context, source cleanup.Source) {
	cleanup.Start(ctx, source, s.PruneRuns)
}

func (s *Service) PruneRuns(ctx context.Context, retention time.Duration) {
	if retention <= 0 {
		return
	}
	if s.runner != nil {
		s.runner.PruneFinished(domaingitlab.RunMemoryRetention)
	}
	threshold := time.Now().UTC().Add(-retention)
	deleted, err := s.repo.DeleteRunsOlderThan(ctx, threshold)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("api: prune gitlab runs: %v", err)
		}
		return
	}
	if deleted > 0 {
		log.Printf("api: pruned %d gitlab run(s) older than %s", deleted, threshold.Format(time.RFC3339))
	}
}

func (s *Service) launch(ctx context.Context, connection gitlab.Connection, kind string, targetID int64,
	targetName string, targets []gitlab.Target, sequential bool) (domaingitlab.Run, error) {
	if s.runner == nil {
		return domaingitlab.Run{}, domaingitlab.ErrRunnerUnavailable
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	for _, active := range s.runner.ActiveRuns() {
		if active.Kind == kind && active.TargetID == targetID {
			return domaingitlab.Run{}, domaingitlab.RunInProgress(targetName, active.RunID)
		}
	}
	runID, err := newRunID()
	if err != nil {
		return domaingitlab.Run{}, domain.Internal(err)
	}
	actor, _ := identity.UserFrom(ctx)
	now := time.Now().UTC()
	run := domaingitlab.Run{
		ID:                runID,
		Kind:              kind,
		TargetID:          targetID,
		TargetName:        targetName,
		Status:            gitlab.StatusQueued,
		Targets:           json.RawMessage("[]"),
		Events:            json.RawMessage("[]"),
		StartedByUsername: actor.Username,
		StartedAt:         &now,
	}
	if _, err := s.repo.InsertRun(ctx, run); err != nil {
		return domaingitlab.Run{}, err
	}
	status, err := s.runner.Start(gitlab.RunRequest{
		RunID:      runID,
		Kind:       kind,
		TargetID:   targetID,
		TargetName: targetName,
		Connection: connection,
		Targets:    targets,
		Sequential: sequential,
		OnUpdate:   s.persist,
	})
	if err != nil {
		finished := time.Now().UTC()
		run.Status = gitlab.StatusFailed
		run.Error = err.Error()
		run.FinishedAt = &finished
		_, _ = s.repo.UpdateRun(context.Background(), run)
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "gitlab.run.start",
			EntityType: "gitlab_" + kind,
			EntityID:   strconv.FormatInt(targetID, 10),
			EntityName: targetName,
			Details:    map[string]any{"run_id": runID},
		}, err)
		return domaingitlab.Run{}, domain.New(domain.KindInvalid, "runner_error", err.Error())
	}
	updated := applyStatus(run, status)
	stored, err := s.repo.UpdateRun(ctx, updated)
	if err != nil {
		stored = updated
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "gitlab.run.start",
		EntityType: "gitlab_" + kind,
		EntityID:   strconv.FormatInt(targetID, 10),
		EntityName: targetName,
		Details:    map[string]any{"run_id": runID, "projects": len(targets)},
	})
	return stored, nil
}

func (s *Service) persist(status gitlab.RunStatus) {
	terminal := gitlab.IsTerminal(status.Status)
	if terminal {
		s.persists.Delete(status.RunID)
	} else if !s.dueForPersist(status.RunID) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
	defer cancel()
	if _, err := s.repo.UpdateRun(ctx, applyStatus(domaingitlab.Run{ID: status.RunID}, status)); err != nil {
		if !errors.Is(err, domain.ErrUnavailable) && !errors.Is(err, domain.ErrNotFound) {
			log.Printf("api: persist gitlab run %s: %v", status.RunID, err)
		}
	}
}

func (s *Service) dueForPersist(runID string) bool {
	now := time.Now()
	previous, loaded := s.persists.LoadOrStore(runID, now)
	if !loaded {
		return true
	}
	last, ok := previous.(time.Time)
	if !ok || now.Sub(last) < s.options.PersistPeriod {
		return false
	}
	return s.persists.CompareAndSwap(runID, previous, now)
}

func (s *Service) connection(ctx context.Context) (gitlab.Connection, domaingitlab.Settings, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return gitlab.Connection{}, domaingitlab.Settings{}, err
	}
	settings, err := s.repo.Settings(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return gitlab.Connection{}, domaingitlab.Settings{}, domaingitlab.ErrNotConfigured
	}
	if err != nil {
		return gitlab.Connection{}, settings, err
	}
	if strings.TrimSpace(settings.BaseURL) == "" {
		return gitlab.Connection{}, settings, domaingitlab.ErrNotConfigured
	}
	token, err := s.repo.UserTokenSecret(ctx, user.ID)
	if err != nil {
		return gitlab.Connection{}, settings, err
	}
	return gitlab.Connection{BaseURL: settings.BaseURL, Token: token}, settings, nil
}

func (s *Service) client(ctx context.Context) (domaingitlab.Client, domaingitlab.Settings, error) {
	connection, settings, err := s.connection(ctx)
	if err != nil {
		return nil, settings, err
	}
	return s.clients.Client(connection.BaseURL, connection.Token), settings, nil
}

func currentUser(ctx context.Context) (identity.User, error) {
	user, ok := identity.UserFrom(ctx)
	if !ok || user.ID == 0 {
		return identity.User{}, domain.ErrUnauthorized
	}
	return user, nil
}

func (s *Service) defaultBranch(ctx context.Context) string {
	settings, err := s.repo.Settings(ctx)
	if err != nil || strings.TrimSpace(settings.SourceBranch) == "" {
		return domaingitlab.DefaultBranch
	}
	return settings.SourceBranch
}

func applyStatus(run domaingitlab.Run, status gitlab.RunStatus) domaingitlab.Run {
	if status.Status != "" {
		run.Status = status.Status
	}
	if status.Error != "" {
		run.Error = status.Error
	}
	if status.LogTail != "" {
		run.LogTail = status.LogTail
	}
	if encoded, err := json.Marshal(status.Targets); err == nil {
		run.Targets = encoded
	}
	if encoded, err := json.Marshal(status.Events); err == nil {
		run.Events = encoded
	}
	if status.StartedAt != nil {
		run.StartedAt = status.StartedAt
	}
	if status.FinishedAt != nil {
		run.FinishedAt = status.FinishedAt
	}
	return run
}

func clientError(err error) error {
	switch {
	case errors.Is(err, gitlab.ErrUnauthorized):
		return domain.New(domain.KindUpstream, "gitlab_unauthorized", err.Error())
	case errors.Is(err, gitlab.ErrNotFound):
		return domain.New(domain.KindNotFound, "gitlab_not_found", "GitLab не нашёл проект или ветку")
	default:
		return domain.New(domain.KindUpstream, "gitlab_request_failed", err.Error())
	}
}

func projectDetails(project domaingitlab.Project) map[string]any {
	return map[string]any{
		"project_id":    project.ProjectID,
		"source_branch": project.SourceBranch,
		"steps":         project.Steps,
		"artifact":      project.Artifact,
	}
}

func newRunID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "glrun-" + hex.EncodeToString(buf), nil
}
