package sshclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type memoryKnownHosts struct {
	mu      sync.Mutex
	records map[string]KnownHost
	nextID  int64
	inserts int
}

func newMemoryKnownHosts() *memoryKnownHosts {
	return &memoryKnownHosts{records: map[string]KnownHost{}, nextID: 1}
}

func knownHostKey(owner int64, host string, port int) string {
	return strconv.FormatInt(owner, 10) + "|" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (s *memoryKnownHosts) GetKnownHost(_ context.Context, owner int64, host string, port int) (KnownHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[knownHostKey(owner, host, port)]
	if !ok {
		return KnownHost{}, ErrKnownHostNotFound
	}
	return record, nil
}

func (s *memoryKnownHosts) PinKnownHost(_ context.Context, record KnownHost) (KnownHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := knownHostKey(record.OwnerID, record.Host, record.Port)
	if _, ok := s.records[key]; ok {
		return KnownHost{}, ErrKnownHostExists
	}
	record.ID = s.nextID
	s.nextID++
	s.inserts++
	s.records[key] = record
	return record, nil
}

type authMode int

const (
	authPassword authMode = iota
	authKeyboardInteractive
)

type testServer struct {
	Host        string
	Port        int
	Fingerprint string
}

func startTestServer(t *testing.T, password string, mode authMode) *testServer {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}

	config := &ssh.ServerConfig{}
	switch mode {
	case authPassword:
		config.PasswordCallback = func(_ ssh.ConnMetadata, offered []byte) (*ssh.Permissions, error) {
			if string(offered) != password {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	case authKeyboardInteractive:
		config.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge("", "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			if len(answers) != 1 || answers[0] != password {
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{}, nil
		}
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				serverConn, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					_ = channel.Reject(ssh.Prohibited, "no channels in this test")
				}
				_ = serverConn.Close()
			}()
		}
	}()

	address := listener.Addr().(*net.TCPAddr)
	return &testServer{
		Host:        "127.0.0.1",
		Port:        address.Port,
		Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
	}
}

func (s *testServer) target(password string) Target {
	return Target{Host: s.Host, Port: s.Port, Username: "tester", Password: password}
}

func TestDialPinsHostKeyOnFirstConnection(t *testing.T) {
	server := startTestServer(t, "secret", authPassword)
	store := newMemoryKnownHosts()
	dialer := NewDialer(store, 5*time.Second)

	conn, err := dialer.Dial(context.Background(), server.target("secret"), Actor{UserID: 7, Username: "tester"})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Client.Close() }()

	if !conn.Pinned {
		t.Fatal("first connection did not report pinning the key")
	}
	if conn.Fingerprint != server.Fingerprint {
		t.Fatalf("fingerprint = %q, want %q", conn.Fingerprint, server.Fingerprint)
	}
	stored, err := store.GetKnownHost(context.Background(), 7, server.Host, server.Port)
	if err != nil {
		t.Fatalf("host key was not pinned: %v", err)
	}
	if stored.Fingerprint != server.Fingerprint {
		t.Fatalf("pinned fingerprint = %q, want %q", stored.Fingerprint, server.Fingerprint)
	}
	if stored.OwnerID != 7 {
		t.Fatalf("pin did not record the owner: %+v", stored)
	}
}

func TestDialReusesPinnedHostKeyWithoutRepinning(t *testing.T) {
	server := startTestServer(t, "secret", authPassword)
	store := newMemoryKnownHosts()
	dialer := NewDialer(store, 5*time.Second)

	first, err := dialer.Dial(context.Background(), server.target("secret"), Actor{})
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	_ = first.Client.Close()

	second, err := dialer.Dial(context.Background(), server.target("secret"), Actor{})
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	defer func() { _ = second.Client.Close() }()

	if second.Pinned {
		t.Fatal("second connection re-pinned an already known key")
	}
	if store.inserts != 1 {
		t.Fatalf("store saw %d inserts, want 1", store.inserts)
	}
}

func TestDialRejectsChangedHostKey(t *testing.T) {
	server := startTestServer(t, "secret", authPassword)
	store := newMemoryKnownHosts()
	if _, err := store.PinKnownHost(context.Background(), KnownHost{
		Host:        server.Host,
		Port:        server.Port,
		KeyType:     "ssh-ed25519",
		Fingerprint: "SHA256:thisIsNotTheKeyTheServerWillOffer",
	}); err != nil {
		t.Fatalf("seed pin: %v", err)
	}
	dialer := NewDialer(store, 5*time.Second)

	conn, err := dialer.Dial(context.Background(), server.target("secret"), Actor{})
	if err == nil {
		_ = conn.Client.Close()
		t.Fatal("dial succeeded against a changed host key")
	}
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("error = %v, want HostKeyMismatchError", err)
	}
	if mismatch.Offered != server.Fingerprint {
		t.Fatalf("offered = %q, want %q", mismatch.Offered, server.Fingerprint)
	}
	if mismatch.Pinned != "SHA256:thisIsNotTheKeyTheServerWillOffer" {
		t.Fatalf("pinned = %q", mismatch.Pinned)
	}
}

func TestDialReportsAuthFailureDistinctly(t *testing.T) {
	server := startTestServer(t, "secret", authPassword)
	dialer := NewDialer(newMemoryKnownHosts(), 5*time.Second)

	conn, err := dialer.Dial(context.Background(), server.target("wrong"), Actor{})
	if err == nil {
		_ = conn.Client.Close()
		t.Fatal("dial succeeded with the wrong password")
	}
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("error = %v, want ErrAuthFailed", err)
	}
}

func TestDialAuthenticatesAgainstKeyboardInteractiveOnlyServer(t *testing.T) {
	server := startTestServer(t, "secret", authKeyboardInteractive)
	dialer := NewDialer(newMemoryKnownHosts(), 5*time.Second)

	conn, err := dialer.Dial(context.Background(), server.target("secret"), Actor{})
	if err != nil {
		t.Fatalf("dial against keyboard-interactive server: %v", err)
	}
	_ = conn.Client.Close()
}

func TestDialReportsUnreachableHost(t *testing.T) {
	dialer := NewDialer(newMemoryKnownHosts(), 2*time.Second)
	conn, err := dialer.Dial(context.Background(), Target{
		Host: "127.0.0.1", Port: 1, Username: "tester", Password: "secret",
	}, Actor{})
	if err == nil {
		_ = conn.Client.Close()
		t.Fatal("dial succeeded against a closed port")
	}
	if errors.Is(err, ErrAuthFailed) {
		t.Fatalf("unreachable host reported as an auth failure: %v", err)
	}
}

func TestDialClearsHandshakeDeadlineFromTheSession(t *testing.T) {
	server := startTestServer(t, "secret", authPassword)
	dialer := NewDialer(newMemoryKnownHosts(), 900*time.Millisecond)

	conn, err := dialer.Dial(context.Background(), server.target("secret"), Actor{})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Client.Close() }()

	time.Sleep(1200 * time.Millisecond)
	_, _, err = conn.Client.OpenChannel("session", nil)
	var openErr *ssh.OpenChannelError
	if !errors.As(err, &openErr) {
		t.Fatalf("connection did not survive past the handshake deadline: %v", err)
	}
}
