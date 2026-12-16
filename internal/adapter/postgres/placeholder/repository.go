package placeholder

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainplaceholder "epsgen/internal/domain/placeholder"
)

const columns = `id, name, category, description, rule, created_at, updated_at`

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) List(ctx context.Context) ([]domainplaceholder.Rule, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+columns+`
FROM placeholder_rules
ORDER BY name
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainplaceholder.Rule{}
	for rows.Next() {
		item, err := scanRule(rows)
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

func (r *Repository) Insert(ctx context.Context, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	if err := r.ready(); err != nil {
		return domainplaceholder.Rule{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO placeholder_rules (name, category, description, rule)
VALUES ($1, $2, $3, $4::jsonb)
RETURNING `+columns, rule.Name, rule.Category, rule.Description, ruleJSON(rule))
	return scanRule(row)
}

func (r *Repository) Update(ctx context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	if err := r.ready(); err != nil {
		return domainplaceholder.Rule{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE placeholder_rules
SET name = $2,
    category = $3,
    description = $4,
    rule = $5::jsonb
WHERE id = $1
RETURNING `+columns, id, rule.Name, rule.Category, rule.Description, ruleJSON(rule))
	return scanRule(row)
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM placeholder_rules WHERE id = $1`, id)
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
	return nil
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

func ruleJSON(rule domainplaceholder.Rule) string {
	raw := string(rule.Rule)
	if strings.TrimSpace(raw) == "" {
		return `{}`
	}
	return raw
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRule(source scanner) (domainplaceholder.Rule, error) {
	var item domainplaceholder.Rule
	var raw []byte
	err := source.Scan(&item.ID, &item.Name, &item.Category, &item.Description, &raw, &item.CreatedAt, &item.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainplaceholder.Rule{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainplaceholder.Rule{}, domain.ErrAlreadyExists
		}
		return domainplaceholder.Rule{}, domain.Internal(err)
	}
	item.Rule = append(item.Rule[:0], raw...)
	return item, nil
}
