package snake

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainsnake "epsgen/internal/domain/snake"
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

func (r *Repository) CreateSession(ctx context.Context, session domainsnake.Session) error {
	if err := r.Ready(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO snake_sessions (id, user_id, seed, created_at)
VALUES ($1, $2, $3, $4)
`, session.ID, session.UserID, int64(session.Seed), session.CreatedAt)
	return storageError(err)
}

func (r *Repository) Session(ctx context.Context, id string, userID int64) (domainsnake.Session, error) {
	if err := r.Ready(); err != nil {
		return domainsnake.Session{}, err
	}
	var (
		item      domainsnake.Session
		seed      int64
		completed sql.NullTime
	)
	err := r.db.QueryRowContext(ctx, `
SELECT id, user_id, seed, created_at, completed_at
FROM snake_sessions
WHERE id = $1 AND user_id = $2
`, id, userID).Scan(&item.ID, &item.UserID, &seed, &item.CreatedAt, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return domainsnake.Session{}, domain.ErrNotFound
	}
	if err != nil {
		return domainsnake.Session{}, domain.Internal(err)
	}
	item.Seed = uint32(seed)
	if completed.Valid {
		item.CompletedAt = &completed.Time
	}
	return item, nil
}

func (r *Repository) Complete(ctx context.Context, sessionID string, userID int64, score int, at time.Time) error {
	if err := r.Ready(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
UPDATE snake_sessions
SET completed_at = $3
WHERE id = $1 AND user_id = $2 AND completed_at IS NULL
`, sessionID, userID, at)
	if err != nil {
		return storageError(err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if changed != 1 {
		return domainsnake.ErrSessionDone
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO snake_scores (user_id, score, updated_at)
SELECT $1, $2, $3 WHERE $2 > 0
ON CONFLICT (user_id) DO UPDATE
SET score = greatest(snake_scores.score, EXCLUDED.score),
    updated_at = CASE
        WHEN EXCLUDED.score > snake_scores.score THEN EXCLUDED.updated_at
        ELSE snake_scores.updated_at
    END
`, userID, score, at)
	if err != nil {
		return storageError(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) Best(ctx context.Context, userID int64) (domainsnake.Leader, error) {
	if err := r.Ready(); err != nil {
		return domainsnake.Leader{}, err
	}
	var item domainsnake.Leader
	err := r.db.QueryRowContext(ctx, `
SELECT s.user_id, u.username, s.score, s.updated_at,
       (SELECT count(*) + 1 FROM snake_scores higher WHERE higher.score > s.score)
FROM snake_scores s
JOIN app_users u ON u.id = s.user_id
WHERE s.user_id = $1
`, userID).Scan(&item.UserID, &item.Username, &item.Score, &item.UpdatedAt, &item.Rank)
	if errors.Is(err, sql.ErrNoRows) {
		return domainsnake.Leader{}, nil
	}
	if err != nil {
		return domainsnake.Leader{}, domain.Internal(err)
	}
	return item, nil
}

func (r *Repository) Leaders(ctx context.Context, limit int) ([]domainsnake.Leader, error) {
	if err := r.Ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT s.user_id, u.username, s.score, s.updated_at,
       rank() OVER (ORDER BY s.score DESC)
FROM snake_scores s
JOIN app_users u ON u.id = s.user_id
ORDER BY s.score DESC, s.updated_at ASC, s.user_id ASC
LIMIT $1
`, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	items := []domainsnake.Leader{}
	for rows.Next() {
		var item domainsnake.Leader
		if err := rows.Scan(&item.UserID, &item.Username, &item.Score, &item.UpdatedAt, &item.Rank); err != nil {
			return nil, domain.Internal(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return items, nil
}

func storageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code {
		case "23503":
			return domain.ErrNotFound
		case "23505":
			return domain.ErrAlreadyExists
		}
	}
	return domain.Internal(err)
}
