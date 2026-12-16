package apitoken

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	"epsgen/internal/domain/apitoken"
)

func TestRepositoryLifecycle(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "api_tokens")
	repo := NewRepository(db)
	ctx := context.Background()
	ownerID := pgtest.User(t, db, "token-owner")
	strangerID := pgtest.User(t, db, "token-stranger")

	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	stored, err := repo.Create(ctx, apitoken.Token{OwnerUserID: ownerID, Name: "claude", Hint: "eps_abcdefgh", ExpiresAt: &expires}, "hash-1", 2)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if stored.ID == 0 || stored.ExpiresAt == nil || !stored.ExpiresAt.Equal(expires) || stored.LastUsedAt != nil {
		t.Fatalf("stored = %+v", stored)
	}
	if _, err := repo.Create(ctx, apitoken.Token{OwnerUserID: ownerID, Name: "ci", Hint: "eps_2"}, "hash-2", 2); err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := repo.Create(ctx, apitoken.Token{OwnerUserID: ownerID, Name: "third", Hint: "eps_3"}, "hash-3", 2); !errors.Is(err, apitoken.ErrLimitReached) {
		t.Fatalf("over limit = %v", err)
	}
	if _, err := repo.Create(ctx, apitoken.Token{OwnerUserID: 999999, Name: "ghost", Hint: "eps_4"}, "hash-4", 2); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown owner = %v", err)
	}

	items, err := repo.List(ctx, ownerID)
	if err != nil || len(items) != 2 {
		t.Fatalf("list = %+v, %v", items, err)
	}
	if others, _ := repo.List(ctx, strangerID); len(others) != 0 {
		t.Fatalf("stranger sees %d tokens", len(others))
	}

	token, user, err := repo.Resolve(ctx, "hash-1")
	if err != nil || token.ID != stored.ID || user.ID != ownerID || user.Username != "token-owner" || !user.Active || len(user.Roles) == 0 {
		t.Fatalf("resolve = %+v %+v %v", token, user, err)
	}
	if _, _, err := repo.Resolve(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("resolve missing = %v", err)
	}

	used := time.Now().UTC().Truncate(time.Microsecond)
	if err := repo.Touch(ctx, stored.ID, used); err != nil {
		t.Fatalf("touch: %v", err)
	}
	token, _, _ = repo.Resolve(ctx, "hash-1")
	if token.LastUsedAt == nil || !token.LastUsedAt.Equal(used) {
		t.Fatalf("last used = %v, want %v", token.LastUsedAt, used)
	}

	if _, err := repo.Delete(ctx, strangerID, stored.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger delete = %v", err)
	}
	removed, err := repo.Delete(ctx, ownerID, stored.ID)
	if err != nil || removed.Name != "claude" {
		t.Fatalf("delete = %+v, %v", removed, err)
	}
	if _, _, err := repo.Resolve(ctx, "hash-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("resolve after delete = %v", err)
	}
}

func TestRepositoryWithoutDatabase(t *testing.T) {
	repo := NewRepository(nil)
	if _, err := repo.List(context.Background(), 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("list = %v", err)
	}
	if _, _, err := repo.Resolve(context.Background(), "x"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("resolve = %v", err)
	}
}
