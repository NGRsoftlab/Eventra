package loadjob

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

func jobConfigLasting(t *testing.T, name string, duration string) json.RawMessage {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(jobConfig(t, name), &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	cfg["duration"] = duration
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	return raw
}

func startedJob(t *testing.T, service *Service, job domainloadjob.Job) domainloadjob.Job {
	t.Helper()
	ctx := context.Background()
	if len(job.Config) == 0 {
		job.Config = jobConfigLasting(t, job.Name, "forever")
	}
	created, err := service.Create(ctx, job)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	stored, err := service.repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	return stored
}

func reconcileAt(t *testing.T, service *Service, at time.Time) {
	t.Helper()
	if err := service.reconcileAt(context.Background(), at); err != nil {
		t.Fatalf("reconcile at %s: %v", at.Format(time.RFC3339), err)
	}
}

func sliceOnHost(repo *memoryRepo, jobID int64, slot int) domainloadjob.Slice {
	for _, slice := range repo.slices[jobID] {
		if slice.Slot == slot {
			return slice
		}
	}
	return domainloadjob.Slice{}
}

func lastEvent(repo *memoryRepo, jobID int64) string {
	kinds := repo.eventKinds(jobID)
	if len(kinds) == 0 {
		return ""
	}
	return kinds[len(kinds)-1]
}

func TestViewsOnlyReadTheState(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "quiet"})
	runtime.statuses = map[string]executor.Status{}

	if _, err := service.Views(context.Background()); err != nil {
		t.Fatalf("views: %v", err)
	}
	stored, _ := repo.ByID(context.Background(), job.ID)
	if stored.State != domainloadjob.StateRunning || len(repo.slices[job.ID]) != 1 {
		t.Fatalf("job = %+v slices = %+v: reading the list must not change the desired state", stored, repo.slices[job.ID])
	}
}

func TestConsoleBackAfterTheLeaseStopsTheJobAndRecordsIt(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "abandoned"})
	id := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)
	status := runtime.statuses[id]
	status.Running = false
	status.StopReason = executor.StopReasonLeaseExpired
	status.Sent = 42
	runtime.statuses[id] = status

	console := restartedConsole(repo, runtime)
	reconcileAt(t, console, time.Now().UTC())

	stored, _ := repo.ByID(context.Background(), job.ID)
	if stored.State != domainloadjob.StateStopped {
		t.Fatalf("state = %q, a job whose load died with the console must not come back on its own", stored.State)
	}
	if len(runtime.started) != 1 {
		t.Fatalf("started = %v, want no automatic restart", runtime.started)
	}
	if lastEvent(repo, job.ID) != domainloadjob.EventConsoleLoss {
		t.Fatalf("events = %v, want %s", repo.eventKinds(job.ID), domainloadjob.EventConsoleLoss)
	}
	if len(repo.runs) != 1 || repo.runs[0].Sent != 42 {
		t.Fatalf("runs = %+v, want the final counters of the run kept", repo.runs)
	}
	if len(repo.slices[job.ID]) != 0 {
		t.Fatalf("slices = %+v, want them released", repo.slices[job.ID])
	}
}

func TestConsoleRestartShorterThanTheLeaseKeepsTheJob(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "survivor"})

	console := restartedConsole(repo, runtime)
	reconcileAt(t, console, time.Now().UTC())

	stored, _ := repo.ByID(context.Background(), job.ID)
	if stored.State != domainloadjob.StateRunning {
		t.Fatalf("state = %q, want running", stored.State)
	}
	if _, ok := runtime.adopted[domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)]; !ok {
		t.Fatal("the new console must hand the slice config back to the runtime")
	}
	if len(runtime.started) != 1 || len(runtime.stopped) != 0 {
		t.Fatalf("started = %v stopped = %v, want the slice left alone", runtime.started, runtime.stopped)
	}
}

func TestACompletedSliceFinishesTheJob(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "done", ExecutorMode: domainloadjob.ExecutorModeAll})
	id := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)
	status := runtime.statuses[id]
	status.Running = false
	status.StopReason = executor.StopReasonCompleted
	runtime.statuses[id] = status

	reconcileAt(t, service, time.Now().UTC())

	stored, _ := repo.ByID(context.Background(), job.ID)
	if stored.State != domainloadjob.StateStopped || lastEvent(repo, job.ID) != domainloadjob.EventCompleted {
		t.Fatalf("state = %q events = %v, want the run closed as completed", stored.State, repo.eventKinds(job.ID))
	}
	if len(repo.runs) != 1 {
		t.Fatalf("runs = %d, want one", len(repo.runs))
	}
}

func TestASliceRestartedAfterANodeRestartKeepsTheJobDeadline(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "timed", Config: jobConfigLasting(t, "timed", "10m")})
	id := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)
	delete(runtime.statuses, id)

	reconcileAt(t, service, job.StartedAt.Add(2*time.Minute))

	restarted, ok := runtime.statuses[id]
	if !ok {
		t.Fatalf("statuses = %+v, want the lost slice started again", runtime.statuses)
	}
	if restarted.Config.Duration != "8m0s" {
		t.Fatalf("duration = %q, want the 8 minutes left of the job", restarted.Config.Duration)
	}
	if runtime.startOpts.Epoch != 2 || runtime.startOpts.RampUp != 0 {
		t.Fatalf("start options = %+v, want a new epoch and no ramp-up", runtime.startOpts)
	}
	if slice := sliceOnHost(repo, job.ID, 0); slice.Epoch != 2 || lastEvent(repo, job.ID) != domainloadjob.EventRestarted {
		t.Fatalf("slice = %+v events = %v", slice, repo.eventKinds(job.ID))
	}
}

func TestASpreadSliceMovesOffASilentNodeOnlyAfterTheFence(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	job := startedJob(t, service, domainloadjob.Job{Name: "spread", ExecutorMode: domainloadjob.ExecutorModeAll})
	movedID := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 2)
	if sliceOnHost(repo, job.ID, 2).HostID != 5 {
		t.Fatalf("slices = %+v, want slot 2 on gen-5", repo.slices[job.ID])
	}

	runtime.down[5] = true
	start := time.Now().UTC()
	reconcileAt(t, service, start)
	reconcileAt(t, service, start.Add(domainloadjob.ReleaseGrace-time.Second))
	if slice := sliceOnHost(repo, job.ID, 2); slice.State != domainloadjob.SliceRunning {
		t.Fatalf("slice = %+v, a short silence must not release it", slice)
	}

	released := start.Add(domainloadjob.ReleaseGrace)
	fence := 45 * time.Second
	runtime.fenced[5] = released.Add(fence)
	reconcileAt(t, service, released)
	if slice := sliceOnHost(repo, job.ID, 2); slice.State != domainloadjob.SliceStopping {
		t.Fatalf("slice = %+v, want it released and waiting for the fence", slice)
	}
	reconcileAt(t, service, released.Add(fence-time.Second))
	if slice := sliceOnHost(repo, job.ID, 2); slice.State != domainloadjob.SliceStopping {
		t.Fatalf("slice = %+v, the old node may still be sending before the fence", slice)
	}

	reconcileAt(t, service, released.Add(fence))
	if kinds := strings.Join(repo.eventKinds(job.ID), ","); len(repo.slices[job.ID]) != 2 || !strings.Contains(kinds, "dropped,resized,resized") {
		t.Fatalf("slices = %+v events = %v, want the fenced slice dropped rather than doubled up on a node",
			repo.slices[job.ID], repo.eventKinds(job.ID))
	}
	delete(runtime.statuses, movedID)

	reconcileAt(t, service, released.Add(fence+5*time.Second))
	liveTotal := func() float64 {
		total := 0.0
		for _, status := range runtime.statuses {
			if status.Running && !runtime.down[status.ExecutorHostID] {
				total += status.PlannedRate
			}
		}
		return total
	}
	if total := liveTotal(); math.Abs(total-100) > 1e-6 {
		t.Fatalf("live rate = %g, the two slices left must take over the lost rate without a restart", total)
	}
	if len(runtime.started) != 3 {
		t.Fatalf("started = %v, a resize must not restart anything", runtime.started)
	}

	runtime.down[5] = false
	back := released.Add(fence + 10*time.Second)
	reconcileAt(t, service, back)
	reconcileAt(t, service, back.Add(domainloadjob.RebalanceEvery-time.Second))
	if len(repo.slices[job.ID]) != 2 {
		t.Fatal("a node that just came back must prove itself before load moves to it")
	}
	reconcileAt(t, service, back.Add(domainloadjob.RebalanceEvery))
	hosts := map[int64]int{}
	for _, slice := range repo.slices[job.ID] {
		hosts[slice.HostID]++
	}
	if hosts[0] != 1 || hosts[2] != 1 || hosts[5] != 1 {
		t.Fatalf("slices per host = %v, want the returning node to get a slice of its own", hosts)
	}
	if total := liveTotal(); math.Abs(total-100) > 1e-6 {
		t.Fatalf("live rate = %g after the growth, want the job rate kept", total)
	}
}

func TestAPinnedJobWaitsForItsNode(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[3] = "gen-3"
	job := startedJob(t, service, domainloadjob.Job{Name: "pinned", ExecutorHostID: 3})
	runtime.down[3] = true

	start := time.Now().UTC()
	reconcileAt(t, service, start)
	reconcileAt(t, service, start.Add(time.Hour))

	slice := sliceOnHost(repo, job.ID, 0)
	if slice.HostID != 3 || slice.State != domainloadjob.SliceRunning || len(runtime.started) != 1 {
		t.Fatalf("slice = %+v started = %v, a pinned job never leaves its node", slice, runtime.started)
	}
}

func TestANodeThatKeepsRefusingIsQuarantinedAndItsSliceMoves(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	job := startedJob(t, service, domainloadjob.Job{Name: "flaky", ExecutorMode: domainloadjob.ExecutorModeAll})
	lost := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 1)
	delete(runtime.statuses, lost)
	runtime.startErr = map[int64]error{2: errors.New("no space left on device")}

	start := time.Now().UTC()
	for attempt := 0; attempt < domainloadjob.QuarantineAfter; attempt++ {
		reconcileAt(t, service, start.Add(time.Duration(attempt)*5*time.Second))
	}
	reconcileAt(t, service, start.Add(15*time.Second))
	if slice := sliceOnHost(repo, job.ID, 1); slice.State != domainloadjob.SlicePending {
		t.Fatalf("slice = %+v, want it taken off the quarantined node", slice)
	}
	reconcileAt(t, service, start.Add(20*time.Second))
	reconcileAt(t, service, start.Add(25*time.Second))
	slices := repo.slices[job.ID]
	if len(slices) != 1 || slices[0].HostID != 0 || math.Abs(slices[0].Rate-100) > 1e-6 {
		t.Fatalf("slices = %+v, want the healthy node to carry the whole rate", slices)
	}
	failed := 0
	for _, kind := range repo.eventKinds(job.ID) {
		if kind == domainloadjob.EventStartFailed {
			failed++
		}
	}
	if failed != domainloadjob.QuarantineAfter {
		t.Fatalf("events = %v, want every refused start in the journal", repo.eventKinds(job.ID))
	}
}

func TestARunStartedBeforeTheUpgradeIsAdoptedIntoSlices(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	saved := saveJob(t, service, "legacy")
	markRunning(t, repo, saved.ID, "legacy-run-1")
	runtime.statuses["legacy-run-1-x2"] = executor.Status{
		ID: "legacy-run-1-x2", Running: true, PlannedRate: 40, ExecutorHostID: 2, StartedAt: time.Now().UTC().Add(-time.Hour),
	}
	runtime.statuses["legacy-run-1-x0"] = executor.Status{
		ID: "legacy-run-1-x0", Running: true, PlannedRate: 60, StartedAt: time.Now().UTC().Add(-time.Hour),
	}

	reconcileAt(t, service, time.Now().UTC())

	slices := repo.slices[saved.ID]
	if len(slices) != 2 || slices[0].RuntimeID != "legacy-run-1-x0" || slices[1].RuntimeID != "legacy-run-1-x2" || slices[1].HostID != 2 {
		t.Fatalf("slices = %+v, want the running assignments recorded as they are", slices)
	}
	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, adopted assignments are not orphans", runtime.stopped)
	}
	if cfg := runtime.adopted["legacy-run-1-x2"]; math.Abs(executor.PlannedRate(cfg)-40) > 1e-9 {
		t.Fatalf("adopted rate = %g, want the slice's own 40 EPS", executor.PlannedRate(cfg))
	}
}

func TestStopRecordsTheStopAndReleasesSlices(t *testing.T) {
	service, repo, _ := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "stop-me"})
	if _, err := service.Stop(context.Background(), job.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(repo.slices[job.ID]) != 0 || lastEvent(repo, job.ID) != domainloadjob.EventStopped {
		t.Fatalf("slices = %+v events = %v", repo.slices[job.ID], repo.eventKinds(job.ID))
	}
	kinds := repo.eventKinds(job.ID)
	if kinds[0] != domainloadjob.EventPlaced {
		t.Fatalf("events = %v, want the placement recorded on start", kinds)
	}
}

func TestShutdownStopsEveryJobAndRecordsWhy(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	job := startedJob(t, service, domainloadjob.Job{Name: "until-upgrade"})

	service.StopGenerators(context.Background())

	stored, _ := repo.ByID(context.Background(), job.ID)
	if runtime.stopAll != 1 || stored.State != domainloadjob.StateStopped {
		t.Fatalf("stop all = %d state = %q, want every generator stopped and the job marked stopped", runtime.stopAll, stored.State)
	}
	if len(repo.runs) != 1 || len(repo.slices[job.ID]) != 0 {
		t.Fatalf("runs = %d slices = %+v, want the run recorded and the slices released", len(repo.runs), repo.slices[job.ID])
	}
	last := repo.events[len(repo.events)-1]
	if last.Kind != domainloadjob.EventStopped || last.Reason != ReasonShutdown {
		t.Fatalf("last event = %+v, want a stop for shutdown, not a console loss after the restart", last)
	}

	reconcileAt(t, restartedConsole(repo, runtime), time.Now().UTC())
	if kinds := repo.eventKinds(job.ID); kinds[len(kinds)-1] != domainloadjob.EventStopped {
		t.Fatalf("events = %v, the next console must find nothing to close", kinds)
	}
}

func TestAFailedShrinkStopsTheGrowthBeforeItOvershoots(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[7] = "gen-7"
	runtime.down[7] = true
	job := startedJob(t, service, domainloadjob.Job{Name: "grow", ExecutorMode: domainloadjob.ExecutorModeAll})
	runtime.down[7] = false
	runtime.resizeErr = map[int64]error{2: errors.New("timeout")}

	start := time.Now().UTC()
	reconcileAt(t, service, start)
	reconcileAt(t, service, start.Add(domainloadjob.RebalanceEvery))

	if len(repo.slices[job.ID]) != 2 {
		t.Fatalf("slices = %+v, no slice may be added while a running one still holds its old rate", repo.slices[job.ID])
	}
	total := 0.0
	for _, status := range runtime.statuses {
		total += status.PlannedRate
	}
	if total > 100+1e-6 {
		t.Fatalf("total rate = %g, a half-done growth must never exceed the plan", total)
	}
}

func TestCountersOfALostSliceStayInTheRun(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	job := startedJob(t, service, domainloadjob.Job{Name: "counted", ExecutorMode: domainloadjob.ExecutorModeAll})
	lostID := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 1)
	keptID := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)
	for id, sent := range map[string]uint64{lostID: 40, keptID: 7} {
		status := runtime.statuses[id]
		status.Sent, status.Generated = sent, sent
		runtime.statuses[id] = status
	}

	start := time.Now().UTC()
	reconcileAt(t, service, start)
	runtime.down[2] = true
	reconcileAt(t, service, start.Add(time.Second))
	reconcileAt(t, service, start.Add(time.Second+domainloadjob.ReleaseGrace))
	reconcileAt(t, service, start.Add(2*time.Second+domainloadjob.ReleaseGrace))
	if len(repo.slices[job.ID]) != 1 || len(repo.segments) != 1 || repo.segments[0].Sent != 40 {
		t.Fatalf("slices = %+v segments = %+v, want the lost slice dropped and its 40 events kept",
			repo.slices[job.ID], repo.segments)
	}
	delete(runtime.statuses, lostID)

	views, err := service.Views(context.Background())
	if err != nil {
		t.Fatalf("views: %v", err)
	}
	if views[0].Sent != 47 {
		t.Fatalf("view sent = %d, want the 7 live events plus the 40 of the dropped slice", views[0].Sent)
	}

	if _, err := service.Stop(context.Background(), job.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	run := repo.runs[len(repo.runs)-1]
	if run.Sent != 47 || strings.Join(run.Hosts, ",") != "gen-2,"+domainloadjob.BuiltinExecutorName {
		t.Fatalf("run = %+v, want every event and both hosts in the history", run)
	}
}

func TestADrainedNodeHandsItsLoadToTheOthersAndGetsNoNewSlices(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	ctx := context.Background()
	job := startedJob(t, service, domainloadjob.Job{Name: "drained", ExecutorMode: domainloadjob.ExecutorModeAll})

	if err := service.SetNodeDraining(ctx, 2, true); err != nil {
		t.Fatalf("drain: %v", err)
	}
	start := time.Now().UTC()
	for step := 0; step < 4; step++ {
		reconcileAt(t, service, start.Add(time.Duration(step)*time.Second))
	}
	for _, slice := range repo.slices[job.ID] {
		if slice.HostID == 2 {
			t.Fatalf("slices = %+v, nothing may stay on a drained node", repo.slices[job.ID])
		}
	}
	total := 0.0
	for _, slice := range repo.slices[job.ID] {
		total += slice.Rate
	}
	if math.Abs(total-100) > 1e-6 || len(repo.slices[job.ID]) != 2 {
		t.Fatalf("slices = %+v, want the job rate on the two nodes left", repo.slices[job.ID])
	}

	pinned := spreadJob(t, "pinned-to-drained")
	pinned.ExecutorMode = domainloadjob.ExecutorModeSingle
	pinned.ExecutorHostID = 2
	created, err := service.Create(ctx, pinned)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); !errors.Is(err, domainloadjob.ErrExecutorUnavailable) {
		t.Fatalf("start on a drained node = %v, want executor_unavailable", err)
	}

	if err := service.SetNodeDraining(ctx, 2, false); err != nil {
		t.Fatalf("undrain: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start after the node is back: %v", err)
	}
}

func TestASilentNodeDoesNotHoldTheReconcilerForTheRequestTimeout(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	job := startedJob(t, service, domainloadjob.Job{Name: "silent", ExecutorMode: domainloadjob.ExecutorModeAll})
	runtime.down[2] = true
	runtime.hang = map[int64]bool{2: true}
	runtime.fenced[2] = time.Now().UTC().Add(time.Hour)

	start := time.Now().UTC()
	reconcileAt(t, service, start)
	began := time.Now()
	reconcileAt(t, service, start.Add(domainloadjob.ReleaseGrace))
	if took := time.Since(began); took > silentStopTimeout+time.Second {
		t.Fatalf("reconcile took %s, a stop on a silent node must give up after %s", took, silentStopTimeout)
	}
	if slice := sliceOnHost(repo, job.ID, 1); slice.State != domainloadjob.SliceStopping {
		t.Fatalf("slice = %+v, want it released and waiting for the fence", slice)
	}
}

func TestPlacementAlertsNameTheGeneratorsThatNeedAnAdmin(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	runtime.names[7] = "gen-7"
	ctx := context.Background()

	if alerts := service.PlacementAlerts(ctx); alerts.Total != 4 || alerts.Usable != 4 || len(alerts.Alerts) != 0 {
		t.Fatalf("alerts = %+v, want four usable generators and no alerts", alerts)
	}

	runtime.down[2] = true
	runtime.down[7] = true
	if err := service.SetNodeDraining(ctx, 7, true); err != nil {
		t.Fatalf("drain: %v", err)
	}
	now := time.Now().UTC()
	for range domainloadjob.QuarantineAfter {
		service.placement.startFailed(5, now)
	}
	alerts := service.PlacementAlerts(ctx)
	want := []domainloadjob.PlacementAlert{
		{HostID: 2, Name: "gen-2", Reason: domainloadjob.AlertOffline},
		{HostID: 5, Name: "gen-5", Reason: domainloadjob.AlertQuarantined},
	}
	if alerts.Total != 4 || alerts.Usable != 1 || !reflect.DeepEqual(alerts.Alerts, want) {
		t.Fatalf("alerts = %+v, want gen-2 offline, gen-5 quarantined and the drained gen-7 left out", alerts)
	}

	runtime.unreachable = true
	if alerts := service.PlacementAlerts(ctx); alerts.Usable != 0 || len(alerts.Alerts) != 3 {
		t.Fatalf("alerts = %+v, want no usable generator left", alerts)
	}
}

func jobConfigLimited(t *testing.T, name string, events uint64) json.RawMessage {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(jobConfigLasting(t, name, "forever"), &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	cfg["max_events"] = events
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	return raw
}

func finishSlice(runtime *fakeRuntime, id string, generated uint64) {
	status := runtime.statuses[id]
	status.Running = false
	status.StopReason = executor.StopReasonCompleted
	status.Generated, status.Sent = generated, generated
	runtime.statuses[id] = status
}

func TestACountedJobSendsExactlyItsEventsAcrossARestart(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	job := startedJob(t, service, domainloadjob.Job{Name: "counted", ExecutorMode: domainloadjob.ExecutorModeAll,
		Config: jobConfigLimited(t, "counted", 1000)})
	first := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 0)
	second := domainloadjob.SliceRuntimeID(job.RuntimeJobID, 1)
	if runtime.statuses[first].Config.MaxEvents != 500 || runtime.statuses[second].Config.MaxEvents != 500 {
		t.Fatalf("quotas = %d/%d, want the 1000 events split evenly",
			runtime.statuses[first].Config.MaxEvents, runtime.statuses[second].Config.MaxEvents)
	}

	start := time.Now().UTC()
	status := runtime.statuses[first]
	status.Generated, status.Sent = 120, 120
	runtime.statuses[first] = status
	reconcileAt(t, service, start)
	delete(runtime.statuses, first)
	reconcileAt(t, service, start.Add(time.Second))
	if quota := runtime.statuses[first].Config.MaxEvents; quota != 380 {
		t.Fatalf("restarted quota = %d, want the 380 events the lost epoch did not generate", quota)
	}

	finishSlice(runtime, second, 500)
	reconcileAt(t, service, start.Add(2*time.Second))
	if stored, _ := repo.ByID(context.Background(), job.ID); stored.State != domainloadjob.StateRunning {
		t.Fatalf("state = %q, the job runs until every slice spent its events", stored.State)
	}
	if slice := sliceOnHost(repo, job.ID, 1); slice.State != domainloadjob.SliceDone {
		t.Fatalf("slice = %+v, want the finished slice kept as done", slice)
	}
	views, err := service.Views(context.Background())
	if err != nil {
		t.Fatalf("views: %v", err)
	}
	if views[0].Sent != 620 {
		t.Fatalf("view sent = %d, want 120 + 500 closed events counted once", views[0].Sent)
	}

	finishSlice(runtime, first, 380)
	reconcileAt(t, service, start.Add(3*time.Second))
	stored, _ := repo.ByID(context.Background(), job.ID)
	if stored.State != domainloadjob.StateStopped || lastEvent(repo, job.ID) != domainloadjob.EventCompleted {
		t.Fatalf("state = %q events = %v, want the run completed", stored.State, repo.eventKinds(job.ID))
	}
	if run := repo.runs[len(repo.runs)-1]; run.Generated != 1000 || run.Sent != 1000 {
		t.Fatalf("run = %+v, want exactly 1000 events in the history", run)
	}
}
