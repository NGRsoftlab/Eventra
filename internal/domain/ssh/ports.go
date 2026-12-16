package ssh

import (
	"context"

	"epsgen/internal/sshclient"
)

type Repository interface {
	Ready() error
	ListHosts(ctx context.Context, owner int64) ([]Host, error)
	Host(ctx context.Context, owner int64, id int64) (Host, error)
	Target(ctx context.Context, owner int64, id int64) (sshclient.Target, Host, error)
	InsertHost(ctx context.Context, host Host) (Host, error)
	UpdateHost(ctx context.Context, owner int64, id int64, host Host) (Host, error)
	DeleteHost(ctx context.Context, owner int64, id int64) error
	ListKnownHosts(ctx context.Context, owner int64) ([]KnownHost, error)
	DeleteKnownHost(ctx context.Context, owner int64, id int64) error
}

type Connector interface {
	Dial(ctx context.Context, target sshclient.Target, actor sshclient.Actor) (*sshclient.Connection, error)
}

type Sessions interface {
	Open(ctx context.Context, request sshclient.OpenRequest) (*sshclient.Session, error)
	List(owner int64) []sshclient.SessionInfo
	Get(id string, owner int64) (*sshclient.Session, error)
	Close(id string, owner int64, reason string) error
}
