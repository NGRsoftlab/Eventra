package remotehost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/playbook"
	"epsgen/internal/sshclient"
)

const (
	defaultPersistPeriod = 2 * time.Second
	persistTimeout       = 5 * time.Second
)

type Options struct {
	PersistPeriod        time.Duration
	OnFleetChange        func()
	ScriptRunnerBinaries domainremotehost.Binaries
	Issuer               domainremotehost.Issuer
	Capabilities         domainremotehost.Capabilities
	ConsoleURL           string
}

type Service struct {
	repo                 domainremotehost.Repository
	deployer             domainremotehost.Deployer
	binaries             domainremotehost.Binaries
	scriptRunnerBinaries domainremotehost.Binaries
	presence             domainremotehost.Presence
	metrics              domainremotehost.MetricsSource
	audit                audit.Recorder
	options              Options
	persists             sync.Map
	launchMu             sync.Mutex
	launching            map[launchKey]struct{}
}

type launchKey struct {
	hostID    int64
	component string
}

func New(repo domainremotehost.Repository, deployer domainremotehost.Deployer, binaries domainremotehost.Binaries,
	presence domainremotehost.Presence, metrics domainremotehost.MetricsSource, recorder audit.Recorder, options Options) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	if options.PersistPeriod <= 0 {
		options.PersistPeriod = defaultPersistPeriod
	}
	return &Service{
		repo:                 repo,
		deployer:             deployer,
		binaries:             binaries,
		scriptRunnerBinaries: options.ScriptRunnerBinaries,
		presence:             presence,
		metrics:              metrics,
		audit:                recorder,
		options:              options,
		launching:            map[launchKey]struct{}{},
	}
}

func (s *Service) BinaryPath() string {
	if s.binaries == nil {
		return ""
	}
	return s.binaries.Path()
}

func (s *Service) BinaryAvailable() bool {
	return s.binaries != nil && s.binaries.Available()
}

func (s *Service) BinaryDigest() string {
	if s.binaries == nil {
		return ""
	}
	return s.binaries.Digest()
}

func (s *Service) ScriptRunnerBinaryPath() string {
	if s.scriptRunnerBinaries == nil {
		return ""
	}
	return s.scriptRunnerBinaries.Path()
}

func (s *Service) ScriptRunnerBinaryAvailable() bool {
	return s.scriptRunnerBinaries != nil && s.scriptRunnerBinaries.Available()
}

func (s *Service) ScriptRunnerBinaryDigest() string {
	if s.scriptRunnerBinaries == nil {
		return ""
	}
	return s.scriptRunnerBinaries.Digest()
}

func (s *Service) List(ctx context.Context) ([]domainremotehost.Host, error) {
	hosts, err := s.repo.List(ctx)
	if err != nil && domain.KindOf(err) != domain.KindUnavailable {
		return nil, err
	}
	items := make([]domainremotehost.Host, 0, len(hosts)+1)
	items = append(items, s.localHost())
	for _, host := range hosts {
		items = append(items, s.withWireInterfaces(host))
	}
	return items, nil
}

func (s *Service) withWireInterfaces(host domainremotehost.Host) domainremotehost.Host {
	if host.ID == domainremotehost.LocalID || s.options.Capabilities == nil {
		return host
	}
	live, ok := s.options.Capabilities.WireInterfaces(host.ID)
	if !ok {
		return host
	}
	host.WireInterfaces = mergeWireInterfaces(host.WireInterfaces, live)
	return host
}

func mergeWireInterfaces(stored []string, live []string) []string {
	if len(live) == 0 {
		return stored
	}
	merged := append([]string(nil), stored...)
	seen := make(map[string]struct{}, len(stored)+len(live))
	for _, name := range stored {
		seen[name] = struct{}{}
	}
	for _, name := range live {
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		merged = append(merged, name)
	}
	return merged
}

func (s *Service) localHost() domainremotehost.Host {
	host := domainremotehost.Local()
	if snapshot, ok := s.localSnapshot(); ok {
		if snapshot.Hostname != "" {
			host.Host = snapshot.Hostname
		}
		seen := snapshot.CollectedAt
		host.LastSeenAt = &seen
	}
	return host
}

func (s *Service) localSnapshot() (hostmetrics.Snapshot, bool) {
	if s.metrics == nil {
		return hostmetrics.Snapshot{}, false
	}
	return s.metrics.HostMetrics(domainremotehost.LocalID)
}

func (s *Service) Metrics(ctx context.Context) ([]domainremotehost.Metrics, error) {
	hosts, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]domainremotehost.Metrics, 0, len(hosts))
	for _, host := range hosts {
		items = append(items, s.hostMetrics(host))
	}
	return items, nil
}

func (s *Service) MetricsFor(ctx context.Context, id int64) (domainremotehost.Metrics, error) {
	host, err := s.Get(ctx, id)
	if err != nil {
		return domainremotehost.Metrics{}, err
	}
	return s.hostMetrics(host), nil
}

func (s *Service) hostMetrics(host domainremotehost.Host) domainremotehost.Metrics {
	item := domainremotehost.Metrics{HostID: host.ID, Name: host.Name, Local: host.Local}
	if s.metrics == nil {
		return item
	}
	if !host.Local && !host.Installed() {
		return item
	}
	snapshot, ok := s.metrics.HostMetrics(host.ID)
	if !ok {
		return item
	}
	item.Available = true
	item.Snapshot = snapshot
	return item
}

func (s *Service) Endpoints(ctx context.Context) ([]domainremotehost.Endpoint, error) {
	return s.endpoints(ctx, domainremotehost.ComponentGenerator)
}

func (s *Service) ScriptRunnerEndpoints(ctx context.Context) ([]domainremotehost.Endpoint, error) {
	return s.endpoints(ctx, domainremotehost.ComponentScriptRunner)
}

func (s *Service) endpoints(ctx context.Context, component string) ([]domainremotehost.Endpoint, error) {
	hosts, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	endpoints := make([]domainremotehost.Endpoint, 0, len(hosts))
	for _, host := range hosts {
		endpoints = append(endpoints, domainremotehost.Endpoint{
			HostID:     host.ID,
			Name:       host.Name,
			Accepting:  host.Accepts(component),
			CertSerial: host.Serial(component),
		})
	}
	return endpoints, nil
}

func (s *Service) fleetChanged() {
	if s.options.OnFleetChange != nil {
		s.options.OnFleetChange()
	}
}

func (s *Service) Get(ctx context.Context, id int64) (domainremotehost.Host, error) {
	if id == domainremotehost.LocalID {
		return s.localHost(), nil
	}
	host, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	return s.withWireInterfaces(host), nil
}

func (s *Service) Create(ctx context.Context, host domainremotehost.Host) (domainremotehost.Host, error) {
	if host.Password == nil || strings.TrimSpace(*host.Password) == "" {
		return domainremotehost.Host{}, domainremotehost.ErrPasswordRequired
	}
	prepared, err := domainremotehost.New(host)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	if user, ok := identity.UserFrom(ctx); ok {
		prepared.CreatedByUserID = user.ID
		prepared.CreatedByUsername = user.Username
	}
	created, err := s.repo.Insert(ctx, prepared)
	if err != nil {
		s.audit.RecordFailure(ctx, hostEvent("executor.host.create", prepared, 0), err)
		return domainremotehost.Host{}, err
	}
	s.audit.Record(ctx, hostEvent("executor.host.create", created, created.ID))
	s.fleetChanged()
	return created, nil
}

func (s *Service) Update(ctx context.Context, id int64, host domainremotehost.Host) (domainremotehost.Host, error) {
	if id == domainremotehost.LocalID {
		return domainremotehost.Host{}, domainremotehost.ErrLocalImmutable
	}
	existing, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	if host.Password != nil && strings.TrimSpace(*host.Password) == "" {
		host.Password = nil
	}
	if host.Password == nil && !existing.HasSecret {
		return domainremotehost.Host{}, domainremotehost.ErrPasswordRequired
	}
	prepared, err := domainremotehost.New(host)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	if err := s.assertIdle(ctx, existing, ""); err != nil {
		return domainremotehost.Host{}, err
	}
	updated, err := s.repo.Update(ctx, id, prepared)
	if err != nil {
		s.audit.RecordFailure(ctx, hostEvent("executor.host.update", prepared, id), err)
		return domainremotehost.Host{}, err
	}
	s.audit.Record(ctx, hostEvent("executor.host.update", updated, id))
	s.fleetChanged()
	return updated, nil
}

func (s *Service) Delete(ctx context.Context, id int64, force bool) error {
	if id == domainremotehost.LocalID {
		return domainremotehost.ErrLocalImmutable
	}
	host, err := s.repo.ByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.assertIdle(ctx, host, ""); err != nil {
		return err
	}
	if (host.Installed() || host.ScriptRunnerInstalled()) && !force {
		return domain.New(domain.KindConflict, "executor_still_installed",
			"на хосте всё ещё установлен сервис: сначала снимите его или удаляйте с force=true")
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, hostEvent("executor.host.delete", host, id), err)
		return err
	}
	s.audit.Record(ctx, hostEvent("executor.host.delete", host, id))
	s.fleetChanged()
	return nil
}

func (s *Service) Check(ctx context.Context, id int64) (domainremotehost.Preflight, error) {
	if id == domainremotehost.LocalID {
		return domainremotehost.Preflight{}, domainremotehost.ErrLocalImmutable
	}
	if s.deployer == nil || !s.deployer.Ready() {
		return domainremotehost.Preflight{}, domainremotehost.ErrDeployerUnavailable
	}
	target, host, err := s.repo.Target(ctx, id)
	if err != nil {
		return domainremotehost.Preflight{}, err
	}
	info, err := s.deployer.Preflight(ctx, target, s.actor(ctx))
	if err != nil {
		result := domainremotehost.Preflight{Error: err.Error()}
		s.audit.RecordFailure(ctx, hostEvent("executor.host.check", host, id), err)
		return result, nil
	}
	s.audit.Record(ctx, hostEvent("executor.host.check", host, id))
	return domainremotehost.Preflight{
		Reachable:   true,
		OS:          info.OS,
		Arch:        info.Arch,
		Systemd:     info.Systemd,
		Root:        info.Root,
		Sudo:        info.Sudo,
		Fingerprint: info.Fingerprint,
	}, nil
}

func (s *Service) Health(ctx context.Context, id int64) (domainremotehost.Health, error) {
	if id == domainremotehost.LocalID {
		return s.localHealth(), nil
	}
	host, err := s.repo.ByID(ctx, id)
	if err != nil {
		return domainremotehost.Health{}, err
	}
	return s.health(ctx, host), nil
}

func (s *Service) localHealth() domainremotehost.Health {
	result := domainremotehost.Health{HostID: domainremotehost.LocalID, Reachable: true, CheckedAt: time.Now().UTC()}
	if _, ok := s.localSnapshot(); !ok {
		result.Error = "метрики хоста недоступны"
	}
	return result
}

func (s *Service) HealthAll(ctx context.Context) ([]domainremotehost.Health, error) {
	hosts, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]domainremotehost.Health, 0, len(hosts)+1)
	results = append(results, s.localHealth())
	for _, host := range hosts {
		if !host.Installed() {
			results = append(results, domainremotehost.Health{HostID: host.ID, CheckedAt: time.Now().UTC(), Error: "executor не установлен"})
			continue
		}
		results = append(results, s.health(ctx, host))
	}
	return results, nil
}

func (s *Service) health(ctx context.Context, host domainremotehost.Host) domainremotehost.Health {
	result := domainremotehost.Health{HostID: host.ID, CheckedAt: time.Now().UTC()}
	if s.presence == nil {
		result.Error = "проверка подключения недоступна"
		return result
	}
	if !s.presence.Connected(domainremotehost.ComponentGenerator, host.ID) {
		result.Error = "сервис не подключён к консоли"
		return result
	}
	result.Reachable = true
	seen := result.CheckedAt
	_ = s.repo.SetState(ctx, host.ID, host.State, "", "", &seen)
	return result
}

func (s *Service) Install(ctx context.Context, id int64) (domainremotehost.Run, error) {
	return s.Launch(ctx, id, domainremotehost.ActionInstall)
}

func (s *Service) Launch(ctx context.Context, id int64, action string) (domainremotehost.Run, error) {
	return s.LaunchComponent(ctx, id, domainremotehost.ComponentGenerator, action)
}

func (s *Service) LaunchComponent(ctx context.Context, id int64, component string, action string) (domainremotehost.Run, error) {
	if id == domainremotehost.LocalID {
		return domainremotehost.Run{}, domainremotehost.ErrLocalImmutable
	}
	if !domainremotehost.ValidAction(action) {
		return domainremotehost.Run{}, domainremotehost.UnknownAction(action)
	}
	if !domainremotehost.ValidComponent(component) {
		return domainremotehost.Run{}, domain.Invalid("неизвестный компонент %q", component)
	}
	if s.deployer == nil || !s.deployer.Ready() {
		return domainremotehost.Run{}, domainremotehost.ErrDeployerUnavailable
	}
	target, host, err := s.repo.Target(ctx, id)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	release, err := s.reserveLaunch(ctx, host, component)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	defer release()
	installed := host.Installed()
	if component == domainremotehost.ComponentScriptRunner {
		installed = host.ScriptRunnerInstalled()
	}
	if action != domainremotehost.ActionInstall && action != domainremotehost.ActionUpgrade && !installed {
		return domainremotehost.Run{}, domainremotehost.ErrNotInstalled
	}

	deploys := action == domainremotehost.ActionInstall || action == domainremotehost.ActionUpgrade
	binary := playbook.Binary{}
	instance := playbook.Instance{ConsoleURL: s.options.ConsoleURL}
	if component == domainremotehost.ComponentGenerator {
		instance.WireInterfaces = host.WireInterfaces
	}
	if deploys {
		if strings.TrimSpace(s.options.ConsoleURL) == "" {
			return domainremotehost.Run{}, domainremotehost.ErrConsoleURLMissing
		}
		if s.options.Issuer == nil {
			return domainremotehost.Run{}, domainremotehost.ErrIssuerUnavailable
		}
		binaries := s.binaries
		if component == domainremotehost.ComponentScriptRunner {
			binaries = s.scriptRunnerBinaries
		}
		if binaries == nil || !binaries.Available() {
			return domainremotehost.Run{}, binaryUnavailable(component)
		}
		binary, err = binaries.Binary()
		if err != nil {
			return domainremotehost.Run{}, binaryUnavailable(component)
		}
		credentials, serial, issueErr := s.options.Issuer.IssueClient(domainremotehost.CertificateName(component, host.ID))
		if issueErr != nil {
			return domainremotehost.Run{}, domain.Internal(issueErr)
		}
		if err := s.repo.SetCertSerial(ctx, host.ID, component, serial); err != nil {
			return domainremotehost.Run{}, err
		}
		instance.Credentials = credentials
	}

	runID, err := newRunID()
	if err != nil {
		return domainremotehost.Run{}, domain.Internal(err)
	}
	now := time.Now().UTC()
	user, _ := identity.UserFrom(ctx)
	run := domainremotehost.Run{
		ID:                runID,
		HostID:            host.ID,
		HostName:          host.Name,
		Action:            action,
		Component:         component,
		Status:            domainremotehost.StatusQueued,
		Steps:             []domainremotehost.Step{},
		StartedByUserID:   user.ID,
		StartedByUsername: user.Username,
		StartedAt:         &now,
	}
	if _, err := s.repo.InsertRun(ctx, run); err != nil {
		return domainremotehost.Run{}, err
	}
	if deploys {
		if component == domainremotehost.ComponentScriptRunner {
			_ = s.repo.SetScriptRunnerState(ctx, host.ID, domainremotehost.StateInstalling, "", "", nil)
		} else {
			_ = s.repo.SetState(ctx, host.ID, domainremotehost.StateInstalling, "", "", nil)
		}
		s.fleetChanged()
	}

	status, err := s.deployer.Start(playbook.RunRequest{
		RunID:     runID,
		HostID:    host.ID,
		HostName:  host.Name,
		Action:    action,
		Component: component,
		Target:    target,
		Actor:     s.actor(ctx),
		Instance:  instance,
		Binary:    binary,
		OnUpdate:  s.persist,
	})
	if err != nil {
		finished := time.Now().UTC()
		run.Status = domainremotehost.StatusFailed
		run.Error = err.Error()
		run.FinishedAt = &finished
		_, _ = s.repo.UpdateRun(context.WithoutCancel(ctx), run)
		if component == domainremotehost.ComponentScriptRunner {
			_ = s.repo.SetScriptRunnerState(context.WithoutCancel(ctx), host.ID, domainremotehost.StateFailed, "", err.Error(), nil)
		} else {
			_ = s.repo.SetState(context.WithoutCancel(ctx), host.ID, domainremotehost.StateFailed, "", err.Error(), nil)
		}
		s.audit.RecordFailure(ctx, runEvent(action, host, runID), err)
		return domainremotehost.Run{}, domain.New(domain.KindInvalid, "deployer_error", err.Error())
	}

	updated := applyStatus(run, status)
	stored, err := s.repo.UpdateRun(ctx, updated)
	if err != nil {
		stored = updated
	}
	s.audit.Record(ctx, runEvent(action, host, runID))
	return stored, nil
}

func activeComponent(component string) string {
	if component == "" {
		return domainremotehost.ComponentGenerator
	}
	return component
}

func binaryUnavailable(component string) error {
	if component == domainremotehost.ComponentScriptRunner {
		return domainremotehost.ErrScriptRunnerBinaryUnavailable
	}
	return domainremotehost.ErrBinaryUnavailable
}

func (s *Service) Runs(ctx context.Context, limit int) ([]domainremotehost.Run, error) {
	runs, err := s.repo.ListRuns(ctx, domainremotehost.NormalizeRunsLimit(limit))
	if err != nil {
		return nil, err
	}
	if s.deployer == nil {
		return runs, nil
	}
	for index, run := range runs {
		if status, ok := s.deployer.Status(run.ID); ok {
			runs[index] = applyStatus(run, status)
		}
	}
	return runs, nil
}

func (s *Service) Run(ctx context.Context, runID string) (domainremotehost.Run, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return domainremotehost.Run{}, domainremotehost.ErrRunIDRequired
	}
	run, err := s.repo.Run(ctx, runID)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	if s.deployer == nil {
		return run, nil
	}
	if status, ok := s.deployer.Status(runID); ok {
		run = applyStatus(run, status)
	}
	return run, nil
}

func (s *Service) StopRun(ctx context.Context, runID string) (domainremotehost.Run, error) {
	run, err := s.Run(ctx, runID)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	if !run.Active() || s.deployer == nil {
		return run, nil
	}
	status, err := s.deployer.Stop(run.ID)
	if errors.Is(err, playbook.ErrRunNotFound) {
		return run, nil
	}
	if err != nil {
		return domainremotehost.Run{}, domain.Internal(err)
	}
	run = applyStatus(run, status)
	if stored, updateErr := s.repo.UpdateRun(ctx, run); updateErr == nil {
		run = stored
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "executor.run.stop",
		EntityType: "executor_host",
		EntityID:   strconv.FormatInt(run.HostID, 10),
		EntityName: run.HostName,
		Details:    map[string]any{"run_id": run.ID, "deploy_action": run.Action},
	})
	return run, nil
}

func (s *Service) Subscribe(ctx context.Context, runID string, buffer int) (domainremotehost.Run, playbook.Subscription, error) {
	run, err := s.Run(ctx, runID)
	if err != nil {
		return domainremotehost.Run{}, playbook.Subscription{}, err
	}
	if s.deployer == nil {
		return run, playbook.Subscription{Cancel: func() {}}, nil
	}
	return run, s.deployer.Subscribe(run.ID, buffer), nil
}

func (s *Service) Recover(ctx context.Context) error {
	affected, err := s.repo.MarkActiveRunsFailed(ctx, "прервано перезапуском epsgen", time.Now().UTC())
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return err
	}
	if affected > 0 {
		log.Printf("executor: marked %d active deploy run(s) as failed after restart", affected)
	}
	return nil
}

func (s *Service) StopAll(ctx context.Context) {
	if s.deployer != nil {
		s.deployer.StopAll()
	}
	affected, err := s.repo.MarkActiveRunsFailed(ctx, "остановлено при выключении epsgen", time.Now().UTC())
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("executor: mark active deploy runs stopped: %v", err)
		}
		return
	}
	if affected > 0 {
		log.Printf("executor: marked %d active deploy run(s) as stopped", affected)
	}
}

func (s *Service) StartRunCleanup(ctx context.Context, source cleanup.Source) {
	cleanup.Start(ctx, source, s.PruneRuns)
}

func (s *Service) PruneRuns(ctx context.Context, retention time.Duration) {
	if retention <= 0 {
		retention = domainremotehost.RunRetention
	}
	if s.deployer != nil {
		s.deployer.PruneFinished(domainremotehost.RunMemoryRetention)
	}
	removed, err := s.repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(-retention))
	if err != nil {
		if !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("executor: prune deploy runs: %v", err)
		}
		return
	}
	if removed > 0 {
		log.Printf("executor: removed %d deploy run(s) older than %s", removed, retention)
	}
}

func (s *Service) reserveLaunch(ctx context.Context, host domainremotehost.Host, component string) (func(), error) {
	key := launchKey{hostID: host.ID, component: component}
	s.launchMu.Lock()
	if _, busy := s.launching[key]; busy {
		s.launchMu.Unlock()
		return nil, domainremotehost.RunInProgress(host.Name, component, "")
	}
	s.launching[key] = struct{}{}
	s.launchMu.Unlock()
	release := func() {
		s.launchMu.Lock()
		delete(s.launching, key)
		s.launchMu.Unlock()
	}
	if err := s.assertIdle(ctx, host, component); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (s *Service) launchingOn(hostID int64) bool {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	for key := range s.launching {
		if key.hostID == hostID {
			return true
		}
	}
	return false
}

func (s *Service) assertIdle(ctx context.Context, host domainremotehost.Host, component string) error {
	if component == "" && s.launchingOn(host.ID) {
		return domainremotehost.RunInProgress(host.Name, "", "")
	}
	if s.deployer != nil {
		for _, active := range s.deployer.ActiveRuns() {
			if active.HostID != host.ID {
				continue
			}
			if component == "" || activeComponent(active.Component) == component {
				return domainremotehost.RunInProgress(host.Name, activeComponent(active.Component), active.RunID)
			}
		}
	}
	active, err := s.repo.ActiveRunForHost(ctx, host.ID, component)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	return domainremotehost.RunInProgress(host.Name, active.Component, active.ID)
}

func (s *Service) persist(status playbook.RunStatus) {
	terminal := playbook.IsTerminal(status.Status)
	if terminal {
		s.persists.Delete(status.RunID)
	} else if !s.dueForPersist(status.RunID) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
	defer cancel()
	if _, err := s.repo.UpdateRun(ctx, applyStatus(domainremotehost.Run{ID: status.RunID}, status)); err != nil {
		if !errors.Is(err, domain.ErrUnavailable) && !errors.Is(err, domain.ErrNotFound) {
			log.Printf("executor: persist deploy run %s: %v", status.RunID, err)
		}
	}
	if terminal {
		s.settle(ctx, status)
		s.fleetChanged()
	}
}

func (s *Service) settle(ctx context.Context, status playbook.RunStatus) {
	if status.HostID <= 0 {
		return
	}
	succeeded := status.Status == playbook.StatusSucceeded
	setState := s.repo.SetState
	if status.Component == domainremotehost.ComponentScriptRunner {
		setState = s.repo.SetScriptRunnerState
	}
	switch status.Action {
	case playbook.ActionInstall, playbook.ActionUpgrade:
		if succeeded {
			now := time.Now().UTC()
			_ = setState(ctx, status.HostID, domainremotehost.StateInstalled, status.BinarySHA256, "", &now)
			return
		}
		_ = setState(ctx, status.HostID, domainremotehost.StateFailed, "", status.Error, nil)
	case playbook.ActionUninstall:
		if succeeded {
			_ = setState(ctx, status.HostID, domainremotehost.StateNew, "", "", nil)
			return
		}
		_ = setState(ctx, status.HostID, domainremotehost.StateFailed, "", status.Error, nil)
	default:
		if succeeded {
			now := time.Now().UTC()
			_ = setState(ctx, status.HostID, domainremotehost.StateInstalled, "", "", &now)
			return
		}
		_ = setState(ctx, status.HostID, domainremotehost.StateInstalled, "", status.Error, nil)
	}
}

func (s *Service) dueForPersist(runID string) bool {
	now := time.Now()
	previous, loaded := s.persists.LoadOrStore(runID, now)
	if !loaded {
		return true
	}
	last, ok := previous.(time.Time)
	if !ok || now.Sub(last) < s.options.PersistPeriod {
		return false
	}
	return s.persists.CompareAndSwap(runID, previous, now)
}

func (s *Service) actor(ctx context.Context) sshclient.Actor {
	user, _ := identity.UserFrom(ctx)
	return sshclient.Actor{UserID: user.ID, Username: user.Username}
}

func applyStatus(run domainremotehost.Run, status playbook.RunStatus) domainremotehost.Run {
	run.ID = status.RunID
	if status.HostID != 0 {
		run.HostID = status.HostID
	}
	if status.HostName != "" {
		run.HostName = status.HostName
	}
	if status.Action != "" {
		run.Action = status.Action
	}
	if status.Component != "" {
		run.Component = status.Component
	}
	run.Status = status.Status
	run.Error = status.Error
	run.LogTail = status.LogTail
	run.Steps = make([]domainremotehost.Step, 0, len(status.Steps))
	for _, step := range status.Steps {
		run.Steps = append(run.Steps, domainremotehost.Step{
			Name:       step.Name,
			Title:      step.Title,
			Status:     step.Status,
			Error:      step.Error,
			StartedAt:  step.StartedAt,
			FinishedAt: step.FinishedAt,
		})
	}
	if status.StartedAt != nil {
		run.StartedAt = status.StartedAt
	}
	if status.FinishedAt != nil {
		run.FinishedAt = status.FinishedAt
	}
	return run
}

func hostEvent(action string, host domainremotehost.Host, id int64) audit.Event {
	if id == 0 {
		id = host.ID
	}
	return audit.Event{
		Action:     action,
		EntityType: "executor_host",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: host.Name,
		Details: map[string]any{
			"host":     host.Host,
			"ssh_port": host.SSHPort,
		},
	}
}

func runEvent(action string, host domainremotehost.Host, runID string) audit.Event {
	return audit.Event{
		Action:     "executor.run." + action,
		EntityType: "executor_host",
		EntityID:   strconv.FormatInt(host.ID, 10),
		EntityName: host.Name,
		Details: map[string]any{
			"run_id":        runID,
			"deploy_action": action,
		},
	}
}

func newRunID() (string, error) {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
