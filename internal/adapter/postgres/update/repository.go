package update

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"epsgen/internal/domain"
	domainupdate "epsgen/internal/domain/update"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Load(ctx context.Context) (domainupdate.CheckState, error) {
	if err := r.ready(); err != nil {
		return domainupdate.CheckState{}, err
	}
	var payload []byte
	err := r.db.QueryRowContext(ctx, `SELECT payload FROM platform_update_state WHERE id = 1`).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return domainupdate.CheckState{}, nil
	}
	if err != nil {
		return domainupdate.CheckState{}, domain.Internal(err)
	}
	var state domainupdate.CheckState
	if err := json.Unmarshal(payload, &state); err != nil {
		return domainupdate.CheckState{}, domain.Internal(err)
	}
	return state, nil
}

func (r *Repository) Save(ctx context.Context, state domainupdate.CheckState) error {
	if err := r.ready(); err != nil {
		return err
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return domain.Internal(err)
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO platform_update_state (id, payload, updated_at) VALUES (1, $1, now())
ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()
`, payload)
	if err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}
