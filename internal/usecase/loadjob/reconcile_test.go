package loadjob

import (
	"context"
	"testing"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

func markRunning(t *testing.T, repo *memoryRepo, id int64, runtimeID string) {
	t.Helper()
	if _, err := repo.SetState(context.Background(), id, domainloadjob.StateRunning, runtimeID, time.Now().UTC()); err != nil {
		t.Fatalf("set state: %v", err)
	}
}

func TestReconcileAdoptsAssignmentStillRunning(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "survivor")
	markRunning(t, repo, saved.ID, "run-survivor")
	runtime.statuses["run-survivor"] = executor.Status{
		ID:        "run-survivor",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-10 * time.Minute),
	}

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateRunning {
		t.Fatalf("state = %q, want the job to stay running when the generator still has it", job.State)
	}
	if job.RuntimeJobID != "run-survivor" {
		t.Fatalf("runtime id = %q, want it preserved", job.RuntimeJobID)
	}
	if _, ok := runtime.adopted["run-survivor"]; !ok {
		t.Fatal("config was not handed back to the runtime, adopted assignment would show empty target in the UI")
	}
	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, want the adopted assignment left alone", runtime.stopped)
	}
}

func TestReconcileAdoptedConfigCarriesSources(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "with-config")
	markRunning(t, repo, saved.ID, "run-cfg")
	runtime.statuses["run-cfg"] = executor.Status{
		ID:        "run-cfg",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-10 * time.Minute),
	}

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	cfg, ok := runtime.adopted["run-cfg"]
	if !ok {
		t.Fatal("assignment was not adopted")
	}
	if len(cfg.Sources) == 0 {
		t.Fatalf("adopted config = %+v, want the stored sources", cfg)
	}
	if cfg.Name != saved.Name {
		t.Fatalf("adopted config name = %q, want %q", cfg.Name, saved.Name)
	}
}

func TestReconcileStopsOrphanOlderThanGrace(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.statuses["run-orphan"] = executor.Status{
		ID:        "run-orphan",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-2 * orphanGrace),
	}

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if len(runtime.stopped) != 1 || runtime.stopped[0] != "run-orphan" {
		t.Fatalf("stopped = %v, want the orphan stopped", runtime.stopped)
	}
}

func TestReconcileSparesYoungOrphanFromStartRace(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.statuses["run-fresh"] = executor.Status{
		ID:        "run-fresh",
		Running:   true,
		StartedAt: time.Now().UTC(),
	}

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, want a just-started assignment spared: the database row may not be written yet", runtime.stopped)
	}
}

func TestReconcileLeavesStoppedJobsAlone(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "idle")

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State == domainloadjob.StateRunning {
		t.Fatalf("state = %q, want the idle job untouched", job.State)
	}
	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, want nothing stopped", runtime.stopped)
	}
}

func TestReconcileIsIdempotent(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "twice")
	markRunning(t, repo, saved.ID, "run-twice")
	runtime.statuses["run-twice"] = executor.Status{
		ID:        "run-twice",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-10 * time.Minute),
	}

	for i := 0; i < 3; i++ {
		if err := service.ReconcileRuntimeState(context.Background()); err != nil {
			t.Fatalf("reconcile %d: %v", i, err)
		}
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateRunning || job.RuntimeJobID != "run-twice" {
		t.Fatalf("job = %+v, want it still adopted after repeated passes", job)
	}
	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, want repeated reconciles to keep hands off", runtime.stopped)
	}
}

func TestReconcileKeepsJobsWhenGeneratorIsUnreachable(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "blip")
	markRunning(t, repo, saved.ID, "run-blip")
	runtime.unreachable = true

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateRunning {
		t.Fatalf("state = %q, want running: a connectivity blip must not close live load jobs", job.State)
	}
	if job.RuntimeJobID != "run-blip" {
		t.Fatalf("runtime id = %q, want it preserved so the job can be adopted back", job.RuntimeJobID)
	}
}

func TestReconcileStopsNoOrphansWhenGeneratorIsUnreachable(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.statuses["run-old"] = executor.Status{
		ID:        "run-old",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-2 * orphanGrace),
	}
	runtime.unreachable = true

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if len(runtime.stopped) != 0 {
		t.Fatalf("stopped = %v, want nothing stopped on an untrustworthy view of the generator", runtime.stopped)
	}
}

func TestReconcileResumesAfterGeneratorComesBack(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "recovering")
	markRunning(t, repo, saved.ID, "run-recovering")
	runtime.statuses["run-recovering"] = executor.Status{
		ID:        "run-recovering",
		Running:   true,
		StartedAt: time.Now().UTC().Add(-10 * time.Minute),
	}

	runtime.unreachable = true
	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile while down: %v", err)
	}
	if len(runtime.adopted) != 0 {
		t.Fatalf("adopted = %v, want nothing adopted while the generator is unreachable", runtime.adopted)
	}

	runtime.unreachable = false
	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile after recovery: %v", err)
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateRunning {
		t.Fatalf("state = %q, want the job still running after recovery", job.State)
	}
	if _, ok := runtime.adopted["run-recovering"]; !ok {
		t.Fatal("job was not adopted once the generator became reachable again")
	}
}

func TestReconcileClosesJobWhenGeneratorLostIt(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	saved := saveJob(t, service, "lost")
	markRunning(t, repo, saved.ID, "run-lost")

	if err := service.ReconcileRuntimeState(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	job, err := repo.ByID(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if job.State != domainloadjob.StateStopped {
		t.Fatalf("state = %q, want stopped when the generator no longer runs it", job.State)
	}
	if _, adopted := runtime.adopted["run-lost"]; adopted {
		t.Fatal("a job the generator lost must not be adopted")
	}
}

func TestStateReportsGeneratorAvailability(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})

	state, err := service.State(context.Background())
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if !state.GeneratorAvailable {
		t.Fatal("generator should read as available while the runtime is healthy")
	}

	runtime.unreachable = true
	state, err = service.State(context.Background())
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.GeneratorAvailable {
		t.Fatal("state must tell the operator the generator is unreachable instead of showing an empty list")
	}
}

func TestOverviewReportsGeneratorAvailability(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	runtime.unreachable = true

	overview, err := service.Overview(context.Background())
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if overview.GeneratorAvailable {
		t.Fatal("overview must surface the lost generator connection")
	}
}
