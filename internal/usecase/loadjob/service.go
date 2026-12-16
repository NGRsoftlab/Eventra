package loadjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
	"epsgen/internal/safego"
)

const (
	DefaultReconcileInterval  = 5 * time.Second
	DefaultRateSampleInterval = time.Second
	DefaultReconcileTimeout   = time.Minute
	minWakeInterval           = time.Second
	ReasonShutdown            = "shutdown"
	orphanGrace               = time.Minute
)

type Service struct {
	repo      domainloadjob.Repository
	runtime   domainloadjob.Runtime
	planner   domainloadjob.Planner
	templates domainloadjob.Templates
	overrides domainloadjob.Overrides
	audit     audit.Recorder
	rates     *rateTracker
	placement *placementMemory
	locks     sync.Map
	wake      chan struct{}
	now       func() time.Time
}

func New(repo domainloadjob.Repository, runtime domainloadjob.Runtime, planner domainloadjob.Planner,
	templates domainloadjob.Templates, overrides domainloadjob.Overrides,
	recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{
		repo:      repo,
		runtime:   runtime,
		planner:   planner,
		templates: templates,
		overrides: overrides,
		audit:     recorder,
		rates:     newRateTracker(),
		placement: newPlacementMemory(),
		wake:      make(chan struct{}, 1),
		now:       func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) Views(ctx context.Context) ([]domainloadjob.View, error) {
	jobs, err := s.repo.List(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrUnavailable) {
			return domainloadjob.RuntimeViews(s.runtime.Statuses()), nil
		}
		return nil, err
	}
	snap := s.snapshot()
	grouped, err := s.slicesByJob(ctx)
	if err != nil {
		return nil, err
	}
	snap.slices = grouped
	snap.segments = s.segmentTotals(ctx, jobs)
	result := make([]domainloadjob.View, 0, len(jobs))
	for _, job := range jobs {
		view, err := s.viewWith(ctx, job, snap)
		if err != nil {
			return nil, err
		}
		result = append(result, view)
	}
	return result, nil
}

func (s *Service) Summaries(ctx context.Context) ([]domainloadjob.Summary, error) {
	views, err := s.Views(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]domainloadjob.Summary, 0, len(views))
	for _, view := range views {
		result = append(result, view.Summarize())
	}
	return result, nil
}

func (s *Service) Get(ctx context.Context, id int64) (domainloadjob.View, error) {
	job, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainloadjob.View{}, err
	}
	return s.view(ctx, job)
}

func (s *Service) Create(ctx context.Context, job domainloadjob.Job) (domainloadjob.View, error) {
	saved, err := s.repo.Insert(ctx, job)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.create",
			EntityType: "load_job",
			EntityName: job.Name,
		}, err)
		return domainloadjob.View{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.create",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(saved.ID, 10),
		EntityName: saved.Name,
	})
	return s.view(ctx, saved)
}

func (s *Service) Save(ctx context.Context, id int64, job domainloadjob.Job, stopRunning bool) (domainloadjob.View, error) {
	if id <= 0 {
		return s.Create(ctx, job)
	}
	existing, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainloadjob.View{}, err
	}
	previousName := existing.Name
	unlock := s.lockJob(id)
	defer unlock()
	if runtime, _, ok := s.runtimeStatus(existing, s.jobSnapshot(ctx, existing)); ok && runtime.Running {
		if !stopRunning {
			return domainloadjob.View{}, domain.New(domain.KindConflict, "running_job_update_requires_stop",
				"load job is running; pass stop_running=true to stop it before saving")
		}
		if _, _, err := s.stopJobRuntime(ctx, existing); err != nil {
			return domainloadjob.View{}, domain.New(domain.KindInvalid, "runtime_stop_failed", err.Error())
		}
		s.releaseSlices(ctx, existing, domainloadjob.EventStopped, "saved")
	}
	saved, err := s.repo.Update(ctx, id, job)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.update",
			EntityType: "load_job",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: job.Name,
		}, err)
		return domainloadjob.View{}, err
	}
	details := map[string]any{}
	if previousName != saved.Name {
		details["previous_name"] = previousName
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.update",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(saved.ID, 10),
		EntityName: saved.Name,
		Details:    details,
	})
	return s.view(ctx, saved)
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	unlock := s.lockJob(id)
	defer unlock()
	job, err := s.repo.ByID(ctx, id)
	if err == nil && job.RuntimeJobID != "" {
		_, _, _ = s.stopJobRuntime(ctx, job)
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.delete",
			EntityType: "load_job",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: job.Name,
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.delete",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: job.Name,
	})
	return nil
}

func (s *Service) Start(ctx context.Context, id int64) (domainloadjob.View, error) {
	unlock := s.lockJob(id)
	defer unlock()
	job, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainloadjob.View{}, err
	}
	if job.State == domainloadjob.StateRunning {
		if runtime, _, ok := s.runtimeStatus(job, s.jobSnapshot(ctx, job)); ok && runtime.Running {
			view, err := s.view(ctx, job)
			if err != nil {
				return domainloadjob.View{}, err
			}
			view.Runtime = &runtime
			view.Running = true
			view.State = domainloadjob.StateRunning
			return view, nil
		}
	}
	now := time.Now().UTC()
	view, err := s.startJob(ctx, job, domainloadjob.NewRuntimeID(job, now), now)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.start",
			EntityType: "load_job",
			EntityID:   strconv.FormatInt(job.ID, 10),
			EntityName: job.Name,
		}, err)
		return domainloadjob.View{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.start",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(view.ID, 10),
		EntityName: view.Name,
		Details:    map[string]any{"runtime_job_id": view.RuntimeJobID},
	})
	return view, nil
}

func (s *Service) Restart(ctx context.Context, id int64) (domainloadjob.View, error) {
	unlock := s.lockJob(id)
	defer unlock()
	job, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainloadjob.View{}, err
	}
	if job.RuntimeJobID != "" {
		_, _, _ = s.stopJobRuntime(ctx, job)
		s.releaseSlices(ctx, job, domainloadjob.EventStopped, "restart")
	}
	now := time.Now().UTC()
	runtimeID := domainloadjob.NextRuntimeID(job, job.RuntimeJobID, now)
	view, err := s.startJob(ctx, job, runtimeID, now)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.restart",
			EntityType: "load_job",
			EntityID:   strconv.FormatInt(job.ID, 10),
			EntityName: job.Name,
			Details:    map[string]any{"runtime_job_id": runtimeID},
		}, err)
		return domainloadjob.View{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.restart",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(view.ID, 10),
		EntityName: view.Name,
		Details:    map[string]any{"runtime_job_id": view.RuntimeJobID},
	})
	return view, nil
}

func (s *Service) Stop(ctx context.Context, id int64) (domainloadjob.View, error) {
	unlock := s.lockJob(id)
	defer unlock()
	job, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainloadjob.View{}, err
	}
	if job.RuntimeJobID != "" {
		finalStatus, _, _ := s.stopJobRuntime(ctx, job)
		s.persistRun(ctx, job, finalStatus)
	}
	s.releaseSlices(ctx, job, domainloadjob.EventStopped, "")
	saved, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateStopped, job.RuntimeJobID, time.Now().UTC())
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "load_job.stop",
			EntityType: "load_job",
			EntityID:   strconv.FormatInt(job.ID, 10),
			EntityName: job.Name,
			Details:    map[string]any{"runtime_job_id": job.RuntimeJobID},
		}, err)
		return domainloadjob.View{}, err
	}
	view, err := s.view(ctx, saved)
	if err != nil {
		return domainloadjob.View{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.stop",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(view.ID, 10),
		EntityName: view.Name,
		Details:    map[string]any{"runtime_job_id": job.RuntimeJobID},
	})
	return view, nil
}

func (s *Service) StopAll(ctx context.Context) (int, []string) {
	stopped := 0
	stopErrors := []string{}
	seen := map[string]struct{}{}

	jobs, err := s.repo.List(ctx)
	if err == nil {
		now := time.Now().UTC()
		for _, job := range jobs {
			runtimeID := strings.TrimSpace(job.RuntimeJobID)
			if runtimeID != "" {
				seen[runtimeID] = struct{}{}
			}
			if job.State != domainloadjob.StateRunning && runtimeID == "" {
				continue
			}
			unlock := s.lockJob(job.ID)
			if runtimeID != "" {
				finalStatus, stoppedIDs, err := s.stopJobRuntime(ctx, job)
				for _, id := range stoppedIDs {
					seen[id] = struct{}{}
				}
				if err != nil {
					if !errors.Is(err, executor.ErrAssignmentNotFound) {
						stopErrors = append(stopErrors, fmt.Sprintf("%s: %v", job.Name, err))
					}
				} else {
					s.persistRun(ctx, job, finalStatus)
				}
			}
			s.releaseSlices(ctx, job, domainloadjob.EventStopped, "stop_all")
			if _, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateStopped, runtimeID, now); err != nil {
				stopErrors = append(stopErrors, fmt.Sprintf("%s: %v", job.Name, err))
			}
			unlock()
			stopped++
		}
	} else if !errors.Is(err, domain.ErrUnavailable) {
		stopErrors = append(stopErrors, err.Error())
	}
	for _, item := range s.runtime.Statuses() {
		if !item.Running {
			continue
		}
		if _, ok := seen[item.ID]; ok {
			continue
		}
		if _, err := s.runtime.Stop(ctx, item.ID); err != nil {
			stopErrors = append(stopErrors, fmt.Sprintf("%s: %v", domainloadjob.FirstNonEmpty(item.Name, item.ID), err))
		}
		stopped++
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.stop_all",
		EntityType: "load_job",
		Details:    map[string]any{"stopped": stopped, "errors": stopErrors},
	})
	return stopped, stopErrors
}

func (s *Service) Preview(ctx context.Context, cfg executor.Config, count int) ([]domainloadjob.PreviewPayload, error) {
	if err := s.templates.Resolve(ctx, &cfg); err != nil {
		return nil, domain.Invalid("%s", err.Error())
	}
	cfg, err := s.overrides.Apply(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return domainloadjob.Preview(cfg, count)
}

func (s *Service) SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error {
	if err := s.templates.Resolve(ctx, &cfg); err != nil {
		return domain.Invalid("%s", err.Error())
	}
	cfg, err := s.overrides.Apply(ctx, cfg)
	if err != nil {
		return err
	}
	sendErr := s.runtime.SendOne(ctx, cfg, sourceIndex, executorHostID)
	details := map[string]any{"source_index": sourceIndex, "sent": sendErr == nil}
	if sendErr != nil {
		details["error"] = sendErr.Error()
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.send_one",
		EntityType: "load_job",
		EntityName: cfg.Name,
		Details:    details,
	})
	return sendErr
}

func (s *Service) SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int,
	executorHostID int64) (int, error) {
	if count <= 0 {
		count = 1
	}
	if count > executor.MaxSendBatch {
		return 0, domain.Invalid("count must be at most %d", executor.MaxSendBatch)
	}
	if err := s.templates.Resolve(ctx, &cfg); err != nil {
		return 0, domain.Invalid("%s", err.Error())
	}
	cfg, err := s.overrides.Apply(ctx, cfg)
	if err != nil {
		return 0, err
	}
	sent, sendErr := s.runtime.SendBatch(ctx, cfg, sourceIndex, count, executorHostID)
	details := map[string]any{"source_index": sourceIndex, "count": count, "sent": sent}
	if sendErr != nil {
		details["error"] = sendErr.Error()
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.send_batch",
		EntityType: "load_job",
		EntityName: cfg.Name,
		Details:    details,
	})
	return sent, sendErr
}

func (s *Service) PreviewSaved(ctx context.Context, id int64, count int) ([]domainloadjob.PreviewPayload, error) {
	job, err := s.repo.ByID(ctx, id)
	if err != nil {
		return nil, err
	}
	cfg, err := job.Configuration()
	if err != nil {
		return nil, err
	}
	return s.Preview(ctx, cfg, count)
}

type RunView struct {
	Run   domainloadjob.Run
	Delta *domainloadjob.RunDelta
}

func (s *Service) Runs(ctx context.Context, jobID int64, limit int) ([]RunView, error) {
	runs, err := s.repo.ListRuns(ctx, jobID, limit)
	if err != nil {
		return nil, err
	}
	items := make([]RunView, 0, len(runs))
	for index, run := range runs {
		item := RunView{Run: run}
		if index+1 < len(runs) {
			delta := domainloadjob.Delta(run, runs[index+1])
			item.Delta = &delta
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) RunErrors(ctx context.Context, runID int64) ([]domainloadjob.RunError, error) {
	return s.repo.ListRunErrors(ctx, runID)
}

func (s *Service) ErrorStats(ctx context.Context, jobID int64, days int) ([]domainloadjob.ErrorStat, error) {
	var since time.Time
	if days > 0 {
		since = time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	}
	return s.repo.AggregateErrors(ctx, jobID, since)
}

func (s *Service) StartReconciler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultReconcileInterval
	}
	safego.Go("loadjob reconciler", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var last time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.wake:
				if time.Since(last) < minWakeInterval {
					continue
				}
			}
			last = time.Now()
			safego.Run("loadjob reconcile", func() {
				reconcileCtx, cancel := context.WithTimeout(ctx, DefaultReconcileTimeout)
				defer cancel()
				if err := s.ReconcileRuntimeState(reconcileCtx); err != nil {
					log.Printf("loadjob: reconcile runtime state: %v", err)
				}
			})
		}
	})
}

func (s *Service) StartRateSampler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultRateSampleInterval
	}
	safego.Go("loadjob rate sampler", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case tick := <-ticker.C:
				safego.Run("loadjob rate sample", func() {
					s.sampleRates(tick.UTC())
				})
			}
		}
	})
}

func (s *Service) sampleRates(now time.Time) {
	status := s.planner.Status(s.runtime.Statuses())
	s.rates.Sample(&status, now)
}

func (s *Service) StopGenerators(ctx context.Context) {
	defer s.runtime.StopAll()
	jobs, err := s.repo.List(ctx)
	if err != nil {
		return
	}
	statuses := s.runtime.Statuses()
	grouped, err := s.slicesByJob(ctx)
	if err != nil {
		return
	}
	snap := runtimeSnapshot{statuses: statuses, slices: grouped}
	now := s.now()
	for _, job := range jobs {
		if job.State != domainloadjob.StateRunning {
			continue
		}
		unlock := s.lockJob(job.ID)
		if final, _, ok := s.runtimeStatus(job, snap); ok {
			final.Running = false
			s.persistRun(ctx, job, final)
		}
		if _, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateStopped, job.RuntimeJobID, now); err != nil {
			log.Printf("loadjob: %q stop on shutdown: %v", job.Name, err)
		}
		s.releaseSlices(ctx, job, domainloadjob.EventStopped, ReasonShutdown)
		unlock()
	}
}

func (s *Service) StartRunCleanup(ctx context.Context, source cleanup.Source) {
	s.startCleanup(ctx, source, func(ctx context.Context, threshold time.Time) (int64, error) {
		if _, err := s.repo.DeletePlacementEventsOlderThan(ctx, threshold); err != nil {
			return 0, err
		}
		if _, err := s.repo.DeleteSegmentsOlderThan(ctx, threshold); err != nil {
			return 0, err
		}
		return s.repo.DeleteRunsOlderThan(ctx, threshold)
	}, "load job run")
}

func (s *Service) StartRunErrorCleanup(ctx context.Context, source cleanup.Source) {
	s.startCleanup(ctx, source, func(ctx context.Context, threshold time.Time) (int64, error) {
		return s.repo.DeleteRunErrorsOlderThan(ctx, threshold)
	}, "load job run error row")
}

func (s *Service) startCleanup(ctx context.Context, source cleanup.Source,
	prune func(context.Context, time.Time) (int64, error), label string) {
	run := func(ctx context.Context, retention time.Duration) {
		if retention <= 0 {
			return
		}
		threshold := time.Now().UTC().Add(-retention)
		deleted, err := prune(ctx, threshold)
		if err != nil {
			if !errors.Is(err, domain.ErrUnavailable) {
				log.Printf("api: prune %ss: %v", label, err)
			}
			return
		}
		if deleted > 0 {
			log.Printf("api: pruned %d %s(s) older than %s", deleted, label, threshold.Format(time.RFC3339))
		}
	}
	cleanup.Start(ctx, source, run)
}

func (s *Service) startJob(ctx context.Context, job domainloadjob.Job, runtimeID string, now time.Time) (domainloadjob.View, error) {
	cfg, err := s.resolvedConfig(ctx, job)
	if err != nil {
		return domainloadjob.View{}, err
	}
	storedID, slices, events, err := s.startSlices(ctx, job, cfg, runtimeID, now)
	if err != nil {
		return domainloadjob.View{}, err
	}
	saved, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateRunning, storedID, now)
	if err != nil {
		return domainloadjob.View{}, err
	}
	for index := range slices {
		slices[index].JobID = job.ID
		slices[index].UpdatedAt = now
		s.placement.started(slices[index])
		events = append(events, sliceEvent(saved, slices[index], domainloadjob.EventPlaced, -1, slices[index].HostID, now, ""))
	}
	for index := range events {
		events[index].RuntimeJobID = storedID
	}
	if err := s.repo.SaveSlices(ctx, job.ID, slices, events, nil); err != nil {
		log.Printf("loadjob: %q record slices: %v", job.Name, err)
	}
	return s.view(ctx, saved)
}

func (s *Service) startSlices(ctx context.Context, job domainloadjob.Job, cfg executor.Config, base string,
	now time.Time) (string, []domainloadjob.Slice, []domainloadjob.PlacementEvent, error) {
	statuses := s.runtime.Statuses()
	nodes := s.placementNodes(ctx)
	skipped := []string{}
	events := []domainloadjob.PlacementEvent{}
	var lastErr error
	for attempt := 1; ; attempt++ {
		slices, err := domainloadjob.Plan(domainloadjob.PlanSpec{Base: base, Config: cfg, Policy: job.Policy()}, nodes)
		if err != nil {
			if lastErr != nil {
				return "", nil, nil, lastErr
			}
			return "", nil, nil, err
		}
		failed, err := s.startPlanned(statuses, slices)
		if err == nil {
			s.auditSkipped(ctx, job, base, len(slices), skipped)
			return base, slices, events, nil
		}
		lastErr = err
		refused := slices[failed]
		s.placement.startFailed(refused.HostID, now)
		skipped = append(skipped, fmt.Sprintf("%s: %v", s.executorLabel(refused.HostID), err))
		events = append(events, sliceEvent(job, refused, domainloadjob.EventStartFailed, -1, refused.HostID, now, err.Error()))
		nodes = domainloadjob.WithoutNode(nodes, refused.HostID)
		for _, started := range slices[:failed] {
			if _, stopErr := s.runtime.StopOn(context.Background(), started.HostID, started.RuntimeID); stopErr != nil {
				log.Printf("loadjob: stop slice %s before replanning: %v", started.RuntimeID, stopErr)
			}
		}
		base = domainloadjob.NextRuntimeID(job, base, now.Add(time.Duration(attempt)*time.Millisecond))
	}
}

func (s *Service) startPlanned(statuses []executor.Status, slices []domainloadjob.Slice) (int, error) {
	for index, slice := range slices {
		kind, id, name, rate, sources := domainloadjob.AdmissionRequest(slice.Config)
		err := s.planner.WithAdmissionPlan(statuses, orchestrator.Request{
			Kind:    kind,
			ID:      id,
			Name:    name,
			Rate:    rate,
			Sources: sources,
		}, func(plan orchestrator.Request) error {
			_, startErr := s.runtime.Start(context.Background(), slice.Config, executor.StartOptions{
				RuntimeID:      slice.RuntimeID,
				RampUp:         plan.RampUp,
				AdaptivePacing: plan.AdaptivePacing,
				ExecutorHostID: slice.HostID,
				Epoch:          slice.Epoch,
			})
			return startErr
		})
		if err != nil {
			return index, err
		}
	}
	return len(slices), nil
}

func (s *Service) auditSkipped(ctx context.Context, job domainloadjob.Job, base string, started int, skipped []string) {
	if len(skipped) == 0 {
		return
	}
	log.Printf("loadjob: %q started on %d executors, skipped: %s", job.Name, started, strings.Join(skipped, "; "))
	s.audit.Record(ctx, audit.Event{
		Action:     "load_job.executor_skipped",
		EntityType: "load_job",
		EntityID:   strconv.FormatInt(job.ID, 10),
		EntityName: job.Name,
		Details: map[string]any{
			"runtime_job_id": base,
			"started":        started,
			"targets":        started + len(skipped),
			"skipped":        skipped,
		},
	})
}

func (s *Service) view(ctx context.Context, job domainloadjob.Job) (domainloadjob.View, error) {
	return s.viewWith(ctx, job, s.jobSnapshot(ctx, job))
}

func (s *Service) viewWith(ctx context.Context, job domainloadjob.Job,
	snap runtimeSnapshot) (domainloadjob.View, error) {
	cfg, err := job.Configuration()
	if err != nil {
		return domainloadjob.View{}, err
	}
	runtime, shards, hasRuntime := s.runtimeStatus(job, snap)
	running := hasRuntime && runtime.Running
	if job.State == domainloadjob.StateRunning && !running {
		s.Wake()
	}
	view := domainloadjob.View{
		ID:               job.ID,
		Name:             job.Name,
		Config:           cfg,
		State:            job.State,
		RuntimeJobID:     job.RuntimeJobID,
		ExecutorHostID:   job.ExecutorHostID,
		ExecutorHostName: s.runtime.ExecutorName(job.ExecutorHostID),
		ExecutorMode:     job.ExecutorMode,
		ExecutorHostIDs:  job.ExecutorHostIDs,
		ExecutorHosts:    s.executorHosts(job, shards),
		FolderID:         job.FolderID,
		Running:          running,
		Target:           domainloadjob.Target(cfg),
		TargetDetails:    domainloadjob.TargetDetails(cfg),
		PlannedRate:      executor.PlannedRate(cfg),
		Sources:          len(cfg.Sources),
		CreatedAt:        job.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:        job.UpdatedAt.Format(time.RFC3339Nano),
	}
	if job.StartedAt != nil {
		view.StartedAt = job.StartedAt.Format(time.RFC3339Nano)
	}
	if job.StoppedAt != nil {
		view.StoppedAt = job.StoppedAt.Format(time.RFC3339Nano)
	}
	if hasRuntime {
		status := runtime
		if job.State == domainloadjob.StateRunning {
			status = snap.segments[job.RuntimeJobID].AddTo(status)
		}
		view.Runtime = &status
		if running {
			view.State = domainloadjob.StateRunning
			if status.RuntimeHealth != "" && status.RuntimeHealth != "running" {
				view.State = status.RuntimeHealth
			}
		}
		if strings.TrimSpace(status.Target) != "" {
			view.Target = status.Target
		}
		if status.PlannedRate > 0 {
			view.PlannedRate = status.PlannedRate
		}
		if status.Sources > 0 {
			view.Sources = status.Sources
		}
		view.Workers = status.Workers
		view.Generated = status.Generated
		view.Sent = status.Sent
		view.Dropped = status.Dropped
		view.Errors = status.Errors
		view.LastError = status.LastError
		view.RuntimeHealth = status.RuntimeHealth
		view.ErrorSamples = status.ErrorSamples
		view.ErrorSummary = status.ErrorSummary
	}
	if cfg.Thresholds != nil && hasRuntime && !running && !runtime.StoppedAt.IsZero() {
		verdict := executor.EvaluateSLA(runtime, *cfg.Thresholds)
		view.Verdict = &verdict
	}
	if view.Verdict == nil && !running && job.ID > 0 {
		view.Verdict = s.latestVerdict(ctx, job.ID)
	}
	return view, nil
}

func (s *Service) latestVerdict(ctx context.Context, jobID int64) *executor.Verdict {
	run, err := s.repo.LatestRun(ctx, jobID)
	if err != nil || len(run.Verdict) == 0 {
		return nil
	}
	var verdict executor.Verdict
	if err := json.Unmarshal(run.Verdict, &verdict); err != nil {
		return nil
	}
	return &verdict
}
