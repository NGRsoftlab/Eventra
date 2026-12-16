package snake

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainsnake "epsgen/internal/domain/snake"
)

type fakeRepository struct {
	ready    error
	scores   map[int64]domainsnake.Leader
	sessions map[string]domainsnake.Session
}

func (f *fakeRepository) Ready() error {
	return f.ready
}

func (f *fakeRepository) CreateSession(_ context.Context, session domainsnake.Session) error {
	f.sessions[session.ID] = session
	return nil
}

func (f *fakeRepository) Session(_ context.Context, id string, userID int64) (domainsnake.Session, error) {
	session, ok := f.sessions[id]
	if !ok || session.UserID != userID {
		return domainsnake.Session{}, domain.ErrNotFound
	}
	return session, nil
}

func (f *fakeRepository) Complete(_ context.Context, sessionID string, userID int64, score int, at time.Time) error {
	session, err := f.Session(context.Background(), sessionID, userID)
	if err != nil {
		return err
	}
	if session.CompletedAt != nil {
		return domainsnake.ErrSessionDone
	}
	session.CompletedAt = &at
	f.sessions[sessionID] = session
	item := f.scores[userID]
	if score > 0 && score > item.Score {
		item.Score = score
		item.UpdatedAt = at
	}
	if score > 0 {
		f.scores[userID] = item
	}
	return nil
}

func (f *fakeRepository) Best(_ context.Context, userID int64) (domainsnake.Leader, error) {
	return f.scores[userID], nil
}

func (f *fakeRepository) Leaders(_ context.Context, _ int) ([]domainsnake.Leader, error) {
	items := make([]domainsnake.Leader, 0, len(f.scores))
	for _, item := range f.scores {
		items = append(items, item)
	}
	return items, nil
}

func userContext(user identity.User) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{User: user})
}

func TestSessionReplayIsVerifiedAndSingleUse(t *testing.T) {
	repo := &fakeRepository{scores: map[int64]domainsnake.Leader{}, sessions: map[string]domainsnake.Session{}}
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	service := New(repo, Options{Now: func() time.Time { return now }})
	ctx := userContext(identity.User{ID: 7, Username: "alice"})
	session, err := service.Start(ctx)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if session.UserID != 7 || repo.sessions[session.ID].Seed != session.Seed {
		t.Fatalf("session = %+v", session)
	}
	session.Seed = 1
	repo.sessions[session.ID] = session
	if _, err := service.Submit(ctx, session.ID, 1, []domainsnake.Move{{Direction: domainsnake.Left}}); !errors.Is(err, domainsnake.ErrInvalidReplay) {
		t.Fatalf("invalid replay = %v", err)
	}
	board, err := service.Submit(ctx, session.ID, 35, nil)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if board.UserID != 7 || board.BestScore != 0 || len(board.Leaders) != 0 {
		t.Fatalf("board = %+v", board)
	}
	if _, err := service.Submit(ctx, session.ID, 35, nil); !errors.Is(err, domainsnake.ErrSessionDone) {
		t.Fatalf("replay session = %v", err)
	}
}

func TestSubmitRejectsExpiredAndForeignSessions(t *testing.T) {
	repo := &fakeRepository{scores: map[int64]domainsnake.Leader{}, sessions: map[string]domainsnake.Session{}}
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	service := New(repo, Options{Now: func() time.Time { return now }})
	ctx := userContext(identity.User{ID: 7})
	repo.sessions["expired"] = domainsnake.Session{ID: "expired", UserID: 7, CreatedAt: now.Add(-domainsnake.SessionTTL - time.Second)}
	if _, err := service.Submit(ctx, "expired", 1, nil); !errors.Is(err, domainsnake.ErrSessionDone) {
		t.Fatalf("expired = %v", err)
	}
	repo.sessions["foreign"] = domainsnake.Session{ID: "foreign", UserID: 8, CreatedAt: now}
	if _, err := service.Submit(ctx, "foreign", 1, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign = %v", err)
	}
}

func TestAccountRequired(t *testing.T) {
	repo := &fakeRepository{scores: map[int64]domainsnake.Leader{}, sessions: map[string]domainsnake.Session{}}
	service := New(repo, Options{})
	if _, err := service.Get(context.Background()); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("anonymous get = %v", err)
	}
	if _, err := service.Start(userContext(identity.User{Username: "anonymous"})); !errors.Is(err, domainsnake.ErrNoAccount) {
		t.Fatalf("auth disabled start = %v", err)
	}
	repo.ready = domain.ErrUnavailable
	if _, err := service.Get(userContext(identity.User{ID: 1})); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("get without storage = %v", err)
	}
}
