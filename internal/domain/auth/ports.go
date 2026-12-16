package auth

import "context"

type Repository interface {
	ByUsername(ctx context.Context, username string) (Account, error)
	List(ctx context.Context) ([]Account, error)
	Create(ctx context.Context, account Account) (Account, error)
	UpdatePassword(ctx context.Context, id int64, passwordHash string) (Account, error)
	UpdateRoles(ctx context.Context, id int64, roles []string) (Account, error)
	SetActive(ctx context.Context, id int64, active bool) (Account, error)
	Delete(ctx context.Context, id int64) (Account, error)
}

type Sessions interface {
	Save(session Session)
	Get(token string) (Session, bool)
	Delete(token string)
	DeleteUser(userID int64)
	Refresh(token string, account Account)
}

type Hasher interface {
	Hash(password string) (string, error)
	Compare(hash string, password string) bool
}

type Presence interface {
	Online(userID int64) bool
}

type Directory interface {
	Enabled() bool
	Authenticate(ctx context.Context, username string, password string) error
}
