package correlation

import (
	"context"
	"time"

	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

type Repository interface {
	List(ctx context.Context) ([]Scenario, error)
	ByID(ctx context.Context, id int64) (Scenario, error)
	Insert(ctx context.Context, item Scenario) (Scenario, error)
	Update(ctx context.Context, id int64, item Scenario) (Scenario, error)
	Delete(ctx context.Context, id int64) error
	InsertRun(ctx context.Context, run Run) (Run, error)
	UpdateRun(ctx context.Context, run Run) (Run, error)
	GetRun(ctx context.Context, id string) (Run, error)
	ListRuns(ctx context.Context, scenarioID int64, limit int) ([]Run, error)
	LatestRuns(ctx context.Context) ([]Run, error)
	MarkActiveRunsInterrupted(ctx context.Context, message string, at time.Time) (int64, error)
	DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type Templates interface {
	List(ctx context.Context) ([]domaintemplate.Template, error)
	ByName(ctx context.Context, name string) (domaintemplate.Template, error)
}

type Placeholders interface {
	Overrides(ctx context.Context) (map[string]any, error)
}

type Sender interface {
	SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error
	AvailableFor(executorHostID int64) bool
}
