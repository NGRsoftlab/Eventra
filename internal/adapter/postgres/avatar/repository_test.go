package avatar

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainavatar "epsgen/internal/domain/avatar"
)

func TestRepositorySaveReadDelete(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "user_avatars")
	repo := NewRepository(db)
	ctx := context.Background()
	userID := pgtest.User(t, db, "avatar-owner")

	stored, err := repo.Save(ctx, domainavatar.Avatar{UserID: userID, MIME: "image/jpeg", Image: []byte{1, 2, 3}})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if stored.UpdatedAt.IsZero() || len(stored.Image) != 3 {
		t.Fatalf("unexpected stored avatar: %+v", stored)
	}
	if got := userAvatarVersion(t, db, userID); !got.Equal(stored.UpdatedAt) {
		t.Fatalf("app_users.avatar_updated_at = %v, want %v", got, stored.UpdatedAt)
	}

	replaced, err := repo.Save(ctx, domainavatar.Avatar{UserID: userID, MIME: "image/jpeg", Image: []byte{9}})
	if err != nil {
		t.Fatalf("save again: %v", err)
	}
	if len(replaced.Image) != 1 {
		t.Fatalf("image was not replaced: %+v", replaced)
	}

	loaded, err := repo.ByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("by user id: %v", err)
	}
	if loaded.MIME != "image/jpeg" || len(loaded.Image) != 1 {
		t.Fatalf("unexpected loaded avatar: %+v", loaded)
	}

	if err := repo.Delete(ctx, userID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.ByUserID(ctx, userID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("read after delete = %v, want not found", err)
	}
	if err := repo.Delete(ctx, userID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete = %v, want not found", err)
	}
}

func TestRepositoryRejectsUnknownUser(t *testing.T) {
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "user_avatars")
	repo := NewRepository(db)

	_, err := repo.Save(context.Background(),
		domainavatar.Avatar{UserID: 999999, MIME: "image/jpeg", Image: []byte{1}})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("save for a missing user = %v, want not found", err)
	}
}

func TestRepositoryWithoutDatabase(t *testing.T) {
	repo := NewRepository(nil)
	ctx := context.Background()
	if err := repo.Ready(); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("ready = %v, want unavailable", err)
	}
	if _, err := repo.Save(ctx, domainavatar.Avatar{UserID: 1}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("save = %v, want unavailable", err)
	}
	if _, err := repo.ByUserID(ctx, 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("by user id = %v, want unavailable", err)
	}
	if err := repo.Delete(ctx, 1); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("delete = %v, want unavailable", err)
	}
}

func userAvatarVersion(t *testing.T, db *sql.DB, userID int64) time.Time {
	t.Helper()
	var value sql.NullTime
	err := db.QueryRowContext(context.Background(),
		`SELECT avatar_updated_at FROM app_users WHERE id = $1`, userID).Scan(&value)
	if err != nil {
		t.Fatalf("read avatar version: %v", err)
	}
	if !value.Valid {
		t.Fatalf("avatar_updated_at is null for user %d", userID)
	}
	return value.Time
}
