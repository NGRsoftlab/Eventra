package correlation

import (
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domaincorrelation "epsgen/internal/domain/correlation"
	"epsgen/internal/executor"
)

type VariableDTO struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type StepDTO struct {
	Name         string         `json:"name"`
	Template     string         `json:"template,omitempty"`
	Group        string         `json:"group,omitempty"`
	Body         string         `json:"body,omitempty"`
	Count        int            `json:"count"`
	IntervalMS   int64          `json:"interval_ms"`
	DelayAfterMS int64          `json:"delay_after_ms"`
	Overrides    map[string]any `json:"overrides,omitempty"`
	Session      *SessionDTO    `json:"session,omitempty"`
}

type SessionDTO struct {
	Client     string `json:"client,omitempty"`
	Server     string `json:"server,omitempty"`
	VLAN       uint16 `json:"vlan,omitempty"`
	MSS        int    `json:"mss,omitempty"`
	GatewayMAC string `json:"gateway_mac,omitempty"`
}

type ScenarioRequest struct {
	Kind             string                `json:"kind,omitempty" enums:"siem,traffic"`
	Name             string                `json:"name"`
	Description      string                `json:"description"`
	Expected         string                `json:"expected"`
	Target           executor.SourceConfig `json:"target"`
	ExecutorHostID   int64                 `json:"executor_host_id"`
	Variables        []VariableDTO         `json:"variables"`
	Steps            []StepDTO             `json:"steps"`
	Iterations       int                   `json:"iterations"`
	IterationPauseMS int64                 `json:"iteration_pause_ms"`
}

type ScenarioView struct {
	ID int64 `json:"id"`
	ScenarioRequest
	TotalEvents int       `json:"total_events"`
	DurationMS  int64     `json:"duration_ms"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ScenarioSummaryView struct {
	ScenarioView
	LastRun *RunView `json:"last_run,omitempty"`
}

type ValueView struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type IterationView struct {
	Iteration int         `json:"iteration"`
	Values    []ValueView `json:"values"`
}

type EventView struct {
	Iteration  int       `json:"iteration"`
	Step       int       `json:"step"`
	StepName   string    `json:"step_name"`
	Index      int       `json:"index"`
	Repeat     int       `json:"repeat"`
	Template   string    `json:"template"`
	Body       string    `json:"body"`
	Truncated  bool      `json:"truncated"`
	SentAt     time.Time `json:"sent_at"`
	LastSentAt time.Time `json:"last_sent_at,omitempty"`
	Error      string    `json:"error,omitempty"`
}

type RunView struct {
	ID             string          `json:"id"`
	ScenarioID     int64           `json:"scenario_id"`
	ScenarioName   string          `json:"scenario_name"`
	Status         string          `json:"status"`
	Error          string          `json:"error,omitempty"`
	StartedBy      string          `json:"started_by"`
	ExecutorHostID int64           `json:"executor_host_id"`
	TotalEvents    int             `json:"total_events"`
	SentEvents     int             `json:"sent_events"`
	Iterations     []IterationView `json:"iterations"`
	Events         []EventView     `json:"events,omitempty"`
	Verdict        string          `json:"verdict"`
	VerdictComment string          `json:"verdict_comment"`
	VerdictBy      string          `json:"verdict_by"`
	VerdictAt      *time.Time      `json:"verdict_at,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
}

type PlannedEventView struct {
	Iteration int    `json:"iteration"`
	Step      int    `json:"step"`
	StepName  string `json:"step_name"`
	Index     int    `json:"index"`
	Template  string `json:"template"`
	Body      string `json:"body"`
	OffsetMS  int64  `json:"offset_ms"`
}

type PreviewResponse struct {
	Values      []ValueView        `json:"values"`
	Events      []PlannedEventView `json:"events"`
	TotalEvents int                `json:"total_events"`
	DurationMS  int64              `json:"duration_ms"`
}

type VerdictRequest struct {
	Verdict string `json:"verdict"`
	Comment string `json:"comment"`
}

type ListResponse struct {
	Items []ScenarioSummaryView `json:"items"`
	Count int                   `json:"count"`
}

type ItemResponse struct {
	Item ScenarioView `json:"item"`
}

type RunResponse struct {
	Run RunView `json:"run"`
}

type RunListResponse struct {
	Items []RunView `json:"items"`
	Count int       `json:"count"`
}

func readScenario(w http.ResponseWriter, r *http.Request) (domaincorrelation.Scenario, error) {
	r.Body = http.MaxBytesReader(w, r.Body, domaincorrelation.MaxRequestBytes)
	var req ScenarioRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domaincorrelation.Scenario{}, err
	}
	return req.scenario(), nil
}

func (req ScenarioRequest) scenario() domaincorrelation.Scenario {
	variables := make([]domaincorrelation.Variable, 0, len(req.Variables))
	for _, item := range req.Variables {
		variables = append(variables, domaincorrelation.Variable{Name: item.Name, Values: item.Values})
	}
	steps := make([]domaincorrelation.Step, 0, len(req.Steps))
	for _, item := range req.Steps {
		steps = append(steps, domaincorrelation.Step{
			Name:       item.Name,
			Event:      domaincorrelation.Event{Template: item.Template, Group: item.Group, Body: item.Body},
			Count:      item.Count,
			Interval:   milliseconds(item.IntervalMS),
			DelayAfter: milliseconds(item.DelayAfterMS),
			Overrides:  item.Overrides,
			Session:    item.Session.session(),
		})
	}
	return domaincorrelation.Scenario{
		Kind:           req.Kind,
		Name:           req.Name,
		Description:    req.Description,
		Expected:       req.Expected,
		Target:         req.Target,
		ExecutorHostID: req.ExecutorHostID,
		Variables:      variables,
		Steps:          steps,
		Iterations:     req.Iterations,
		IterationPause: milliseconds(req.IterationPauseMS),
	}
}

func (dto *SessionDTO) session() domaincorrelation.Session {
	if dto == nil {
		return domaincorrelation.Session{}
	}
	return domaincorrelation.Session{Client: dto.Client, Server: dto.Server, VLAN: dto.VLAN, MSS: dto.MSS, GatewayMAC: dto.GatewayMAC}
}

func sessionDTO(session domaincorrelation.Session) *SessionDTO {
	if session.IsZero() {
		return nil
	}
	return &SessionDTO{Client: session.Client, Server: session.Server, VLAN: session.VLAN, MSS: session.MSS, GatewayMAC: session.GatewayMAC}
}

func milliseconds(value int64) time.Duration {
	if value < 0 {
		return -1
	}
	if value > domaincorrelation.MaxDelay.Milliseconds() {
		return domaincorrelation.MaxDelay + time.Millisecond
	}
	return time.Duration(value) * time.Millisecond
}

func scenarioView(item domaincorrelation.Scenario) ScenarioView {
	variables := make([]VariableDTO, 0, len(item.Variables))
	for _, variable := range item.Variables {
		variables = append(variables, VariableDTO{Name: variable.Name, Values: variable.Values})
	}
	steps := make([]StepDTO, 0, len(item.Steps))
	for _, step := range item.Steps {
		steps = append(steps, StepDTO{
			Name:         step.Name,
			Template:     step.Event.Template,
			Group:        step.Event.Group,
			Body:         step.Event.Body,
			Count:        step.Count,
			IntervalMS:   step.Interval.Milliseconds(),
			DelayAfterMS: step.DelayAfter.Milliseconds(),
			Overrides:    step.Overrides,
			Session:      sessionDTO(step.Session),
		})
	}
	return ScenarioView{
		ID: item.ID,
		ScenarioRequest: ScenarioRequest{
			Kind:             item.Kind,
			Name:             item.Name,
			Description:      item.Description,
			Expected:         item.Expected,
			Target:           item.Target,
			ExecutorHostID:   item.ExecutorHostID,
			Variables:        variables,
			Steps:            steps,
			Iterations:       item.Iterations,
			IterationPauseMS: item.IterationPause.Milliseconds(),
		},
		TotalEvents: item.TotalEvents(),
		DurationMS:  item.Duration().Milliseconds(),
		CreatedAt:   item.CreatedAt,
		UpdatedAt:   item.UpdatedAt,
	}
}

func summaryViews(items []domaincorrelation.Overview) []ScenarioSummaryView {
	views := make([]ScenarioSummaryView, 0, len(items))
	for _, item := range items {
		view := ScenarioSummaryView{ScenarioView: scenarioView(item.Scenario)}
		if item.LastRun != nil {
			run := runView(*item.LastRun)
			view.LastRun = &run
		}
		views = append(views, view)
	}
	return views
}

func iterationViews(items []domaincorrelation.IterationValues) []IterationView {
	views := make([]IterationView, 0, len(items))
	for _, item := range items {
		views = append(views, IterationView{Iteration: item.Iteration, Values: valueViews(item.Values)})
	}
	return views
}

func valueViews(items []domaincorrelation.VariableValue) []ValueView {
	views := make([]ValueView, 0, len(items))
	for _, item := range items {
		views = append(views, ValueView{Name: item.Name, Value: item.Value})
	}
	return views
}

func runView(run domaincorrelation.Run) RunView {
	view := RunView{
		ID:             run.ID,
		ScenarioID:     run.ScenarioID,
		ScenarioName:   run.ScenarioName,
		Status:         run.Status,
		Error:          run.Error,
		StartedBy:      run.StartedBy,
		ExecutorHostID: run.ExecutorHostID,
		TotalEvents:    run.TotalEvents,
		SentEvents:     run.SentEvents,
		Iterations:     iterationViews(run.Iterations),
		Verdict:        run.Verdict,
		VerdictComment: run.VerdictComment,
		VerdictBy:      run.VerdictBy,
		VerdictAt:      run.VerdictAt,
		StartedAt:      run.StartedAt,
		FinishedAt:     run.FinishedAt,
	}
	if len(run.Events) > 0 {
		view.Events = make([]EventView, 0, len(run.Events))
		for _, event := range run.Events {
			view.Events = append(view.Events, EventView{
				Iteration:  event.Iteration,
				Step:       event.Step,
				StepName:   event.StepName,
				Index:      event.Index,
				Repeat:     event.Repeat,
				Template:   event.Template,
				Body:       event.Body,
				Truncated:  event.Truncated,
				SentAt:     event.SentAt,
				LastSentAt: event.LastSentAt,
				Error:      event.Error,
			})
		}
	}
	return view
}

func runViews(runs []domaincorrelation.Run) []RunView {
	views := make([]RunView, 0, len(runs))
	for _, run := range runs {
		views = append(views, runView(run))
	}
	return views
}

func previewResponse(preview domaincorrelation.Preview) PreviewResponse {
	events := make([]PlannedEventView, 0, len(preview.Events))
	for _, event := range preview.Events {
		events = append(events, PlannedEventView{
			Iteration: event.Iteration,
			Step:      event.Step,
			StepName:  event.StepName,
			Index:     event.Index,
			Template:  event.Template,
			Body:      event.Body,
			OffsetMS:  event.Offset.Milliseconds(),
		})
	}
	return PreviewResponse{
		Values:      valueViews(preview.Values.Values),
		Events:      events,
		TotalEvents: preview.TotalEvents,
		DurationMS:  preview.Duration.Milliseconds(),
	}
}
