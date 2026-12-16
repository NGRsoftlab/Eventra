package loadjob

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "load_job_slice_segments", "load_job_placement_events", "load_job_slices", "load_job_run_errors", "load_job_runs", "load_jobs", "load_job_folders")
	return NewRepository(db)
}

func TestJobsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	job, err := repo.Insert(ctx, domainloadjob.Job{
		Name:    "smoke",
		Config:  json.RawMessage(`{"name":"smoke","duration":"1m"}`),
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if job.ID == 0 || !job.Enabled || job.State != domainloadjob.StateStopped {
		t.Fatalf("inserted job = %+v", job)
	}
	cfg, err := job.Configuration()
	if err != nil || cfg.Duration != "1m" {
		t.Fatalf("config did not survive the round trip: %+v %v", cfg, err)
	}

	twin, err := repo.Insert(ctx, domainloadjob.Job{Name: "smoke", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert a namesake: %v", err)
	}
	if twin.ID == job.ID {
		t.Fatalf("namesake jobs must get their own id: %d", twin.ID)
	}
	if err := repo.Delete(ctx, twin.ID); err != nil {
		t.Fatalf("delete namesake: %v", err)
	}

	byID, err := repo.ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if byID.Name != "smoke" {
		t.Fatalf("job by id = %+v", byID)
	}
	if _, err := repo.ByID(ctx, job.ID+1000); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}

	updated, err := repo.Update(ctx, job.ID, domainloadjob.Job{
		Name:         "smoke-2",
		Config:       json.RawMessage(`{"duration":"5m"}`),
		Enabled:      false,
		State:        domainloadjob.StateStopped,
		RuntimeJobID: "loadjob-1-run-x",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "smoke-2" || updated.Enabled || updated.RuntimeJobID != "loadjob-1-run-x" {
		t.Fatalf("updated job = %+v", updated)
	}

	started := time.Now().UTC().Truncate(time.Millisecond)
	running, err := repo.SetState(ctx, job.ID, domainloadjob.StateRunning, "loadjob-1-run-y", started)
	if err != nil {
		t.Fatalf("set running: %v", err)
	}
	if running.State != domainloadjob.StateRunning || running.StartedAt == nil || running.StoppedAt != nil {
		t.Fatalf("running job = %+v", running)
	}
	stopped, err := repo.SetState(ctx, job.ID, domainloadjob.StateStopped, "", started.Add(time.Minute))
	if err != nil {
		t.Fatalf("set stopped: %v", err)
	}
	if stopped.State != domainloadjob.StateStopped || stopped.StoppedAt == nil || stopped.RuntimeJobID != "" {
		t.Fatalf("stopped job = %+v", stopped)
	}
	if stopped.StartedAt == nil {
		t.Fatalf("stopping must keep started_at: %+v", stopped)
	}

	jobs, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("listed jobs = %d", len(jobs))
	}

	if err := repo.Delete(ctx, job.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.Delete(ctx, job.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestRunsAndErrorBreakdown(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	job, err := repo.Insert(ctx, domainloadjob.Job{Name: "runs", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert job: %v", err)
	}

	started := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	first, err := repo.InsertRun(ctx, domainloadjob.Run{
		LoadJobID:    job.ID,
		RuntimeJobID: "loadjob-run-1",
		PlannedRate:  1000,
		Generated:    500,
		Sent:         490,
		Dropped:      5,
		Errors:       5,
		LastError:    "connection refused",
		Verdict:      json.RawMessage(`{"passed":false}`),
		StartedAt:    started,
		StoppedAt:    started.Add(time.Minute),
		ErrorBreakdown: []domainloadjob.RunError{
			{SourceName: "src-a", SourceType: "http", ErrorType: "timeout", Count: 3,
				FirstSeen: started, LastSeen: started.Add(time.Second), MaxPayloadBytes: 128},
			{SourceName: "src-b", SourceType: "jdbc", ErrorType: "deadlock", Count: 2,
				FirstSeen: started, LastSeen: started.Add(time.Second)},
			{SourceName: "src-c", SourceType: "http", ErrorType: "ignored", Count: 0},
		},
	})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if first.ID == 0 || first.Sent != 490 {
		t.Fatalf("inserted run = %+v", first)
	}
	var verdict struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal(first.Verdict, &verdict); err != nil || verdict.Passed {
		t.Fatalf("verdict did not survive the round trip: %s %v", first.Verdict, err)
	}

	breakdown, err := repo.ListRunErrors(ctx, first.ID)
	if err != nil {
		t.Fatalf("list run errors: %v", err)
	}
	if len(breakdown) != 2 {
		t.Fatalf("zero-count errors must be skipped: %+v", breakdown)
	}
	if breakdown[0].ErrorType != "timeout" || breakdown[0].Count != 3 || breakdown[0].MaxPayloadBytes != 128 {
		t.Fatalf("first error = %+v", breakdown[0])
	}

	second, err := repo.InsertRun(ctx, domainloadjob.Run{
		LoadJobID:    job.ID,
		RuntimeJobID: "loadjob-run-2",
		Sent:         900,
		StartedAt:    started.Add(30 * time.Minute),
		StoppedAt:    started.Add(31 * time.Minute),
		ErrorBreakdown: []domainloadjob.RunError{
			{SourceName: "src-a", SourceType: "http", ErrorType: "timeout", Count: 4,
				FirstSeen: started.Add(30 * time.Minute), LastSeen: started.Add(31 * time.Minute)},
		},
	})
	if err != nil {
		t.Fatalf("insert second run: %v", err)
	}

	latest, err := repo.LatestRun(ctx, job.ID)
	if err != nil {
		t.Fatalf("latest run: %v", err)
	}
	if latest.ID != second.ID {
		t.Fatalf("latest run = %+v", latest)
	}

	runs, err := repo.ListRuns(ctx, job.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 || runs[0].ID != second.ID {
		t.Fatalf("runs are out of order: %+v", runs)
	}

	stats, err := repo.AggregateErrors(ctx, job.ID, started.Add(-time.Hour))
	if err != nil {
		t.Fatalf("aggregate errors: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("aggregated stats = %+v", stats)
	}
	if stats[0].ErrorType != "timeout" || stats[0].Count != 7 || stats[0].Runs != 2 {
		t.Fatalf("timeout stat = %+v", stats[0])
	}

	recent, err := repo.AggregateErrors(ctx, job.ID, started.Add(20*time.Minute))
	if err != nil {
		t.Fatalf("aggregate recent errors: %v", err)
	}
	if len(recent) != 1 || recent[0].Count != 4 {
		t.Fatalf("since filter is not applied: %+v", recent)
	}

	kept, err := repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatalf("delete runs with an old cutoff: %v", err)
	}
	if kept != 0 {
		t.Fatalf("fresh rows must survive an old cutoff, deleted %d", kept)
	}

	deletedErrors, err := repo.DeleteRunErrorsOlderThan(ctx, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("delete run errors: %v", err)
	}
	if deletedErrors != 3 {
		t.Fatalf("expected every error row to go, got %d", deletedErrors)
	}
	if breakdown, err := repo.ListRunErrors(ctx, first.ID); err != nil || len(breakdown) != 0 {
		t.Fatalf("errors after cleanup = %+v %v", breakdown, err)
	}

	deletedRuns, err := repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("delete runs: %v", err)
	}
	if deletedRuns != 2 {
		t.Fatalf("expected both runs to go, got %d", deletedRuns)
	}
	left, err := repo.ListRuns(ctx, job.ID, 10)
	if err != nil {
		t.Fatalf("list runs after cleanup: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("runs after cleanup = %+v", left)
	}
}

func TestJobsCarryTheirExecutor(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "load_job_run_errors", "load_job_runs", "load_jobs", "executor_deploy_runs", "executor_hosts")
	repo := NewRepository(db)
	ctx := context.Background()

	var hostID int64
	if err := db.QueryRowContext(ctx, `
INSERT INTO executor_hosts (name, host, ssh_port, username, state)
VALUES ('gen-1', '10.0.0.7', 22, 'deploy', 'installed')
RETURNING id
`).Scan(&hostID); err != nil {
		t.Fatalf("seed executor host: %v", err)
	}

	job, err := repo.Insert(ctx, domainloadjob.Job{
		Name:           "pinned",
		Config:         json.RawMessage(`{"name":"pinned","duration":"1m"}`),
		Enabled:        true,
		ExecutorHostID: hostID,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if job.ExecutorHostID != hostID {
		t.Fatalf("inserted job = %+v", job)
	}

	reloaded, err := repo.ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if reloaded.ExecutorHostID != hostID {
		t.Fatalf("executor did not survive the round trip: %+v", reloaded)
	}

	unpinned, err := repo.Update(ctx, job.ID, domainloadjob.Job{
		Name:    "pinned",
		Config:  json.RawMessage(`{"duration":"1m"}`),
		Enabled: true,
		State:   domainloadjob.StateStopped,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if unpinned.ExecutorHostID != 0 {
		t.Fatalf("clearing the executor did not stick: %+v", unpinned)
	}

	if _, err := repo.Update(ctx, job.ID, domainloadjob.Job{
		Name:           "pinned",
		Config:         json.RawMessage(`{"duration":"1m"}`),
		Enabled:        true,
		State:          domainloadjob.StateStopped,
		ExecutorHostID: hostID,
	}); err != nil {
		t.Fatalf("re-pin: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM executor_hosts WHERE id = $1`, hostID); err != nil {
		t.Fatalf("delete executor host: %v", err)
	}
	orphan, err := repo.ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if orphan.ExecutorHostID != 0 {
		t.Fatalf("dropping the executor must unpin the job, got %+v", orphan)
	}
}

func TestJobsCarryTheirExecutorMode(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	job, err := repo.Insert(ctx, domainloadjob.Job{
		Name:         "spread",
		Config:       json.RawMessage(`{"name":"spread","duration":"1m"}`),
		Enabled:      true,
		ExecutorMode: domainloadjob.ExecutorModeAll,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if job.ExecutorMode != domainloadjob.ExecutorModeAll {
		t.Fatalf("inserted job = %+v", job)
	}

	reloaded, err := repo.ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if reloaded.ExecutorMode != domainloadjob.ExecutorModeAll {
		t.Fatalf("the executor mode did not survive the round trip: %+v", reloaded)
	}

	pinned, err := repo.Update(ctx, job.ID, domainloadjob.Job{
		Name:    "spread",
		Config:  json.RawMessage(`{"duration":"1m"}`),
		Enabled: true,
		State:   domainloadjob.StateStopped,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if pinned.ExecutorMode != domainloadjob.ExecutorModeSingle {
		t.Fatalf("an empty mode must be stored as %q, got %+v", domainloadjob.ExecutorModeSingle, pinned)
	}
}

func TestSlicesAndPlacementEventsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	job, err := repo.Insert(ctx, domainloadjob.Job{Name: "spread", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	other, err := repo.Insert(ctx, domainloadjob.Job{Name: "other", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert other: %v", err)
	}

	at := time.Now().UTC().Truncate(time.Millisecond)
	slot, to := 1, int64(7)
	slices := []domainloadjob.Slice{
		{Slot: 0, RuntimeID: "spread-run-1-s0", HostID: 0, Rate: 33.5, Epoch: 1, State: domainloadjob.SliceRunning, UpdatedAt: at},
		{Slot: 1, RuntimeID: "spread-run-1-s1", HostID: 7, Rate: 66.5, Epoch: 3, State: domainloadjob.SliceStopping, UpdatedAt: at},
	}
	events := []domainloadjob.PlacementEvent{
		{RuntimeJobID: "spread-run-1", At: at, Kind: domainloadjob.EventPlaced, Slot: &slot, ToHostID: &to, Rate: 66.5},
		{RuntimeJobID: "spread-run-1", At: at.Add(time.Second), Kind: domainloadjob.EventReleased, Slot: &slot, FromHostID: &to,
			Reason: domainloadjob.ReasonNodeUnhealthy},
	}
	if err := repo.SaveSlices(ctx, job.ID, slices, events, nil); err != nil {
		t.Fatalf("save slices: %v", err)
	}
	if err := repo.SaveSlices(ctx, other.ID, slices[:1], nil, nil); err != nil {
		t.Fatalf("save other slices: %v", err)
	}

	all, err := repo.AllSlices(ctx)
	if err != nil {
		t.Fatalf("all slices: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("slices = %+v, want three", all)
	}
	stored := all[1]
	if stored.JobID != job.ID || stored.Slot != 1 || stored.HostID != 7 || stored.Epoch != 3 ||
		stored.State != domainloadjob.SliceStopping || stored.Rate != 66.5 || !stored.UpdatedAt.Equal(at) {
		t.Fatalf("slice = %+v", stored)
	}

	if err := repo.SaveSlices(ctx, job.ID, slices[:1], nil, nil); err != nil {
		t.Fatalf("replace slices: %v", err)
	}
	all, _ = repo.AllSlices(ctx)
	if len(all) != 2 {
		t.Fatalf("slices = %+v, a save replaces the slices of that job only", all)
	}

	listed, err := repo.PlacementEvents(ctx, job.ID, 10)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(listed) != 2 || listed[0].Kind != domainloadjob.EventReleased || listed[1].Kind != domainloadjob.EventPlaced {
		t.Fatalf("events = %+v, want newest first", listed)
	}
	if listed[0].FromHostID == nil || *listed[0].FromHostID != 7 || listed[0].ToHostID != nil || listed[0].Reason != domainloadjob.ReasonNodeUnhealthy {
		t.Fatalf("released event = %+v", listed[0])
	}
	if listed[1].Slot == nil || *listed[1].Slot != 1 || listed[1].Rate != 66.5 {
		t.Fatalf("placed event = %+v", listed[1])
	}

	if everything, err := repo.PlacementEvents(ctx, 0, 10); err != nil || len(everything) != 2 {
		t.Fatalf("events of every job = %d err = %v, want both", len(everything), err)
	}
	deleted, err := repo.DeletePlacementEventsOlderThan(ctx, at.Add(500*time.Millisecond))
	if err != nil || deleted != 1 {
		t.Fatalf("deleted = %d err = %v, want the older event pruned", deleted, err)
	}

	if err := repo.Delete(ctx, job.ID); err != nil {
		t.Fatalf("delete job: %v", err)
	}
	all, _ = repo.AllSlices(ctx)
	if len(all) != 1 || all[0].JobID != other.ID {
		t.Fatalf("slices = %+v, deleting a job must drop its slices", all)
	}
	if err := repo.SaveSlices(ctx, job.ID+1000, slices, nil, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("save for a missing job = %v, want ErrNotFound", err)
	}
}

func TestJobsCarryTheirPickedExecutors(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	job, err := repo.Insert(ctx, domainloadjob.Job{
		Name:            "picked",
		Config:          json.RawMessage(`{}`),
		ExecutorMode:    domainloadjob.ExecutorModeSet,
		ExecutorHostIDs: []int64{0, 4},
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	reloaded, err := repo.ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if reloaded.ExecutorMode != domainloadjob.ExecutorModeSet || len(reloaded.ExecutorHostIDs) != 2 || reloaded.ExecutorHostIDs[1] != 4 {
		t.Fatalf("job = %+v, want the picked set kept", reloaded)
	}

	external, err := repo.Update(ctx, job.ID, domainloadjob.Job{
		Name:            "picked",
		Config:          json.RawMessage(`{}`),
		State:           domainloadjob.StateStopped,
		ExecutorMode:    domainloadjob.ExecutorModeExternal,
		ExecutorHostIDs: []int64{4},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if external.ExecutorMode != domainloadjob.ExecutorModeExternal || len(external.ExecutorHostIDs) != 0 {
		t.Fatalf("job = %+v, only the set mode keeps host ids", external)
	}
}

func TestSegmentsAddUpPerRunAndRunsKeepTheirHosts(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	job, err := repo.Insert(ctx, domainloadjob.Job{Name: "moved", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	segments := []domainloadjob.Segment{
		{RuntimeJobID: "moved-run-1", Slot: 0, Epoch: 1, HostID: 2, HostName: "gen-2", PlannedRate: 50,
			Generated: 100, Sent: 90, Dropped: 5, Errors: 5, StopReason: "node_lost", StartedAt: at, StoppedAt: at},
		{RuntimeJobID: "moved-run-1", Slot: 1, Epoch: 2, HostID: 0, HostName: "встроенный генератор", PlannedRate: 50,
			Generated: 10, Sent: 10, StartedAt: at, StoppedAt: at},
		{RuntimeJobID: "other-run", Slot: 0, Epoch: 1, HostID: 2, HostName: "gen-2", Sent: 7, StartedAt: at, StoppedAt: at},
	}
	if err := repo.SaveSlices(ctx, job.ID, nil, nil, segments); err != nil {
		t.Fatalf("save segments: %v", err)
	}
	totals, err := repo.SegmentTotals(ctx, []string{"moved-run-1", "missing"})
	if err != nil {
		t.Fatalf("totals: %v", err)
	}
	got := totals["moved-run-1"]
	if got.Generated != 110 || got.Sent != 100 || got.Dropped != 5 || got.Errors != 5 || len(got.Hosts) != 2 {
		t.Fatalf("totals = %+v, want the two segments of the run added up with both hosts", got)
	}
	if _, ok := totals["missing"]; ok {
		t.Fatal("a run without segments must not appear in the totals")
	}

	run, err := repo.InsertRun(ctx, domainloadjob.Run{LoadJobID: job.ID, RuntimeJobID: "moved-run-1",
		Hosts: []string{"gen-2", "встроенный генератор"}, StartedAt: at, StoppedAt: at})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if len(run.Hosts) != 2 || run.Hosts[0] != "gen-2" {
		t.Fatalf("run hosts = %v", run.Hosts)
	}
	if deleted, err := repo.DeleteSegmentsOlderThan(ctx, time.Now().UTC().Add(time.Minute)); err != nil || deleted != 3 {
		t.Fatalf("deleted = %d err = %v, want every segment pruned", deleted, err)
	}
}

func TestNodesCanBeDrainedAndBroughtBack(t *testing.T) {
	repo := testRepository(t)
	pgtest.Truncate(t, repo.db, "load_node_drains")
	ctx := context.Background()
	for _, host := range []int64{0, 4} {
		if err := repo.SetNodeDrained(ctx, host, true, "admin"); err != nil {
			t.Fatalf("drain %d: %v", host, err)
		}
	}
	if err := repo.SetNodeDrained(ctx, 4, true, "admin"); err != nil {
		t.Fatalf("drain twice: %v", err)
	}
	drained, err := repo.DrainedNodes(ctx)
	if err != nil || len(drained) != 2 || drained[0].IsZero() {
		t.Fatalf("drained = %v err = %v, want the built-in node and host 4", drained, err)
	}
	if err := repo.SetNodeDrained(ctx, 4, false, "admin"); err != nil {
		t.Fatalf("undrain: %v", err)
	}
	drained, _ = repo.DrainedNodes(ctx)
	if _, still := drained[4]; still || len(drained) != 1 {
		t.Fatalf("drained = %v, want only the built-in node left", drained)
	}
}

func TestFoldersKeepJobsAcrossSavesAndDeletes(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	folder, err := repo.InsertFolder(ctx, domainloadjob.Folder{Name: "steps"})
	if err != nil {
		t.Fatalf("insert folder: %v", err)
	}
	if _, err := repo.InsertFolder(ctx, domainloadjob.Folder{Name: "STEPS"}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("a namesake folder = %v", err)
	}
	job, err := repo.Insert(ctx, domainloadjob.Job{Name: "a", Config: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("insert job: %v", err)
	}

	moved, err := repo.MoveJobs(ctx, folder.ID, []int64{job.ID, job.ID + 1000})
	if err != nil || moved != 1 {
		t.Fatalf("moved = %d, err = %v", moved, err)
	}
	moved, err = repo.MoveJobs(ctx, folder.ID, []int64{job.ID})
	if err != nil || moved != 0 {
		t.Fatalf("moving into the same folder again: moved = %d, err = %v", moved, err)
	}
	if _, err := repo.MoveJobs(ctx, folder.ID+1000, []int64{job.ID}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("moving into a missing folder = %v", err)
	}

	saved, err := repo.Update(ctx, job.ID, domainloadjob.Job{Name: "a2", Config: json.RawMessage(`{}`)})
	if err != nil || saved.FolderID != folder.ID {
		t.Fatalf("saving a job must keep its folder: folder = %d, err = %v", saved.FolderID, err)
	}

	renamed, err := repo.RenameFolder(ctx, folder.ID, "ladder")
	if err != nil || renamed.Name != "ladder" {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	if err := repo.DeleteFolder(ctx, folder.ID); err != nil {
		t.Fatalf("delete folder: %v", err)
	}
	if err := repo.DeleteFolder(ctx, folder.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleting twice = %v", err)
	}
	orphan, err := repo.ByID(ctx, job.ID)
	if err != nil || orphan.FolderID != 0 {
		t.Fatalf("a job of a deleted folder must stay outside of any folder: %+v, %v", orphan, err)
	}
	folders, err := repo.Folders(ctx)
	if err != nil || len(folders) != 0 {
		t.Fatalf("folders = %+v, %v", folders, err)
	}
}
