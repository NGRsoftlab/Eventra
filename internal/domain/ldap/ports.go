package ldap

import "context"

type Repository interface {
	Ready() error
	Load(ctx context.Context) (Settings, error)
	Save(ctx context.Context, settings Settings) (Settings, error)
}

type Directory interface {
	Authenticate(ctx context.Context, settings Settings, username string, password string) error
	Probe(ctx context.Context, settings Settings) (ProbeResult, error)
}
