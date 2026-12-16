package remotehost

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainremotehost "epsgen/internal/domain/remotehost"
)

func testRepository(t *testing.T) (*Repository, int64) {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "executor_deploy_runs", "executor_hosts")
	author := pgtest.User(t, db, "executor-admin")
	return NewRepository(db, pgtest.PlainCipher{}), author
}

func seedHost(t *testing.T, repo *Repository, author int64, name string) domainremotehost.Host {
	t.Helper()
	password := "s3cret"
	host, err := repo.Insert(context.Background(), domainremotehost.Host{
		Name:              name,
		Host:              "10.0.0.7",
		SSHPort:           22,
		Username:          "deploy",
		Password:          &password,
		State:             domainremotehost.StateNew,
		CreatedByUserID:   author,
		CreatedByUsername: "executor-admin",
	})
	if err != nil {
		t.Fatalf("insert %s: %v", name, err)
	}
	return host
}

func TestHostRoundTripsWithoutLeakingSecrets(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()

	if err := repo.Ready(); err != nil {
		t.Fatalf("ready: %v", err)
	}

	host := seedHost(t, repo, author, "gen-1")
	if host.ID == 0 || !host.HasSecret || host.CertSerial != "" {
		t.Fatalf("inserted host = %+v", host)
	}
	if host.Password != nil {
		t.Fatal("the password must never travel back out of the repository")
	}
	if host.State != domainremotehost.StateNew {
		t.Fatalf("host = %+v", host)
	}
	if host.CreatedByUsername != "executor-admin" {
		t.Fatalf("author = %q", host.CreatedByUsername)
	}

	target, stored, err := repo.Target(ctx, host.ID)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if target.Password != "s3cret" || target.Host != "10.0.0.7" || target.Port != 22 {
		t.Fatalf("target = %+v", target)
	}
	if stored.Name != "gen-1" {
		t.Fatalf("stored = %+v", stored)
	}

	listed, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != host.ID {
		t.Fatalf("list = %+v", listed)
	}
}

func TestUpdateKeepsTheStoredPasswordWhenOmitted(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	updated, err := repo.Update(ctx, host.ID, domainremotehost.Host{
		Name:     "gen-1-renamed",
		Host:     "10.0.0.8",
		SSHPort:  2222,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "gen-1-renamed" || updated.SSHPort != 2222 || updated.Host != "10.0.0.8" {
		t.Fatalf("updated = %+v", updated)
	}
	if !updated.HasSecret {
		t.Fatal("omitting the password must keep the stored one")
	}
	target, _, err := repo.Target(ctx, host.ID)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if target.Password != "s3cret" {
		t.Fatalf("password = %q", target.Password)
	}
}

func TestNameIsUniqueAndHostsMayShareAMachine(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	seedHost(t, repo, author, "gen-1")

	password := "x"
	_, err := repo.Insert(ctx, domainremotehost.Host{
		Name: "GEN-1", Host: "10.0.0.9", SSHPort: 22, Username: "deploy",
		Password: &password, State: domainremotehost.StateNew,
	})
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("duplicate name = %v, want a conflict", err)
	}
	if _, err := repo.Insert(ctx, domainremotehost.Host{
		Name: "gen-2", Host: "10.0.0.7", SSHPort: 22, Username: "deploy",
		Password: &password, State: domainremotehost.StateNew,
	}); err != nil {
		t.Fatalf("second host on the same machine: %v", err)
	}
}

func TestCertSerialIsPinnedPerComponent(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	if err := repo.SetCertSerial(ctx, host.ID, domainremotehost.ComponentGenerator, "0a1b"); err != nil {
		t.Fatalf("set generator serial: %v", err)
	}
	if err := repo.SetCertSerial(ctx, host.ID, domainremotehost.ComponentScriptRunner, "2c3d"); err != nil {
		t.Fatalf("set runner serial: %v", err)
	}
	reloaded, err := repo.ByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if reloaded.CertSerial != "0a1b" || reloaded.ScriptRunnerCertSerial != "2c3d" {
		t.Fatalf("serials = %q/%q", reloaded.CertSerial, reloaded.ScriptRunnerCertSerial)
	}
	if err := repo.SetCertSerial(ctx, host.ID+999, domainremotehost.ComponentGenerator, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("serial for a missing host = %v", err)
	}
}

func TestSetStateStampsProgress(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	seen := time.Now().UTC().Truncate(time.Millisecond)
	if err := repo.SetState(ctx, host.ID, domainremotehost.StateInstalled, "abc123", "", &seen); err != nil {
		t.Fatalf("set state: %v", err)
	}
	stored, err := repo.ByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.State != domainremotehost.StateInstalled || stored.BinarySHA256 != "abc123" {
		t.Fatalf("stored = %+v", stored)
	}
	if stored.LastSeenAt == nil || !stored.LastSeenAt.Equal(seen) {
		t.Fatalf("last seen = %v, want %v", stored.LastSeenAt, seen)
	}

	// An empty digest keeps the one already recorded.
	if err := repo.SetState(ctx, host.ID, domainremotehost.StateFailed, "", "нет systemd", nil); err != nil {
		t.Fatalf("set state: %v", err)
	}
	stored, err = repo.ByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.BinarySHA256 != "abc123" || stored.LastError != "нет systemd" {
		t.Fatalf("stored = %+v", stored)
	}
	if stored.LastSeenAt == nil {
		t.Fatal("a nil timestamp must not wipe last_seen_at")
	}
}

func TestRunsAreStoredWithTheirSteps(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	started := time.Now().UTC().Truncate(time.Millisecond)
	run, err := repo.InsertRun(ctx, domainremotehost.Run{
		ID:                "run-1",
		HostID:            host.ID,
		HostName:          host.Name,
		Action:            domainremotehost.ActionInstall,
		Component:         domainremotehost.ComponentGenerator,
		Status:            domainremotehost.StatusQueued,
		Steps:             []domainremotehost.Step{},
		StartedByUserID:   author,
		StartedByUsername: "executor-admin",
		StartedAt:         &started,
	})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if run.Status != domainremotehost.StatusQueued || len(run.Steps) != 0 {
		t.Fatalf("run = %+v", run)
	}

	for _, component := range []string{"", domainremotehost.ComponentGenerator} {
		active, err := repo.ActiveRunForHost(ctx, host.ID, component)
		if err != nil {
			t.Fatalf("active run for %q: %v", component, err)
		}
		if active.ID != "run-1" {
			t.Fatalf("active for %q = %+v", component, active)
		}
	}
	if _, err := repo.ActiveRunForHost(ctx, host.ID, domainremotehost.ComponentScriptRunner); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("active script runner run = %v", err)
	}

	finished := time.Now().UTC().Truncate(time.Millisecond)
	run.Status = domainremotehost.StatusSucceeded
	run.LogTail = "готово"
	run.FinishedAt = &finished
	run.Steps = []domainremotehost.Step{
		{Name: "connect", Title: "Подключение по SSH", Status: domainremotehost.StatusSucceeded, StartedAt: &started},
		{Name: "binary", Title: "Доставка бинаря", Status: domainremotehost.StatusSkipped},
	}
	updated, err := repo.UpdateRun(ctx, run)
	if err != nil {
		t.Fatalf("update run: %v", err)
	}
	if len(updated.Steps) != 2 || updated.Steps[1].Name != "binary" {
		t.Fatalf("steps = %+v", updated.Steps)
	}
	if updated.Steps[0].StartedAt == nil || !updated.Steps[0].StartedAt.Equal(started) {
		t.Fatalf("step timestamps did not survive the round trip: %+v", updated.Steps[0])
	}
	if updated.HostName != "gen-1" || updated.StartedByUsername != "executor-admin" {
		t.Fatalf("updated = %+v", updated)
	}

	if _, err := repo.ActiveRunForHost(ctx, host.ID, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("active run after finish = %v", err)
	}

	runs, err := repo.ListRuns(ctx, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != "run-1" {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestActiveRunsAreFailedOnRestartAndPruned(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	if _, err := repo.InsertRun(ctx, domainremotehost.Run{
		ID: "run-1", HostID: host.ID, HostName: host.Name,
		Action: domainremotehost.ActionInstall, Status: domainremotehost.StatusRunning,
	}); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	affected, err := repo.MarkActiveRunsFailed(ctx, "прервано перезапуском epsgen", time.Now().UTC())
	if err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if affected != 1 {
		t.Fatalf("affected = %d", affected)
	}
	stored, err := repo.Run(ctx, "run-1")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if stored.Status != domainremotehost.StatusFailed || stored.FinishedAt == nil {
		t.Fatalf("run = %+v", stored)
	}

	removed, err := repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d", removed)
	}
}

func TestDeletingAHostTakesItsRunsWithIt(t *testing.T) {
	repo, author := testRepository(t)
	ctx := context.Background()
	host := seedHost(t, repo, author, "gen-1")

	if _, err := repo.InsertRun(ctx, domainremotehost.Run{
		ID: "run-1", HostID: host.ID, HostName: host.Name,
		Action: domainremotehost.ActionInstall, Status: domainremotehost.StatusSucceeded,
	}); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := repo.Delete(ctx, host.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Run(ctx, "run-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("run after host delete = %v", err)
	}
	if err := repo.Delete(ctx, host.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
}

func TestRepositoryWithoutCipherOrDatabaseIsUnavailable(t *testing.T) {
	if err := NewRepository(nil, nil).Ready(); !errors.Is(err, domainremotehost.ErrEncryptionUnavailable) {
		t.Fatalf("without a cipher = %v", err)
	}
	if err := NewRepository(nil, pgtest.PlainCipher{}).Ready(); !errors.Is(err, domainremotehost.ErrStorageUnavailable) {
		t.Fatalf("without a database = %v", err)
	}
	if _, err := NewRepository(nil, pgtest.PlainCipher{}).List(context.Background()); err == nil {
		t.Fatal("a repository without a database must refuse to work")
	}
}
