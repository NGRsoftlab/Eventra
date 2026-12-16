package template

import (
	"context"

	"epsgen/internal/render"
)

type Repository interface {
	List(ctx context.Context) ([]Template, error)
	Summaries(ctx context.Context) ([]Summary, error)
	ByName(ctx context.Context, name string) (Template, error)
	ByID(ctx context.Context, id int64) (Template, error)
	Insert(ctx context.Context, item Template) (Template, error)
	Update(ctx context.Context, id int64, item Template) (Template, error)
	Delete(ctx context.Context, id int64) error
}

type Overrides interface {
	Compiled(ctx context.Context) (render.CompiledOverrides, error)
}
