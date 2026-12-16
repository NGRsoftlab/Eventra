package apitoken

import (
	"context"
	"time"

	"epsgen/internal/domain/identity"
)

type Repository interface {
	Ready() error
	List(ctx context.Context, ownerUserID int64) ([]Token, error)
	Create(ctx context.Context, token Token, hash string, limit int) (Token, error)
	Delete(ctx context.Context, ownerUserID int64, id int64) (Token, error)
	Resolve(ctx context.Context, hash string) (Token, identity.User, error)
	Touch(ctx context.Context, id int64, at time.Time) error
}
