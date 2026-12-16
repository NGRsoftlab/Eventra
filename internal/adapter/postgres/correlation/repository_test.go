package correlation

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domaincorrelation "epsgen/internal/domain/correlation"
	"epsgen/internal/executor"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "correlation_runs", "correlation_scenarios")
	return NewRepository(db)
}

func sampleScenario(name string) domaincorrelation.Scenario {
	return domaincorrelation.Scenario{
		Name:        name,
		Description: "подбор пароля",
		Expected:    "инцидент Brute force",
		Target: executor.SourceConfig{
			Type:     "syslog",
			Receiver: executor.ReceiverConfig{Host: "siem.local", Port: 514, Transport: "tcp"},
			Sender:   executor.SenderConfig{Hostname: "dc01"},
		},
		Variables: []domaincorrelation.Variable{{Name: "attacker_ip", Values: []string{"{public_ip}", "10.0.0.1"}}},
		Steps: []domaincorrelation.Step{
			{Name: "fail", Event: domaincorrelation.Event{Template: "win-4625"}, Count: 5, Interval: 250 * time.Millisecond, DelayAfter: 2 * time.Second},
			{Name: "ok", Event: domaincorrelation.Event{Body: "ok {attacker_ip}"}, Count: 1, Overrides: map[string]any{"user": []any{"a", "b"}}},
		},
		Iterations:     3,
		IterationPause: 10 * time.Second,
	}
}

func TestScenarioRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	created, err := repo.Insert(ctx, sampleScenario("brute"))
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := repo.Insert(ctx, sampleScenario("brute")); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected name conflict, got %v", err)
	}

	loaded, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if loaded.Target.Receiver.Host != "siem.local" || loaded.Target.Sender.Hostname != "dc01" ||
		len(loaded.Variables) != 1 || len(loaded.Variables[0].Values) != 2 ||
		loaded.Steps[0].Interval != 250*time.Millisecond || loaded.Steps[0].DelayAfter != 2*time.Second ||
		loaded.Steps[0].Event.Template != "win-4625" || loaded.Steps[1].Event.Body != "ok {attacker_ip}" ||
		len(loaded.Steps[1].Overrides["user"].([]any)) != 2 ||
		loaded.Iterations != 3 || loaded.IterationPause != 10*time.Second || loaded.Expected != "инцидент Brute force" {
		t.Fatalf("scenario did not survive the round trip: %+v", loaded)
	}

	changed := sampleScenario("brute v2")
	changed.Steps = changed.Steps[:1]
	updated, err := repo.Update(ctx, created.ID, changed)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "brute v2" || len(updated.Steps) != 1 {
		t.Fatalf("updated = %+v", updated)
	}
	if _, err := repo.Update(ctx, created.ID+1000, changed); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}

	items, err := repo.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("list = %v, %v", items, err)
	}
	if err := repo.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.Delete(ctx, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestRunsLifecycle(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	scenario, err := repo.Insert(ctx, sampleScenario("chain"))
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	started := time.Now().UTC().Truncate(time.Millisecond)
	older := domaincorrelation.Run{
		ID: "corr-old", ScenarioID: scenario.ID, ScenarioName: scenario.Name,
		Status: domaincorrelation.StatusSucceeded, StartedAt: started.Add(-48 * time.Hour),
	}
	if _, err := repo.InsertRun(ctx, older); err != nil {
		t.Fatalf("insert old run: %v", err)
	}
	run := domaincorrelation.Run{
		ID: "corr-new", ScenarioID: scenario.ID, ScenarioName: scenario.Name, Status: domaincorrelation.StatusRunning,
		StartedBy: "operator1", TotalEvents: 16, StartedAt: started,
	}
	if _, err := repo.InsertRun(ctx, run); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	finished := started.Add(time.Minute)
	run.Status = domaincorrelation.StatusSucceeded
	run.SentEvents = 1
	run.FinishedAt = &finished
	run.Iterations = []domaincorrelation.IterationValues{{Iteration: 1, Values: []domaincorrelation.VariableValue{{Name: "attacker_ip", Value: "1.2.3.4"}}}}
	run.Events = []domaincorrelation.SentEvent{{Iteration: 1, Step: 0, StepName: "fail", Template: "win-4625", Body: "fail 1.2.3.4", SentAt: started}}
	if _, err := repo.UpdateRun(ctx, run); err != nil {
		t.Fatalf("update run: %v", err)
	}

	loaded, err := repo.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if loaded.Status != domaincorrelation.StatusSucceeded || loaded.FinishedAt == nil || loaded.StartedBy != "operator1" ||
		len(loaded.Events) != 1 || loaded.Events[0].Body != "fail 1.2.3.4" ||
		loaded.Iterations[0].Values[0].Value != "1.2.3.4" {
		t.Fatalf("run did not survive the round trip: %+v", loaded)
	}

	runs, err := repo.ListRuns(ctx, scenario.ID, 10)
	if err != nil || len(runs) != 2 || runs[0].ID != "corr-new" || runs[0].Events != nil {
		t.Fatalf("list runs = %+v, %v", runs, err)
	}
	latest, err := repo.LatestRuns(ctx)
	if err != nil || len(latest) != 1 || latest[0].ID != "corr-new" {
		t.Fatalf("latest runs = %+v, %v", latest, err)
	}

	stuck := domaincorrelation.Run{ID: "corr-stuck", ScenarioID: scenario.ID, Status: domaincorrelation.StatusRunning, StartedAt: started}
	if _, err := repo.InsertRun(ctx, stuck); err != nil {
		t.Fatalf("insert stuck run: %v", err)
	}
	affected, err := repo.MarkActiveRunsInterrupted(ctx, "restart", finished)
	if err != nil || affected != 1 {
		t.Fatalf("mark interrupted = %d, %v", affected, err)
	}
	if got, _ := repo.GetRun(ctx, "corr-stuck"); got.Status != domaincorrelation.StatusInterrupted || got.Error != "restart" {
		t.Fatalf("stuck run = %+v", got)
	}

	deleted, err := repo.DeleteRunsOlderThan(ctx, started.Add(-time.Hour))
	if err != nil || deleted != 1 {
		t.Fatalf("delete old runs = %d, %v", deleted, err)
	}

	if err := repo.Delete(ctx, scenario.ID); err != nil {
		t.Fatalf("delete scenario: %v", err)
	}
	if _, err := repo.GetRun(ctx, run.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("runs must cascade with scenario, got %v", err)
	}
}

func TestRepositoryWithoutDatabase(t *testing.T) {
	repo := NewRepository(nil)
	if _, err := repo.List(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("expected unavailable, got %v", err)
	}
}

func TestTrafficScenarioKeepsKindAndSession(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	item := sampleScenario("upload")
	item.Kind = domaincorrelation.KindTraffic
	item.Steps[0].Session = domaincorrelation.Session{Client: "{attacker_ip}:40000", Server: "203.0.113.5:8080", VLAN: 20, MSS: 1200, GatewayMAC: "02:aa:bb:cc:dd:ee"}
	created, err := repo.Insert(ctx, item)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	loaded, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if loaded.Kind != domaincorrelation.KindTraffic || loaded.Steps[0].Session != item.Steps[0].Session || !loaded.Steps[1].Session.IsZero() {
		t.Fatalf("loaded = kind %q sessions %+v %+v", loaded.Kind, loaded.Steps[0].Session, loaded.Steps[1].Session)
	}
	item.Kind = domaincorrelation.KindSIEM
	item.Steps[0].Session = domaincorrelation.Session{}
	updated, err := repo.Update(ctx, created.ID, item)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Kind != domaincorrelation.KindSIEM || !updated.Steps[0].Session.IsZero() {
		t.Fatalf("updated = kind %q session %+v", updated.Kind, updated.Steps[0].Session)
	}
}
