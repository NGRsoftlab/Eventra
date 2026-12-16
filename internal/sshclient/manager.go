package sshclient

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"epsgen/internal/safego"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	DefaultMaxSessionsPerUser = 10
	DefaultIdleTimeout        = 30 * time.Minute
	DefaultTerminalType       = "xterm-256color"
)

var (
	ErrSessionNotFound = errors.New("ssh session not found")
	ErrTooManySessions = errors.New("too many open ssh sessions")
)

type Manager struct {
	dialer      *Dialer
	maxPerUser  int
	idleTimeout time.Duration

	mu       sync.Mutex
	sessions map[string]*Session
}

func NewManager(dialer *Dialer, maxPerUser int, idleTimeout time.Duration) *Manager {
	manager := &Manager{dialer: dialer, sessions: map[string]*Session{}}
	manager.SetLimits(maxPerUser, idleTimeout)
	return manager
}

func (m *Manager) SetLimits(maxPerUser int, idleTimeout time.Duration) {
	if maxPerUser <= 0 {
		maxPerUser = DefaultMaxSessionsPerUser
	}
	if idleTimeout <= 0 {
		idleTimeout = DefaultIdleTimeout
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxPerUser = maxPerUser
	m.idleTimeout = idleTimeout
}

type OpenRequest struct {
	Target   Target
	Actor    Actor
	HostID   int64
	HostName string
	Cols     int
	Rows     int
}

func (m *Manager) Open(ctx context.Context, req OpenRequest) (*Session, error) {
	if err := m.checkQuota(req.Actor.UserID); err != nil {
		return nil, err
	}

	conn, err := m.dialer.Dial(ctx, req.Target, req.Actor)
	if err != nil {
		return nil, err
	}

	session, err := conn.Client.NewSession()
	if err != nil {
		_ = conn.Client.Close()
		return nil, fmt.Errorf("open ssh session: %w", err)
	}

	cols, rows := normalizeWindow(req.Cols, req.Rows)
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty(DefaultTerminalType, rows, cols, modes); err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, fmt.Errorf("request pty: %w", err)
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	if err := session.Shell(); err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}

	id, err := newSessionID()
	if err != nil {
		_ = session.Close()
		_ = conn.Client.Close()
		return nil, err
	}

	now := time.Now().UTC()
	live := &Session{
		id:           id,
		ownerUserID:  req.Actor.UserID,
		hostID:       req.HostID,
		hostName:     req.HostName,
		address:      req.Target.Address(),
		username:     req.Target.Username,
		fingerprint:  conn.Fingerprint,
		createdAt:    now,
		client:       conn.Client,
		session:      session,
		stdin:        stdin,
		scrollback:   newByteRing(scrollbackBytes),
		subscribers:  map[int64]chan []byte{},
		lastActivity: now,
		done:         make(chan struct{}),
	}

	m.mu.Lock()
	m.sessions[id] = live
	m.mu.Unlock()

	safego.Go("sshclient stdout pump "+id, func() { live.pump(stdout) })
	safego.Go("sshclient stderr pump "+id, func() { live.pump(stderr) })
	safego.Go("sshclient session wait "+id, func() {
		err := session.Wait()
		reason := "shell exited"
		if err != nil {
			reason = err.Error()
		}
		live.finish(reason)
		log.Printf("sshclient: session %s to %s ended: %s", id, live.address, reason)
	})

	log.Printf("sshclient: session %s opened to %s@%s by user %d",
		id, req.Target.Username, req.Target.Address(), req.Actor.UserID)
	return live, nil
}

func (m *Manager) checkQuota(userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	open := 0
	for _, session := range m.sessions {
		if session.ownerUserID == userID && !session.isClosed() {
			open++
		}
	}
	if open >= m.maxPerUser {
		return fmt.Errorf("%w: limit is %d", ErrTooManySessions, m.maxPerUser)
	}
	return nil
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (m *Manager) Get(id string, ownerUserID int64) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[id]
	if !ok || session.ownerUserID != ownerUserID {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

func (m *Manager) List(ownerUserID int64) []SessionInfo {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, session := range m.sessions {
		if session.ownerUserID == ownerUserID {
			sessions = append(sessions, session)
		}
	}
	m.mu.Unlock()

	out := make([]SessionInfo, 0, len(sessions))
	for _, session := range sessions {
		out = append(out, session.Info())
	}
	return out
}

func (m *Manager) Close(id string, ownerUserID int64, reason string) error {
	session, err := m.Get(id, ownerUserID)
	if err != nil {
		return err
	}
	session.finish(reason)
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
	return nil
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.sessions = map[string]*Session{}
	m.mu.Unlock()

	for _, session := range sessions {
		session.finish("server shutting down")
	}
}

func (m *Manager) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	safego.Go("sshclient session reaper", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				safego.Run("sshclient reap", func() { m.reap(time.Now().UTC()) })
			}
		}
	})
}

func (m *Manager) reap(now time.Time) int {
	m.mu.Lock()
	idleTimeout := m.idleTimeout
	expired := make([]*Session, 0)
	for id, session := range m.sessions {
		info := session.Info()
		if info.Closed {
			delete(m.sessions, id)
			continue
		}
		if info.Attachments == 0 && now.Sub(info.LastActivity) > idleTimeout {
			expired = append(expired, session)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()

	for _, session := range expired {
		log.Printf("sshclient: session %s to %s closed after %s idle", session.id, session.address, idleTimeout)
		session.finish("closed after being idle")
	}
	return len(expired)
}

func normalizeWindow(cols, rows int) (int, int) {
	if cols <= 0 || cols > 500 {
		cols = 80
	}
	if rows <= 0 || rows > 300 {
		rows = 24
	}
	return cols, rows
}

func newSessionID() (string, error) {
	var raw [18]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
