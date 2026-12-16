package snake

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainsnake "epsgen/internal/domain/snake"
)

func TestRepositoryLeaderboard(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "snake_sessions", "snake_scores")
	repo := NewRepository(db)
	ctx := context.Background()
	aliceID := pgtest.User(t, db, "snake-alice")
	bobID := pgtest.User(t, db, "snake-bob")
	carolID := pgtest.User(t, db, "snake-carol")
	first := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	second := first.Add(time.Minute)

	complete := func(id string, userID int64, score int, at time.Time) {
		t.Helper()
		session := domainsnake.Session{ID: id, UserID: userID, Seed: 42, CreatedAt: at.Add(-time.Minute)}
		if err := repo.CreateSession(ctx, session); err != nil {
			t.Fatalf("create session: %v", err)
		}
		if err := repo.Complete(ctx, id, userID, score, at); err != nil {
			t.Fatalf("complete: %v", err)
		}
	}
	complete("alice-run", aliceID, 100, first)
	complete("bob-run", bobID, 200, second)
	complete("carol-run", carolID, 100, second)
	complete("alice-low-run", aliceID, 20, second)

	best, err := repo.Best(ctx, aliceID)
	if err != nil || best.Score != 100 || !best.UpdatedAt.Equal(first) || best.Rank != 2 {
		t.Fatalf("best = %+v, %v", best, err)
	}
	leaders, err := repo.Leaders(ctx, 2)
	if err != nil || len(leaders) != 2 {
		t.Fatalf("leaders = %+v, %v", leaders, err)
	}
	if leaders[0].UserID != bobID || leaders[0].Rank != 1 || leaders[1].UserID != aliceID || leaders[1].Rank != 2 {
		t.Fatalf("leaders = %+v", leaders)
	}
	stored, err := repo.Session(ctx, "alice-run", aliceID)
	if err != nil || stored.Seed != 42 || stored.CompletedAt == nil || !stored.CompletedAt.Equal(first) {
		t.Fatalf("session = %+v, %v", stored, err)
	}
	if _, err := repo.Session(ctx, "alice-run", bobID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign session = %v", err)
	}
	if err := repo.Complete(ctx, "alice-run", aliceID, 200, second); !errors.Is(err, domainsnake.ErrSessionDone) {
		t.Fatalf("second completion = %v", err)
	}
	if err := repo.CreateSession(ctx, domainsnake.Session{ID: "ghost", UserID: 999999}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user = %v", err)
	}
}

func TestRepositoryWithoutDatabase(t *testing.T) {
	repo := NewRepository(nil)
	ctx := context.Background()
	if err := repo.CreateSession(ctx, domainsnake.Session{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("create session = %v", err)
	}
	if _, err := repo.Session(ctx, "x", 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("session = %v", err)
	}
	if err := repo.Complete(ctx, "x", 1, 10, time.Now()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("complete = %v", err)
	}
	if _, err := repo.Best(ctx, 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("best = %v", err)
	}
	if _, err := repo.Leaders(ctx, 10); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("leaders = %v", err)
	}
}
