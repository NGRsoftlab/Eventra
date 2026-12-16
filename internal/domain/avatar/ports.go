package avatar

import "context"

type Repository interface {
	Ready() error
	Save(ctx context.Context, item Avatar) (Avatar, error)
	ByUserID(ctx context.Context, userID int64) (Avatar, error)
	Delete(ctx context.Context, userID int64) error
}
