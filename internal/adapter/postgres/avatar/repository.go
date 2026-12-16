package avatar

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainavatar "epsgen/internal/domain/avatar"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

func (r *Repository) Save(ctx context.Context, item domainavatar.Avatar) (domainavatar.Avatar, error) {
	if err := r.Ready(); err != nil {
		return domainavatar.Avatar{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainavatar.Avatar{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
INSERT INTO user_avatars (user_id, mime, image, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (user_id) DO UPDATE
SET mime = EXCLUDED.mime,
    image = EXCLUDED.image,
    updated_at = now()
RETURNING user_id, mime, image, updated_at
`, item.UserID, item.MIME, item.Image)
	stored, err := scanAvatar(row)
	if err != nil {
		return domainavatar.Avatar{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE app_users
SET avatar_updated_at = $2
WHERE id = $1
`, stored.UserID, stored.UpdatedAt); err != nil {
		return domainavatar.Avatar{}, domain.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return domainavatar.Avatar{}, domain.Internal(err)
	}
	return stored, nil
}

func (r *Repository) ByUserID(ctx context.Context, userID int64) (domainavatar.Avatar, error) {
	if err := r.Ready(); err != nil {
		return domainavatar.Avatar{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT user_id, mime, image, updated_at
FROM user_avatars
WHERE user_id = $1
`, userID)
	return scanAvatar(row)
}

func (r *Repository) Delete(ctx context.Context, userID int64) error {
	if err := r.Ready(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `DELETE FROM user_avatars WHERE user_id = $1`, userID)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE app_users
SET avatar_updated_at = NULL
WHERE id = $1
`, userID); err != nil {
		return domain.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAvatar(source scanner) (domainavatar.Avatar, error) {
	var item domainavatar.Avatar
	err := source.Scan(&item.UserID, &item.MIME, &item.Image, &item.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainavatar.Avatar{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23503" {
			return domainavatar.Avatar{}, domain.ErrNotFound
		}
		return domainavatar.Avatar{}, domain.Internal(err)
	}
	return item, nil
}
