package correlation

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	mathrand "math/rand/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domaincorrelation "epsgen/internal/domain/correlation"
	"epsgen/internal/domain/identity"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/protocol"
	"epsgen/internal/safego"
)

const persistTimeout = 5 * time.Second

const pcapFrameGap = 50 * time.Microsecond

type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now()
}

func (systemClock) After(d time.Duration) <-chan time.Time {
	return time.After(d)
}

type Options struct {
	Clock Clock
}

type activeRun struct {
	run        domaincorrelation.Run
	cancel     context.CancelFunc
	done       chan struct{}
	stopStatus string
	finished   bool
}

type Service struct {
	repo         domaincorrelation.Repository
	templates    domaincorrelation.Templates
	placeholders domaincorrelation.Placeholders
	sender       domaincorrelation.Sender
	audit        audit.Recorder
	clock        Clock

	mu         sync.Mutex
	active     map[string]*activeRun
	byScenario map[int64]string
	wg         sync.WaitGroup
	changed    atomic.Pointer[func()]
}

func New(
	repo domaincorrelation.Repository,
	templates domaincorrelation.Templates,
	placeholders domaincorrelation.Placeholders,
	sender domaincorrelation.Sender,
	recorder audit.Recorder,
	opts Options,
) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	if opts.Clock == nil {
		opts.Clock = systemClock{}
	}
	return &Service{
		repo:         repo,
		templates:    templates,
		placeholders: placeholders,
		sender:       sender,
		audit:        recorder,
		clock:        opts.Clock,
		active:       map[string]*activeRun{},
		byScenario:   map[int64]string{},
	}
}

func (s *Service) OnChange(fn func()) {
	s.changed.Store(&fn)
}

func (s *Service) notify() {
	if fn := s.changed.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

func (s *Service) List(ctx context.Context) ([]domaincorrelation.Overview, error) {
	items, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	latest, err := s.repo.LatestRuns(ctx)
	if err != nil {
		return nil, err
	}
	byScenario := make(map[int64]domaincorrelation.Run, len(latest))
	for _, run := range latest {
		byScenario[run.ScenarioID] = run
	}
	result := make([]domaincorrelation.Overview, 0, len(items))
	for _, item := range items {
		overview := domaincorrelation.Overview{Scenario: item}
		if run, ok := s.activeSnapshot(s.activeRunID(item.ID)); ok {
			run.Events = nil
			overview.LastRun = &run
		} else if run, ok := byScenario[item.ID]; ok {
			overview.LastRun = &run
		}
		result = append(result, overview)
	}
	return result, nil
}

func (s *Service) Get(ctx context.Context, id int64) (domaincorrelation.Scenario, error) {
	return s.repo.ByID(ctx, id)
}

func (s *Service) Create(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	item, err := domaincorrelation.New(item)
	if err != nil {
		return domaincorrelation.Scenario{}, err
	}
	created, err := s.repo.Insert(ctx, item)
	event := audit.Event{Action: "correlation.create", EntityType: "correlation_scenario", EntityName: item.Name, Details: auditDetails(item)}
	if err != nil {
		s.audit.RecordFailure(ctx, event, err)
		return domaincorrelation.Scenario{}, err
	}
	event.EntityID = strconv.FormatInt(created.ID, 10)
	s.audit.Record(ctx, event)
	s.notify()
	return created, nil
}

func (s *Service) Update(ctx context.Context, id int64, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	item, err := domaincorrelation.New(item)
	if err != nil {
		return domaincorrelation.Scenario{}, err
	}
	updated, err := s.repo.Update(ctx, id, item)
	event := audit.Event{
		Action:     "correlation.update",
		EntityType: "correlation_scenario",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: item.Name,
		Details:    auditDetails(item),
	}
	if err != nil {
		s.audit.RecordFailure(ctx, event, err)
		return domaincorrelation.Scenario{}, err
	}
	s.audit.Record(ctx, event)
	s.notify()
	return updated, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	item, err := s.repo.ByID(ctx, id)
	if err != nil {
		return err
	}
	if runID := s.activeRunID(id); runID != "" {
		s.stop(ctx, runID, domaincorrelation.StatusCancelled)
	}
	event := audit.Event{
		Action:     "correlation.delete",
		EntityType: "correlation_scenario",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: item.Name,
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, event, err)
		return err
	}
	s.audit.Record(ctx, event)
	s.notify()
	return nil
}

func (s *Service) Preview(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Preview, error) {
	item, err := domaincorrelation.New(item)
	if err != nil {
		return domaincorrelation.Preview{}, err
	}
	plan, err := s.plan(ctx, item)
	if err != nil {
		return domaincorrelation.Preview{}, err
	}
	values, events, err := plan.Preview("preview", newRand())
	if err != nil {
		return domaincorrelation.Preview{}, err
	}
	return domaincorrelation.Preview{
		Values:      values,
		Events:      events,
		TotalEvents: item.TotalEvents(),
		Duration:    item.Duration(),
	}, nil
}

func (s *Service) PCAP(ctx context.Context, item domaincorrelation.Scenario) ([]byte, error) {
	item, err := domaincorrelation.New(item)
	if err != nil {
		return nil, err
	}
	if item.Kind != domaincorrelation.KindTraffic {
		return nil, domaincorrelation.ErrNotTraffic
	}
	plan, err := s.plan(ctx, item)
	if err != nil {
		return nil, err
	}
	_, events, err := plan.Preview("preview", newRand())
	if err != nil {
		return nil, err
	}
	targets := map[int]config.TargetConfig{}
	sessions := make([]protocol.WireSession, 0, len(events))
	for _, event := range events {
		target, ok := targets[event.Step]
		if !ok {
			if target, err = plan.WireTarget(event.Step); err != nil {
				return nil, err
			}
			targets[event.Step] = target
		}
		sessions = append(sessions, protocol.WireSession{Target: target, Payload: []byte(event.Body)})
	}
	stamp := s.clock.Now()
	tick := func() time.Time {
		stamp = stamp.Add(pcapFrameGap)
		return stamp
	}
	var out bytes.Buffer
	if err := protocol.WriteWirePCAP(&out, sessions, tick); err != nil {
		return nil, domain.Invalid("%s", err.Error())
	}
	return out.Bytes(), nil
}

func (s *Service) Start(ctx context.Context, id int64) (domaincorrelation.Run, error) {
	stored, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	item, err := domaincorrelation.New(stored)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	if err := item.Runnable(); err != nil {
		return domaincorrelation.Run{}, err
	}
	plan, err := s.plan(ctx, item)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	if s.sender == nil || !s.sender.AvailableFor(item.ExecutorHostID) {
		return domaincorrelation.Run{}, domaincorrelation.ErrExecutorUnavailable
	}
	if !s.reserve(id) {
		return domaincorrelation.Run{}, domaincorrelation.ErrRunInProgress
	}
	runID, err := newRunID()
	if err != nil {
		s.release(id, "")
		return domaincorrelation.Run{}, domain.Internal(err)
	}
	run := domaincorrelation.Run{
		ID:             runID,
		ScenarioID:     item.ID,
		ScenarioName:   item.Name,
		Status:         domaincorrelation.StatusRunning,
		StartedBy:      actorName(ctx),
		ExecutorHostID: item.ExecutorHostID,
		TotalEvents:    item.TotalEvents(),
		StartedAt:      s.clock.Now().UTC(),
	}
	event := audit.Event{
		Action:     "correlation.run.start",
		EntityType: "correlation_scenario",
		EntityID:   strconv.FormatInt(item.ID, 10),
		EntityName: item.Name,
		Details:    map[string]any{"run_id": runID, "total_events": run.TotalEvents, "executor_host_id": item.ExecutorHostID},
	}
	run, err = s.repo.InsertRun(ctx, run)
	if err != nil {
		s.release(id, "")
		s.audit.RecordFailure(ctx, event, err)
		return domaincorrelation.Run{}, err
	}

	runCtx, cancel := context.WithTimeout(context.Background(), domaincorrelation.MaxRunDuration+time.Minute)
	active := &activeRun{run: run.Clone(), cancel: cancel, done: make(chan struct{})}
	s.mu.Lock()
	s.active[run.ID] = active
	s.byScenario[id] = run.ID
	s.mu.Unlock()

	s.wg.Add(1)
	safego.Go("correlation run "+run.ID, func() {
		defer s.wg.Done()
		defer safego.RecoverWith("correlation run "+run.ID, func(err error) {
			s.finish(active, domaincorrelation.StatusFailed, err.Error())
		})
		s.execute(runCtx, active, plan)
	})
	s.audit.Record(ctx, event)
	s.notify()
	return run, nil
}

func (s *Service) Cancel(ctx context.Context, runID string) (domaincorrelation.Run, error) {
	if !s.stop(ctx, runID, domaincorrelation.StatusCancelled) {
		if _, err := s.repo.GetRun(ctx, runID); err != nil {
			return domaincorrelation.Run{}, err
		}
		return domaincorrelation.Run{}, domaincorrelation.ErrRunFinished
	}
	run, err := s.GetRun(ctx, runID)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "correlation.run.cancel",
		EntityType: "correlation_scenario",
		EntityID:   strconv.FormatInt(run.ScenarioID, 10),
		EntityName: run.ScenarioName,
		Details:    map[string]any{"run_id": run.ID, "sent_events": run.SentEvents},
	})
	return run, nil
}

func (s *Service) GetRun(ctx context.Context, runID string) (domaincorrelation.Run, error) {
	if run, ok := s.activeSnapshot(runID); ok {
		return run, nil
	}
	return s.repo.GetRun(ctx, runID)
}

func (s *Service) ListRuns(ctx context.Context, scenarioID int64, limit int) ([]domaincorrelation.Run, error) {
	if limit <= 0 {
		limit = domaincorrelation.DefaultRunLimit
	}
	limit = min(limit, domaincorrelation.MaxRunLimit)
	runs, err := s.repo.ListRuns(ctx, scenarioID, limit)
	if err != nil {
		return nil, err
	}
	for index, run := range runs {
		if live, ok := s.activeSnapshot(run.ID); ok {
			live.Events = nil
			runs[index] = live
		}
	}
	return runs, nil
}

func (s *Service) SetVerdict(ctx context.Context, runID string, verdict string, comment string) (domaincorrelation.Run, error) {
	verdict, comment, err := domaincorrelation.NewVerdict(verdict, comment)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	if _, ok := s.activeSnapshot(runID); ok {
		return domaincorrelation.Run{}, domaincorrelation.ErrRunActive
	}
	run, err := s.repo.GetRun(ctx, runID)
	if err != nil {
		return domaincorrelation.Run{}, err
	}
	if run.Active() {
		return domaincorrelation.Run{}, domaincorrelation.ErrRunActive
	}
	run.Verdict = verdict
	run.VerdictComment = comment
	run.VerdictBy = ""
	run.VerdictAt = nil
	if verdict != domaincorrelation.VerdictNone {
		at := s.clock.Now().UTC()
		run.VerdictBy = actorName(ctx)
		run.VerdictAt = &at
	}
	event := audit.Event{
		Action:     "correlation.run.verdict",
		EntityType: "correlation_scenario",
		EntityID:   strconv.FormatInt(run.ScenarioID, 10),
		EntityName: run.ScenarioName,
		Details:    map[string]any{"run_id": run.ID, "verdict": verdict, "comment": comment},
	}
	updated, err := s.repo.UpdateRun(ctx, run)
	if err != nil {
		s.audit.RecordFailure(ctx, event, err)
		return domaincorrelation.Run{}, err
	}
	s.audit.Record(ctx, event)
	s.notify()
	return updated, nil
}

func (s *Service) Recover(ctx context.Context) error {
	affected, err := s.repo.MarkActiveRunsInterrupted(ctx, "interrupted by epsgen restart", s.clock.Now().UTC())
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return err
	}
	if affected > 0 {
		log.Printf("correlation: marked %d active run(s) as interrupted after restart", affected)
	}
	return nil
}

func (s *Service) StopAll(ctx context.Context) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.active))
	for id := range s.active {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.stop(ctx, id, domaincorrelation.StatusInterrupted)
	}
	affected, err := s.repo.MarkActiveRunsInterrupted(ctx, "stopped by epsgen shutdown", s.clock.Now().UTC())
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("correlation: mark active runs interrupted: %v", err)
		}
		return
	}
	if affected > 0 {
		log.Printf("correlation: marked %d active run(s) as interrupted", affected)
	}
}

func (s *Service) StartRunCleanup(ctx context.Context, source cleanup.Source) {
	cleanup.Start(ctx, source, s.PruneRuns)
}

func (s *Service) PruneRuns(ctx context.Context, retention time.Duration) {
	threshold := s.clock.Now().UTC().Add(-retention)
	deleted, err := s.repo.DeleteRunsOlderThan(ctx, threshold)
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("correlation: prune runs: %v", err)
		}
		return
	}
	if deleted > 0 {
		log.Printf("correlation: pruned %d run(s) older than %s", deleted, threshold.Format(time.RFC3339))
		s.notify()
	}
}

func (s *Service) plan(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Plan, error) {
	base, err := s.placeholders.Overrides(ctx)
	if err != nil {
		return domaincorrelation.Plan{}, err
	}
	pools := make([][]domaincorrelation.TemplateRef, len(item.Steps))
	var catalog []domaintemplate.Template
	for index, step := range item.Steps {
		switch step.Event.Kind() {
		case domaincorrelation.EventTemplate:
			found, err := s.templates.ByName(ctx, step.Event.Template)
			if errors.Is(err, domain.ErrNotFound) {
				return domaincorrelation.Plan{}, domain.Invalid("steps[%d]: template %q not found", index, step.Event.Template)
			}
			if err != nil {
				return domaincorrelation.Plan{}, err
			}
			if !found.Is(item.TemplateKind()) {
				return domaincorrelation.Plan{}, domain.Invalid("steps[%d]: template %q is not of kind %q", index, found.Name, item.TemplateKind())
			}
			pools[index] = []domaincorrelation.TemplateRef{{Name: found.Name, Group: found.Group, Body: found.Body}}
		case domaincorrelation.EventGroup:
			if catalog == nil {
				if catalog, err = s.templates.List(ctx); err != nil {
					return domaincorrelation.Plan{}, err
				}
			}
			for _, candidate := range catalog {
				if candidate.Group == step.Event.Group && candidate.Is(item.TemplateKind()) {
					pools[index] = append(pools[index], domaincorrelation.TemplateRef{
						Name: candidate.Name, Group: candidate.Group, Body: candidate.Body,
					})
				}
			}
			if len(pools[index]) == 0 {
				return domaincorrelation.Plan{}, domain.Invalid("steps[%d]: no templates found in group %q", index, step.Event.Group)
			}
		}
	}
	return domaincorrelation.NewPlan(item, base, pools)
}

func (s *Service) execute(ctx context.Context, active *activeRun, plan domaincorrelation.Plan) {
	defer active.cancel()
	scenario := plan.Scenario()
	rng := newRand()
	runID := active.run.ID
	var values domaincorrelation.IterationValues
	var overrides map[string]any
	currentStep := -1
	for _, slot := range scenario.Schedule() {
		if slot.Wait > 0 {
			select {
			case <-ctx.Done():
				s.interrupt(ctx, active)
				return
			case <-s.clock.After(slot.Wait):
			}
		}
		if ctx.Err() != nil {
			s.interrupt(ctx, active)
			return
		}
		if slot.Step == 0 && slot.Index == 0 {
			values = plan.Variables(runID, slot.Iteration, rng)
			s.mutate(active, func(run *domaincorrelation.Run) {
				run.Iterations = append(run.Iterations, values)
			})
			currentStep = -1
		}
		if slot.Step != currentStep {
			if currentStep >= 0 || slot.Iteration > 1 {
				s.persist(active)
			}
			overrides = plan.StepOverrides(runID, values, slot.Step)
			currentStep = slot.Step
		}
		ref, payload, err := plan.Render(slot.Step, overrides, rng)
		if err != nil {
			s.finish(active, domaincorrelation.StatusFailed, err.Error())
			return
		}
		sendErr := s.sender.SendOne(ctx, plan.SendConfig(slot.Step, payload), 0, scenario.ExecutorHostID)
		body, truncated := domaincorrelation.StoredBody(payload)
		sent := domaincorrelation.SentEvent{
			Iteration: slot.Iteration,
			Step:      slot.Step,
			StepName:  scenario.Steps[slot.Step].Name,
			Index:     slot.Index,
			Repeat:    1,
			Template:  ref.Name,
			Body:      body,
			Truncated: truncated,
			SentAt:    s.clock.Now().UTC(),
		}
		if sendErr != nil {
			sent.Error = sendErr.Error()
		}
		s.mutate(active, func(run *domaincorrelation.Run) {
			run.RecordSent(sent)
			if sendErr == nil {
				run.SentEvents++
			}
		})
		if sendErr != nil {
			if ctx.Err() != nil {
				s.interrupt(ctx, active)
				return
			}
			s.finish(active, domaincorrelation.StatusFailed, sendErr.Error())
			return
		}
	}
	s.finish(active, domaincorrelation.StatusSucceeded, "")
}

func (s *Service) interrupt(ctx context.Context, active *activeRun) {
	s.mu.Lock()
	status := active.stopStatus
	s.mu.Unlock()
	switch {
	case status != "":
		s.finish(active, status, "")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		s.finish(active, domaincorrelation.StatusFailed, "run exceeded "+domaincorrelation.MaxRunDuration.String())
	default:
		s.finish(active, domaincorrelation.StatusCancelled, "")
	}
}

func (s *Service) finish(active *activeRun, status string, message string) {
	s.mu.Lock()
	if active.finished {
		s.mu.Unlock()
		return
	}
	active.finished = true
	finishedAt := s.clock.Now().UTC()
	active.run.Status = status
	active.run.Error = message
	active.run.FinishedAt = &finishedAt
	run := active.run.Clone()
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
	defer cancel()
	if _, err := s.repo.UpdateRun(ctx, run); err != nil && !errors.Is(err, domain.ErrNotFound) {
		log.Printf("correlation: persist finished run %s: %v", run.ID, err)
	}
	s.release(run.ScenarioID, run.ID)
	close(active.done)
	s.notify()
}

func (s *Service) stop(ctx context.Context, runID string, status string) bool {
	s.mu.Lock()
	active, ok := s.active[runID]
	if ok && active.stopStatus == "" {
		active.stopStatus = status
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	active.cancel()
	select {
	case <-active.done:
	case <-ctx.Done():
	}
	return true
}

func (s *Service) mutate(active *activeRun, apply func(run *domaincorrelation.Run)) {
	s.mu.Lock()
	apply(&active.run)
	s.mu.Unlock()
	s.notify()
}

func (s *Service) persist(active *activeRun) {
	s.mu.Lock()
	run := active.run.Clone()
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
	defer cancel()
	if _, err := s.repo.UpdateRun(ctx, run); err != nil && !errors.Is(err, domain.ErrNotFound) {
		log.Printf("correlation: persist run %s progress: %v", run.ID, err)
	}
}

func (s *Service) reserve(scenarioID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.byScenario[scenarioID]; busy {
		return false
	}
	s.byScenario[scenarioID] = ""
	return true
}

func (s *Service) release(scenarioID int64, runID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.byScenario[scenarioID]; ok && current == runID {
		delete(s.byScenario, scenarioID)
	}
	if runID != "" {
		delete(s.active, runID)
	}
}

func (s *Service) activeRunID(scenarioID int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byScenario[scenarioID]
}

func (s *Service) activeSnapshot(runID string) (domaincorrelation.Run, bool) {
	if runID == "" {
		return domaincorrelation.Run{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	active, ok := s.active[runID]
	if !ok {
		return domaincorrelation.Run{}, false
	}
	return active.run.Clone(), true
}

func actorName(ctx context.Context) string {
	if user, ok := identity.UserFrom(ctx); ok {
		return user.Username
	}
	return ""
}

func auditDetails(item domaincorrelation.Scenario) map[string]any {
	return map[string]any{
		"protocol":         item.Target.Type,
		"executor_host_id": item.ExecutorHostID,
		"steps":            len(item.Steps),
		"variables":        len(item.Variables),
		"iterations":       item.Iterations,
		"total_events":     item.TotalEvents(),
	}
}

func newRand() *mathrand.Rand {
	return mathrand.New(mathrand.NewPCG(mathrand.Uint64(), mathrand.Uint64()))
}

func newRunID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "corr-" + hex.EncodeToString(buf), nil
}
