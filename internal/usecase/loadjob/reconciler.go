package loadjob

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"sync"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

type placementMemory struct {
	mu               sync.Mutex
	unhealthySince   map[int64]time.Time
	healthySince     map[int64]time.Time
	failures         map[int64]int
	quarantinedUntil map[int64]time.Time
	seen             map[string]bool
	adopted          map[string]bool
	lastSeen         map[string]executor.Status
	rebalancedAt     map[int64]time.Time
}

func newPlacementMemory() *placementMemory {
	return &placementMemory{
		unhealthySince:   map[int64]time.Time{},
		healthySince:     map[int64]time.Time{},
		failures:         map[int64]int{},
		quarantinedUntil: map[int64]time.Time{},
		seen:             map[string]bool{},
		adopted:          map[string]bool{},
		lastSeen:         map[string]executor.Status{},
		rebalancedAt:     map[int64]time.Time{},
	}
}

func sliceKey(slice domainloadjob.Slice) string {
	return slice.RuntimeID + "@" + strconv.FormatInt(slice.HostID, 10) + "#" + strconv.FormatInt(slice.Epoch, 10)
}

func statusKey(runtimeID string, hostID int64) string {
	return runtimeID + "@" + strconv.FormatInt(hostID, 10)
}

func (m *placementMemory) nodeViews(nodes []domainloadjob.NodeHealth, slices []domainloadjob.Slice, now time.Time,
	fencedAt func(int64) time.Time) []domainloadjob.NodeView {
	views := m.healthViews(nodes, slices, now)
	for index := range views {
		views[index].FencedAt = fencedAt(views[index].HostID)
	}
	return views
}

func (m *placementMemory) healthViews(nodes []domainloadjob.NodeHealth, slices []domainloadjob.Slice, now time.Time) []domainloadjob.NodeView {
	m.mu.Lock()
	defer m.mu.Unlock()
	views := make([]domainloadjob.NodeView, 0, len(nodes))
	known := map[int64]bool{}
	for _, node := range nodes {
		known[node.HostID] = true
		view := m.viewLocked(node.HostID, node.Healthy, node.Fenceable, now)
		view.Resizable = node.Resizable
		views = append(views, view)
	}
	for _, slice := range slices {
		if known[slice.HostID] {
			continue
		}
		known[slice.HostID] = true
		views = append(views, m.viewLocked(slice.HostID, false, true, now))
	}
	return views
}

func (m *placementMemory) viewLocked(hostID int64, healthy bool, fenceable bool, now time.Time) domainloadjob.NodeView {
	view := domainloadjob.NodeView{HostID: hostID, Healthy: healthy, Fenceable: fenceable}
	if healthy {
		delete(m.unhealthySince, hostID)
		since, ok := m.healthySince[hostID]
		if !ok {
			since = now
			m.healthySince[hostID] = now
		}
		view.HealthySince = since
	} else {
		delete(m.healthySince, hostID)
		since, ok := m.unhealthySince[hostID]
		if !ok {
			since = now
			m.unhealthySince[hostID] = now
		}
		view.UnhealthySince = since
	}
	view.Quarantined = m.quarantinedUntil[hostID].After(now)
	return view
}

func (m *placementMemory) nodeState(hostID int64) (quarantinedUntil time.Time, healthySince time.Time, unhealthySince time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quarantinedUntil[hostID], m.healthySince[hostID], m.unhealthySince[hostID]
}

func (m *placementMemory) startFailed(hostID int64, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[hostID]++
	if m.failures[hostID] >= domainloadjob.QuarantineAfter {
		m.quarantinedUntil[hostID] = now.Add(domainloadjob.QuarantineFor)
		m.failures[hostID] = 0
		log.Printf("loadjob: executor %d refused %d starts in a row, quarantined until %s",
			hostID, domainloadjob.QuarantineAfter, now.Add(domainloadjob.QuarantineFor).Format(time.RFC3339))
	}
}

func (m *placementMemory) started(slice domainloadjob.Slice) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[slice.HostID] = 0
	m.seen[sliceKey(slice)] = true
	m.adopted[sliceKey(slice)] = true
}

func (m *placementMemory) observedAlive(slice domainloadjob.Slice) (firstTime bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := sliceKey(slice)
	m.seen[key] = true
	if m.adopted[key] {
		return false
	}
	m.adopted[key] = true
	return true
}

func (m *placementMemory) observe(slice domainloadjob.Slice, status executor.Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSeen[sliceKey(slice)] = status
}

func (m *placementMemory) last(slice domainloadjob.Slice) (executor.Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status, ok := m.lastSeen[sliceKey(slice)]
	return status, ok
}

func (m *placementMemory) takeLast(slice domainloadjob.Slice) (executor.Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := sliceKey(slice)
	status, ok := m.lastSeen[key]
	delete(m.lastSeen, key)
	return status, ok
}

func (m *placementMemory) forget(slices []domainloadjob.Slice) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, slice := range slices {
		delete(m.lastSeen, sliceKey(slice))
	}
}

func (m *placementMemory) wasSeen(slice domainloadjob.Slice) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen[sliceKey(slice)]
}

func (m *placementMemory) lastRebalance(jobID int64) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rebalancedAt[jobID]
}

func (m *placementMemory) rebalanced(jobID int64, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rebalancedAt[jobID] = now
}

func (s *Service) lockJob(id int64) func() {
	value, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *Service) drainedNodes(ctx context.Context) map[int64]time.Time {
	drained, err := s.repo.DrainedNodes(ctx)
	if err != nil {
		return map[int64]time.Time{}
	}
	return drained
}

func (s *Service) placementNodes(ctx context.Context) []domainloadjob.NodeHealth {
	nodes := s.runtime.Nodes()
	drained := s.drainedNodes(ctx)
	for index := range nodes {
		if _, ok := drained[nodes[index].HostID]; ok {
			nodes[index].Healthy = false
		}
	}
	return nodes
}

func (s *Service) SetNodeDraining(ctx context.Context, hostID int64, draining bool) error {
	actor, _ := identity.ActorFrom(ctx)
	if err := s.repo.SetNodeDrained(ctx, hostID, draining, actor.User.Username); err != nil {
		return err
	}
	action := "executor.drain"
	if !draining {
		action = "executor.undrain"
	}
	s.audit.Record(ctx, audit.Event{
		Action:     action,
		EntityType: "executor",
		EntityID:   strconv.FormatInt(hostID, 10),
		EntityName: s.executorLabel(hostID),
	})
	s.Wake()
	return nil
}

func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) slicesByJob(ctx context.Context) (map[int64][]domainloadjob.Slice, error) {
	all, err := s.repo.AllSlices(ctx)
	if err != nil {
		return nil, err
	}
	grouped := map[int64][]domainloadjob.Slice{}
	for _, slice := range all {
		grouped[slice.JobID] = append(grouped[slice.JobID], slice)
	}
	return grouped, nil
}

func (s *Service) slicesOf(ctx context.Context, jobID int64) []domainloadjob.Slice {
	grouped, err := s.slicesByJob(ctx)
	if err != nil {
		return nil
	}
	return grouped[jobID]
}

func findStatus(statuses []executor.Status, runtimeID string, hostID int64) (executor.Status, bool) {
	for _, status := range statuses {
		if status.ID == runtimeID && status.ExecutorHostID == hostID {
			return status, true
		}
	}
	return executor.Status{}, false
}

func jobDeadline(job domainloadjob.Job, cfg executor.Config) time.Time {
	if job.StartedAt == nil {
		return time.Time{}
	}
	_, _, duration, err := executor.TargetFromConfig(cfg)
	if err != nil || duration <= 0 {
		return time.Time{}
	}
	return job.StartedAt.Add(duration)
}

func (s *Service) resolvedConfig(ctx context.Context, job domainloadjob.Job) (executor.Config, error) {
	cfg, err := job.Configuration()
	if err != nil {
		return executor.Config{}, err
	}
	cfg.Name = job.Name
	if err := s.templates.Resolve(ctx, &cfg); err != nil {
		return executor.Config{}, err
	}
	return s.overrides.Apply(ctx, cfg)
}

func (s *Service) ReconcileRuntimeState(ctx context.Context) error {
	return s.reconcileAt(ctx, s.now())
}

func (s *Service) reconcileAt(ctx context.Context, now time.Time) error {
	jobs, err := s.repo.List(ctx)
	if errors.Is(err, domain.ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	grouped, err := s.slicesByJob(ctx)
	if err != nil {
		return err
	}

	statuses := s.runtime.Statuses()
	if !s.runtime.Available() {
		log.Printf("loadjob: generator is unreachable, skipping reconcile to keep running jobs untouched")
		return nil
	}
	all := make([]domainloadjob.Slice, 0)
	for _, slices := range grouped {
		all = append(all, slices...)
	}
	drained := s.drainedNodes(ctx)
	nodes := s.placement.nodeViews(s.runtime.Nodes(), all, now, s.runtime.FencedAt)
	for index := range nodes {
		_, nodes[index].Draining = drained[nodes[index].HostID]
	}

	claimed := map[string]struct{}{}
	claimedIDs := map[string]struct{}{}
	counts := map[string]int{}
	for _, job := range jobs {
		slices := grouped[job.ID]
		for _, slice := range slices {
			claimed[statusKey(slice.RuntimeID, slice.HostID)] = struct{}{}
		}
		if job.State != domainloadjob.StateRunning && len(slices) == 0 {
			continue
		}
		unlock := s.lockJob(job.ID)
		outcome, err := s.reconcileJob(ctx, job, statuses, nodes, now, claimedIDs)
		unlock()
		if err != nil {
			return err
		}
		counts[outcome]++
	}

	stoppedOrphans := s.stopOrphans(ctx, statuses, nodes, claimed, claimedIDs, now)
	delete(counts, "")
	if len(counts) > 0 || stoppedOrphans > 0 {
		log.Printf("loadjob: runtime reconciled %v orphans_stopped=%d", counts, stoppedOrphans)
	}
	return nil
}

func (s *Service) reconcileJob(ctx context.Context, job domainloadjob.Job, statuses []executor.Status,
	nodes []domainloadjob.NodeView, now time.Time, claimedIDs map[string]struct{}) (string, error) {
	current, err := s.repo.ByID(ctx, job.ID)
	if err != nil {
		return "", nil
	}
	job = current
	slices := s.slicesOf(ctx, job.ID)
	if job.State != domainloadjob.StateRunning {
		if len(slices) > 0 {
			return "", s.repo.SaveSlices(ctx, job.ID, nil, nil, nil)
		}
		return "", nil
	}
	if len(slices) == 0 {
		return s.adoptLegacy(ctx, job, statuses, now, claimedIDs)
	}
	healthy := map[int64]bool{}
	for _, node := range nodes {
		healthy[node.HostID] = node.Healthy
	}
	cfg, cfgErr := s.resolvedConfig(ctx, job)
	if cfgErr != nil {
		stored, err := job.Configuration()
		if err != nil {
			return "", nil
		}
		cfg = stored
	}

	observed := map[int]domainloadjob.Observation{}
	seen := map[int]bool{}
	for _, slice := range slices {
		status, found := findStatus(statuses, slice.RuntimeID, slice.HostID)
		observation := domainloadjob.Observation{Found: found, Running: found && status.Running, StopReason: status.StopReason}
		if found {
			s.placement.observe(slice, status)
		}
		observed[slice.Slot] = observation
		if observation.Running && healthy[slice.HostID] && slice.State == domainloadjob.SliceRunning {
			if s.placement.observedAlive(slice) {
				s.runtime.Adopt(slice.RuntimeID, domainloadjob.ScaleConfig(cfg, slice.Rate))
			}
		}
		seen[slice.Slot] = s.placement.wasSeen(slice)
	}

	deadline := jobDeadline(job, cfg)
	decision := domainloadjob.Reconcile(domainloadjob.ReconcileInput{
		Policy:        job.Policy(),
		Slices:        slices,
		Observed:      observed,
		Seen:          seen,
		Nodes:         nodes,
		Now:           now,
		Deadline:      deadline,
		TotalRate:     executor.PlannedRate(cfg),
		LastRebalance: s.placement.lastRebalance(job.ID),
		Counted:       cfg.MaxEvents > 0,
	})
	if decision.Finish != "" {
		return decision.Finish, s.finishJob(ctx, job, slices, statuses, decision.Finish, now)
	}
	if len(decision.Steps) == 0 {
		return "", nil
	}
	if cfgErr != nil {
		log.Printf("loadjob: %q cannot be replaced, its config does not resolve: %v", job.Name, cfgErr)
		return "", nil
	}
	return "replaced", s.applySteps(ctx, job, cfg, slices, decision.Steps, deadline, now)
}

func (s *Service) applySteps(ctx context.Context, job domainloadjob.Job, cfg executor.Config,
	slices []domainloadjob.Slice, steps []domainloadjob.Step, deadline time.Time, now time.Time) error {
	bySlot := map[int]domainloadjob.Slice{}
	for _, slice := range slices {
		bySlot[slice.Slot] = slice
	}
	events := []domainloadjob.PlacementEvent{}
	segments := []domainloadjob.Segment{}
	closeSegment := func(previous domainloadjob.Slice, reason string) {
		if status, ok := s.placement.takeLast(previous); ok {
			segments = append(segments, domainloadjob.SegmentOf(previous, job.RuntimeJobID,
				s.executorLabel(previous.HostID), status, reason, now))
		}
	}
	shrinkFailed := false
	for _, step := range steps {
		slice, ok := bySlot[step.Slot]
		if !ok && step.Kind != domainloadjob.StepAdd {
			continue
		}
		previous := slice
		switch step.Kind {
		case domainloadjob.StepRestart, domainloadjob.StepPlace:
			kind := domainloadjob.EventRestarted
			if step.Kind == domainloadjob.StepPlace {
				kind = domainloadjob.EventMoved
				if slice.State == domainloadjob.SliceRunning {
					_, _ = s.stopWithin(ctx, silentStopTimeout, slice.HostID, slice.RuntimeID)
				}
			}
			slice, events = s.placeSlice(ctx, job, cfg, slice, step, kind, deadline, now, events)
			if slice.Epoch != previous.Epoch || slice.State == domainloadjob.SliceDone {
				closeSegment(previous, step.Reason)
			}
		case domainloadjob.StepComplete:
			closeSegment(slice, domainloadjob.EventCompleted)
			slice.State = domainloadjob.SliceDone
			slice.UpdatedAt = now
			events = append(events, sliceEvent(job, slice, domainloadjob.EventCompleted, step.From, -1, now, ""))
		case domainloadjob.StepRelease:
			stopped, stopErr := s.stopWithin(ctx, releaseTimeout(step.Reason), step.From, slice.RuntimeID)
			slice.State = domainloadjob.SliceStopping
			if stopErr == nil {
				s.placement.observe(slice, stopped)
			}
			if stopConfirmed(stopErr) {
				slice.State = domainloadjob.SlicePending
			}
			slice.UpdatedAt = now
			events = append(events, sliceEvent(job, slice, domainloadjob.EventReleased, step.From, -1, now, step.Reason))
		case domainloadjob.StepRebalance:
			s.placement.rebalanced(job.ID, now)
			stopped, stopErr := s.stopWithin(ctx, stopTimeout, step.From, slice.RuntimeID)
			if stopErr == nil {
				s.placement.observe(slice, stopped)
			}
			if !stopConfirmed(stopErr) {
				slice.State = domainloadjob.SliceStopping
				slice.UpdatedAt = now
				events = append(events, sliceEvent(job, slice, domainloadjob.EventReleased, step.From, -1, now, step.Reason))
				break
			}
			slice.State = domainloadjob.SlicePending
			slice, events = s.placeSlice(ctx, job, cfg, slice, step, domainloadjob.EventMoved, deadline, now, events)
			if slice.Epoch != previous.Epoch {
				closeSegment(previous, step.Reason)
			}
		case domainloadjob.StepResize:
			if step.Rate > slice.Rate && shrinkFailed {
				continue
			}
			resizeCtx, cancel := context.WithTimeout(ctx, resizeTimeout)
			_, err := s.runtime.ResizeOn(resizeCtx, slice.HostID, slice.RuntimeID, step.Rate, slice.Epoch)
			cancel()
			if err != nil {
				if step.Rate < slice.Rate {
					shrinkFailed = true
				}
				log.Printf("loadjob: %q slice %d did not change its rate on %s: %v", job.Name, slice.Slot,
					s.executorLabel(slice.HostID), err)
				continue
			}
			slice.Rate = step.Rate
			slice.UpdatedAt = now
			s.runtime.Adopt(slice.RuntimeID, domainloadjob.ScaleConfig(cfg, slice.Rate))
			events = append(events, sliceEvent(job, slice, domainloadjob.EventResized, slice.HostID, slice.HostID, now, step.Reason))
		case domainloadjob.StepAdd:
			if shrinkFailed {
				continue
			}
			s.placement.rebalanced(job.ID, now)
			slice = domainloadjob.Slice{
				JobID:     job.ID,
				Slot:      step.Slot,
				RuntimeID: domainloadjob.SliceRuntimeID(job.RuntimeJobID, step.Slot),
				HostID:    step.To,
				Rate:      step.Rate,
				State:     domainloadjob.SlicePending,
				UpdatedAt: now,
			}
			slice, events = s.placeSlice(ctx, job, cfg, slice, step, domainloadjob.EventPlaced, deadline, now, events)
		case domainloadjob.StepDrop:
			if slice.State == domainloadjob.SliceRunning {
				_, _ = s.stopWithin(ctx, silentStopTimeout, slice.HostID, slice.RuntimeID)
			}
			delete(bySlot, step.Slot)
			closeSegment(slice, step.Reason)
			events = append(events, sliceEvent(job, slice, domainloadjob.EventDropped, step.From, -1, now, step.Reason))
			continue
		}
		bySlot[slice.Slot] = slice
	}
	result := make([]domainloadjob.Slice, 0, len(bySlot))
	for _, slice := range bySlot {
		result = append(result, slice)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Slot < result[j].Slot })
	return s.repo.SaveSlices(ctx, job.ID, result, events, segments)
}

func (s *Service) placeSlice(ctx context.Context, job domainloadjob.Job, cfg executor.Config, slice domainloadjob.Slice,
	step domainloadjob.Step, kind string, deadline time.Time, now time.Time,
	events []domainloadjob.PlacementEvent) (domainloadjob.Slice, []domainloadjob.PlacementEvent) {
	sliceCfg := domainloadjob.ScaleConfig(cfg, slice.Rate)
	if !deadline.IsZero() {
		remaining := deadline.Sub(now).Round(time.Second)
		if remaining < time.Second {
			remaining = time.Second
		}
		sliceCfg.Duration = remaining.String()
	}
	if cfg.MaxEvents > 0 {
		left := slice.MaxEvents
		if status, ok := s.placement.last(slice); ok {
			left -= min(left, status.Generated)
		}
		if left == 0 {
			slice.State = domainloadjob.SliceDone
			slice.UpdatedAt = now
			return slice, append(events, sliceEvent(job, slice, domainloadjob.EventCompleted, slice.HostID, -1, now, step.Reason))
		}
		sliceCfg.MaxEvents = left
	}
	epoch := slice.Epoch + 1
	if err := s.startSlice(sliceCfg, slice.RuntimeID, step.To, epoch, 0); err != nil {
		s.placement.startFailed(step.To, now)
		log.Printf("loadjob: %q slice %d did not start on %s: %v", job.Name, slice.Slot, s.executorLabel(step.To), err)
		return slice, append(events, sliceEvent(job, slice, domainloadjob.EventStartFailed, -1, step.To, now, err.Error()))
	}
	from := slice.HostID
	slice.HostID = step.To
	slice.Epoch = epoch
	slice.MaxEvents = sliceCfg.MaxEvents
	slice.State = domainloadjob.SliceRunning
	slice.UpdatedAt = now
	s.placement.started(slice)
	reason := step.Reason
	log.Printf("loadjob: %q slice %d %s from %s to %s (%s)", job.Name, slice.Slot, kind,
		s.executorLabel(from), s.executorLabel(step.To), reason)
	return slice, append(events, sliceEvent(job, slice, kind, from, step.To, now, reason))
}

func (s *Service) startSlice(cfg executor.Config, runtimeID string, hostID int64, epoch int64, rampUp time.Duration) error {
	kind, id, name, rate, sources := domainloadjob.AdmissionRequest(cfg)
	return s.planner.WithAdmissionPlan(s.runtime.Statuses(), orchestrator.Request{
		Kind:    kind,
		ID:      id,
		Name:    name,
		Rate:    rate,
		Sources: sources,
	}, func(plan orchestrator.Request) error {
		_, err := s.runtime.Start(context.Background(), cfg, executor.StartOptions{
			RuntimeID:      runtimeID,
			RampUp:         rampUp,
			AdaptivePacing: plan.AdaptivePacing,
			ExecutorHostID: hostID,
			Epoch:          epoch,
		})
		return err
	})
}

const (
	silentStopTimeout = 3 * time.Second
	stopTimeout       = executor.StopDrainTimeout + 2*time.Second
	resizeTimeout     = 5 * time.Second
)

func releaseTimeout(reason string) time.Duration {
	if reason == domainloadjob.ReasonNodeUnhealthy {
		return silentStopTimeout
	}
	return stopTimeout
}

func (s *Service) stopWithin(ctx context.Context, timeout time.Duration, hostID int64, runtimeID string) (executor.Status, error) {
	stopCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.runtime.StopOn(stopCtx, hostID, runtimeID)
}

func stopConfirmed(err error) bool {
	return err == nil || errors.Is(err, executor.ErrAssignmentNotFound)
}

func sliceEvent(job domainloadjob.Job, slice domainloadjob.Slice, kind string, from int64, to int64,
	at time.Time, reason string) domainloadjob.PlacementEvent {
	slot := slice.Slot
	event := domainloadjob.PlacementEvent{
		JobID:        job.ID,
		RuntimeJobID: job.RuntimeJobID,
		At:           at,
		Kind:         kind,
		Slot:         &slot,
		Rate:         slice.Rate,
		Reason:       reason,
	}
	if from >= 0 {
		value := from
		event.FromHostID = &value
	}
	if to >= 0 {
		value := to
		event.ToHostID = &value
	}
	return event
}

func jobEvent(job domainloadjob.Job, kind string, at time.Time, reason string) domainloadjob.PlacementEvent {
	return domainloadjob.PlacementEvent{JobID: job.ID, RuntimeJobID: job.RuntimeJobID, At: at, Kind: kind, Reason: reason}
}

func (s *Service) finishJob(ctx context.Context, job domainloadjob.Job, slices []domainloadjob.Slice,
	statuses []executor.Status, kind string, now time.Time) error {
	final, _ := s.stopSlices(ctx, job, slices, statuses)
	s.persistRun(ctx, job, final)
	s.placement.forget(slices)
	if _, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateStopped, job.RuntimeJobID, now); err != nil {
		return err
	}
	log.Printf("loadjob: %q finished: %s", job.Name, kind)
	return s.repo.SaveSlices(ctx, job.ID, nil, []domainloadjob.PlacementEvent{jobEvent(job, kind, now, "")}, nil)
}

func (s *Service) stopSlices(ctx context.Context, job domainloadjob.Job, slices []domainloadjob.Slice,
	statuses []executor.Status) (executor.Status, error) {
	collected := make([]executor.Status, 0, len(slices))
	var firstErr error
	for _, slice := range slices {
		if slice.State == domainloadjob.SliceDone {
			continue
		}
		observed, found := findStatus(statuses, slice.RuntimeID, slice.HostID)
		if found && !observed.Running {
			collected = append(collected, observed)
			continue
		}
		status, err := s.stopWithin(ctx, stopTimeout, slice.HostID, slice.RuntimeID)
		if err != nil {
			if found {
				collected = append(collected, observed)
			}
			if firstErr == nil && found {
				firstErr = fmt.Errorf("%s: %w", s.executorLabel(slice.HostID), err)
			}
			continue
		}
		collected = append(collected, status)
	}
	merged := domainloadjob.MergeStatuses(collected)
	merged.ID = job.RuntimeJobID
	merged.Running = false
	return merged, firstErr
}

func (s *Service) adoptLegacy(ctx context.Context, job domainloadjob.Job, statuses []executor.Status, now time.Time,
	claimedIDs map[string]struct{}) (string, error) {
	live := make([]executor.Status, 0)
	for _, status := range statuses {
		if status.Running && domainloadjob.OwnsRuntimeID(job.RuntimeJobID, status.ID) {
			live = append(live, status)
		}
	}
	if len(live) == 0 {
		if !s.executorReachable(job) {
			return "unreachable", nil
		}
		if _, err := s.repo.SetState(ctx, job.ID, domainloadjob.StateStopped, "", now); err != nil {
			return "", err
		}
		return "closed", nil
	}
	sortSlices(live)
	cfg, cfgErr := job.Configuration()
	slices := make([]domainloadjob.Slice, 0, len(live))
	for slot, status := range live {
		claimedIDs[status.ID] = struct{}{}
		slice := domainloadjob.Slice{
			JobID:     job.ID,
			Slot:      slot,
			RuntimeID: status.ID,
			HostID:    status.ExecutorHostID,
			Rate:      status.PlannedRate,
			Epoch:     status.Epoch,
			State:     domainloadjob.SliceRunning,
			UpdatedAt: now,
		}
		s.placement.started(slice)
		if cfgErr == nil {
			s.runtime.Adopt(status.ID, domainloadjob.ScaleConfig(cfg, status.PlannedRate))
		}
		slices = append(slices, slice)
	}
	if err := s.repo.SaveSlices(ctx, job.ID, slices, nil, nil); err != nil {
		return "", err
	}
	return "adopted", nil
}

func (s *Service) stopOrphans(ctx context.Context, statuses []executor.Status, nodes []domainloadjob.NodeView,
	claimed map[string]struct{}, claimedIDs map[string]struct{}, now time.Time) int {
	healthy := map[int64]bool{}
	for _, node := range nodes {
		healthy[node.HostID] = node.Healthy
	}
	stopped := 0
	for _, status := range statuses {
		if !status.Running || !healthy[status.ExecutorHostID] {
			continue
		}
		if _, ok := claimed[statusKey(status.ID, status.ExecutorHostID)]; ok {
			continue
		}
		if _, ok := claimedIDs[status.ID]; ok {
			continue
		}
		if !status.StartedAt.IsZero() && now.Sub(status.StartedAt) < orphanGrace {
			continue
		}
		if _, err := s.stopWithin(ctx, stopTimeout, status.ExecutorHostID, status.ID); err != nil {
			log.Printf("loadjob: stop orphan assignment %s on %s: %v", status.ID, s.executorLabel(status.ExecutorHostID), err)
			continue
		}
		log.Printf("loadjob: stopped orphan assignment %s on %s, no running job claims it",
			status.ID, s.executorLabel(status.ExecutorHostID))
		stopped++
	}
	return stopped
}
