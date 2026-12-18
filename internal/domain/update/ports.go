package update

import (
	"context"

	"epsgen/internal/hostupdate"
)

type Host interface {
	Status(ctx context.Context) (hostupdate.Status, error)
	Snapshots(ctx context.Context) ([]hostupdate.Snapshot, error)
	Apply(ctx context.Context, release hostupdate.Release) (hostupdate.Status, error)
	Restore(ctx context.Context, snapshotID string) (hostupdate.Status, error)
}
