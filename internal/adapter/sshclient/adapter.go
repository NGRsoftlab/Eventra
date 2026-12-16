package sshclient

import (
	"context"
	"time"

	"epsgen/internal/sshclient"
)

type Connector struct {
	dialer *sshclient.Dialer
}

func NewConnector(dialer *sshclient.Dialer) *Connector {
	return &Connector{dialer: dialer}
}

func (c *Connector) Dial(ctx context.Context, target sshclient.Target, actor sshclient.Actor) (*sshclient.Connection, error) {
	return c.dialer.Dial(ctx, target, actor)
}

type Sessions struct {
	manager *sshclient.Manager
}

func NewSessions(manager *sshclient.Manager) *Sessions {
	return &Sessions{manager: manager}
}

func (s *Sessions) Open(ctx context.Context, request sshclient.OpenRequest) (*sshclient.Session, error) {
	return s.manager.Open(ctx, request)
}

func (s *Sessions) List(owner int64) []sshclient.SessionInfo {
	return s.manager.List(owner)
}

func (s *Sessions) Get(id string, owner int64) (*sshclient.Session, error) {
	return s.manager.Get(id, owner)
}

func (s *Sessions) Close(id string, owner int64, reason string) error {
	return s.manager.Close(id, owner, reason)
}

func (s *Sessions) CloseAll() {
	s.manager.CloseAll()
}

func (s *Sessions) StartReaper(ctx context.Context, interval time.Duration) {
	s.manager.StartReaper(ctx, interval)
}

func (s *Sessions) SetLimits(maxPerUser int, idleTimeout time.Duration) {
	s.manager.SetLimits(maxPerUser, idleTimeout)
}
