package apitoken

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/apitoken"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
)

type fakeRepository struct {
	ready   error
	nextID  int64
	tokens  map[int64]apitoken.Token
	hashes  map[string]int64
	users   map[int64]identity.User
	touches int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		tokens: map[int64]apitoken.Token{},
		hashes: map[string]int64{},
		users:  map[int64]identity.User{},
	}
}

func (f *fakeRepository) Ready() error {
	return f.ready
}

func (f *fakeRepository) List(_ context.Context, owner int64) ([]apitoken.Token, error) {
	var result []apitoken.Token
	for _, item := range f.tokens {
		if item.OwnerUserID == owner {
			result = append(result, item)
		}
	}
	return result, nil
}

func (f *fakeRepository) Create(_ context.Context, token apitoken.Token, hash string, limit int) (apitoken.Token, error) {
	owned, _ := f.List(context.Background(), token.OwnerUserID)
	if len(owned) >= limit {
		return apitoken.Token{}, apitoken.ErrLimitReached
	}
	f.nextID++
	token.ID = f.nextID
	token.CreatedAt = time.Now()
	f.tokens[token.ID] = token
	f.hashes[hash] = token.ID
	return token, nil
}

func (f *fakeRepository) Delete(_ context.Context, owner int64, id int64) (apitoken.Token, error) {
	item, ok := f.tokens[id]
	if !ok || item.OwnerUserID != owner {
		return apitoken.Token{}, domain.ErrNotFound
	}
	delete(f.tokens, id)
	for hash, tokenID := range f.hashes {
		if tokenID == id {
			delete(f.hashes, hash)
		}
	}
	return item, nil
}

func (f *fakeRepository) Resolve(_ context.Context, hash string) (apitoken.Token, identity.User, error) {
	id, ok := f.hashes[hash]
	if !ok {
		return apitoken.Token{}, identity.User{}, domain.ErrNotFound
	}
	item := f.tokens[id]
	return item, f.users[item.OwnerUserID], nil
}

func (f *fakeRepository) Touch(_ context.Context, id int64, at time.Time) error {
	item := f.tokens[id]
	item.LastUsedAt = &at
	f.tokens[id] = item
	f.touches++
	return nil
}

type recorder struct {
	events []audit.Event
}

func (r *recorder) Record(_ context.Context, event audit.Event) {
	r.events = append(r.events, event)
}

func (r *recorder) RecordFailure(_ context.Context, event audit.Event, _ error) {
	r.events = append(r.events, event)
}

func userContext(user identity.User) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{User: user})
}

func TestCreateListAndRevoke(t *testing.T) {
	repo := newFakeRepository()
	trail := &recorder{}
	service := New(repo, trail, Options{})
	alice := identity.User{ID: 1, Username: "alice", Roles: []string{"operator"}, Active: true}
	repo.users[alice.ID] = alice
	ctx := userContext(alice)

	issued, err := service.Create(ctx, "claude", 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !apitoken.Plausible(issued.Secret) || issued.Token.Hint != apitoken.Hint(issued.Secret) {
		t.Fatalf("issued = %+v", issued)
	}
	if _, stored := repo.hashes[issued.Secret]; stored {
		t.Fatal("the secret itself must never be stored")
	}
	items, err := service.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("list = %v, %v", items, err)
	}
	user, ok := service.AuthenticateBearer(context.Background(), issued.Secret)
	if !ok || user.Username != "alice" {
		t.Fatalf("authenticate = %+v, %v", user, ok)
	}

	bob := identity.User{ID: 2, Username: "bob", Active: true}
	if err := service.Delete(userContext(bob), issued.Token.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign revoke = %v, want not found", err)
	}
	if err := service.Delete(ctx, issued.Token.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, ok := service.AuthenticateBearer(context.Background(), issued.Secret); ok {
		t.Fatal("revoked token must not authenticate")
	}
	if len(trail.events) != 2 || trail.events[0].Action != "profile.api_token.create" ||
		trail.events[1].Action != "profile.api_token.delete" {
		t.Fatalf("audit = %+v", trail.events)
	}
}

func TestAuthenticateRejectsExpiredInactiveAndForeign(t *testing.T) {
	repo := newFakeRepository()
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	clock := now
	service := New(repo, nil, Options{Now: func() time.Time { return clock }})
	alice := identity.User{ID: 1, Username: "alice", Active: true}
	repo.users[alice.ID] = alice
	issued, err := service.Create(userContext(alice), "weekly", 7)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, ok := service.AuthenticateBearer(context.Background(), "eps_unknown"); ok {
		t.Fatal("unknown token authenticated")
	}
	if _, ok := service.AuthenticateBearer(context.Background(), "session-cookie-value"); ok {
		t.Fatal("non-token string authenticated")
	}

	if _, ok := service.AuthenticateBearer(context.Background(), issued.Secret); !ok {
		t.Fatal("fresh token rejected")
	}
	if _, ok := service.AuthenticateBearer(context.Background(), issued.Secret); !ok || repo.touches != 1 {
		t.Fatalf("second use within the touch interval: touches = %d, want 1", repo.touches)
	}

	repo.users[alice.ID] = identity.User{ID: 1, Username: "alice", Active: false}
	if _, ok := service.AuthenticateBearer(context.Background(), issued.Secret); ok {
		t.Fatal("token of a deactivated user authenticated")
	}
	repo.users[alice.ID] = alice

	clock = now.Add(8 * 24 * time.Hour)
	if _, ok := service.AuthenticateBearer(context.Background(), issued.Secret); ok {
		t.Fatal("expired token authenticated")
	}
}

func TestAccountRequired(t *testing.T) {
	repo := newFakeRepository()
	service := New(repo, nil, Options{})
	if _, err := service.Create(context.Background(), "x", 0); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("anonymous create = %v", err)
	}
	if _, err := service.Create(userContext(identity.User{Username: "anonymous"}), "x", 0); !errors.Is(err, apitoken.ErrNoAccount) {
		t.Fatalf("auth disabled create = %v", err)
	}
	repo.ready = domain.ErrUnavailable
	if _, err := service.List(userContext(identity.User{ID: 1})); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("list without storage = %v", err)
	}
	if _, ok := service.AuthenticateBearer(context.Background(), "eps_anything"); ok {
		t.Fatal("authenticated without storage")
	}
}

func TestLimitPerUser(t *testing.T) {
	repo := newFakeRepository()
	service := New(repo, nil, Options{})
	ctx := userContext(identity.User{ID: 1, Username: "alice", Active: true})
	for range apitoken.MaxPerUser {
		if _, err := service.Create(ctx, "t", 0); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	if _, err := service.Create(ctx, "one too many", 0); !errors.Is(err, apitoken.ErrLimitReached) {
		t.Fatalf("over limit = %v", err)
	}
}
