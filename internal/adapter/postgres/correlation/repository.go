package correlation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domaincorrelation "epsgen/internal/domain/correlation"
)

const (
	scenarioColumns = `id, kind, name, description, expected, target, COALESCE(executor_host_id, 0), variables, steps,
       iterations, iteration_pause_ms, created_at, updated_at`
	runSummaryColumns = `id, scenario_id, scenario_name, status, error, started_by, executor_host_id, total_events,
       sent_events, iterations, verdict, verdict_comment, verdict_by, verdict_at, started_at, finished_at`
	runColumns = runSummaryColumns + `, events`
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

type variableRecord struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type stepRecord struct {
	Name         string         `json:"name,omitempty"`
	Template     string         `json:"template,omitempty"`
	Group        string         `json:"group,omitempty"`
	Body         string         `json:"body,omitempty"`
	Count        int            `json:"count"`
	IntervalMS   int64          `json:"interval_ms,omitempty"`
	DelayAfterMS int64          `json:"delay_after_ms,omitempty"`
	Overrides    map[string]any `json:"overrides,omitempty"`
	Session      *sessionRecord `json:"session,omitempty"`
}

type sessionRecord struct {
	Client     string `json:"client,omitempty"`
	Server     string `json:"server,omitempty"`
	VLAN       uint16 `json:"vlan,omitempty"`
	MSS        int    `json:"mss,omitempty"`
	GatewayMAC string `json:"gateway_mac,omitempty"`
}

type iterationRecord struct {
	Iteration int              `json:"iteration"`
	Values    []variableValues `json:"values"`
}

type variableValues struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type eventRecord struct {
	Iteration  int       `json:"iteration"`
	Step       int       `json:"step"`
	StepName   string    `json:"step_name,omitempty"`
	Index      int       `json:"index"`
	Repeat     int       `json:"repeat,omitempty"`
	Template   string    `json:"template,omitempty"`
	Body       string    `json:"body"`
	Truncated  bool      `json:"truncated,omitempty"`
	SentAt     time.Time `json:"sent_at"`
	LastSentAt time.Time `json:"last_sent_at,omitempty"`
	Error      string    `json:"error,omitempty"`
}

func (r *Repository) List(ctx context.Context) ([]domaincorrelation.Scenario, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+scenarioColumns+` FROM correlation_scenarios ORDER BY lower(name), id`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domaincorrelation.Scenario{}
	for rows.Next() {
		item, err := scanScenario(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) ByID(ctx context.Context, id int64) (domaincorrelation.Scenario, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Scenario{}, err
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+scenarioColumns+` FROM correlation_scenarios WHERE id = $1`, id)
	return scanScenario(row)
}

func (r *Repository) Insert(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Scenario{}, err
	}
	args, err := scenarioArgs(item)
	if err != nil {
		return domaincorrelation.Scenario{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO correlation_scenarios (name, description, expected, target, executor_host_id, variables, steps,
                                   iterations, iteration_pause_ms, kind)
VALUES ($1, $2, $3, $4::jsonb, $5, $6::jsonb, $7::jsonb, $8, $9, $10)
RETURNING `+scenarioColumns, args...)
	created, err := scanScenario(row)
	return created, nameConflict(err, item.Name)
}

func (r *Repository) Update(ctx context.Context, id int64, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Scenario{}, err
	}
	args, err := scenarioArgs(item)
	if err != nil {
		return domaincorrelation.Scenario{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE correlation_scenarios
SET name = $2,
    description = $3,
    expected = $4,
    target = $5::jsonb,
    executor_host_id = $6,
    variables = $7::jsonb,
    steps = $8::jsonb,
    iterations = $9,
    iteration_pause_ms = $10,
    kind = $11
WHERE id = $1
RETURNING `+scenarioColumns, append([]any{id}, args...)...)
	updated, err := scanScenario(row)
	return updated, nameConflict(err, item.Name)
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM correlation_scenarios WHERE id = $1`, id)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) InsertRun(ctx context.Context, run domaincorrelation.Run) (domaincorrelation.Run, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Run{}, err
	}
	iterations, events, err := runPayload(run)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO correlation_runs (id, scenario_id, scenario_name, status, error, started_by, executor_host_id,
                              total_events, sent_events, iterations, events, verdict, verdict_comment,
                              verdict_by, verdict_at, started_at, finished_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb, $12, $13, $14, $15, $16, $17)
RETURNING `+runColumns,
		run.ID, run.ScenarioID, run.ScenarioName, run.Status, run.Error, run.StartedBy, run.ExecutorHostID,
		run.TotalEvents, run.SentEvents, iterations, events, run.Verdict, run.VerdictComment,
		run.VerdictBy, nullTime(run.VerdictAt), run.StartedAt, nullTime(run.FinishedAt))
	return scanRun(row, true)
}

func (r *Repository) UpdateRun(ctx context.Context, run domaincorrelation.Run) (domaincorrelation.Run, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Run{}, err
	}
	iterations, events, err := runPayload(run)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE correlation_runs
SET status = $2,
    error = $3,
    sent_events = $4,
    iterations = $5::jsonb,
    events = $6::jsonb,
    verdict = $7,
    verdict_comment = $8,
    verdict_by = $9,
    verdict_at = $10,
    finished_at = $11
WHERE id = $1
RETURNING `+runColumns,
		run.ID, run.Status, run.Error, run.SentEvents, iterations, events, run.Verdict, run.VerdictComment,
		run.VerdictBy, nullTime(run.VerdictAt), nullTime(run.FinishedAt))
	return scanRun(row, true)
}

func (r *Repository) GetRun(ctx context.Context, id string) (domaincorrelation.Run, error) {
	if err := r.ready(); err != nil {
		return domaincorrelation.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM correlation_runs WHERE id = $1`, id)
	return scanRun(row, true)
}

func (r *Repository) ListRuns(ctx context.Context, scenarioID int64, limit int) ([]domaincorrelation.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runSummaryColumns+`
FROM correlation_runs
WHERE scenario_id = $1
ORDER BY started_at DESC, id
LIMIT $2
`, scenarioID, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return collectRuns(rows)
}

func (r *Repository) LatestRuns(ctx context.Context) ([]domaincorrelation.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT ON (scenario_id) `+runSummaryColumns+`
FROM correlation_runs
ORDER BY scenario_id, started_at DESC, id
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return collectRuns(rows)
}

func (r *Repository) MarkActiveRunsInterrupted(ctx context.Context, message string, at time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE correlation_runs
SET status = 'interrupted',
    error = CASE WHEN error = '' THEN $1 ELSE error END,
    finished_at = COALESCE(finished_at, $2)
WHERE status = 'running'
`, message, at)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM correlation_runs WHERE started_at < $1 AND status <> 'running'`, before)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scenarioArgs(item domaincorrelation.Scenario) ([]any, error) {
	target, err := json.Marshal(item.Target)
	if err != nil {
		return nil, domain.Internal(err)
	}
	variables := make([]variableRecord, 0, len(item.Variables))
	for _, variable := range item.Variables {
		variables = append(variables, variableRecord{Name: variable.Name, Values: variable.Values})
	}
	variablesJSON, err := json.Marshal(variables)
	if err != nil {
		return nil, domain.Internal(err)
	}
	steps := make([]stepRecord, 0, len(item.Steps))
	for _, step := range item.Steps {
		steps = append(steps, stepRecord{
			Name:         step.Name,
			Template:     step.Event.Template,
			Group:        step.Event.Group,
			Body:         step.Event.Body,
			Count:        step.Count,
			IntervalMS:   step.Interval.Milliseconds(),
			DelayAfterMS: step.DelayAfter.Milliseconds(),
			Overrides:    step.Overrides,
			Session:      newSessionRecord(step.Session),
		})
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return []any{
		item.Name, item.Description, item.Expected, string(target), nullHostID(item.ExecutorHostID),
		string(variablesJSON), string(stepsJSON), item.Iterations, item.IterationPause.Milliseconds(), scenarioKind(item.Kind),
	}, nil
}

func scenarioKind(kind string) string {
	if kind == "" {
		return domaincorrelation.KindSIEM
	}
	return kind
}

func newSessionRecord(session domaincorrelation.Session) *sessionRecord {
	if session.IsZero() {
		return nil
	}
	return &sessionRecord{Client: session.Client, Server: session.Server, VLAN: session.VLAN, MSS: session.MSS, GatewayMAC: session.GatewayMAC}
}

func (r *sessionRecord) session() domaincorrelation.Session {
	if r == nil {
		return domaincorrelation.Session{}
	}
	return domaincorrelation.Session{Client: r.Client, Server: r.Server, VLAN: r.VLAN, MSS: r.MSS, GatewayMAC: r.GatewayMAC}
}

func scanScenario(row scanner) (domaincorrelation.Scenario, error) {
	var (
		item                     domaincorrelation.Scenario
		target, variables, steps []byte
		iterationPauseMS         int64
	)
	err := row.Scan(&item.ID, &item.Kind, &item.Name, &item.Description, &item.Expected, &target, &item.ExecutorHostID,
		&variables, &steps, &item.Iterations, &iterationPauseMS, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domaincorrelation.Scenario{}, domain.ErrNotFound
	}
	if err != nil {
		return domaincorrelation.Scenario{}, mapError(err)
	}
	item.IterationPause = time.Duration(iterationPauseMS) * time.Millisecond
	if err := json.Unmarshal(target, &item.Target); err != nil {
		return domaincorrelation.Scenario{}, domain.Internal(err)
	}
	var variableRecords []variableRecord
	if err := json.Unmarshal(variables, &variableRecords); err != nil {
		return domaincorrelation.Scenario{}, domain.Internal(err)
	}
	item.Variables = make([]domaincorrelation.Variable, 0, len(variableRecords))
	for _, record := range variableRecords {
		item.Variables = append(item.Variables, domaincorrelation.Variable{Name: record.Name, Values: record.Values})
	}
	var stepRecords []stepRecord
	if err := json.Unmarshal(steps, &stepRecords); err != nil {
		return domaincorrelation.Scenario{}, domain.Internal(err)
	}
	item.Steps = make([]domaincorrelation.Step, 0, len(stepRecords))
	for _, record := range stepRecords {
		item.Steps = append(item.Steps, domaincorrelation.Step{
			Name:       record.Name,
			Event:      domaincorrelation.Event{Template: record.Template, Group: record.Group, Body: record.Body},
			Count:      record.Count,
			Interval:   time.Duration(record.IntervalMS) * time.Millisecond,
			DelayAfter: time.Duration(record.DelayAfterMS) * time.Millisecond,
			Overrides:  record.Overrides,
			Session:    record.Session.session(),
		})
	}
	return item, nil
}

func runPayload(run domaincorrelation.Run) (string, string, error) {
	iterations := make([]iterationRecord, 0, len(run.Iterations))
	for _, iteration := range run.Iterations {
		values := make([]variableValues, 0, len(iteration.Values))
		for _, value := range iteration.Values {
			values = append(values, variableValues{Name: value.Name, Value: value.Value})
		}
		iterations = append(iterations, iterationRecord{Iteration: iteration.Iteration, Values: values})
	}
	iterationsJSON, err := json.Marshal(iterations)
	if err != nil {
		return "", "", domain.Internal(err)
	}
	events := make([]eventRecord, 0, len(run.Events))
	for _, event := range run.Events {
		events = append(events, eventRecord{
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
	eventsJSON, err := json.Marshal(events)
	if err != nil {
		return "", "", domain.Internal(err)
	}
	return string(iterationsJSON), string(eventsJSON), nil
}

func collectRuns(rows *sql.Rows) ([]domaincorrelation.Run, error) {
	defer func() { _ = rows.Close() }()
	result := []domaincorrelation.Run{}
	for rows.Next() {
		run, err := scanRun(rows, false)
		if err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func scanRun(row scanner, withEvents bool) (domaincorrelation.Run, error) {
	var (
		run                   domaincorrelation.Run
		iterations, events    []byte
		verdictAt, finishedAt sql.NullTime
	)
	dest := []any{&run.ID, &run.ScenarioID, &run.ScenarioName, &run.Status, &run.Error, &run.StartedBy,
		&run.ExecutorHostID, &run.TotalEvents, &run.SentEvents, &iterations, &run.Verdict, &run.VerdictComment,
		&run.VerdictBy, &verdictAt, &run.StartedAt, &finishedAt}
	if withEvents {
		dest = append(dest, &events)
	}
	err := row.Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return domaincorrelation.Run{}, domain.ErrNotFound
	}
	if err != nil {
		return domaincorrelation.Run{}, mapError(err)
	}
	run.VerdictAt = timePointer(verdictAt)
	run.FinishedAt = timePointer(finishedAt)
	var iterationRecords []iterationRecord
	if err := json.Unmarshal(iterations, &iterationRecords); err != nil {
		return domaincorrelation.Run{}, domain.Internal(err)
	}
	for _, record := range iterationRecords {
		values := make([]domaincorrelation.VariableValue, 0, len(record.Values))
		for _, value := range record.Values {
			values = append(values, domaincorrelation.VariableValue{Name: value.Name, Value: value.Value})
		}
		run.Iterations = append(run.Iterations, domaincorrelation.IterationValues{Iteration: record.Iteration, Values: values})
	}
	if !withEvents {
		return run, nil
	}
	var eventRecords []eventRecord
	if err := json.Unmarshal(events, &eventRecords); err != nil {
		return domaincorrelation.Run{}, domain.Internal(err)
	}
	for _, record := range eventRecords {
		run.Events = append(run.Events, domaincorrelation.SentEvent{
			Iteration:  record.Iteration,
			Step:       record.Step,
			StepName:   record.StepName,
			Index:      record.Index,
			Repeat:     record.Repeat,
			Template:   record.Template,
			Body:       record.Body,
			Truncated:  record.Truncated,
			SentAt:     record.SentAt,
			LastSentAt: record.LastSentAt,
			Error:      record.Error,
		})
	}
	return run, nil
}

func nameConflict(err error, name string) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return domaincorrelation.NameConflict(name)
	}
	return err
}

func mapError(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code {
		case "23505":
			return domain.Wrap(err, domain.KindConflict, domain.ErrAlreadyExists.Code, domain.ErrAlreadyExists.Message)
		case "23503":
			return domain.ErrNotFound
		}
	}
	return domain.Internal(err)
}

func nullHostID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}

func timePointer(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	at := value.Time
	return &at
}
