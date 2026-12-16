package identity

import (
	"context"
	"time"
)

type User struct {
	ID              int64
	Username        string
	Roles           []string
	Active          bool
	AvatarUpdatedAt time.Time
}

func (u User) HasRole(role string) bool {
	for _, item := range u.Roles {
		if item == role {
			return true
		}
	}
	return false
}

func (u User) Known() bool {
	return u.ID != 0 || u.Username != ""
}

type Actor struct {
	User       User
	RemoteAddr string
	UserAgent  string
}

type actorKey struct{}

func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func ActorFrom(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorKey{}).(Actor)
	return actor, ok
}

func UserFrom(ctx context.Context) (User, bool) {
	actor, ok := ActorFrom(ctx)
	if !ok || !actor.User.Known() {
		return User{}, false
	}
	return actor.User, true
}
