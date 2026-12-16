package placeholder

import "context"

type Repository interface {
	List(ctx context.Context) ([]Rule, error)
	Insert(ctx context.Context, rule Rule) (Rule, error)
	Update(ctx context.Context, id int64, rule Rule) (Rule, error)
	Delete(ctx context.Context, id int64) error
}
