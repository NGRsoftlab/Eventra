package correlation

import (
	"strings"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
)

const (
	StatusRunning     = "running"
	StatusSucceeded   = "succeeded"
	StatusFailed      = "failed"
	StatusCancelled   = "cancelled"
	StatusInterrupted = "interrupted"

	VerdictNone         = ""
	VerdictTriggered    = "triggered"
	VerdictNotTriggered = "not_triggered"
)

type VariableValue struct {
	Name  string
	Value string
}

type IterationValues struct {
	Iteration int
	Values    []VariableValue
}

type SentEvent struct {
	Iteration  int
	Step       int
	StepName   string
	Index      int
	Repeat     int
	Template   string
	Body       string
	Truncated  bool
	SentAt     time.Time
	LastSentAt time.Time
	Error      string
}

func (r *Run) RecordSent(event SentEvent) {
	if event.Repeat <= 0 {
		event.Repeat = 1
	}
	if event.LastSentAt.IsZero() {
		event.LastSentAt = event.SentAt
	}
	if event.Error == "" && len(r.Events) > 0 {
		last := &r.Events[len(r.Events)-1]
		if last.Error == "" && last.Iteration == event.Iteration && last.Step == event.Step {
			last.Repeat += event.Repeat
			last.LastSentAt = event.SentAt
			return
		}
	}
	r.Events = append(r.Events, event)
}

type Run struct {
	ID             string
	ScenarioID     int64
	ScenarioName   string
	Status         string
	Error          string
	StartedBy      string
	ExecutorHostID int64
	TotalEvents    int
	SentEvents     int
	Iterations     []IterationValues
	Events         []SentEvent
	Verdict        string
	VerdictComment string
	VerdictBy      string
	VerdictAt      *time.Time
	StartedAt      time.Time
	FinishedAt     *time.Time
}

func (r Run) Active() bool {
	return r.Status == StatusRunning
}

func (r Run) Clone() Run {
	clone := r
	clone.Iterations = append([]IterationValues(nil), r.Iterations...)
	clone.Events = append([]SentEvent(nil), r.Events...)
	return clone
}

func NewVerdict(verdict string, comment string) (string, string, error) {
	verdict = strings.TrimSpace(verdict)
	comment = strings.TrimSpace(comment)
	switch verdict {
	case VerdictNone, VerdictTriggered, VerdictNotTriggered:
	default:
		return "", "", domain.Invalid("verdict must be one of %q, %q or empty", VerdictTriggered, VerdictNotTriggered)
	}
	if utf8.RuneCountInString(comment) > MaxDescriptionLength {
		return "", "", ErrDescriptionTooLong
	}
	if verdict == VerdictNone {
		comment = ""
	}
	return verdict, comment, nil
}

func StoredBody(body string) (string, bool) {
	if len(body) <= MaxStoredBodyBytes {
		return body, false
	}
	cut := MaxStoredBodyBytes
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut], true
}

type Overview struct {
	Scenario Scenario
	LastRun  *Run
}

type Preview struct {
	Values      IterationValues
	Events      []PlannedEvent
	TotalEvents int
	Duration    time.Duration
}
