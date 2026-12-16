package gitlab

import (
	"context"
	"time"

	"epsgen/internal/gitlab"
)

type SettingsRepository interface {
	Settings(ctx context.Context) (Settings, error)
	SaveSettings(ctx context.Context, settings Settings) (Settings, error)
	UserToken(ctx context.Context, userID int64) (UserToken, error)
	UserTokenSecret(ctx context.Context, userID int64) (string, error)
	SaveUserToken(ctx context.Context, userID int64, token string) (UserToken, error)
	DeleteUserToken(ctx context.Context, userID int64) error
}

type CatalogRepository interface {
	ListProjects(ctx context.Context) ([]Project, error)
	Project(ctx context.Context, id int64) (Project, error)
	InsertProject(ctx context.Context, project Project) (Project, error)
	UpdateProject(ctx context.Context, id int64, project Project) (Project, error)
	DeleteProject(ctx context.Context, id int64) error
	ListGroups(ctx context.Context) ([]Group, error)
	Group(ctx context.Context, id int64) (Group, error)
	InsertGroup(ctx context.Context, group Group) (Group, error)
	UpdateGroup(ctx context.Context, id int64, group Group) (Group, error)
	DeleteGroup(ctx context.Context, id int64) error
}

type RunRepository interface {
	ListRuns(ctx context.Context, limit int) ([]Run, error)
	Run(ctx context.Context, id string) (Run, error)
	InsertRun(ctx context.Context, run Run) (Run, error)
	UpdateRun(ctx context.Context, run Run) (Run, error)
	MarkActiveRunsFailed(ctx context.Context, message string, finishedAt time.Time) (int64, error)
	DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type Repository interface {
	SettingsRepository
	CatalogRepository
	RunRepository
}

type Client interface {
	BaseURL() string
	Identity(ctx context.Context) (gitlab.Identity, error)
	Project(ctx context.Context, projectID string) (gitlab.Project, error)
	BranchExists(ctx context.Context, projectID string, branch string) (bool, error)
	Branches(ctx context.Context, projectID string, search string, limit int) ([]string, error)
	LatestPipeline(ctx context.Context, projectID string, branch string) (gitlab.Pipeline, bool, error)
	PipelineJobs(ctx context.Context, projectID string, pipelineID int64) ([]gitlab.Job, error)
}

type Clients interface {
	Client(baseURL string, token string) Client
}

type Runner interface {
	Start(request gitlab.RunRequest) (gitlab.RunStatus, error)
	Stop(runID string) (gitlab.RunStatus, error)
	Status(runID string) (gitlab.RunStatus, bool)
	ActiveRuns() []gitlab.RunStatus
	Subscribe(runID string, buffer int) gitlab.Subscription
	StopAll()
	PruneFinished(olderThan time.Duration)
}
