package settings

import (
	"context"
	"errors"
	"log"
	"sync"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainsettings "epsgen/internal/domain/settings"
)

type Listener func(domainsettings.Settings)

type Service struct {
	repo     domainsettings.Repository
	audit    domainaudit.Recorder
	defaults domainsettings.Settings

	mu        sync.RWMutex
	current   domainsettings.Settings
	listeners []Listener
}

func New(repo domainsettings.Repository, recorder domainaudit.Recorder, defaults domainsettings.Settings) *Service {
	if recorder == nil {
		recorder = domainaudit.NoopRecorder{}
	}
	validated, err := defaults.Validated()
	if err != nil {
		validated = domainsettings.Defaults()
	}
	return &Service{repo: repo, audit: recorder, defaults: validated, current: validated}
}

func (s *Service) Load(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	stored, err := s.repo.Load(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("epsgen: load platform settings: %v", err)
		}
		return
	}
	validated, err := stored.Validated()
	if err != nil {
		log.Printf("epsgen: stored platform settings are invalid, falling back to defaults: %v", err)
		return
	}
	s.mu.Lock()
	s.current = validated
	s.mu.Unlock()
}

func (s *Service) Current() domainsettings.Settings {
	if s == nil {
		return domainsettings.Defaults()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *Service) Defaults() domainsettings.Settings {
	if s == nil {
		return domainsettings.Defaults()
	}
	return s.defaults
}

func (s *Service) Get(ctx context.Context) (domainsettings.Settings, error) {
	return s.Current(), nil
}

func (s *Service) Update(ctx context.Context, next domainsettings.Settings) (domainsettings.Settings, error) {
	validated, err := next.Validated()
	if err != nil {
		s.audit.RecordFailure(ctx, updateEvent(next), err)
		return domainsettings.Settings{}, err
	}
	if s.repo == nil {
		return domainsettings.Settings{}, domain.ErrUnavailable
	}
	if user, ok := identity.UserFrom(ctx); ok {
		validated.UpdatedBy = user.Username
		validated.UpdatedByUserID = user.ID
	}
	saved, err := s.repo.Save(ctx, validated)
	if err != nil {
		s.audit.RecordFailure(ctx, updateEvent(validated), err)
		return domainsettings.Settings{}, err
	}
	s.mu.Lock()
	s.current = saved
	listeners := append([]Listener(nil), s.listeners...)
	s.mu.Unlock()

	for _, listener := range listeners {
		listener(saved)
	}
	s.audit.Record(ctx, updateEvent(saved))
	return saved, nil
}

func (s *Service) Subscribe(listener Listener) {
	if s == nil || listener == nil {
		return
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, listener)
	s.mu.Unlock()
	listener(s.Current())
}

func (s *Service) Policy(pick func(domainsettings.Retention) cleanup.Policy) cleanup.Source {
	return func() cleanup.Policy {
		return pick(s.Current().Retention)
	}
}

func updateEvent(settings domainsettings.Settings) domainaudit.Event {
	return domainaudit.Event{
		Action:     "settings.update",
		EntityType: "settings",
		EntityID:   "platform",
		EntityName: "platform",
		Details: map[string]any{
			"audit_retention":        settings.Retention.Audit.TTL.String(),
			"script_run_retention":   settings.Retention.ScriptRuns.TTL.String(),
			"load_job_run_retention": settings.Retention.LoadJobRuns.TTL.String(),
			"http_history_retention": settings.Retention.HTTPClientHistory.TTL.String(),
			"gitlab_run_retention":   settings.Retention.GitLabRuns.TTL.String(),
			"ssh_idle_timeout":       settings.SSH.IdleTimeout.String(),
			"ssh_max_sessions":       settings.SSH.MaxSessionsPerUser,
			"chat_max_file_bytes":    settings.Chat.MaxFileBytes,
			"chat_user_quota_bytes":  settings.Chat.UserQuotaBytes,
		},
	}
}
