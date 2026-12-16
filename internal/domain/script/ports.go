package script

import (
	"context"
	"time"
)

type Repository interface {
	List(ctx context.Context) ([]Script, error)
	ByID(ctx context.Context, id int64) (Script, error)
	Insert(ctx context.Context, item Script) (Script, error)
	Update(ctx context.Context, id int64, item Script) (Script, error)
	Delete(ctx context.Context, id int64) error
	File(ctx context.Context, scriptID int64, name string) (File, error)
	PutFiles(ctx context.Context, scriptID int64, files []File, entrypoint string) (Script, error)
	DeleteFile(ctx context.Context, scriptID int64, name string) (Script, error)
	RenameFile(ctx context.Context, scriptID int64, oldName, newName string, updateEntrypoint bool) (Script, error)
	DeleteDirectory(ctx context.Context, scriptID int64, path string) (Script, error)
	RenameDirectory(ctx context.Context, scriptID int64, oldPath, newPath string) (Script, error)
	ListRuns(ctx context.Context, scriptID int64, limit int) ([]Run, error)
	ListActiveRuns(ctx context.Context, scriptID int64) ([]Run, error)
	ListAllActiveRuns(ctx context.Context) ([]Run, error)
	GetRun(ctx context.Context, id string) (Run, error)
	InsertRun(ctx context.Context, run Run) (Run, error)
	UpdateRun(ctx context.Context, run Run) (Run, error)
	MarkActiveRunsFailed(ctx context.Context, message string, finishedAt time.Time) (int64, error)
	DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type RunRequest struct {
	RunID          string
	ScriptName     string
	RunnerHostID   int64
	PythonVersion  string
	CPUCores       float64
	MemMB          int
	TimeoutMinutes int
	Entrypoint     string
	Files          []File
	Requirements   string
	Environment    []EnvironmentVariable
	Arguments      []string
	OnFinish       func(RunStatus)
}

type Subscription struct {
	Tail     string
	Lines    <-chan string
	Cancel   func()
	Terminal bool
	Found    bool
}

type TerminalAttachment struct {
	Scrollback []byte
	Truncated  bool
	Output     <-chan []byte
	Done       <-chan struct{}
	Cancel     func()
	Found      bool
}

type Runner interface {
	Enabled() bool
	Start(request RunRequest) (RunStatus, error)
	Stop(runID string) (RunStatus, error)
	Status(runID string) (RunStatus, bool)
	Subscribe(runID string, buffer int) Subscription
	Attach(runID string, buffer int) TerminalAttachment
	Write(runID string, data []byte) error
	Resize(runID string, cols, rows int) error
	StopAll()
	CleanupOrphans(ctx context.Context)
	PruneVenvCache(ctx context.Context, keep []CacheKey) (int, error)
}

type RunnerCatalog interface {
	RunnerName(ctx context.Context, hostID int64) (string, error)
}
