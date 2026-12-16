package ldap

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"

	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainldap "epsgen/internal/domain/ldap"
)

type Service struct {
	repo      domainldap.Repository
	directory domainldap.Directory
	audit     domainaudit.Recorder

	mu      sync.RWMutex
	current domainldap.Settings
}

func New(repo domainldap.Repository, directory domainldap.Directory, recorder domainaudit.Recorder) *Service {
	if recorder == nil {
		recorder = domainaudit.NoopRecorder{}
	}
	return &Service{repo: repo, directory: directory, audit: recorder, current: domainldap.Defaults()}
}

func (s *Service) Load(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	stored, err := s.repo.Load(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrUnavailable) &&
			!errors.Is(err, domainldap.ErrEncryptionUnavailable) {
			log.Printf("epsgen: load LDAP settings: %v", err)
		}
		return
	}
	validated, err := stored.Validated()
	if err != nil {
		log.Printf("epsgen: stored LDAP settings are invalid, domain sign-in is disabled: %v", err)
		return
	}
	s.mu.Lock()
	s.current = validated
	s.mu.Unlock()
	if validated.Configured() {
		log.Printf("epsgen: LDAP sign-in is enabled, servers=%v base=%q attribute=%q",
			validated.Servers, validated.UserBase, validated.UsernameAttribute)
	}
}

func (s *Service) Current() domainldap.Settings {
	if s == nil {
		return domainldap.Defaults()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *Service) Enabled() bool {
	return s.Current().Configured()
}

func (s *Service) Get(ctx context.Context) (domainldap.Settings, error) {
	return s.Current(), nil
}

func (s *Service) Update(ctx context.Context, next domainldap.Settings) (domainldap.Settings, error) {
	validated, err := s.prepare(next)
	if err != nil {
		s.audit.RecordFailure(ctx, updateEvent(next), err)
		return domainldap.Settings{}, err
	}
	if s.repo == nil {
		return domainldap.Settings{}, domain.ErrUnavailable
	}
	if user, ok := identity.UserFrom(ctx); ok {
		validated.UpdatedBy = user.Username
		validated.UpdatedByUserID = user.ID
	}
	saved, err := s.repo.Save(ctx, validated)
	if err != nil {
		s.audit.RecordFailure(ctx, updateEvent(validated), err)
		return domainldap.Settings{}, err
	}
	saved, err = saved.Validated()
	if err != nil {
		s.audit.RecordFailure(ctx, updateEvent(saved), err)
		return domainldap.Settings{}, err
	}
	s.mu.Lock()
	s.current = saved
	s.mu.Unlock()
	s.audit.Record(ctx, updateEvent(saved))
	return saved, nil
}

func (s *Service) Test(ctx context.Context, next domainldap.Settings) (domainldap.ProbeResult, error) {
	if s.directory == nil {
		return domainldap.ProbeResult{}, domainldap.ErrNotConfigured
	}
	candidate, err := s.prepare(next)
	if err != nil {
		return domainldap.ProbeResult{}, err
	}
	result, err := s.directory.Probe(ctx, candidate)
	if err != nil {
		s.audit.RecordFailure(ctx, testEvent(candidate, domainldap.ProbeResult{}), err)
		return domainldap.ProbeResult{}, err
	}
	s.audit.Record(ctx, testEvent(candidate, result))
	return result, nil
}

func (s *Service) Authenticate(ctx context.Context, username string, password string) error {
	if s == nil || s.directory == nil {
		return domainldap.ErrNotConfigured
	}
	settings := s.Current()
	if !settings.Configured() {
		return domainldap.ErrNotConfigured
	}
	return s.directory.Authenticate(ctx, settings, username, password)
}

func (s *Service) prepare(next domainldap.Settings) (domainldap.Settings, error) {
	current := s.Current()
	if strings.TrimSpace(next.BindPassword) == "" {
		next.BindPassword = current.BindPassword
	}
	next.HasBindPassword = next.BindPassword != ""
	validated, err := next.Validated()
	if err != nil {
		return domainldap.Settings{}, err
	}
	return validated, nil
}

func updateEvent(settings domainldap.Settings) domainaudit.Event {
	return domainaudit.Event{
		Action:     "ldap.settings.update",
		EntityType: "settings",
		EntityID:   "ldap",
		EntityName: "ldap",
		Details:    details(settings),
	}
}

func testEvent(settings domainldap.Settings, result domainldap.ProbeResult) domainaudit.Event {
	event := domainaudit.Event{
		Action:     "ldap.settings.test",
		EntityType: "settings",
		EntityID:   "ldap",
		EntityName: "ldap",
		Details:    details(settings),
	}
	if result.Server != "" {
		event.Details["answered_by"] = result.Server
		event.Details["entries"] = result.Entries
	}
	return event
}

func details(settings domainldap.Settings) map[string]any {
	servers := make([]string, 0, len(settings.Servers))
	for _, server := range settings.Servers {
		servers = append(servers, server.Address())
	}
	return map[string]any{
		"enabled":            settings.Enabled,
		"domain":             settings.Domain,
		"servers":            servers,
		"bind_dn":            settings.BindDN,
		"user_base":          settings.UserBase,
		"username_attribute": settings.UsernameAttribute,
		"tls":                string(settings.TLS),
	}
}
