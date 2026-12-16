package playbook

import (
	"context"
	"io"
	"time"

	"epsgen/internal/sshclient"
)

const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusSkipped   = "skipped"
)

const (
	ActionInstall   = "install"
	ActionUpgrade   = "upgrade"
	ActionStart     = "start"
	ActionStop      = "stop"
	ActionRestart   = "restart"
	ActionUninstall = "uninstall"
)

func IsTerminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusCancelled, StatusSkipped:
		return true
	}
	return false
}

type Binary struct {
	SHA256 string
	Size   int64
	Open   func() (io.ReadCloser, error)
}

type Credentials struct {
	CA   []byte
	Cert []byte
	Key  []byte
}

type Instance struct {
	ConsoleURL     string
	Credentials    Credentials
	WireInterfaces []string
}

type RunRequest struct {
	RunID     string
	HostID    int64
	HostName  string
	Action    string
	Component string
	Target    sshclient.Target
	Actor     sshclient.Actor
	Instance  Instance
	Binary    Binary
	OnUpdate  func(RunStatus)
}

type StepStatus struct {
	Name       string     `json:"name"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type RunStatus struct {
	RunID        string       `json:"run_id"`
	HostID       int64        `json:"host_id"`
	HostName     string       `json:"host_name"`
	Action       string       `json:"action"`
	Component    string       `json:"component"`
	Status       string       `json:"status"`
	Error        string       `json:"error,omitempty"`
	LogTail      string       `json:"log_tail,omitempty"`
	Steps        []StepStatus `json:"steps"`
	BinarySHA256 string       `json:"binary_sha256,omitempty"`
	Fingerprint  string       `json:"fingerprint,omitempty"`
	StartedAt    *time.Time   `json:"started_at,omitempty"`
	FinishedAt   *time.Time   `json:"finished_at,omitempty"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

func (s RunStatus) clone() RunStatus {
	out := s
	out.Steps = append([]StepStatus(nil), s.Steps...)
	return out
}

type Subscription struct {
	Tail     string
	Lines    <-chan string
	Cancel   func()
	Terminal bool
	Found    bool
}

type Preflight struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Systemd     bool   `json:"systemd"`
	Root        bool   `json:"root"`
	Sudo        bool   `json:"sudo"`
	Fingerprint string `json:"fingerprint"`
}

type Dialer interface {
	Dial(ctx context.Context, target sshclient.Target, actor sshclient.Actor) (*sshclient.Connection, error)
}
