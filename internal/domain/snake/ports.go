package snake

import (
	"context"
	"time"
)

type Repository interface {
	Ready() error
	CreateSession(ctx context.Context, session Session) error
	Session(ctx context.Context, id string, userID int64) (Session, error)
	Complete(ctx context.Context, sessionID string, userID int64, score int, at time.Time) error
	Best(ctx context.Context, userID int64) (Leader, error)
	Leaders(ctx context.Context, limit int) ([]Leader, error)
}
