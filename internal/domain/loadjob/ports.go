package loadjob

import (
	"context"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

type Repository interface {
	List(ctx context.Context) ([]Job, error)
	ByID(ctx context.Context, id int64) (Job, error)
	Insert(ctx context.Context, job Job) (Job, error)
	Update(ctx context.Context, id int64, job Job) (Job, error)
	SetState(ctx context.Context, id int64, state string, runtimeJobID string, at time.Time) (Job, error)
	Delete(ctx context.Context, id int64) error
	Folders(ctx context.Context) ([]Folder, error)
	InsertFolder(ctx context.Context, folder Folder) (Folder, error)
	RenameFolder(ctx context.Context, id int64, name string) (Folder, error)
	DeleteFolder(ctx context.Context, id int64) error
	MoveJobs(ctx context.Context, folderID int64, jobIDs []int64) (int64, error)
	InsertRun(ctx context.Context, run Run) (Run, error)
	ListRuns(ctx context.Context, jobID int64, limit int) ([]Run, error)
	LatestRun(ctx context.Context, jobID int64) (Run, error)
	ListRunErrors(ctx context.Context, runID int64) ([]RunError, error)
	AggregateErrors(ctx context.Context, jobID int64, since time.Time) ([]ErrorStat, error)
	DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error)
	DeleteRunErrorsOlderThan(ctx context.Context, before time.Time) (int64, error)
	AllSlices(ctx context.Context) ([]Slice, error)
	SaveSlices(ctx context.Context, jobID int64, slices []Slice, events []PlacementEvent, segments []Segment) error
	SegmentTotals(ctx context.Context, runtimeJobIDs []string) (map[string]SegmentTotals, error)
	DeleteSegmentsOlderThan(ctx context.Context, before time.Time) (int64, error)
	DrainedNodes(ctx context.Context) (map[int64]time.Time, error)
	SetNodeDrained(ctx context.Context, hostID int64, drained bool, by string) error
	PlacementEvents(ctx context.Context, jobID int64, limit int) ([]PlacementEvent, error)
	DeletePlacementEventsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type Runtime interface {
	Start(ctx context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error)
	Stop(ctx context.Context, runtimeID string) (executor.Status, error)
	StopOn(ctx context.Context, executorHostID int64, runtimeID string) (executor.Status, error)
	ResizeOn(ctx context.Context, executorHostID int64, runtimeID string, eps float64, epoch int64) (executor.Status, error)
	StopAll()
	Statuses() []executor.Status
	ByID(runtimeID string) (executor.Status, bool)
	SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error
	SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, executorHostID int64) (int, error)
	Adopt(runtimeID string, cfg executor.Config)
	Available() bool
	AvailableFor(executorHostID int64) bool
	ExecutorName(executorHostID int64) string
	Executors() []ExecutorOption
	Nodes() []NodeHealth
	FencedAt(executorHostID int64) time.Time
}

type Planner interface {
	WithAdmissionPlan(current []executor.Status, request orchestrator.Request, run func(orchestrator.Request) error) error
	Status(current []executor.Status) orchestrator.Status
	Settings() orchestrator.Settings
	UpdateSettings(settings orchestrator.Settings) (orchestrator.Settings, error)
}

type Templates interface {
	Resolve(ctx context.Context, cfg *executor.Config) error
}

type Overrides interface {
	Apply(ctx context.Context, cfg executor.Config) (executor.Config, error)
}
