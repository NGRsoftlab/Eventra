package correlation

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
	"epsgen/internal/executor"
	"epsgen/internal/render"
)

const (
	MaxRequestBytes      = 2 << 20
	MaxNameLength        = 200
	MaxDescriptionLength = 2000
	MaxVariables         = 50
	MaxVariableValues    = 100
	MaxSteps             = 50
	MaxStepCount         = 1000
	MaxIterations        = 100
	MaxEventsPerRun      = 1000
	MaxDelay             = time.Hour
	MaxRunDuration       = 6 * time.Hour
	MaxStoredBodyBytes   = 8192
	DefaultRunLimit      = 50
	MaxRunLimit          = 200
	RunRetention         = 30 * 24 * time.Hour
	RunCleanupInterval   = time.Hour

	VariableRunID     = "run_id"
	VariableIteration = "iteration"
)

const (
	EventTemplate = "template"
	EventGroup    = "group"
	EventBody     = "body"
)

type Variable struct {
	Name   string
	Values []string
}

type Event struct {
	Template string
	Group    string
	Body     string
}

type Step struct {
	Name       string
	Event      Event
	Count      int
	Interval   time.Duration
	DelayAfter time.Duration
	Overrides  map[string]any
	Session    Session
}

type Scenario struct {
	ID             int64
	Kind           string
	Name           string
	Description    string
	Expected       string
	Target         executor.SourceConfig
	ExecutorHostID int64
	Variables      []Variable
	Steps          []Step
	Iterations     int
	IterationPause time.Duration
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

var (
	ErrNameRequired        = domain.Invalid("name is required")
	ErrNameTooLong         = domain.Invalid("name must be at most %d characters", MaxNameLength)
	ErrDescriptionTooLong  = domain.Invalid("description and expected result must be at most %d characters", MaxDescriptionLength)
	ErrTargetRequired      = domain.Invalid("target protocol is required")
	ErrTargetNetFlow       = domain.Invalid("netflow target does not carry event bodies and cannot be used for correlation")
	ErrExecutorInvalid     = domain.Invalid("executor_host_id must point at a single executor")
	ErrStepsRequired       = domain.Invalid("at least one step is required")
	ErrTooManySteps        = domain.Invalid("scenario must have at most %d steps", MaxSteps)
	ErrTooManyVariables    = domain.Invalid("scenario must have at most %d variables", MaxVariables)
	ErrIterationsRange     = domain.Invalid("iterations must be between 1 and %d", MaxIterations)
	ErrTooManyEvents       = domain.Invalid("scenario sends more than %d events per run", MaxEventsPerRun)
	ErrRunTooLong          = domain.Invalid("scenario runs longer than %s", MaxRunDuration)
	ErrRunInProgress       = domain.New(domain.KindConflict, "correlation_run_in_progress", "scenario is already running")
	ErrRunFinished         = domain.New(domain.KindConflict, "correlation_run_finished", "run is already finished")
	ErrRunActive           = domain.New(domain.KindConflict, "correlation_run_active", "verdict can be set only after the run finishes")
	ErrExecutorUnavailable = domain.New(domain.KindUnavailable, "executor_unavailable", "selected executor is not available")
)

func NameConflict(name string) error {
	return domain.New(domain.KindConflict, "name_conflict",
		fmt.Sprintf("correlation scenario with name %q already exists", name))
}

func New(item Scenario) (Scenario, error) {
	item.Name = strings.TrimSpace(item.Name)
	item.Description = strings.TrimSpace(item.Description)
	item.Expected = strings.TrimSpace(item.Expected)
	if item.Name == "" {
		return Scenario{}, ErrNameRequired
	}
	if utf8.RuneCountInString(item.Name) > MaxNameLength {
		return Scenario{}, ErrNameTooLong
	}
	if utf8.RuneCountInString(item.Description) > MaxDescriptionLength ||
		utf8.RuneCountInString(item.Expected) > MaxDescriptionLength {
		return Scenario{}, ErrDescriptionTooLong
	}
	if item.ExecutorHostID < 0 {
		return Scenario{}, ErrExecutorInvalid
	}
	kind, err := NormalizeKind(item.Kind)
	if err != nil {
		return Scenario{}, err
	}
	item.Kind = kind
	target, err := normalizeTarget(item.Target, item.Name, kind)
	if err != nil {
		return Scenario{}, err
	}
	item.Target = target
	if item.Variables, err = normalizeVariables(item.Variables); err != nil {
		return Scenario{}, err
	}
	if item.Steps, err = normalizeSteps(item.Steps, kind); err != nil {
		return Scenario{}, err
	}
	if item.Iterations == 0 {
		item.Iterations = 1
	}
	if item.Iterations < 1 || item.Iterations > MaxIterations {
		return Scenario{}, ErrIterationsRange
	}
	if err := checkDelay("iteration_pause", item.IterationPause); err != nil {
		return Scenario{}, err
	}
	if item.TotalEvents() > MaxEventsPerRun {
		return Scenario{}, ErrTooManyEvents
	}
	if item.Duration() > MaxRunDuration {
		return Scenario{}, ErrRunTooLong
	}
	return item, nil
}

func (s Scenario) TotalEvents() int {
	perIteration := 0
	for _, step := range s.Steps {
		perIteration += step.Count
	}
	return perIteration * max(s.Iterations, 1)
}

func (s Scenario) Duration() time.Duration {
	var perIteration time.Duration
	for _, step := range s.Steps {
		if step.Count > 1 {
			perIteration += time.Duration(step.Count-1) * step.Interval
		}
		perIteration += step.DelayAfter
	}
	iterations := time.Duration(max(s.Iterations, 1))
	total := iterations*perIteration + (iterations-1)*s.IterationPause
	if len(s.Steps) > 0 {
		total -= s.Steps[len(s.Steps)-1].DelayAfter
	}
	return total
}

func (s Scenario) Config() executor.Config {
	source := s.Target
	source.Generation = executor.GenerationConfig{EPS: 1}
	return executor.Config{Name: s.Name, Sources: []executor.SourceConfig{source}}
}

func (e Event) Kind() string {
	switch {
	case strings.TrimSpace(e.Body) != "":
		return EventBody
	case e.Template != "":
		return EventTemplate
	case e.Group != "":
		return EventGroup
	default:
		return ""
	}
}

func normalizeTarget(target executor.SourceConfig, name string, kind string) (executor.SourceConfig, error) {
	target.Type = strings.ToLower(strings.TrimSpace(target.Type))
	if target.Type == "" {
		return executor.SourceConfig{}, ErrTargetRequired
	}
	if target.Type == "netflow" {
		return executor.SourceConfig{}, ErrTargetNetFlow
	}
	if kind == KindTraffic && target.Type != ProtocolWire {
		return executor.SourceConfig{}, ErrTrafficTarget
	}
	if kind == KindSIEM && target.Type == ProtocolWire {
		return executor.SourceConfig{}, ErrTargetWire
	}
	target.Generation = executor.GenerationConfig{}
	probe := Scenario{Name: name, Target: target}.Config()
	base, _, _, err := executor.TargetFromConfig(probe)
	if err != nil {
		return executor.SourceConfig{}, domain.Invalid("target: %s", err.Error())
	}
	if err := executor.ValidateSources(base, probe.Sources); err != nil {
		return executor.SourceConfig{}, domain.Invalid("target: %s", err.Error())
	}
	return target, nil
}

func normalizeVariables(items []Variable) ([]Variable, error) {
	if len(items) > MaxVariables {
		return nil, ErrTooManyVariables
	}
	result := make([]Variable, 0, len(items))
	seen := map[string]struct{}{}
	for index, item := range items {
		item.Name = strings.TrimSpace(item.Name)
		label := fmt.Sprintf("variables[%d]", index)
		if item.Name == "" {
			return nil, domain.Invalid("%s: name is required", label)
		}
		if !IsPlaceholderName(item.Name) {
			return nil, domain.Invalid("%s: name %q must contain only [A-Za-z0-9_.+-]", label, item.Name)
		}
		if item.Name == VariableRunID || item.Name == VariableIteration {
			return nil, domain.Invalid("%s: name %q is reserved", label, item.Name)
		}
		if IsTimePlaceholder(item.Name) {
			return nil, domain.Invalid("%s: time placeholder %q cannot be pinned for the whole scenario", label, item.Name)
		}
		if _, ok := seen[item.Name]; ok {
			return nil, domain.Invalid("%s: duplicate variable %q", label, item.Name)
		}
		seen[item.Name] = struct{}{}
		values := make([]string, 0, len(item.Values))
		for _, value := range item.Values {
			if strings.TrimSpace(value) == "" {
				continue
			}
			values = append(values, value)
		}
		if len(values) == 0 {
			return nil, domain.Invalid("%s: at least one value is required", label)
		}
		if len(values) > MaxVariableValues {
			return nil, domain.Invalid("%s: at most %d values are allowed", label, MaxVariableValues)
		}
		item.Values = values
		result = append(result, item)
	}
	return result, nil
}

func normalizeSteps(items []Step, kind string) ([]Step, error) {
	if len(items) == 0 {
		return nil, ErrStepsRequired
	}
	if len(items) > MaxSteps {
		return nil, ErrTooManySteps
	}
	result := make([]Step, 0, len(items))
	for index, item := range items {
		label := fmt.Sprintf("steps[%d]", index)
		item.Name = strings.TrimSpace(item.Name)
		if utf8.RuneCountInString(item.Name) > MaxNameLength {
			return nil, domain.Invalid("%s: name must be at most %d characters", label, MaxNameLength)
		}
		item.Event.Template = strings.TrimSpace(item.Event.Template)
		item.Event.Group = strings.TrimSpace(item.Event.Group)
		switch item.Event.Kind() {
		case EventBody:
			item.Event.Template, item.Event.Group = "", ""
		case EventTemplate:
			item.Event.Group, item.Event.Body = "", ""
		case EventGroup:
			item.Event.Body = ""
		default:
			return nil, domain.Invalid("%s: choose a template, a template group or write the event body", label)
		}
		if item.Count == 0 {
			item.Count = 1
		}
		if item.Count < 1 || item.Count > MaxStepCount {
			return nil, domain.Invalid("%s: count must be between 1 and %d", label, MaxStepCount)
		}
		if err := checkDelay(label+".interval", item.Interval); err != nil {
			return nil, err
		}
		if err := checkDelay(label+".delay_after", item.DelayAfter); err != nil {
			return nil, err
		}
		if len(item.Overrides) == 0 {
			item.Overrides = nil
		} else if err := render.ValidateOverrideRules(item.Overrides); err != nil {
			return nil, domain.Invalid("%s.overrides: %s", label, err.Error())
		}
		if kind != KindTraffic && !item.Session.IsZero() {
			return nil, ErrSessionForbidden
		}
		session, err := normalizeSession(label, item.Session)
		if err != nil {
			return nil, err
		}
		item.Session = session
		result = append(result, item)
	}
	return result, nil
}

func checkDelay(label string, value time.Duration) error {
	if value < 0 || value > MaxDelay {
		return domain.Invalid("%s must be between 0 and %s", label, MaxDelay)
	}
	return nil
}

func IsPlaceholderName(name string) bool {
	if name == "" {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' ||
			char == '_' || char == '.' || char == '-' || char == '+' {
			continue
		}
		return false
	}
	return true
}

var timePlaceholders = sync.OnceValue(func() map[string]struct{} {
	names := map[string]struct{}{}
	for _, item := range render.Placeholders() {
		if item.Category == "time" {
			names[item.Name] = struct{}{}
		}
	}
	return names
})

func IsTimePlaceholder(name string) bool {
	_, ok := timePlaceholders()[name]
	return ok
}
