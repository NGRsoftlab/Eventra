package ssh

import (
	"context"
	"errors"
	"testing"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

type memoryRepo struct {
	ready   error
	hosts   map[int64]domainssh.Host
	secrets map[int64]string
	known   map[int64]domainssh.KnownHost
	nextID  int64
	deleted []int64
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		hosts:   map[int64]domainssh.Host{},
		secrets: map[int64]string{},
		known:   map[int64]domainssh.KnownHost{1: {ID: 1, OwnerID: 1, Host: "stand", Port: 22}},
		nextID:  1,
	}
}

func (m *memoryRepo) Ready() error { return m.ready }

func (m *memoryRepo) ListHosts(_ context.Context, owner int64) ([]domainssh.Host, error) {
	items := []domainssh.Host{}
	for _, host := range m.hosts {
		if host.OwnerID == owner {
			items = append(items, host)
		}
	}
	return items, nil
}

func (m *memoryRepo) Host(_ context.Context, owner int64, id int64) (domainssh.Host, error) {
	host, ok := m.hosts[id]
	if !ok || host.OwnerID != owner {
		return domainssh.Host{}, domain.ErrNotFound
	}
	return host, nil
}

func (m *memoryRepo) Target(ctx context.Context, owner int64, id int64) (sshclient.Target, domainssh.Host, error) {
	host, err := m.Host(ctx, owner, id)
	if err != nil {
		return sshclient.Target{}, domainssh.Host{}, err
	}
	secret, ok := m.secrets[id]
	if !ok {
		return sshclient.Target{}, domainssh.Host{}, domainssh.ErrPasswordMissing
	}
	return sshclient.Target{Host: host.Host, Port: host.Port, Username: host.Username, Password: secret}, host, nil
}

func (m *memoryRepo) InsertHost(_ context.Context, host domainssh.Host) (domainssh.Host, error) {
	for _, existing := range m.hosts {
		if existing.OwnerID == host.OwnerID && existing.Name == host.Name {
			return domainssh.Host{}, domain.ErrAlreadyExists
		}
	}
	host.ID = m.nextID
	m.nextID++
	if host.Password != nil {
		m.secrets[host.ID] = *host.Password
		host.HasSecret = true
	}
	m.hosts[host.ID] = host
	return host, nil
}

func (m *memoryRepo) UpdateHost(_ context.Context, owner int64, id int64, host domainssh.Host) (domainssh.Host, error) {
	existing, ok := m.hosts[id]
	if !ok || existing.OwnerID != owner {
		return domainssh.Host{}, domain.ErrNotFound
	}
	host.ID = id
	host.OwnerID = owner
	if host.Password != nil {
		m.secrets[id] = *host.Password
	}
	_, host.HasSecret = m.secrets[id]
	m.hosts[id] = host
	return host, nil
}

func (m *memoryRepo) DeleteHost(_ context.Context, owner int64, id int64) error {
	host, ok := m.hosts[id]
	if !ok || host.OwnerID != owner {
		return domain.ErrNotFound
	}
	delete(m.hosts, id)
	return nil
}

func (m *memoryRepo) ListKnownHosts(_ context.Context, owner int64) ([]domainssh.KnownHost, error) {
	items := []domainssh.KnownHost{}
	for _, host := range m.known {
		if host.OwnerID == owner {
			items = append(items, host)
		}
	}
	return items, nil
}

func (m *memoryRepo) DeleteKnownHost(_ context.Context, owner int64, id int64) error {
	host, ok := m.known[id]
	if !ok || host.OwnerID != owner {
		return domain.ErrNotFound
	}
	delete(m.known, id)
	m.deleted = append(m.deleted, id)
	return nil
}

type fakeConnector struct {
	connection *sshclient.Connection
	err        error
}

func (f fakeConnector) Dial(context.Context, sshclient.Target, sshclient.Actor) (*sshclient.Connection, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.connection, nil
}

type fakeSessions struct{}

func (fakeSessions) Open(context.Context, sshclient.OpenRequest) (*sshclient.Session, error) {
	return nil, sshclient.ErrTooManySessions
}

func (fakeSessions) List(int64) []sshclient.SessionInfo { return nil }

func (fakeSessions) Get(string, int64) (*sshclient.Session, error) {
	return nil, errors.New("session not found")
}

func (fakeSessions) Close(string, int64, string) error {
	return errors.New("session not found")
}

func newService(repo *memoryRepo, connector fakeConnector) *Service {
	return New(repo, connector, fakeSessions{}, nil)
}

func userContext(id int64, roles ...string) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: id, Username: "user", Roles: roles, Active: true},
	})
}

func TestHostsRequireAnAuthenticatedOwner(t *testing.T) {
	service := newService(newMemoryRepo(), fakeConnector{})

	if _, err := service.Hosts(context.Background()); !errors.Is(err, domainssh.ErrProfileUnavailable) {
		t.Fatalf("expected profile_unavailable, got %v", err)
	}
}

func TestHostsReportMissingEncryption(t *testing.T) {
	repo := newMemoryRepo()
	repo.ready = domainssh.ErrEncryptionUnavailable
	service := newService(repo, fakeConnector{})

	if _, err := service.Hosts(userContext(1)); !errors.Is(err, domainssh.ErrEncryptionUnavailable) {
		t.Fatalf("expected encryption error, got %v", err)
	}
}

func TestHostNameConflictIsReported(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, fakeConnector{})
	ctx := userContext(1)
	password := "secret"

	host, err := domainssh.New(domainssh.Host{Name: "stand", Host: "10.0.0.1", Username: "root", Password: &password})
	if err != nil {
		t.Fatalf("build host: %v", err)
	}
	if _, err := service.CreateHost(ctx, host); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = service.CreateHost(ctx, host)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
}

func TestHostsAreScopedToTheirOwner(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, fakeConnector{})
	password := "secret"
	host, _ := domainssh.New(domainssh.Host{Name: "stand", Host: "10.0.0.1", Username: "root", Password: &password})
	created, err := service.CreateHost(userContext(1), host)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := service.Hosts(userContext(2)); err != nil {
		t.Fatalf("list: %v", err)
	}
	if hosts, _ := service.Hosts(userContext(2)); len(hosts) != 0 {
		t.Fatalf("another user sees %d hosts", len(hosts))
	}
	if err := service.DeleteHost(userContext(2), created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-owner delete: %v", err)
	}
}

func TestTestHostReportsMissingPassword(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, fakeConnector{})
	host, _ := domainssh.New(domainssh.Host{Name: "stand", Host: "10.0.0.1", Username: "root"})
	created, err := service.CreateHost(userContext(1), host)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := service.TestHost(userContext(1), created.ID); !errors.Is(err, domainssh.ErrPasswordMissing) {
		t.Fatalf("expected ssh_password_missing, got %v", err)
	}
}

func TestTestHostMapsDialFailures(t *testing.T) {
	repo := newMemoryRepo()
	password := "secret"
	host, _ := domainssh.New(domainssh.Host{Name: "stand", Host: "10.0.0.1", Username: "root", Password: &password})

	authService := newService(repo, fakeConnector{err: sshclient.ErrAuthFailed})
	created, err := authService.CreateHost(userContext(1), host)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := authService.TestHost(userContext(1), created.ID); !errors.Is(err, domainssh.ErrAuthFailed) {
		t.Fatalf("expected ssh_auth_failed, got %v", err)
	}

	mismatchService := newService(repo, fakeConnector{err: &sshclient.HostKeyMismatchError{
		Host: "10.0.0.1", Port: 22, Pinned: "a", Offered: "b",
	}})
	_, err = mismatchService.TestHost(userContext(1), created.ID)
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("expected a conflict for a changed key, got %v", err)
	}

	downService := newService(repo, fakeConnector{err: errors.New("connection refused")})
	_, err = downService.TestHost(userContext(1), created.ID)
	if domain.KindOf(err) != domain.KindUpstream {
		t.Fatalf("expected an upstream error, got %v", err)
	}
}

func TestUsersForgetOnlyTheirOwnPinnedKeys(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, fakeConnector{})

	if err := service.DeleteKnownHost(userContext(2, "ssh"), 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger was allowed to unpin: %v", err)
	}
	if err := service.DeleteKnownHost(userContext(1, "ssh"), 1); err != nil {
		t.Fatalf("owner unpin: %v", err)
	}
	if len(repo.deleted) != 1 {
		t.Fatalf("known host was not deleted: %+v", repo.deleted)
	}
}

func TestOpenSessionMapsTheSessionCap(t *testing.T) {
	repo := newMemoryRepo()
	service := newService(repo, fakeConnector{})
	password := "secret"
	host, _ := domainssh.New(domainssh.Host{Name: "stand", Host: "10.0.0.1", Username: "root", Password: &password})
	created, err := service.CreateHost(userContext(1), host)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	_, err = service.OpenSession(userContext(1), created.ID, 80, 24)
	if domain.KindOf(err) != domain.KindRateLimited {
		t.Fatalf("expected a rate limit, got %v", err)
	}
}
