package update

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainnotification "epsgen/internal/domain/notification"
	domainupdate "epsgen/internal/domain/update"
	"epsgen/internal/hostupdate"
)

type Notifier interface {
	NotifyAdmins(ctx context.Context, item domainnotification.Notification) error
}

type PasswordConfirmer interface {
	ConfirmPassword(ctx context.Context, password string) error
}

type Options struct {
	CurrentVersion string
	FeedURL        string
	CheckInterval  time.Duration
	HTTPClient     hostupdate.HTTPDoer
}

type Service struct {
	repo      domainupdate.Repository
	host      domainupdate.Host
	notifier  Notifier
	confirmer PasswordConfirmer
	audit     audit.Recorder
	options   Options

	mu    sync.Mutex
	state domainupdate.CheckState

	operationMu  sync.Mutex
	operationKey string
}

func New(repo domainupdate.Repository, host domainupdate.Host, notifier Notifier, confirmer PasswordConfirmer, recorder audit.Recorder, options Options) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	if options.FeedURL == "" {
		options.FeedURL = hostupdate.DefaultFeedURL
	}
	if options.CheckInterval <= 0 {
		options.CheckInterval = 6 * time.Hour
	}
	if options.HTTPClient == nil {
		options.HTTPClient = hostupdate.NewHTTPClient(30 * time.Second)
	}
	return &Service{
		repo: repo, host: host, notifier: notifier, confirmer: confirmer, audit: recorder, options: options,
		state: domainupdate.CheckState{CurrentVersion: hostupdate.NormalizeVersion(options.CurrentVersion)},
	}
}

func (s *Service) Status(ctx context.Context) (domainupdate.Status, error) {
	state, err := s.load(ctx)
	if err != nil {
		return domainupdate.Status{}, err
	}
	result := domainupdate.Status{CheckState: state, Operation: hostupdate.Status{State: "idle"}}
	if s.host == nil {
		result.UpdaterError = "host updater is not configured"
		return result, nil
	}
	operation, err := s.host.Status(ctx)
	if err != nil {
		result.UpdaterError = err.Error()
		return result, nil
	}
	result.UpdaterAvailable = true
	result.Operation = operation
	s.recordOperation(ctx, operation)
	return result, nil
}

func (s *Service) Check(ctx context.Context) (domainupdate.CheckState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state
	state.CurrentVersion = hostupdate.NormalizeVersion(s.options.CurrentVersion)
	state.LastCheckedAt = time.Now().UTC()
	state.LastError = ""
	release, err := hostupdate.FetchRelease(ctx, s.options.HTTPClient, s.options.FeedURL, "")
	if err != nil {
		state.LastError = err.Error()
		s.state = state
		_ = s.save(ctx, state)
		return state, domain.Wrap(err, domain.KindUpstream, "release_check_failed", "could not check for updates")
	}
	comparison, err := hostupdate.CompareVersions(release.Version, state.CurrentVersion)
	if err != nil {
		state.LastError = err.Error()
		s.state = state
		_ = s.save(ctx, state)
		return state, domain.Invalid("invalid current or release version")
	}
	if comparison > 0 {
		if release.PackageURL == "" || release.ManifestURL == "" || release.SignatureURL == "" {
			state.LastError = "release " + release.Version + " does not contain a signed amd64 package"
			s.state = state
			_ = s.save(ctx, state)
			return state, domain.New(domain.KindUpstream, "incomplete_release", state.LastError)
		}
		releaseCopy := release
		state.Available = &releaseCopy
	} else {
		state.Available = nil
	}
	s.state = state
	if err := s.save(ctx, state); err != nil {
		return state, err
	}
	if state.Available != nil && s.notifier != nil {
		item := domainnotification.Notification{
			Type:    domainnotification.TypeUpdateAvailable,
			Title:   "Доступно обновление Eventra " + release.Version,
			Message: "Доступен новый релиз " + release.Version + ". Текущая версия: " + state.CurrentVersion + ".",
			Data:    map[string]any{"version": release.Version, "page_url": release.PageURL},
		}
		if err := s.notifier.NotifyAdmins(ctx, item); err != nil {
			log.Printf("api: notify admins about release: %v", err)
		}
	}
	return state, nil
}

func (s *Service) Snapshots(ctx context.Context) ([]hostupdate.Snapshot, error) {
	if s.host == nil {
		return nil, domain.ErrUnavailable
	}
	items, err := s.host.Snapshots(ctx)
	if err != nil {
		return nil, domain.Wrap(err, domain.KindUnavailable, "updater_unavailable", "could not list host snapshots")
	}
	return items, nil
}

func (s *Service) Apply(ctx context.Context, password string) (hostupdate.Status, error) {
	if s.confirmer == nil {
		return hostupdate.Status{}, domain.ErrForbidden
	}
	if err := s.confirmer.ConfirmPassword(ctx, password); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "platform.update.apply", EntityType: "platform_update"}, err)
		return hostupdate.Status{}, err
	}
	state, err := s.load(ctx)
	if err != nil {
		return hostupdate.Status{}, err
	}
	if state.Available == nil {
		return hostupdate.Status{}, domain.New(domain.KindConflict, "update_not_available", "no newer release is available")
	}
	if s.host == nil {
		return hostupdate.Status{}, domain.ErrUnavailable
	}
	status, err := s.host.Apply(ctx, *state.Available)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "platform.update.apply", EntityType: "platform_update", EntityName: state.Available.Version}, err)
		return status, domain.Wrap(err, domain.KindUnavailable, "updater_unavailable", "could not start host update")
	}
	s.audit.Record(ctx, audit.Event{
		Action: "platform.update.apply", EntityType: "platform_update", EntityName: state.Available.Version,
		Details: map[string]any{"from": state.CurrentVersion, "to": state.Available.Version},
	})
	return status, nil
}

func (s *Service) Restore(ctx context.Context, password, snapshotID string) (hostupdate.Status, error) {
	if !hostupdate.ValidSnapshotID(snapshotID) {
		return hostupdate.Status{}, domain.Invalid("invalid snapshot id")
	}
	if s.confirmer == nil {
		return hostupdate.Status{}, domain.ErrForbidden
	}
	if err := s.confirmer.ConfirmPassword(ctx, password); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "platform.update.rollback", EntityType: "update_snapshot", EntityID: snapshotID}, err)
		return hostupdate.Status{}, err
	}
	if s.host == nil {
		return hostupdate.Status{}, domain.ErrUnavailable
	}
	status, err := s.host.Restore(ctx, snapshotID)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{Action: "platform.update.rollback", EntityType: "update_snapshot", EntityID: snapshotID}, err)
		return status, domain.Wrap(err, domain.KindUnavailable, "updater_unavailable", "could not start snapshot restore")
	}
	s.audit.Record(ctx, audit.Event{Action: "platform.update.rollback", EntityType: "update_snapshot", EntityID: snapshotID})
	return status, nil
}

func (s *Service) Start(ctx context.Context) {
	go s.monitorHost(ctx)
	go func() {
		s.checkBackground(ctx)
		ticker := time.NewTicker(s.options.CheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.checkBackground(ctx)
			}
		}
	}()
}

func (s *Service) monitorHost(ctx context.Context) {
	if s.host == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			operation, err := s.host.Status(ctx)
			if err == nil {
				s.recordOperation(ctx, operation)
			}
		}
	}
}

func (s *Service) recordOperation(ctx context.Context, operation hostupdate.Status) {
	if operation.State != "succeeded" && operation.State != "failed" {
		return
	}
	key := operation.Operation + ":" + operation.StartedAt.Format(time.RFC3339Nano) + ":" + operation.State
	s.operationMu.Lock()
	if key == s.operationKey {
		s.operationMu.Unlock()
		return
	}
	s.operationKey = key
	s.operationMu.Unlock()
	action := "platform." + operation.Operation + "." + operation.State
	details := map[string]any{
		"version": operation.Version, "snapshot_id": operation.SnapshotID,
		"rolled_back": operation.RolledBack, "error": operation.Error,
	}
	s.audit.Record(ctx, audit.Event{Action: action, EntityType: "platform_update", EntityName: operation.Version, Details: details})
}

func (s *Service) checkBackground(ctx context.Context) {
	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if _, err := s.Check(checkCtx); err != nil && !errors.Is(err, domain.ErrUnavailable) {
		log.Printf("api: check platform releases: %v", err)
	}
}

func (s *Service) load(ctx context.Context) (domainupdate.CheckState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.repo != nil {
		state, err := s.repo.Load(ctx)
		if err == nil {
			state.CurrentVersion = hostupdate.NormalizeVersion(s.options.CurrentVersion)
			s.state = state
		} else if !errors.Is(err, domain.ErrUnavailable) {
			return domainupdate.CheckState{}, err
		}
	}
	return s.state, nil
}

func (s *Service) save(ctx context.Context, state domainupdate.CheckState) error {
	if s.repo == nil {
		return nil
	}
	err := s.repo.Save(ctx, state)
	if errors.Is(err, domain.ErrUnavailable) {
		return nil
	}
	return err
}

func (s *Service) FeedURL() string {
	return strings.TrimSpace(s.options.FeedURL)
}
