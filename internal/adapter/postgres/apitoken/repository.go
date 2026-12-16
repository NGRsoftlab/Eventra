package apitoken

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	"epsgen/internal/domain/apitoken"
	"epsgen/internal/domain/identity"
)

const tokenColumns = `id, owner_user_id, name, token_hint, expires_at, last_used_at, created_at`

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

func (r *Repository) List(ctx context.Context, ownerUserID int64) ([]apitoken.Token, error) {
	if err := r.Ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+tokenColumns+`
FROM api_tokens
WHERE owner_user_id = $1
ORDER BY created_at DESC, id DESC
`, ownerUserID)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []apitoken.Token{}
	for rows.Next() {
		item, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) Create(ctx context.Context, token apitoken.Token, hash string, limit int) (apitoken.Token, error) {
	if err := r.Ready(); err != nil {
		return apitoken.Token{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO api_tokens (owner_user_id, name, token_hash, token_hint, expires_at)
SELECT $1, $2, $3, $4, $5
WHERE (SELECT count(*) FROM api_tokens WHERE owner_user_id = $1) < $6
RETURNING `+tokenColumns+`
`, token.OwnerUserID, token.Name, hash, token.Hint, nullableTime(token.ExpiresAt), limit)
	stored, err := readToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return apitoken.Token{}, apitoken.ErrLimitReached
	}
	return stored, storageError(err)
}

func (r *Repository) Delete(ctx context.Context, ownerUserID int64, id int64) (apitoken.Token, error) {
	if err := r.Ready(); err != nil {
		return apitoken.Token{}, err
	}
	row := r.db.QueryRowContext(ctx, `
DELETE FROM api_tokens
WHERE id = $1 AND owner_user_id = $2
RETURNING `+tokenColumns+`
`, id, ownerUserID)
	return scanToken(row)
}

func (r *Repository) Resolve(ctx context.Context, hash string) (apitoken.Token, identity.User, error) {
	if err := r.Ready(); err != nil {
		return apitoken.Token{}, identity.User{}, err
	}
	var (
		token      apitoken.Token
		user       identity.User
		expiresAt  sql.NullTime
		lastUsedAt sql.NullTime
		avatarAt   sql.NullTime
		roles      []string
	)
	err := r.db.QueryRowContext(ctx, `
SELECT t.id, t.owner_user_id, t.name, t.token_hint, t.expires_at, t.last_used_at, t.created_at,
       u.id, u.username, u.roles, u.active, u.avatar_updated_at
FROM api_tokens t
JOIN app_users u ON u.id = t.owner_user_id
WHERE t.token_hash = $1
`, hash).Scan(
		&token.ID, &token.OwnerUserID, &token.Name, &token.Hint, &expiresAt, &lastUsedAt, &token.CreatedAt,
		&user.ID, &user.Username, pq.Array(&roles), &user.Active, &avatarAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return apitoken.Token{}, identity.User{}, domain.ErrNotFound
	}
	if err != nil {
		return apitoken.Token{}, identity.User{}, domain.Internal(err)
	}
	token.ExpiresAt = timePointer(expiresAt)
	token.LastUsedAt = timePointer(lastUsedAt)
	user.Roles = roles
	if avatarAt.Valid {
		user.AvatarUpdatedAt = avatarAt.Time
	}
	return token, user, nil
}

func (r *Repository) Touch(ctx context.Context, id int64, at time.Time) error {
	if err := r.Ready(); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `
UPDATE api_tokens
SET last_used_at = $2
WHERE id = $1
`, id, at); err != nil {
		return domain.Internal(err)
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanToken(row scanner) (apitoken.Token, error) {
	item, err := readToken(row)
	return item, storageError(err)
}

func readToken(row scanner) (apitoken.Token, error) {
	var (
		item       apitoken.Token
		expiresAt  sql.NullTime
		lastUsedAt sql.NullTime
	)
	if err := row.Scan(&item.ID, &item.OwnerUserID, &item.Name, &item.Hint, &expiresAt, &lastUsedAt,
		&item.CreatedAt); err != nil {
		return apitoken.Token{}, err
	}
	item.ExpiresAt = timePointer(expiresAt)
	item.LastUsedAt = timePointer(lastUsedAt)
	return item, nil
}

func storageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23503" {
		return domain.ErrNotFound
	}
	return domain.Internal(err)
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}

func timePointer(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	at := value.Time
	return &at
}
