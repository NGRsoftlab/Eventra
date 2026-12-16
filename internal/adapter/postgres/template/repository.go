package template

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
)

const (
	fullColumns    = `id, name, template_group, kind, description, body, created_at, updated_at`
	summaryColumns = `id, name, template_group, kind, description, created_at, updated_at`
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) List(ctx context.Context) ([]domaintemplate.Template, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+fullColumns+`
FROM templates
ORDER BY template_group, name
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domaintemplate.Template{}
	for rows.Next() {
		item, err := scanTemplate(rows)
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

func (r *Repository) Summaries(ctx context.Context) ([]domaintemplate.Summary, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+summaryColumns+`
FROM templates
ORDER BY template_group, name
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domaintemplate.Summary{}
	for rows.Next() {
		var item domaintemplate.Summary
		if err := rows.Scan(&item.ID, &item.Name, &item.Group, &item.Kind, &item.Description, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, domain.Internal(err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) ByName(ctx context.Context, name string) (domaintemplate.Template, error) {
	if err := r.ready(); err != nil {
		return domaintemplate.Template{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+fullColumns+`
FROM templates
WHERE name = $1
`, name)
	return scanTemplate(row)
}

func (r *Repository) ByID(ctx context.Context, id int64) (domaintemplate.Template, error) {
	if err := r.ready(); err != nil {
		return domaintemplate.Template{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+fullColumns+`
FROM templates
WHERE id = $1
`, id)
	return scanTemplate(row)
}

func (r *Repository) Insert(ctx context.Context, item domaintemplate.Template) (domaintemplate.Template, error) {
	if err := r.ready(); err != nil {
		return domaintemplate.Template{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO templates (name, template_group, kind, description, body)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+fullColumns, item.Name, normalizeGroup(item.Group), normalizeKind(item.Kind), strings.TrimSpace(item.Description), item.Body)
	return scanTemplate(row)
}

func (r *Repository) Update(ctx context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error) {
	if err := r.ready(); err != nil {
		return domaintemplate.Template{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE templates
SET name = $2,
    template_group = $3,
    kind = COALESCE(NULLIF($4, ''), kind),
    description = $5,
    body = $6
WHERE id = $1
RETURNING `+fullColumns, id, item.Name, normalizeGroup(item.Group), item.Kind, strings.TrimSpace(item.Description), item.Body)
	return scanTemplate(row)
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM templates WHERE id = $1`, id)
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

type scanner interface {
	Scan(dest ...any) error
}

func scanTemplate(source scanner) (domaintemplate.Template, error) {
	var item domaintemplate.Template
	err := source.Scan(&item.ID, &item.Name, &item.Group, &item.Kind, &item.Description, &item.Body, &item.CreatedAt, &item.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domaintemplate.Template{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domaintemplate.Template{}, domain.ErrAlreadyExists
		}
		return domaintemplate.Template{}, domain.Internal(err)
	}
	return item, nil
}

func normalizeKind(kind string) string {
	if kind == "" {
		return domaintemplate.KindEvent
	}
	return kind
}

func normalizeGroup(group string) string {
	group = strings.TrimSpace(group)
	if group == "" {
		return "default"
	}
	return group
}
