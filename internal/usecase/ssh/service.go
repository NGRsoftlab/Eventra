package ssh

import (
	"context"
	"errors"
	"strconv"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

type Service struct {
	repo      domainssh.Repository
	connector domainssh.Connector
	sessions  domainssh.Sessions
	audit     audit.Recorder
}

func New(repo domainssh.Repository, connector domainssh.Connector, sessions domainssh.Sessions,
	recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, connector: connector, sessions: sessions, audit: recorder}
}

func (s *Service) Hosts(ctx context.Context) ([]domainssh.Host, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListHosts(ctx, owner)
}

func (s *Service) CreateHost(ctx context.Context, host domainssh.Host) (domainssh.Host, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainssh.Host{}, err
	}
	host.OwnerID = owner
	created, err := s.repo.InsertHost(ctx, host)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "ssh.host.create",
			EntityType: "ssh_host",
			EntityName: host.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domainssh.Host{}, domainssh.NameConflict(host.Name)
		}
		return domainssh.Host{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.host.create",
		EntityType: "ssh_host",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Name,
		Details:    map[string]any{"host": created.Host, "port": created.Port, "username": created.Username},
	})
	return created, nil
}

func (s *Service) UpdateHost(ctx context.Context, id int64, host domainssh.Host) (domainssh.Host, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return domainssh.Host{}, err
	}
	updated, err := s.repo.UpdateHost(ctx, owner, id, host)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "ssh.host.update",
			EntityType: "ssh_host",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: host.Name,
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domainssh.Host{}, domainssh.NameConflict(host.Name)
		}
		return domainssh.Host{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.host.update",
		EntityType: "ssh_host",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Name,
		Details: map[string]any{
			"host":             updated.Host,
			"port":             updated.Port,
			"username":         updated.Username,
			"password_changed": host.Password != nil,
		},
	})
	return updated, nil
}

func (s *Service) DeleteHost(ctx context.Context, id int64) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	existing, err := s.repo.Host(ctx, owner, id)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteHost(ctx, owner, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "ssh.host.delete",
			EntityType: "ssh_host",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: existing.Name,
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.host.delete",
		EntityType: "ssh_host",
		EntityID:   strconv.FormatInt(id, 10),
		EntityName: existing.Name,
		Details:    map[string]any{"host": existing.Host, "port": existing.Port},
	})
	return nil
}

type TestResult struct {
	Fingerprint   string
	KeyType       string
	ServerVersion string
	Pinned        bool
}

func (s *Service) TestHost(ctx context.Context, id int64) (TestResult, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return TestResult{}, err
	}
	target, host, err := s.repo.Target(ctx, owner, id)
	if err != nil {
		return TestResult{}, err
	}
	user, _ := identity.UserFrom(ctx)
	connection, err := s.connector.Dial(ctx, target, sshclient.Actor{UserID: user.ID, Username: user.Username})
	if err != nil {
		return TestResult{}, s.dialError(ctx, "ssh.host.test", host, err)
	}
	defer func() { _ = connection.Client.Close() }()

	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.host.test",
		EntityType: "ssh_host",
		EntityID:   strconv.FormatInt(host.ID, 10),
		EntityName: host.Name,
		Details: map[string]any{
			"host":        host.Host,
			"port":        host.Port,
			"fingerprint": connection.Fingerprint,
			"pinned":      connection.Pinned,
		},
	})
	return TestResult{
		Fingerprint:   connection.Fingerprint,
		KeyType:       connection.KeyType,
		ServerVersion: connection.ServerVersion,
		Pinned:        connection.Pinned,
	}, nil
}

func (s *Service) KnownHosts(ctx context.Context) ([]domainssh.KnownHost, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.ListKnownHosts(ctx, owner)
}

func (s *Service) DeleteKnownHost(ctx context.Context, id int64) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteKnownHost(ctx, owner, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "ssh.known_host.delete",
			EntityType: "ssh_known_host",
			EntityID:   strconv.FormatInt(id, 10),
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.known_host.delete",
		EntityType: "ssh_known_host",
		EntityID:   strconv.FormatInt(id, 10),
	})
	return nil
}

func (s *Service) OpenSession(ctx context.Context, hostID int64, cols int, rows int) (sshclient.SessionInfo, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return sshclient.SessionInfo{}, err
	}
	target, host, err := s.repo.Target(ctx, owner, hostID)
	if err != nil {
		return sshclient.SessionInfo{}, err
	}
	user, _ := identity.UserFrom(ctx)
	session, err := s.sessions.Open(ctx, sshclient.OpenRequest{
		Target:   target,
		Actor:    sshclient.Actor{UserID: user.ID, Username: user.Username},
		HostID:   host.ID,
		HostName: host.Name,
		Cols:     cols,
		Rows:     rows,
	})
	if errors.Is(err, sshclient.ErrTooManySessions) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "ssh.session.open",
			EntityType: "ssh_host",
			EntityID:   strconv.FormatInt(host.ID, 10),
			EntityName: host.Name,
			Details:    map[string]any{"reason": "too_many_sessions"},
		}, err)
		return sshclient.SessionInfo{}, domain.New(domain.KindRateLimited, "ssh_too_many_sessions", err.Error())
	}
	if err != nil {
		return sshclient.SessionInfo{}, s.dialError(ctx, "ssh.session.open", host, err)
	}
	info := session.Info()
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.session.open",
		EntityType: "ssh_host",
		EntityID:   strconv.FormatInt(host.ID, 10),
		EntityName: host.Name,
		Details:    map[string]any{"session_id": info.ID, "address": info.Address, "username": info.Username},
	})
	return info, nil
}

func (s *Service) Sessions(ctx context.Context) ([]sshclient.SessionInfo, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	return s.sessions.List(owner), nil
}

func (s *Service) Session(ctx context.Context, id string) (*sshclient.Session, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	session, err := s.sessions.Get(id, owner)
	if err != nil {
		return nil, domain.New(domain.KindNotFound, "not_found", err.Error())
	}
	return session, nil
}

func (s *Service) CloseSession(ctx context.Context, id string) error {
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	if err := s.sessions.Close(id, owner, "closed by user"); err != nil {
		return domain.New(domain.KindNotFound, "not_found", err.Error())
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "ssh.session.close",
		EntityType: "ssh_session",
		EntityID:   id,
	})
	return nil
}

func (s *Service) RecordFileAction(ctx context.Context, action string, session *sshclient.Session, details map[string]any) {
	info := session.Info()
	if details == nil {
		details = map[string]any{}
	}
	details["address"] = info.Address
	details["username"] = info.Username
	s.audit.Record(ctx, audit.Event{
		Action:     action,
		EntityType: "ssh_session",
		EntityID:   info.ID,
		EntityName: info.HostName,
		Details:    details,
	})
}

func (s *Service) RecordFileFailure(ctx context.Context, action string, session *sshclient.Session, err error, details map[string]any) {
	info := session.Info()
	if details == nil {
		details = map[string]any{}
	}
	s.audit.RecordFailure(ctx, audit.Event{
		Action:     action,
		EntityType: "ssh_session",
		EntityID:   info.ID,
		EntityName: info.HostName,
		Details:    details,
	}, err)
}

func (s *Service) owner(ctx context.Context) (int64, error) {
	if err := s.repo.Ready(); err != nil {
		return 0, err
	}
	user, ok := identity.UserFrom(ctx)
	if !ok || user.ID == 0 {
		return 0, domainssh.ErrProfileUnavailable
	}
	return user.ID, nil
}

func (s *Service) dialError(ctx context.Context, action string, host domainssh.Host, err error) error {
	entityID := strconv.FormatInt(host.ID, 10)
	var mismatch *sshclient.HostKeyMismatchError
	if errors.As(err, &mismatch) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     action,
			EntityType: "ssh_host",
			EntityID:   entityID,
			EntityName: host.Name,
			Details: map[string]any{
				"reason":   "host_key_mismatch",
				"pinned":   mismatch.Pinned,
				"offered":  mismatch.Offered,
				"host":     host.Host,
				"port":     host.Port,
				"key_type": mismatch.KeyType,
			},
		}, err)
		return domain.New(domain.KindConflict, "ssh_host_key_mismatch", mismatch.Error())
	}
	if errors.Is(err, sshclient.ErrAuthFailed) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     action,
			EntityType: "ssh_host",
			EntityID:   entityID,
			EntityName: host.Name,
			Details:    map[string]any{"reason": "auth_failed", "host": host.Host, "port": host.Port},
		}, err)
		return domainssh.ErrAuthFailed
	}
	s.audit.RecordFailure(ctx, audit.Event{
		Action:     action,
		EntityType: "ssh_host",
		EntityID:   entityID,
		EntityName: host.Name,
		Details:    map[string]any{"reason": "connect_failed", "host": host.Host, "port": host.Port},
	}, err)
	return domain.New(domain.KindUpstream, "ssh_connect_failed", err.Error())
}
