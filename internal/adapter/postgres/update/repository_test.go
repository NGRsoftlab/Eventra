package update

import (
	"context"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	domainupdate "epsgen/internal/domain/update"
	"epsgen/internal/hostupdate"
)

func TestStateRoundTrip(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "platform_update_state")
	repo := NewRepository(db)
	ctx := context.Background()
	state := domainupdate.CheckState{
		CurrentVersion: "1.0.1",
		Available:      &hostupdate.Release{Version: "1.0.2", Title: "Eventra 1.0.2"},
		LastCheckedAt:  time.Now().UTC().Truncate(time.Second),
	}
	if err := repo.Save(ctx, state); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Available == nil || loaded.Available.Version != "1.0.2" || !loaded.LastCheckedAt.Equal(state.LastCheckedAt) {
		t.Fatalf("loaded = %+v", loaded)
	}
}
