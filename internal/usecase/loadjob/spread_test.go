package loadjob

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"testing"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

func spreadJob(t *testing.T, name string) domainloadjob.Job {
	t.Helper()
	return domainloadjob.Job{
		Name:         name,
		Config:       jobConfig(t, name),
		ExecutorMode: domainloadjob.ExecutorModeAll,
	}
}

func startedRates(runtime *fakeRuntime) map[int64]float64 {
	rates := map[int64]float64{}
	for _, status := range runtime.Statuses() {
		rates[status.ExecutorHostID] = status.PlannedRate
	}
	return rates
}

func TestStartSpreadsTheRateAcrossEveryAvailableHost(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	view, err := service.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	rates := startedRates(runtime)
	if len(rates) != 3 {
		t.Fatalf("the job must run on the built-in generator and both executors, got %+v", rates)
	}
	total := 0.0
	for host, rate := range rates {
		if rate == 0 {
			t.Fatalf("host %d got no rate: %+v", host, rates)
		}
		total += rate
	}
	if math.Abs(total-100) > 1e-9 {
		t.Fatalf("the shards must add up to the configured 100 EPS, got %g (%+v)", total, rates)
	}

	stored, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.State != domainloadjob.StateRunning {
		t.Fatalf("stored job = %+v", stored)
	}
	for _, status := range runtime.Statuses() {
		if !domainloadjob.OwnsRuntimeID(stored.RuntimeJobID, status.ID) {
			t.Fatalf("assignment %q does not belong to the job runtime id %q", status.ID, stored.RuntimeJobID)
		}
	}
	if view.PlannedRate != 100 {
		t.Fatalf("the view must report the total planned rate, got %g", view.PlannedRate)
	}
	if !view.Running {
		t.Fatalf("the view must report the job as running: %+v", view)
	}
	hosts := append([]string(nil), view.ExecutorHosts...)
	sort.Strings(hosts)
	if strings.Join(hosts, ",") != "gen-2,gen-5,"+domainloadjob.BuiltinExecutorName {
		t.Fatalf("executor hosts = %+v", view.ExecutorHosts)
	}
}

func TestStartSkipsHostsThatAreDown(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	runtime.down[5] = true
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}

	rates := startedRates(runtime)
	if len(rates) != 2 {
		t.Fatalf("an unreachable host must be skipped, got %+v", rates)
	}
	if _, ok := rates[5]; ok {
		t.Fatalf("host 5 is down and must not receive load: %+v", rates)
	}
	if rates[0]+rates[2] != 100 {
		t.Fatalf("the live hosts must carry the whole rate, got %+v", rates)
	}
}

func TestStartKeepsGoingWhenOneHostRefuses(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.startErr = map[int64]error{2: errors.New("connection refused")}
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("a refusing host must not fail the whole start: %v", err)
	}
	rates := startedRates(runtime)
	if len(rates) != 1 || rates[0] != 100 {
		t.Fatalf("the share of a refusing host must move to the hosts left, got %+v", rates)
	}
}

func TestStartFailsWhenEveryHostRefuses(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.startErr = map[int64]error{0: errors.New("connection refused")}
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err == nil {
		t.Fatalf("start must fail when no host accepted the job")
	}
}

func TestStartFailsWhenNoHostIsAvailable(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.unreachable = true
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = service.Start(ctx, created.ID)
	if !errors.Is(err, domainloadjob.ErrNoExecutorAvailable) {
		t.Fatalf("start error = %v, want %v", err, domainloadjob.ErrNoExecutorAvailable)
	}
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("error kind = %q", domain.KindOf(err))
	}
}

func TestStopTakesDownEveryShard(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := service.Stop(ctx, created.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(runtime.Statuses()) != 0 {
		t.Fatalf("every shard must be stopped, left running: %+v", runtime.Statuses())
	}
	stored, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.State != domainloadjob.StateStopped {
		t.Fatalf("stored job = %+v", stored)
	}
	runs, err := repo.ListRuns(ctx, created.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("a spread job must persist one merged run, got %d", len(runs))
	}
	if runs[0].RuntimeJobID != stored.RuntimeJobID {
		t.Fatalf("run runtime id = %q, want %q", runs[0].RuntimeJobID, stored.RuntimeJobID)
	}
	if math.Abs(runs[0].PlannedRate-100) > 1e-9 {
		t.Fatalf("the merged run must carry the total planned rate, got %g", runs[0].PlannedRate)
	}
}

func TestReconcileAdoptsEveryShard(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := restartedConsole(repo, runtime).ReconcileRuntimeState(ctx); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	stored, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.State != domainloadjob.StateRunning {
		t.Fatalf("a spread job with live shards must stay running, got %q", stored.State)
	}
	if len(runtime.adopted) != 2 {
		t.Fatalf("every shard must be adopted, got %+v", runtime.adopted)
	}
	if len(runtime.Statuses()) != 2 {
		t.Fatalf("the orphan sweeper must not touch the shards, left: %+v", runtime.Statuses())
	}
	total := 0.0
	for _, cfg := range runtime.adopted {
		total += executor.PlannedRate(cfg)
	}
	if math.Abs(total-100) > 1e-9 {
		t.Fatalf("adopted shard configs must add up to the total rate, got %g", total)
	}
}

func TestEveryStartGoesThroughSlices(t *testing.T) {
	ctx := context.Background()
	for name, job := range map[string]domainloadjob.Job{
		"single": {Name: "single", ExecutorMode: domainloadjob.ExecutorModeSingle},
		"spread": {Name: "spread", ExecutorMode: domainloadjob.ExecutorModeAll},
	} {
		t.Run(name, func(t *testing.T) {
			service, repo, runtime := newService(t, fakeCatalog{})
			job.Config = jobConfig(t, job.Name)
			created, err := service.Create(ctx, job)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if _, err := service.Start(ctx, created.ID); err != nil {
				t.Fatalf("start: %v", err)
			}
			stored, _ := repo.ByID(ctx, created.ID)
			if len(runtime.started) != 1 || runtime.started[0] != domainloadjob.SliceRuntimeID(stored.RuntimeJobID, 0) {
				t.Fatalf("started = %v, want exactly %s: without external nodes the job is one slice", runtime.started,
					domainloadjob.SliceRuntimeID(stored.RuntimeJobID, 0))
			}
			if runtime.startOpts.ExecutorHostID != 0 {
				t.Fatalf("slice went to node %d, want the built-in node", runtime.startOpts.ExecutorHostID)
			}
		})
	}
}

func TestSpreadOverThreeNodesStartsThreeSlicesThatAddUp(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[7] = "gen-7"
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	stored, _ := repo.ByID(ctx, created.ID)
	slots := map[string]int64{}
	total := 0.0
	for _, status := range runtime.Statuses() {
		slots[status.ID] = status.ExecutorHostID
		total += status.PlannedRate
	}
	for slot, host := range []int64{0, 2, 7} {
		if got, ok := slots[domainloadjob.SliceRuntimeID(stored.RuntimeJobID, slot)]; !ok || got != host {
			t.Fatalf("slices = %v, want slot %d on node %d", slots, slot, host)
		}
	}
	if math.Abs(total-100) > 1e-9 {
		t.Fatalf("slices add up to %g, want 100", total)
	}
}

func TestARefusalAfterAStartedSliceReplansUnderAFreshRuntimeID(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	runtime.startErr = map[int64]error{5: errors.New("connection refused")}
	ctx := context.Background()

	created, err := service.Create(ctx, spreadJob(t, "spread"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	stored, _ := repo.ByID(ctx, created.ID)
	rates := map[int64]float64{}
	for _, status := range runtime.Statuses() {
		if !domainloadjob.OwnsRuntimeID(stored.RuntimeJobID, status.ID) {
			t.Fatalf("slice %s of an abandoned plan is still running", status.ID)
		}
		rates[status.ExecutorHostID] += status.PlannedRate
	}
	if len(rates) != 2 || math.Abs(rates[0]+rates[2]-100) > 1e-9 {
		t.Fatalf("rates = %+v, want the whole rate on the two nodes that accepted", rates)
	}
	if len(runtime.stopped) == 0 {
		t.Fatal("slices of the abandoned plan must be stopped before replanning")
	}
}

func TestPinnedJobOnADownNodeIsRefused(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[3] = "gen-3"
	runtime.down[3] = true
	ctx := context.Background()

	job := spreadJob(t, "pinned")
	job.ExecutorMode = domainloadjob.ExecutorModeSingle
	job.ExecutorHostID = 3
	created, err := service.Create(ctx, job)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); !errors.Is(err, domainloadjob.ErrExecutorUnavailable) {
		t.Fatalf("start error = %v, want executor_unavailable", err)
	}
	if len(runtime.started) != 0 {
		t.Fatalf("started = %v, a pinned job must not fall back to another node", runtime.started)
	}
}

func TestExternalModeLeavesTheBuiltInNodeOut(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	ctx := context.Background()

	job := spreadJob(t, "external")
	job.ExecutorMode = domainloadjob.ExecutorModeExternal
	created, err := service.Create(ctx, job)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	view, err := service.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	rates := startedRates(runtime)
	if _, builtin := rates[0]; builtin || len(rates) != 2 || math.Abs(rates[2]+rates[5]-100) > 1e-9 {
		t.Fatalf("rates = %+v, want the whole rate on the external hosts only", rates)
	}
	if strings.Join(view.ExecutorHosts, ",") != "gen-2,gen-5" {
		t.Fatalf("executor hosts = %v", view.ExecutorHosts)
	}
}

func TestSetModeRunsOnlyOnThePickedHosts(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.names[2] = "gen-2"
	runtime.names[5] = "gen-5"
	ctx := context.Background()

	job := spreadJob(t, "picked")
	job.ExecutorMode = domainloadjob.ExecutorModeSet
	job.ExecutorHostIDs = []int64{0, 5}
	created, err := service.Create(ctx, job)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	rates := startedRates(runtime)
	if _, skipped := rates[2]; skipped || len(rates) != 2 || math.Abs(rates[0]+rates[5]-100) > 1e-9 {
		t.Fatalf("rates = %+v, want the job on the built-in node and gen-5 only", rates)
	}

	runtime.down[5] = true
	runtime.down[0] = true
	if _, err := service.Stop(ctx, created.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); !errors.Is(err, domainloadjob.ErrNoExecutorAvailable) {
		t.Fatalf("start with every picked host down = %v, want no_executor_available even though gen-2 is up", err)
	}
}
