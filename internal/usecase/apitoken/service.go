package apitoken

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/apitoken"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
)

type Options struct {
	Now func() time.Time
}

type Service struct {
	repo  apitoken.Repository
	audit audit.Recorder
	now   func() time.Time
}

func New(repo apitoken.Repository, recorder audit.Recorder, options Options) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Service{repo: repo, audit: recorder, now: now}
}

func (s *Service) List(ctx context.Context) ([]apitoken.Token, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.List(ctx, caller.ID)
}

func (s *Service) Create(ctx context.Context, name string, ttlDays int) (apitoken.Issued, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return apitoken.Issued{}, err
	}
	token, err := apitoken.New(caller.ID, name, ttlDays, s.now())
	if err != nil {
		return apitoken.Issued{}, err
	}
	secret, err := apitoken.Generate()
	if err != nil {
		return apitoken.Issued{}, domain.Internal(err)
	}
	token.Hint = apitoken.Hint(secret)
	stored, err := s.repo.Create(ctx, token, apitoken.Hash(secret), apitoken.MaxPerUser)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "profile.api_token.create",
			EntityType: "api_token",
			EntityName: token.Name,
		}, err)
		return apitoken.Issued{}, err
	}
	details := map[string]any{"owner": caller.Username, "hint": stored.Hint}
	if stored.ExpiresAt != nil {
		details["expires_at"] = stored.ExpiresAt.UTC().Format(time.RFC3339)
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "profile.api_token.create",
		EntityType: "api_token",
		EntityID:   strconv.FormatInt(stored.ID, 10),
		EntityName: stored.Name,
		Details:    details,
	})
	return apitoken.Issued{Token: stored, Secret: secret}, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	caller, err := s.account(ctx)
	if err != nil {
		return err
	}
	if id <= 0 {
		return domain.ErrNotFound
	}
	removed, err := s.repo.Delete(ctx, caller.ID, id)
	if err != nil {
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "profile.api_token.delete",
		EntityType: "api_token",
		EntityID:   strconv.FormatInt(removed.ID, 10),
		EntityName: removed.Name,
		Details:    map[string]any{"owner": caller.Username, "hint": removed.Hint},
	})
	return nil
}

func (s *Service) AuthenticateBearer(ctx context.Context, secret string) (identity.User, bool) {
	secret = strings.TrimSpace(secret)
	if !apitoken.Plausible(secret) || s.repo.Ready() != nil {
		return identity.User{}, false
	}
	token, user, err := s.repo.Resolve(ctx, apitoken.Hash(secret))
	if err != nil {
		return identity.User{}, false
	}
	now := s.now().UTC()
	if token.Expired(now) || !user.Active {
		return identity.User{}, false
	}
	if token.NeedsTouch(now) {
		if err := s.repo.Touch(ctx, token.ID, now); err != nil {
			log.Printf("api tokens: touch token %d: %v", token.ID, err)
		}
	}
	return user, true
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
		return identity.User{}, apitoken.ErrNoAccount
	}
	return caller, nil
}
