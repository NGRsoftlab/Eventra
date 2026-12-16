package avatar

import (
	"context"
	"strconv"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainavatar "epsgen/internal/domain/avatar"
	"epsgen/internal/domain/identity"
	"epsgen/internal/imaging"
)

type Service struct {
	repo  domainavatar.Repository
	audit audit.Recorder
}

func New(repo domainavatar.Repository, recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, audit: recorder}
}

func (s *Service) Upload(ctx context.Context, data []byte) (domainavatar.Avatar, error) {
	caller, err := s.account(ctx)
	if err != nil {
		return domainavatar.Avatar{}, err
	}
	if len(data) == 0 {
		return domainavatar.Avatar{}, domainavatar.ErrEmptyImage
	}
	if len(data) > domainavatar.MaxUploadBytes {
		return domainavatar.Avatar{}, domainavatar.ErrImageTooLarge
	}
	picture, mime, err := imaging.Square(data, domainavatar.Size)
	if err != nil {
		return domainavatar.Avatar{}, domainavatar.ErrUnsupportedImage
	}
	stored, err := s.repo.Save(ctx, domainavatar.Avatar{UserID: caller.ID, MIME: mime, Image: picture})
	if err != nil {
		return domainavatar.Avatar{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "profile.avatar.save",
		EntityType: "user",
		EntityID:   strconv.FormatInt(caller.ID, 10),
		EntityName: caller.Username,
		Details:    map[string]any{"bytes": len(picture)},
	})
	return stored, nil
}

func (s *Service) Remove(ctx context.Context) error {
	caller, err := s.account(ctx)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, caller.ID); err != nil {
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "profile.avatar.delete",
		EntityType: "user",
		EntityID:   strconv.FormatInt(caller.ID, 10),
		EntityName: caller.Username,
	})
	return nil
}

func (s *Service) ByUserID(ctx context.Context, userID int64) (domainavatar.Avatar, error) {
	if _, err := s.caller(ctx); err != nil {
		return domainavatar.Avatar{}, err
	}
	if userID <= 0 {
		return domainavatar.Avatar{}, domain.ErrNotFound
	}
	return s.repo.ByUserID(ctx, userID)
}

func (s *Service) caller(ctx context.Context) (identity.User, error) {
	if err := s.repo.Ready(); err != nil {
		return identity.User{}, err
	}
	caller, ok := identity.UserFrom(ctx)
	if !ok {
		return identity.User{}, domain.ErrUnauthorized
	}
	return caller, nil
}

func (s *Service) account(ctx context.Context) (identity.User, error) {
	caller, err := s.caller(ctx)
	if err != nil {
		return identity.User{}, err
	}
	if caller.ID <= 0 {
		return identity.User{}, domainavatar.ErrNoAccount
	}
	return caller, nil
}
