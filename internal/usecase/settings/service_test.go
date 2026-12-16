package settings

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainsettings "epsgen/internal/domain/settings"
)

type fakeRepository struct {
	stored  domainsettings.Settings
	present bool
	loadErr error
	saveErr error
}

func (f *fakeRepository) Load(context.Context) (domainsettings.Settings, error) {
	if f.loadErr != nil {
		return domainsettings.Settings{}, f.loadErr
	}
	if !f.present {
		return domainsettings.Settings{}, domain.ErrNotFound
	}
	return f.stored, nil
}

func (f *fakeRepository) Save(_ context.Context, settings domainsettings.Settings) (domainsettings.Settings, error) {
	if f.saveErr != nil {
		return domainsettings.Settings{}, f.saveErr
	}
	settings.UpdatedAt = time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	f.stored = settings
	f.present = true
	return settings, nil
}

func TestLoadFallsBackToDefaultsWithoutStoredRow(t *testing.T) {
	service := New(&fakeRepository{}, nil, domainsettings.Defaults())
	service.Load(context.Background())

	if service.Current().Generation != domainsettings.Defaults().Generation {
		t.Fatalf("current = %+v", service.Current())
	}
}

func TestLoadKeepsDefaultsWhenDatabaseIsUnavailable(t *testing.T) {
	service := New(&fakeRepository{loadErr: domain.ErrUnavailable}, nil, domainsettings.Defaults())
	service.Load(context.Background())

	if _, err := service.Current().Validated(); err != nil {
		t.Fatalf("current settings are invalid: %v", err)
	}
}

func TestLoadIgnoresInvalidStoredSettings(t *testing.T) {
	stored := domainsettings.Defaults()
	stored.SSH.MaxSessionsPerUser = 0
	service := New(&fakeRepository{stored: stored, present: true}, nil, domainsettings.Defaults())
	service.Load(context.Background())

	if service.Current().SSH.MaxSessionsPerUser == 0 {
		t.Fatal("invalid stored settings were accepted")
	}
}

func TestUpdatePersistsNotifiesAndStampsTheActor(t *testing.T) {
	repo := &fakeRepository{}
	service := New(repo, nil, domainsettings.Defaults())

	var seen []domainsettings.Settings
	service.Subscribe(func(settings domainsettings.Settings) {
		seen = append(seen, settings)
	})

	next := service.Current()
	next.SSH.MaxSessionsPerUser = 3
	next.Retention.Audit = cleanup.Policy{TTL: 72 * time.Hour, Interval: 2 * time.Hour}

	ctx := identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: 7, Username: "admin"},
	})
	saved, err := service.Update(ctx, next)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if saved.UpdatedBy != "admin" || saved.UpdatedByUserID != 7 {
		t.Fatalf("actor was not stamped: %+v", saved)
	}
	if repo.stored.SSH.MaxSessionsPerUser != 3 {
		t.Fatalf("stored = %+v", repo.stored)
	}
	if service.Current().Retention.Audit.TTL != 72*time.Hour {
		t.Fatalf("current = %+v", service.Current().Retention.Audit)
	}
	if len(seen) != 2 || seen[1].SSH.MaxSessionsPerUser != 3 {
		t.Fatalf("listener calls = %+v", seen)
	}
}

func TestUpdateRejectsInvalidSettings(t *testing.T) {
	repo := &fakeRepository{}
	service := New(repo, nil, domainsettings.Defaults())

	next := service.Current()
	next.SSH.MaxSessionsPerUser = 0
	if _, err := service.Update(context.Background(), next); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("expected an invalid error, got %v", err)
	}
	if repo.present {
		t.Fatal("invalid settings were persisted")
	}
}

func TestUpdateReportsStorageFailure(t *testing.T) {
	service := New(&fakeRepository{saveErr: domain.ErrUnavailable}, nil, domainsettings.Defaults())

	if _, err := service.Update(context.Background(), service.Current()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("expected the storage error, got %v", err)
	}
}

func TestPolicyFollowsTheCurrentSettings(t *testing.T) {
	repo := &fakeRepository{}
	service := New(repo, nil, domainsettings.Defaults())
	source := service.Policy(func(r domainsettings.Retention) cleanup.Policy { return r.LoadJobRuns })

	next := service.Current()
	next.Retention.LoadJobRuns = cleanup.Policy{TTL: 24 * time.Hour, Interval: 90 * time.Minute}
	if _, err := service.Update(context.Background(), next); err != nil {
		t.Fatalf("update: %v", err)
	}
	if source() != (cleanup.Policy{TTL: 24 * time.Hour, Interval: 90 * time.Minute}) {
		t.Fatalf("policy = %+v", source())
	}
}
