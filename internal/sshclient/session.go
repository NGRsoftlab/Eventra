package sshclient

import (
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	scrollbackBytes = 128 << 10
	readChunkBytes  = 32 << 10
)

type SessionInfo struct {
	ID           string    `json:"id"`
	HostID       int64     `json:"host_id"`
	HostName     string    `json:"host_name"`
	Address      string    `json:"address"`
	Username     string    `json:"username"`
	Fingerprint  string    `json:"fingerprint"`
	CreatedAt    time.Time `json:"created_at"`
	LastActivity time.Time `json:"last_activity"`
	Closed       bool      `json:"closed"`
	CloseReason  string    `json:"close_reason,omitempty"`
	Attachments  int       `json:"attachments"`
}

type Session struct {
	id          string
	ownerUserID int64
	hostID      int64
	hostName    string
	address     string
	username    string
	fingerprint string
	createdAt   time.Time

	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser

	sftpMu sync.Mutex
	sftp   *sftp.Client

	monitorMu   sync.Mutex
	monitorPrev *monitorSample
	monitorLast *Monitor

	mu           sync.Mutex
	scrollback   *byteRing
	subscribers  map[int64]chan []byte
	nextSub      int64
	lastActivity time.Time
	closed       bool
	closeReason  string
	done         chan struct{}
}

func (s *Session) ID() string { return s.id }

func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionInfo{
		ID:           s.id,
		HostID:       s.hostID,
		HostName:     s.hostName,
		Address:      s.address,
		Username:     s.username,
		Fingerprint:  s.fingerprint,
		CreatedAt:    s.createdAt,
		LastActivity: s.lastActivity,
		Closed:       s.closed,
		CloseReason:  s.closeReason,
		Attachments:  len(s.subscribers),
	}
}

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Write(data []byte) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("session %s is closed", s.id)
	}
	s.lastActivity = time.Now().UTC()
	s.mu.Unlock()
	_, err := s.stdin.Write(data)
	return err
}

func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.lastActivity = time.Now().UTC()
	s.mu.Unlock()
	return s.session.WindowChange(rows, cols)
}

func (s *Session) Attach(buffer int) (scrollback []byte, truncated bool, out <-chan []byte, cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextSub
	s.nextSub++
	channel := make(chan []byte, buffer)
	s.subscribers[id] = channel
	s.lastActivity = time.Now().UTC()
	return s.scrollback.Snapshot(), s.scrollback.Truncated(), channel, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if existing, ok := s.subscribers[id]; ok {
			delete(s.subscribers, id)
			close(existing)
		}
	}
}

func (s *Session) broadcast(chunk []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scrollback.Write(chunk)
	s.lastActivity = time.Now().UTC()
	for id, subscriber := range s.subscribers {
		select {
		case subscriber <- append([]byte(nil), chunk...):
		default:
			delete(s.subscribers, id)
			close(subscriber)
		}
	}
}

func (s *Session) pump(reader io.Reader) {
	buffer := make([]byte, readChunkBytes)
	for {
		read, err := reader.Read(buffer)
		if read > 0 {
			s.broadcast(buffer[:read])
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) finish(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.closeReason = reason
	subscribers := s.subscribers
	s.subscribers = map[int64]chan []byte{}
	s.mu.Unlock()

	for _, subscriber := range subscribers {
		close(subscriber)
	}
	close(s.done)
	s.closeSFTP()
	_ = s.stdin.Close()
	_ = s.session.Close()
	_ = s.client.Close()
}
