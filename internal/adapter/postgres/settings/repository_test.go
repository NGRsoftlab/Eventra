package settings

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	domainsettings "epsgen/internal/domain/settings"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "platform_settings")
	return NewRepository(db)
}

func TestLoadWithoutRowReportsNotFound(t *testing.T) {
	repo := testRepository(t)

	if _, err := repo.Load(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty settings: %v", err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	owner := pgtest.User(t, repo.db, "settings-admin")

	next := domainsettings.Defaults()
	next.Generation = domainsettings.Generation{SmoothStart: false, RampUp: 42 * time.Second,
		LeaseTTL: 50 * time.Second, LeaseRenew: 7 * time.Second}
	next.Retention.Audit = cleanup.Policy{TTL: 72 * time.Hour, Interval: 2 * time.Hour}
	next.SSH.MaxSessionsPerUser = 3
	next.UpdatedBy = "settings-admin"
	next.UpdatedByUserID = owner

	saved, err := repo.Save(ctx, next)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.UpdatedBy != "settings-admin" || saved.UpdatedAt.IsZero() {
		t.Fatalf("saved = %+v", saved)
	}

	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Retention.Audit != (cleanup.Policy{TTL: 72 * time.Hour, Interval: 2 * time.Hour}) {
		t.Fatalf("audit policy = %+v", loaded.Retention.Audit)
	}
	// Настройки генерации когда-то не попадали в документ, и после рестарта весь
	// сохранённый конфиг отбраковывался валидацией.
	if loaded.Generation != next.Generation {
		t.Fatalf("generation = %+v, want %+v", loaded.Generation, next.Generation)
	}
	if _, err := loaded.Validated(); err != nil {
		t.Fatalf("loaded settings must survive validation: %v", err)
	}
	if loaded.SSH.MaxSessionsPerUser != 3 || loaded.SSH.IdleTimeout != next.SSH.IdleTimeout {
		t.Fatalf("ssh = %+v", loaded.SSH)
	}
	if loaded.UpdatedBy != "settings-admin" {
		t.Fatalf("updated by = %q", loaded.UpdatedBy)
	}
}

func TestSaveKeepsASingleRow(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	first := domainsettings.Defaults()
	first.SSH.MaxSessionsPerUser = 3
	if _, err := repo.Save(ctx, first); err != nil {
		t.Fatalf("first save: %v", err)
	}
	second := domainsettings.Defaults()
	second.SSH.MaxSessionsPerUser = 7
	if _, err := repo.Save(ctx, second); err != nil {
		t.Fatalf("second save: %v", err)
	}

	var rows int
	if err := repo.db.QueryRowContext(ctx, `SELECT count(*) FROM platform_settings`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d", rows)
	}
	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.SSH.MaxSessionsPerUser != 7 {
		t.Fatalf("max sessions per user = %d", loaded.SSH.MaxSessionsPerUser)
	}
}

func TestLoadFillsMissingFieldsWithDefaults(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	if _, err := repo.db.ExecContext(ctx, `
INSERT INTO platform_settings (id, payload) VALUES (1, '{"generation":{"ramp_up_seconds":0},"audit":{"page_size":777}}'::jsonb)
`); err != nil {
		t.Fatalf("insert partial payload: %v", err)
	}

	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.SSH != domainsettings.Defaults().SSH {
		t.Fatalf("ssh = %+v, want defaults", loaded.SSH)
	}
	if loaded.Retention.GitLabRuns != domainsettings.Defaults().Retention.GitLabRuns {
		t.Fatalf("gitlab retention = %+v", loaded.Retention.GitLabRuns)
	}
}

func TestRepositoryWithoutDatabaseIsUnavailable(t *testing.T) {
	repo := NewRepository(nil)
	ctx := context.Background()

	if _, err := repo.Load(ctx); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("load: %v", err)
	}
	if _, err := repo.Save(ctx, domainsettings.Defaults()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("save: %v", err)
	}
}

func TestSettingsSavedBeforeLeasesLoadLeaseDefaults(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	if _, err := repo.db.ExecContext(ctx, `
INSERT INTO platform_settings (id, payload) VALUES (1, '{"generation":{"smooth_start":true,"ramp_up_seconds":5}}'::jsonb)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	defaults := domainsettings.Defaults().Generation
	if loaded.Generation.LeaseTTL != defaults.LeaseTTL || loaded.Generation.LeaseRenew != defaults.LeaseRenew {
		t.Fatalf("generation = %+v, want lease defaults for a payload saved before leases existed", loaded.Generation)
	}
	if loaded.Generation.RampUp != 5*time.Second {
		t.Fatalf("ramp up = %s, want the stored value kept", loaded.Generation.RampUp)
	}
}
