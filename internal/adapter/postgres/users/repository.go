package users

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
)

const accountColumns = `id, username, password_hash, roles, active, auth_source, avatar_updated_at, created_at, updated_at`

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) ByUsername(ctx context.Context, username string) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+accountColumns+`
FROM app_users
WHERE username = $1
`, username)
	return scanAccount(row)
}

func (r *Repository) List(ctx context.Context) ([]domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+accountColumns+`
FROM app_users
ORDER BY username
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainauth.Account{}
	for rows.Next() {
		item, err := scanAccount(rows)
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

func (r *Repository) Create(ctx context.Context, account domainauth.Account) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO app_users (username, password_hash, roles, active, auth_source)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+accountColumns, account.Username, account.PasswordHash,
		pq.Array(domainauth.NormalizeRoles(account.Roles)), account.Active,
		domainauth.NormalizeSource(account.Source))
	created, err := scanAccount(row)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainauth.Account{}, domain.ErrAlreadyExists
		}
		return domainauth.Account{}, err
	}
	return created, nil
}

func (r *Repository) UpdatePassword(ctx context.Context, id int64, passwordHash string) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE app_users
SET password_hash = $2,
    updated_at = now()
WHERE id = $1
RETURNING `+accountColumns, id, passwordHash)
	return scanAccount(row)
}

func (r *Repository) UpdateRoles(ctx context.Context, id int64, roles []string) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE app_users
SET roles = $2,
    updated_at = now()
WHERE id = $1
RETURNING `+accountColumns, id, pq.Array(domainauth.NormalizeRoles(roles)))
	return scanAccount(row)
}

func (r *Repository) SetActive(ctx context.Context, id int64, active bool) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE app_users
SET active = $2,
    updated_at = now()
WHERE id = $1
RETURNING `+accountColumns, id, active)
	return scanAccount(row)
}

func (r *Repository) Delete(ctx context.Context, id int64) (domainauth.Account, error) {
	if err := r.ready(); err != nil {
		return domainauth.Account{}, err
	}
	row := r.db.QueryRowContext(ctx, `
DELETE FROM app_users
WHERE id = $1
RETURNING `+accountColumns, id)
	return scanAccount(row)
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAccount(source scanner) (domainauth.Account, error) {
	var account domainauth.Account
	var user identity.User
	var roles pq.StringArray
	var avatarUpdatedAt sql.NullTime
	err := source.Scan(&user.ID, &user.Username, &account.PasswordHash, &roles, &user.Active,
		&account.Source, &avatarUpdatedAt, &account.CreatedAt, &account.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainauth.Account{}, domain.ErrNotFound
	case err != nil:
		return domainauth.Account{}, err
	}
	user.Roles = domainauth.NormalizeRoles(roles)
	account.Source = domainauth.NormalizeSource(account.Source)
	if avatarUpdatedAt.Valid {
		user.AvatarUpdatedAt = avatarUpdatedAt.Time
	}
	account.User = user
	return account, nil
}
