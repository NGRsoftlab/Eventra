package scriptrunner

import "time"

type ScriptFile struct {
	Name    string `json:"name"`
	Content []byte `json:"content"`
}

type EnvironmentVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type TerminalAttachment struct {
	Scrollback []byte
	Truncated  bool
	Output     <-chan []byte
	Done       <-chan struct{}
	Cancel     func()
	Found      bool
}

type CacheKey struct {
	PythonVersion string
	Requirements  string
}

type RunRequest struct {
	RunID          string                `json:"run_id"`
	ScriptName     string                `json:"script_name"`
	PythonVersion  string                `json:"python_version"`
	CPUCores       float64               `json:"cpu_cores"`
	MemMB          int                   `json:"mem_mb"`
	TimeoutMinutes int                   `json:"timeout_minutes"`
	Entrypoint     string                `json:"entrypoint"`
	Files          []ScriptFile          `json:"files"`
	Requirements   string                `json:"requirements"`
	Environment    []EnvironmentVariable `json:"environment"`
	Arguments      []string              `json:"arguments"`

	OnFinish func(RunStatus) `json:"-"`
}

type RunStatus struct {
	RunID      string     `json:"run_id"`
	ScriptName string     `json:"script_name"`
	Status     string     `json:"status"`
	ExitCode   *int       `json:"exit_code,omitempty"`
	Error      string     `json:"error,omitempty"`
	LogTail    string     `json:"log_tail,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

const (
	StatusQueued    = "queued"
	StatusPreparing = "preparing"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusTimeout   = "timeout"
	StatusCancelled = "cancelled"
)

func IsTerminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusTimeout, StatusCancelled:
		return true
	}
	return false
}
