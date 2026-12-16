package users

import (
	"context"
	"database/sql"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
)

type Directory struct {
	repo *Repository
}

func NewDirectory(db *sql.DB) *Directory {
	return &Directory{repo: NewRepository(db)}
}

func (d *Directory) List(ctx context.Context) ([]identity.User, error) {
	accounts, err := d.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	users := make([]identity.User, 0, len(accounts))
	for _, account := range accounts {
		users = append(users, account.User)
	}
	return users, nil
}

func (d *Directory) ByID(ctx context.Context, id int64) (identity.User, error) {
	users, err := d.List(ctx)
	if err != nil {
		return identity.User{}, err
	}
	for _, user := range users {
		if user.ID == id {
			return user, nil
		}
	}
	return identity.User{}, domain.ErrNotFound
}
