package remotehost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/playbook"
	"epsgen/internal/sshclient"
)

type fakeRepo struct {
	mu       sync.Mutex
	ready    error
	hosts    map[int64]domainremotehost.Host
	secrets  map[int64]string
	runs     map[string]domainremotehost.Run
	order    []string
	nextID   int64
	insertEr error
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		hosts:   map[int64]domainremotehost.Host{},
		secrets: map[int64]string{},
		runs:    map[string]domainremotehost.Run{},
		nextID:  1,
	}
}

func (f *fakeRepo) Ready() error { return f.ready }

func (f *fakeRepo) List(context.Context) ([]domainremotehost.Host, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domainremotehost.Host, 0, len(f.hosts))
	for _, host := range f.hosts {
		out = append(out, host)
	}
	return out, nil
}

func (f *fakeRepo) ByID(_ context.Context, id int64) (domainremotehost.Host, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, ok := f.hosts[id]
	if !ok {
		return domainremotehost.Host{}, domain.ErrNotFound
	}
	return host, nil
}

func (f *fakeRepo) Insert(_ context.Context, host domainremotehost.Host) (domainremotehost.Host, error) {
	if f.insertEr != nil {
		return domainremotehost.Host{}, f.insertEr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	host.ID = f.nextID
	f.nextID++
	if host.Password != nil {
		f.secrets[host.ID] = *host.Password
		host.HasSecret = true
		host.Password = nil
	}
	host.CreatedAt = time.Now().UTC()
	host.UpdatedAt = host.CreatedAt
	f.hosts[host.ID] = host
	return host, nil
}

func (f *fakeRepo) Update(_ context.Context, id int64, host domainremotehost.Host) (domainremotehost.Host, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	existing, ok := f.hosts[id]
	if !ok {
		return domainremotehost.Host{}, domain.ErrNotFound
	}
	if host.Password != nil {
		f.secrets[id] = *host.Password
	}
	host.ID = id
	host.State = existing.State
	host.BinarySHA256 = existing.BinarySHA256
	host.LastError = existing.LastError
	host.LastSeenAt = existing.LastSeenAt
	host.ScriptRunnerState = existing.ScriptRunnerState
	host.ScriptRunnerBinarySHA256 = existing.ScriptRunnerBinarySHA256
	host.ScriptRunnerLastError = existing.ScriptRunnerLastError
	host.ScriptRunnerLastSeenAt = existing.ScriptRunnerLastSeenAt
	host.HasSecret = f.secrets[id] != ""
	host.CertSerial = existing.CertSerial
	host.ScriptRunnerCertSerial = existing.ScriptRunnerCertSerial
	host.Password = nil
	host.CreatedByUserID = existing.CreatedByUserID
	host.CreatedByUsername = existing.CreatedByUsername
	host.CreatedAt = existing.CreatedAt
	host.UpdatedAt = time.Now().UTC()
	f.hosts[id] = host
	return host, nil
}

func (f *fakeRepo) Delete(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.hosts[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.hosts, id)
	return nil
}

func (f *fakeRepo) Target(_ context.Context, id int64) (sshclient.Target, domainremotehost.Host, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, ok := f.hosts[id]
	if !ok {
		return sshclient.Target{}, domainremotehost.Host{}, domain.ErrNotFound
	}
	secret, ok := f.secrets[id]
	if !ok {
		return sshclient.Target{}, domainremotehost.Host{}, domainremotehost.ErrPasswordMissing
	}
	return sshclient.Target{
		Host:     host.Host,
		Port:     host.SSHPort,
		Username: host.Username,
		Password: secret,
	}, host, nil
}

func (f *fakeRepo) SetState(_ context.Context, id int64, state string, sha string, lastError string, seenAt *time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, ok := f.hosts[id]
	if !ok {
		return domain.ErrNotFound
	}
	host.State = state
	if sha != "" {
		host.BinarySHA256 = sha
	}
	host.LastError = lastError
	if seenAt != nil {
		host.LastSeenAt = seenAt
	}
	f.hosts[id] = host
	return nil
}

func (f *fakeRepo) SetScriptRunnerState(_ context.Context, id int64, state string, sha string, lastError string, seenAt *time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, ok := f.hosts[id]
	if !ok {
		return domain.ErrNotFound
	}
	host.ScriptRunnerState = state
	if sha != "" {
		host.ScriptRunnerBinarySHA256 = sha
	}
	host.ScriptRunnerLastError = lastError
	if seenAt != nil {
		host.ScriptRunnerLastSeenAt = seenAt
	}
	f.hosts[id] = host
	return nil
}

func (f *fakeRepo) SetCertSerial(_ context.Context, id int64, component string, serial string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	host, ok := f.hosts[id]
	if !ok {
		return domain.ErrNotFound
	}
	if component == domainremotehost.ComponentScriptRunner {
		host.ScriptRunnerCertSerial = serial
	} else {
		host.CertSerial = serial
	}
	f.hosts[id] = host
	return nil
}

func (f *fakeRepo) ListRuns(_ context.Context, limit int) ([]domainremotehost.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domainremotehost.Run, 0, len(f.order))
	for index := len(f.order) - 1; index >= 0 && len(out) < limit; index-- {
		out = append(out, f.runs[f.order[index]])
	}
	return out, nil
}

func (f *fakeRepo) Run(_ context.Context, id string) (domainremotehost.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run, ok := f.runs[id]
	if !ok {
		return domainremotehost.Run{}, domain.ErrNotFound
	}
	return run, nil
}

func (f *fakeRepo) InsertRun(_ context.Context, run domainremotehost.Run) (domainremotehost.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run.CreatedAt = time.Now().UTC()
	run.UpdatedAt = run.CreatedAt
	f.runs[run.ID] = run
	f.order = append(f.order, run.ID)
	return run, nil
}

func (f *fakeRepo) UpdateRun(_ context.Context, run domainremotehost.Run) (domainremotehost.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	existing, ok := f.runs[run.ID]
	if !ok {
		return domainremotehost.Run{}, domain.ErrNotFound
	}
	run.CreatedAt = existing.CreatedAt
	if run.HostID == 0 {
		run.HostID = existing.HostID
	}
	if run.HostName == "" {
		run.HostName = existing.HostName
	}
	if run.Action == "" {
		run.Action = existing.Action
	}
	if run.StartedByUsername == "" {
		run.StartedByUsername = existing.StartedByUsername
	}
	run.UpdatedAt = time.Now().UTC()
	f.runs[run.ID] = run
	return run, nil
}

func (f *fakeRepo) ActiveRunForHost(_ context.Context, hostID int64, component string) (domainremotehost.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.order {
		run := f.runs[id]
		if run.HostID == hostID && run.Active() && (component == "" || run.Component == component) {
			return run, nil
		}
	}
	return domainremotehost.Run{}, domain.ErrNotFound
}

func (f *fakeRepo) MarkActiveRunsFailed(_ context.Context, message string, at time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var affected int64
	for id, run := range f.runs {
		if !run.Active() {
			continue
		}
		run.Status = domainremotehost.StatusFailed
		if run.Error == "" {
			run.Error = message
		}
		run.FinishedAt = &at
		f.runs[id] = run
		affected++
	}
	return affected, nil
}

func (f *fakeRepo) DeleteRunsOlderThan(context.Context, time.Time) (int64, error) { return 0, nil }

type fakeDeployer struct {
	mu        sync.Mutex
	ready     bool
	requests  []playbook.RunRequest
	statuses  map[string]playbook.RunStatus
	startErr  error
	preflight playbook.Preflight
	probeErr  error
}

func newFakeDeployer() *fakeDeployer {
	return &fakeDeployer{ready: true, statuses: map[string]playbook.RunStatus{}}
}

func (f *fakeDeployer) Ready() bool { return f.ready }

func (f *fakeDeployer) Start(request playbook.RunRequest) (playbook.RunStatus, error) {
	if f.startErr != nil {
		return playbook.RunStatus{}, f.startErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
	status := playbook.RunStatus{
		RunID:     request.RunID,
		HostID:    request.HostID,
		HostName:  request.HostName,
		Action:    request.Action,
		Component: request.Component,
		Status:    playbook.StatusRunning,
		Steps:     []playbook.StepStatus{{Name: "connect", Title: "SSH", Status: playbook.StatusRunning}},
	}
	f.statuses[request.RunID] = status
	return status, nil
}

func (f *fakeDeployer) Stop(runID string) (playbook.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, ok := f.statuses[runID]
	if !ok {
		return playbook.RunStatus{}, playbook.ErrRunNotFound
	}
	status.Status = playbook.StatusCancelled
	f.statuses[runID] = status
	return status, nil
}

func (f *fakeDeployer) Status(runID string) (playbook.RunStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, ok := f.statuses[runID]
	return status, ok
}

func (f *fakeDeployer) ActiveRuns() []playbook.RunStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []playbook.RunStatus{}
	for _, status := range f.statuses {
		if !playbook.IsTerminal(status.Status) {
			out = append(out, status)
		}
	}
	return out
}

func (f *fakeDeployer) Subscribe(string, int) playbook.Subscription {
	return playbook.Subscription{Cancel: func() {}}
}

func (f *fakeDeployer) Preflight(context.Context, sshclient.Target, sshclient.Actor) (playbook.Preflight, error) {
	if f.probeErr != nil {
		return playbook.Preflight{}, f.probeErr
	}
	return f.preflight, nil
}

func (f *fakeDeployer) StopAll()                    {}
func (f *fakeDeployer) PruneFinished(time.Duration) {}
func (f *fakeDeployer) finish(runID string, status string, sha string, message string) {
	f.mu.Lock()
	current := f.statuses[runID]
	current.Status = status
	current.BinarySHA256 = sha
	current.Error = message
	finished := time.Now().UTC()
	current.FinishedAt = &finished
	f.statuses[runID] = current
	f.mu.Unlock()
}

type fakeBinaries struct {
	available bool
}

func (f fakeBinaries) Available() bool { return f.available }
func (f fakeBinaries) Path() string    { return "/usr/lib/epsgen/epsgen-generator" }
func (f fakeBinaries) Digest() string {
	if !f.available {
		return ""
	}
	return "abc123"
}
func (f fakeBinaries) Binary() (playbook.Binary, error) {
	if !f.available {
		return playbook.Binary{}, playbook.ErrBinaryUnavailable
	}
	return playbook.Binary{
		SHA256: "abc123",
		Size:   4,
		Open: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("bin!")), nil
		},
	}, nil
}

type fakePresence struct{ connected bool }

func (f fakePresence) Connected(string, int64) bool { return f.connected }

type fakeCapabilities struct {
	interfaces map[int64][]string
}

func (f fakeCapabilities) WireInterfaces(hostID int64) ([]string, bool) {
	value, ok := f.interfaces[hostID]
	return value, ok
}

type fakeIssuer struct {
	mu     sync.Mutex
	issued []string
}

func (f *fakeIssuer) IssueClient(commonName string) (playbook.Credentials, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issued = append(f.issued, commonName)
	serial := fmt.Sprintf("%02x", len(f.issued))
	return playbook.Credentials{CA: []byte("ca"), Cert: []byte("cert-" + serial), Key: []byte("key")}, serial, nil
}

func testOptions() Options {
	return Options{Issuer: &fakeIssuer{}, ConsoleURL: "https://10.0.0.1:8443"}
}

func adminContext() context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: 42, Username: "admin", Roles: []string{"admin"}, Active: true},
	})
}

func newService(repo *fakeRepo, deployer *fakeDeployer) *Service {
	return New(repo, deployer, fakeBinaries{available: true}, fakePresence{connected: true}, nil, nil, testOptions())
}

func seedHost(t *testing.T, service *Service, repo *fakeRepo) domainremotehost.Host {
	t.Helper()
	password := "s3cret"
	host, err := service.Create(adminContext(), domainremotehost.Host{
		Name:     "gen-1",
		Host:     "10.0.0.7",
		Username: "deploy",
		Password: &password,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.secrets[host.ID] != password {
		t.Fatalf("password was not stored")
	}
	return host
}

func TestCreateNeedsAPasswordAndRecordsTheAuthor(t *testing.T) {
	repo := newFakeRepo()
	service := newService(repo, newFakeDeployer())

	if _, err := service.Create(adminContext(), domainremotehost.Host{
		Name: "gen-1", Host: "10.0.0.7", Username: "deploy",
	}); !errors.Is(err, domainremotehost.ErrPasswordRequired) {
		t.Fatalf("create without a password = %v", err)
	}

	host := seedHost(t, service, repo)
	if host.CreatedByUsername != "admin" || host.CreatedByUserID != 42 {
		t.Fatalf("author = %q/%d", host.CreatedByUsername, host.CreatedByUserID)
	}
	if host.State != domainremotehost.StateNew {
		t.Fatalf("state = %q", host.State)
	}
}

func TestNodeReportedWireInterfacesWin(t *testing.T) {
	repo := newFakeRepo()
	host := seedHost(t, newService(repo, newFakeDeployer()), repo)
	stored := repo.hosts[host.ID]
	stored.WireInterfaces = []string{"ens224", "ens256"}
	repo.hosts[host.ID] = stored

	build := func(capabilities domainremotehost.Capabilities) *Service {
		return New(repo, newFakeDeployer(), fakeBinaries{available: true}, fakePresence{connected: true}, nil, nil,
			Options{Issuer: &fakeIssuer{}, Capabilities: capabilities})
	}

	want := []string{"ens224", "ens256", "wire0"}
	live := build(fakeCapabilities{interfaces: map[int64][]string{host.ID: {"ens256", "wire0"}}})
	hosts, err := live.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(hosts) != 2 || hosts[1].ID != host.ID {
		t.Fatalf("list = %+v", hosts)
	}
	if got := hosts[1].WireInterfaces; !slices.Equal(got, want) {
		t.Fatalf("wire interfaces = %v, want %v", got, want)
	}

	single, err := live.Get(context.Background(), host.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !slices.Equal(single.WireInterfaces, want) {
		t.Fatalf("get wire interfaces = %v, want %v", single.WireInterfaces, want)
	}

	fallback, err := build(fakeCapabilities{}).Get(context.Background(), host.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !slices.Equal(fallback.WireInterfaces, []string{"ens224", "ens256"}) {
		t.Fatalf("offline wire interfaces = %v, want the stored ones", fallback.WireInterfaces)
	}
}

func TestUpdateKeepsPasswordAndInstalledServices(t *testing.T) {
	repo := newFakeRepo()
	service := newService(repo, newFakeDeployer())
	host := seedHost(t, service, repo)
	_ = repo.SetCertSerial(context.Background(), host.ID, domainremotehost.ComponentGenerator, "0a")
	_ = repo.SetState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)
	_ = repo.SetScriptRunnerState(context.Background(), host.ID, domainremotehost.StateInstalled, "def456", "", nil)

	updated, err := service.Update(adminContext(), host.ID, domainremotehost.Host{
		Name: "renamed-host", Host: "10.0.0.8", Username: "deploy",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if repo.secrets[host.ID] != "s3cret" {
		t.Fatalf("the stored password was dropped: %q", repo.secrets[host.ID])
	}
	if updated.State != domainremotehost.StateInstalled || updated.ScriptRunnerState != domainremotehost.StateInstalled {
		t.Fatalf("service states = %q/%q", updated.State, updated.ScriptRunnerState)
	}
	if updated.CertSerial != "0a" {
		t.Fatalf("certificate serial = %q, editing SSH settings must not revoke the node", updated.CertSerial)
	}
}

func TestDeleteGuardsAnInstalledHost(t *testing.T) {
	repo := newFakeRepo()
	service := newService(repo, newFakeDeployer())
	host := seedHost(t, service, repo)
	_ = repo.SetState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)

	err := service.Delete(adminContext(), host.ID, false)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("delete installed = %v, want a conflict", err)
	}
	if err := service.Delete(adminContext(), host.ID, true); err != nil {
		t.Fatalf("forced delete: %v", err)
	}
	if _, err := service.Get(adminContext(), host.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("host still present: %v", err)
	}
}

func TestDeleteGuardsAnInstalledScriptRunner(t *testing.T) {
	repo := newFakeRepo()
	service := newService(repo, newFakeDeployer())
	host := seedHost(t, service, repo)
	_ = repo.SetScriptRunnerState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)

	err := service.Delete(adminContext(), host.ID, false)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("delete installed runner = %v, want a conflict", err)
	}
}

func TestInstallIssuesACertificateAndPassesTheBinary(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	run, err := service.Install(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if run.Action != domainremotehost.ActionInstall || run.HostID != host.ID {
		t.Fatalf("run = %+v", run)
	}
	request := deployer.requests[0]
	if request.Instance.ConsoleURL != "https://10.0.0.1:8443" {
		t.Fatalf("console url = %q", request.Instance.ConsoleURL)
	}
	if string(request.Instance.Credentials.Cert) != "cert-01" {
		t.Fatalf("credentials = %+v, want the freshly issued certificate", request.Instance.Credentials)
	}
	if got := repo.hosts[host.ID].CertSerial; got != "01" {
		t.Fatalf("stored serial = %q, the console must pin the certificate before the node connects", got)
	}
	if request.Binary.SHA256 != "abc123" {
		t.Fatalf("binary = %+v", request.Binary)
	}
	if request.Target.Password != "s3cret" {
		t.Fatal("the deployer must receive the decrypted password")
	}
	if got := repo.hosts[host.ID].State; got != domainremotehost.StateInstalling {
		t.Fatalf("state during install = %q", got)
	}

	deployer.finish(run.ID, playbook.StatusSucceeded, "abc123", "")
	service.persist(mustStatus(t, deployer, run.ID))
	installed := repo.hosts[host.ID]
	if installed.State != domainremotehost.StateInstalled {
		t.Fatalf("state after a good install = %q", installed.State)
	}
	if installed.BinarySHA256 != "abc123" {
		t.Fatalf("binary sha = %q", installed.BinarySHA256)
	}
	if installed.LastSeenAt == nil {
		t.Fatal("last_seen_at must be stamped after a good install")
	}

	second, err := service.Install(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if got := repo.hosts[host.ID].CertSerial; got != "02" {
		t.Fatalf("serial after reinstall = %q, a reinstall must revoke the previous certificate", got)
	}
	deployer.finish(second.ID, playbook.StatusSucceeded, "abc123", "")
}

func TestInstallNeedsTheConsoleAddressAndTheCA(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	noURL := New(repo, deployer, fakeBinaries{available: true}, fakePresence{}, nil, nil, Options{Issuer: &fakeIssuer{}})
	host := seedHost(t, noURL, repo)
	if _, err := noURL.Install(adminContext(), host.ID); !errors.Is(err, domainremotehost.ErrConsoleURLMissing) {
		t.Fatalf("install without EPSGEN_AGENT_PUBLIC_URL = %v", err)
	}
	noCA := New(repo, deployer, fakeBinaries{available: true}, fakePresence{}, nil, nil, Options{ConsoleURL: "https://10.0.0.1:8443"})
	if _, err := noCA.Install(adminContext(), host.ID); !errors.Is(err, domainremotehost.ErrIssuerUnavailable) {
		t.Fatalf("install without the CA = %v", err)
	}
	if len(deployer.requests) != 0 {
		t.Fatal("nothing may be deployed without a console address and a certificate")
	}
}

func TestFailedInstallLeavesTheHostFailed(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	run, err := service.Install(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	deployer.finish(run.ID, playbook.StatusFailed, "", "нет systemd")
	service.persist(mustStatus(t, deployer, run.ID))

	stored := repo.hosts[host.ID]
	if stored.State != domainremotehost.StateFailed {
		t.Fatalf("state = %q, want failed", stored.State)
	}
	if stored.LastError != "нет systemd" {
		t.Fatalf("last error = %q", stored.LastError)
	}
}

func TestLifecycleActionsNeedAnInstalledHost(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	if _, err := service.Launch(adminContext(), host.ID, domainremotehost.ActionRestart); !errors.Is(err, domainremotehost.ErrNotInstalled) {
		t.Fatalf("restart before install = %v", err)
	}
	if _, err := service.Launch(adminContext(), host.ID, "reboot"); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("unknown action = %v", err)
	}

	_ = repo.SetState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)
	run, err := service.Launch(adminContext(), host.ID, domainremotehost.ActionRestart)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if deployer.requests[0].Binary.Open != nil {
		t.Fatal("a restart must not ship the binary")
	}
	deployer.finish(run.ID, playbook.StatusSucceeded, "", "")
	service.persist(mustStatus(t, deployer, run.ID))
	if got := repo.hosts[host.ID].State; got != domainremotehost.StateInstalled {
		t.Fatalf("state after restart = %q", got)
	}
}

func TestUninstallReturnsTheHostToNew(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)
	_ = repo.SetState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)

	run, err := service.Launch(adminContext(), host.ID, domainremotehost.ActionUninstall)
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	deployer.finish(run.ID, playbook.StatusSucceeded, "", "")
	service.persist(mustStatus(t, deployer, run.ID))
	if got := repo.hosts[host.ID].State; got != domainremotehost.StateNew {
		t.Fatalf("state after uninstall = %q, want new", got)
	}
}

func TestOneRunPerServiceAtATime(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := New(repo, deployer, fakeBinaries{available: true}, fakePresence{connected: true}, nil, nil, Options{
		Issuer:               &fakeIssuer{},
		ConsoleURL:           "https://10.0.0.1:8443",
		ScriptRunnerBinaries: fakeBinaries{available: true},
	})
	host := seedHost(t, service, repo)

	if _, err := service.Install(adminContext(), host.ID); err != nil {
		t.Fatalf("install: %v", err)
	}
	_, err := service.Install(adminContext(), host.ID)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("second install = %v, want a conflict", err)
	}
	if _, err := service.LaunchComponent(adminContext(), host.ID, domainremotehost.ComponentScriptRunner, domainremotehost.ActionInstall); err != nil {
		t.Fatalf("script runner install next to a generator install: %v", err)
	}
	if _, err := service.LaunchComponent(adminContext(), host.ID, domainremotehost.ComponentScriptRunner, domainremotehost.ActionInstall); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("second script runner install = %v, want a conflict", err)
	}
	if err := service.Delete(adminContext(), host.ID, true); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("delete during a run = %v, want a conflict", err)
	}
}

func TestParallelRunsOnDifferentHosts(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	first := seedHost(t, service, repo)
	password := "s3cret"
	second, err := service.Create(adminContext(), domainremotehost.Host{
		Name:     "gen-2",
		Host:     "10.0.0.8",
		Username: "deploy",
		Password: &password,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, host := range []domainremotehost.Host{first, second} {
		if _, err := service.Install(adminContext(), host.ID); err != nil {
			t.Fatalf("install on %s: %v", host.Name, err)
		}
	}
	if active := deployer.ActiveRuns(); len(active) != 2 {
		t.Fatalf("active runs = %d, want 2", len(active))
	}
}

func TestInstallNeedsTheShippedBinary(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := New(repo, deployer, fakeBinaries{available: false}, fakePresence{}, nil, nil, testOptions())
	host := seedHost(t, service, repo)

	if _, err := service.Install(adminContext(), host.ID); !errors.Is(err, domainremotehost.ErrBinaryUnavailable) {
		t.Fatalf("install without a binary = %v", err)
	}
	if service.BinaryAvailable() {
		t.Fatal("BinaryAvailable must follow the source")
	}
}

func TestCheckReportsAnUnreachableHostWithoutFailing(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	deployer.probeErr = errors.New("connection refused")
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	info, err := service.Check(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if info.Reachable || !strings.Contains(info.Error, "connection refused") {
		t.Fatalf("preflight = %+v", info)
	}

	deployer.probeErr = nil
	deployer.preflight = playbook.Preflight{OS: "Linux", Arch: "x86_64", Systemd: true, Root: true}
	good, err := service.Check(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !good.Reachable || good.Arch != "x86_64" || !good.Systemd || !good.Root {
		t.Fatalf("preflight = %+v", good)
	}
}

func TestHealthStampsLastSeen(t *testing.T) {
	repo := newFakeRepo()
	service := newService(repo, newFakeDeployer())
	host := seedHost(t, service, repo)
	_ = repo.SetState(context.Background(), host.ID, domainremotehost.StateInstalled, "abc123", "", nil)

	health, err := service.Health(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if !health.Reachable || health.HostID != host.ID {
		t.Fatalf("health = %+v", health)
	}
	if repo.hosts[host.ID].LastSeenAt == nil {
		t.Fatal("a connected node must stamp last_seen_at")
	}

	offline := New(repo, newFakeDeployer(), fakeBinaries{available: true}, fakePresence{}, nil, nil, testOptions())
	unhealthy, err := offline.Health(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if unhealthy.Reachable || !strings.Contains(unhealthy.Error, "не подключён") {
		t.Fatalf("health = %+v", unhealthy)
	}
}

func TestStopRunMarksTheRunCancelled(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	run, err := service.Install(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	stopped, err := service.StopRun(adminContext(), run.ID)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.Status != domainremotehost.StatusCancelled {
		t.Fatalf("status = %q", stopped.Status)
	}
	if _, err := service.Run(adminContext(), " "); !errors.Is(err, domainremotehost.ErrRunIDRequired) {
		t.Fatalf("blank run id = %v", err)
	}
}

func TestRecoverFailsRunsLeftBehindByARestart(t *testing.T) {
	repo := newFakeRepo()
	deployer := newFakeDeployer()
	service := newService(repo, deployer)
	host := seedHost(t, service, repo)

	run, err := service.Install(adminContext(), host.ID)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := service.Recover(adminContext()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	stored := repo.runs[run.ID]
	if stored.Status != domainremotehost.StatusFailed || stored.FinishedAt == nil {
		t.Fatalf("run after recover = %+v", stored)
	}
}

func mustStatus(t *testing.T, deployer *fakeDeployer, runID string) playbook.RunStatus {
	t.Helper()
	status, ok := deployer.Status(runID)
	if !ok {
		t.Fatalf("run %s is unknown to the deployer", runID)
	}
	return status
}
