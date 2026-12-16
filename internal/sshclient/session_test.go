package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type windowSize struct {
	Cols int
	Rows int
}

type shellServer struct {
	Host string
	Port int

	mu      sync.Mutex
	windows []windowSize
	ptyReqs int
}

func (s *shellServer) recordWindow(size windowSize) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.windows = append(s.windows, size)
}

func (s *shellServer) windowHistory() []windowSize {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]windowSize{}, s.windows...)
}

func (s *shellServer) ptyRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ptyReqs
}

func parseWindowChange(payload []byte) windowSize {
	if len(payload) < 8 {
		return windowSize{}
	}
	return windowSize{
		Cols: int(binary.BigEndian.Uint32(payload[0:4])),
		Rows: int(binary.BigEndian.Uint32(payload[4:8])),
	}
}

func parsePtyRequest(payload []byte) windowSize {
	if len(payload) < 4 {
		return windowSize{}
	}
	termLen := int(binary.BigEndian.Uint32(payload[0:4]))
	offset := 4 + termLen
	if len(payload) < offset+8 {
		return windowSize{}
	}
	return windowSize{
		Cols: int(binary.BigEndian.Uint32(payload[offset : offset+4])),
		Rows: int(binary.BigEndian.Uint32(payload[offset+4 : offset+8])),
	}
}

func serveSFTP(channel ssh.Channel, root string) {
	options := []sftp.ServerOption{}
	if root != "" {
		options = append(options, sftp.WithServerWorkingDirectory(root))
	}
	server, err := sftp.NewServer(channel, options...)
	if err != nil {
		_ = channel.Close()
		return
	}
	_ = server.Serve()
	_ = server.Close()
	_ = channel.Close()
}

func startShellServer(t *testing.T, password string, banner string) *shellServer {
	t.Helper()
	return startShellServerWithSFTP(t, password, banner, "")
}

func startShellServerWithSFTP(t *testing.T, password string, banner string, sftpRoot string) *shellServer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, offered []byte) (*ssh.Permissions, error) {
			if string(offered) != password {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		},
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	server := &shellServer{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}

	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				serverConn, channels, globalRequests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					_ = raw.Close()
					return
				}
				defer func() { _ = serverConn.Close() }()
				go ssh.DiscardRequests(globalRequests)

				for newChannel := range channels {
					if newChannel.ChannelType() != "session" {
						_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions")
						continue
					}
					channel, requests, err := newChannel.Accept()
					if err != nil {
						return
					}
					go func() {
						for req := range requests {
							switch req.Type {
							case "pty-req":
								server.mu.Lock()
								server.ptyReqs++
								server.mu.Unlock()
								server.recordWindow(parsePtyRequest(req.Payload))
								_ = req.Reply(true, nil)
							case "window-change":
								server.recordWindow(parseWindowChange(req.Payload))
							case "subsystem":
								if len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp" {
									_ = req.Reply(true, nil)
									go serveSFTP(channel, sftpRoot)
									continue
								}
								_ = req.Reply(false, nil)
							case "shell":
								_ = req.Reply(true, nil)
								if banner != "" {
									_, _ = channel.Write([]byte(banner))
								}
								go func() {
									_, _ = io.Copy(channel, channel)
									_ = channel.Close()
								}()
							default:
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()

	return server
}

func (s *shellServer) target(password string) Target {
	return Target{Host: s.Host, Port: s.Port, Username: "tester", Password: password}
}

func newTestManager(t *testing.T, maxPerUser int, idle time.Duration) *Manager {
	t.Helper()
	dialer := NewDialer(newMemoryKnownHosts(), 5*time.Second)
	manager := NewManager(dialer, maxPerUser, idle)
	t.Cleanup(manager.CloseAll)
	return manager
}

func waitFor(t *testing.T, seed []byte, output <-chan []byte, want string, timeout time.Duration) string {
	t.Helper()
	deadline := time.After(timeout)
	var seen strings.Builder
	seen.Write(seed)
	if strings.Contains(seen.String(), want) {
		return seen.String()
	}
	for {
		select {
		case chunk, ok := <-output:
			if !ok {
				t.Fatalf("output channel closed while waiting for %q, saw %q", want, seen.String())
			}
			seen.Write(chunk)
			if strings.Contains(seen.String(), want) {
				return seen.String()
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q, saw %q", want, seen.String())
		}
	}
}

func TestSessionRoundTripsTerminalBytes(t *testing.T) {
	server := startShellServer(t, "secret", "welcome\r\n")
	manager := newTestManager(t, 5, time.Minute)

	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"),
		Actor:  Actor{UserID: 1, Username: "tester"},
		Cols:   120, Rows: 40,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	scrollback, _, output, cancel := session.Attach(64)
	defer cancel()

	waitFor(t, scrollback, output, "welcome", 5*time.Second)

	if err := session.Write([]byte("hello terminal")); err != nil {
		t.Fatalf("write: %v", err)
	}
	waitFor(t, nil, output, "hello terminal", 5*time.Second)

	if server.ptyRequests() != 1 {
		t.Fatalf("pty requests = %d, want 1", server.ptyRequests())
	}
	if history := server.windowHistory(); len(history) == 0 || history[0].Cols != 120 || history[0].Rows != 40 {
		t.Fatalf("initial window = %+v, want 120x40", history)
	}
}

func TestSessionResizeReachesTheRemote(t *testing.T) {
	server := startShellServer(t, "secret", "ready\r\n")
	manager := newTestManager(t, 5, time.Minute)

	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1}, Cols: 80, Rows: 24,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	scrollback, _, output, cancel := session.Attach(64)
	defer cancel()
	waitFor(t, scrollback, output, "ready", 5*time.Second)

	if err := session.Resize(132, 50); err != nil {
		t.Fatalf("resize: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		history := server.windowHistory()
		if len(history) >= 2 && history[len(history)-1].Cols == 132 && history[len(history)-1].Rows == 50 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("resize never reached the remote, history=%+v", server.windowHistory())
}

func TestSessionReplaysScrollbackToLateSubscriber(t *testing.T) {
	server := startShellServer(t, "secret", "banner-line\r\n")
	manager := newTestManager(t, 5, time.Minute)

	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	firstScrollback, _, output, cancel := session.Attach(64)
	waitFor(t, firstScrollback, output, "banner-line", 5*time.Second)
	cancel()

	scrollback, truncated, second, cancelSecond := session.Attach(64)
	defer cancelSecond()
	_ = second

	if !strings.Contains(string(scrollback), "banner-line") {
		t.Fatalf("scrollback = %q, want it to contain the banner", scrollback)
	}
	if truncated {
		t.Fatal("short session reported truncated scrollback")
	}
}

func TestManagerEnforcesPerUserSessionLimit(t *testing.T) {
	server := startShellServer(t, "secret", "ok\r\n")
	manager := newTestManager(t, 2, time.Minute)

	for index := 0; index < 2; index++ {
		if _, err := manager.Open(context.Background(), OpenRequest{
			Target: server.target("secret"), Actor: Actor{UserID: 7},
		}); err != nil {
			t.Fatalf("open %d: %v", index, err)
		}
	}

	_, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 7},
	})
	if !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("error = %v, want ErrTooManySessions", err)
	}

	if _, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 8},
	}); err != nil {
		t.Fatalf("other user was blocked by the first user's limit: %v", err)
	}
}

func TestManagerScopesSessionsToTheirOwner(t *testing.T) {
	server := startShellServer(t, "secret", "ok\r\n")
	manager := newTestManager(t, 5, time.Minute)

	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	if _, err := manager.Get(session.ID(), 2); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("another user reached the session: %v", err)
	}
	if _, err := manager.Get(session.ID(), 1); err != nil {
		t.Fatalf("owner could not reach their own session: %v", err)
	}
	if listed := manager.List(2); len(listed) != 0 {
		t.Fatalf("another user listed %d sessions", len(listed))
	}
}

func TestReaperClosesIdleUnattachedSessionsOnly(t *testing.T) {
	server := startShellServer(t, "secret", "ok\r\n")
	manager := newTestManager(t, 5, 30*time.Millisecond)

	idle, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1},
	})
	if err != nil {
		t.Fatalf("open idle: %v", err)
	}
	watched, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1},
	})
	if err != nil {
		t.Fatalf("open watched: %v", err)
	}
	_, _, _, cancel := watched.Attach(64)
	defer cancel()

	time.Sleep(80 * time.Millisecond)
	if reaped := manager.reap(time.Now().UTC()); reaped != 1 {
		t.Fatalf("reaped %d sessions, want 1", reaped)
	}
	if !idle.isClosed() {
		t.Fatal("idle session survived the reaper")
	}
	if watched.isClosed() {
		t.Fatal("reaper closed a session that had a client attached")
	}
}

func TestSessionWriteFailsOnceClosed(t *testing.T) {
	server := startShellServer(t, "secret", "ok\r\n")
	manager := newTestManager(t, 5, time.Minute)

	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"), Actor: Actor{UserID: 1},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := manager.Close(session.ID(), 1, "test"); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := session.Write([]byte("x")); err == nil {
		t.Fatal("write to a closed session succeeded")
	}
	select {
	case <-session.Done():
	case <-time.After(time.Second):
		t.Fatal("Done was not closed after the session ended")
	}
}
