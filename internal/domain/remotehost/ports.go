package remotehost

import (
	"context"
	"time"

	"epsgen/internal/hostmetrics"
	"epsgen/internal/playbook"
	"epsgen/internal/sshclient"
)

type HostRepository interface {
	Ready() error
	List(ctx context.Context) ([]Host, error)
	ByID(ctx context.Context, id int64) (Host, error)
	Insert(ctx context.Context, host Host) (Host, error)
	Update(ctx context.Context, id int64, host Host) (Host, error)
	Delete(ctx context.Context, id int64) error
	Target(ctx context.Context, id int64) (sshclient.Target, Host, error)
	SetState(ctx context.Context, id int64, state string, binarySHA256 string, lastError string, seenAt *time.Time) error
	SetScriptRunnerState(ctx context.Context, id int64, state string, binarySHA256 string, lastError string, seenAt *time.Time) error
	SetCertSerial(ctx context.Context, id int64, component string, serial string) error
}

type RunRepository interface {
	ListRuns(ctx context.Context, limit int) ([]Run, error)
	Run(ctx context.Context, id string) (Run, error)
	InsertRun(ctx context.Context, run Run) (Run, error)
	UpdateRun(ctx context.Context, run Run) (Run, error)
	ActiveRunForHost(ctx context.Context, hostID int64, component string) (Run, error)
	MarkActiveRunsFailed(ctx context.Context, message string, finishedAt time.Time) (int64, error)
	DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type Repository interface {
	HostRepository
	RunRepository
}

type Deployer interface {
	Ready() bool
	Start(request playbook.RunRequest) (playbook.RunStatus, error)
	Stop(runID string) (playbook.RunStatus, error)
	Status(runID string) (playbook.RunStatus, bool)
	ActiveRuns() []playbook.RunStatus
	Subscribe(runID string, buffer int) playbook.Subscription
	Preflight(ctx context.Context, target sshclient.Target, actor sshclient.Actor) (playbook.Preflight, error)
	StopAll()
	PruneFinished(olderThan time.Duration)
}

type Binaries interface {
	Available() bool
	Path() string
	Digest() string
	Binary() (playbook.Binary, error)
}

type MetricsSource interface {
	HostMetrics(hostID int64) (hostmetrics.Snapshot, bool)
}

type Presence interface {
	Connected(component string, hostID int64) bool
}

type Capabilities interface {
	WireInterfaces(hostID int64) ([]string, bool)
}

type Issuer interface {
	IssueClient(commonName string) (playbook.Credentials, string, error)
}
