package settings

import "context"

type Repository interface {
	Load(ctx context.Context) (Settings, error)
	Save(ctx context.Context, settings Settings) (Settings, error)
}
