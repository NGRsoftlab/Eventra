package snake

import (
	"context"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainsnake "epsgen/internal/domain/snake"
)

type Options struct {
	Now func() time.Time
}

type Service struct {
	repo domainsnake.Repository
	now  func() time.Time
}

func New(repo domainsnake.Repository, options Options) *Service {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Service{repo: repo, now: now}
}

func (s *Service) Get(ctx context.Context) (domainsnake.Board, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return domainsnake.Board{}, err
	}
	return s.board(ctx, caller.ID)
}

func (s *Service) Start(ctx context.Context) (domainsnake.Session, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return domainsnake.Session{}, err
	}
	session, err := domainsnake.NewSession(caller.ID, s.now())
	if err != nil {
		return domainsnake.Session{}, domain.Internal(err)
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return domainsnake.Session{}, err
	}
	return session, nil
}

func (s *Service) Submit(ctx context.Context, sessionID string, ticks int, moves []domainsnake.Move) (domainsnake.Board, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return domainsnake.Board{}, err
	}
	now := s.now().UTC()
	session, err := s.repo.Session(ctx, sessionID, caller.ID)
	if err != nil {
		return domainsnake.Board{}, err
	}
	if session.CompletedAt != nil || now.Before(session.CreatedAt) || now.Sub(session.CreatedAt) > domainsnake.SessionTTL {
		return domainsnake.Board{}, domainsnake.ErrSessionDone
	}
	score, err := domainsnake.Replay(session.Seed, ticks, moves)
	if err != nil {
		return domainsnake.Board{}, err
	}
	if err := s.repo.Complete(ctx, session.ID, caller.ID, score, now); err != nil {
		return domainsnake.Board{}, err
	}
	return s.board(ctx, caller.ID)
}

func (s *Service) board(ctx context.Context, userID int64) (domainsnake.Board, error) {
	best, err := s.repo.Best(ctx, userID)
	if err != nil {
		return domainsnake.Board{}, err
	}
	leaders, err := s.repo.Leaders(ctx, domainsnake.LeaderboardSize)
	if err != nil {
		return domainsnake.Board{}, err
	}
	return domainsnake.Board{UserID: userID, BestScore: best.Score, Rank: best.Rank, Leaders: leaders}, nil
}

func (s *Service) account(ctx context.Context) (identity.User, error) {
	if err := s.repo.Ready(); err != nil {
		return identity.User{}, err
	}
	caller, ok := identity.UserFrom(ctx)
	if !ok {
		return identity.User{}, domain.ErrUnauthorized
	}
	if caller.ID <= 0 {
		return identity.User{}, domainsnake.ErrNoAccount
	}
	return caller, nil
}
