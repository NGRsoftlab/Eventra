package gitlab

import "time"

const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusSkipped   = "skipped"
	StatusWarning   = "warning"
)

const (
	KindProject = "project"
	KindGroup   = "group"
)

const (
	PhaseQueued         = "queued"
	PhaseSourceCheck    = "source_check"
	PhaseBranchCreate   = "branch_create"
	PhasePipelineWait   = "pipeline_wait"
	PhaseJob            = "job"
	PhasePipelineFinish = "pipeline_finish"
)

func IsTerminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusCancelled, StatusSkipped:
		return true
	}
	return false
}

type Target struct {
	ProjectRowID int64    `json:"project_row_id"`
	Name         string   `json:"name"`
	ProjectID    string   `json:"project_id"`
	SourceBranch string   `json:"source_branch"`
	Steps        []string `json:"steps"`
	Artifact     bool     `json:"artifact"`
	DependsOn    []int64  `json:"depends_on,omitempty"`
}

type TargetStatus struct {
	ProjectRowID int64      `json:"project_row_id,omitempty"`
	Name         string     `json:"name"`
	ProjectID    string     `json:"project_id"`
	SourceBranch string     `json:"source_branch"`
	Branch       string     `json:"branch,omitempty"`
	Status       string     `json:"status"`
	Phase        string     `json:"phase,omitempty"`
	Steps        []string   `json:"steps"`
	CurrentStep  string     `json:"current_step,omitempty"`
	DoneSteps    int        `json:"done_steps"`
	PipelineID   int64      `json:"pipeline_id,omitempty"`
	PipelineURL  string     `json:"pipeline_url,omitempty"`
	ArtifactURL  string     `json:"artifact_url,omitempty"`
	Error        string     `json:"error,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	DependsOn    []int64    `json:"depends_on,omitempty"`
}

type Connection struct {
	BaseURL string
	Token   string
}

type RunRequest struct {
	RunID      string
	Kind       string
	TargetID   int64
	TargetName string
	Connection Connection
	Targets    []Target
	Sequential bool
	OnUpdate   func(RunStatus)
}

type Subscription struct {
	Tail     string
	Lines    <-chan string
	Cancel   func()
	Terminal bool
	Found    bool
}

type RunEvent struct {
	ID         int64      `json:"id"`
	Project    string     `json:"project,omitempty"`
	Kind       string     `json:"kind"`
	Key        string     `json:"key"`
	Title      string     `json:"title"`
	Detail     string     `json:"detail,omitempty"`
	Status     string     `json:"status"`
	URL        string     `json:"url,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type RunStatus struct {
	RunID      string         `json:"run_id"`
	Kind       string         `json:"kind"`
	TargetID   int64          `json:"target_id,omitempty"`
	TargetName string         `json:"target_name"`
	Status     string         `json:"status"`
	Error      string         `json:"error,omitempty"`
	LogTail    string         `json:"log_tail,omitempty"`
	Targets    []TargetStatus `json:"targets"`
	Events     []RunEvent     `json:"events"`
	StartedAt  *time.Time     `json:"started_at,omitempty"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

func (s RunStatus) clone() RunStatus {
	out := s
	out.Targets = append([]TargetStatus(nil), s.Targets...)
	out.Events = append([]RunEvent(nil), s.Events...)
	for i := range out.Targets {
		out.Targets[i].Steps = cloneSteps(s.Targets[i].Steps)
		out.Targets[i].DependsOn = append([]int64(nil), s.Targets[i].DependsOn...)
	}
	return out
}

func cloneSteps(steps []string) []string {
	out := make([]string, len(steps))
	copy(out, steps)
	return out
}
