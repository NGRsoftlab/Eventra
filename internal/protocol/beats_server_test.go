package protocol

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"epsgen/internal/config"
)

type fakeBeatsServer struct {
	ln       net.Listener
	mu       sync.Mutex
	received int
	windows  []uint32
	noAck    bool
}

func newFakeBeatsServer(t *testing.T) *fakeBeatsServer {
	t.Helper()
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	s := &fakeBeatsServer{ln: ln}
	go s.serve()
	return s
}

func (s *fakeBeatsServer) addr() string { return s.ln.Addr().String() }

func (s *fakeBeatsServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.received
}

func (s *fakeBeatsServer) serve() {
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	reader := conn
	var window, inWindow uint32
	header := make([]byte, 2)
	for {
		if _, err := io.ReadFull(reader, header); err != nil {
			return
		}
		switch header[1] {
		case lumberjackWindow:
			buf := make([]byte, 4)
			if _, err := io.ReadFull(reader, buf); err != nil {
				return
			}
			window = binary.BigEndian.Uint32(buf)
			inWindow = 0
			s.mu.Lock()
			s.windows = append(s.windows, window)
			s.mu.Unlock()
		case lumberjackJSON:
			meta := make([]byte, 8)
			if _, err := io.ReadFull(reader, meta); err != nil {
				return
			}
			seq := binary.BigEndian.Uint32(meta[0:4])
			length := binary.BigEndian.Uint32(meta[4:8])
			if _, err := io.ReadFull(reader, make([]byte, length)); err != nil {
				return
			}
			inWindow++
			s.mu.Lock()
			s.received++
			full := window > 0 && inWindow == window && !s.noAck
			s.mu.Unlock()
			if full {
				ack := []byte{lumberjackVersionV2, lumberjackAck, 0, 0, 0, 0}
				binary.BigEndian.PutUint32(ack[2:], seq)
				if _, err := conn.Write(ack); err != nil {
					return
				}
			}
		default:
			return
		}
	}
}

func (s *fakeBeatsServer) announced() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint32(nil), s.windows...)
}

func TestBeatsSenderSendAnnouncesSingleEventWindow(t *testing.T) {
	server := newFakeBeatsServer(t)
	sender, err := NewBeatsSender(config.TargetConfig{Target: server.addr()})
	if err != nil {
		t.Fatalf("NewBeatsSender: %v", err)
	}
	defer sender.Close()

	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := sender.Send(ctx, []byte(fmt.Sprintf(`{"n":%d}`, i)))
		cancel()
		if err != nil {
			t.Fatalf("Send #%d: %v", i, err)
		}
	}
	if got := server.count(); got != 3 {
		t.Fatalf("server received %d events, want 3", got)
	}
	if windows := server.announced(); len(windows) != 3 || windows[0] != 1 || windows[1] != 1 || windows[2] != 1 {
		t.Fatalf("announced windows = %v, want [1 1 1]", windows)
	}
}

func TestBeatsSenderSendBatchSplitsIntoAcknowledgedWindows(t *testing.T) {
	server := newFakeBeatsServer(t)
	sender, err := NewBeatsSender(config.TargetConfig{Target: server.addr()})
	if err != nil {
		t.Fatalf("NewBeatsSender: %v", err)
	}
	defer sender.Close()

	const total = beatsWindowSize + 88
	payloads := make([][]byte, total)
	for i := range payloads {
		payloads[i] = []byte(fmt.Sprintf(`{"n":%d}`, i))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sent, err := sender.SendBatch(ctx, payloads)
	if err != nil {
		t.Fatalf("SendBatch: %v", err)
	}
	if sent != total {
		t.Fatalf("sent = %d, want %d", sent, total)
	}
	if got := server.count(); got != total {
		t.Fatalf("server received %d events, want %d", got, total)
	}
	if windows := server.announced(); len(windows) != 2 || windows[0] != beatsWindowSize || windows[1] != 88 {
		t.Fatalf("announced windows = %v, want [%d 88]", windows, beatsWindowSize)
	}
}

func TestBeatsSenderSendBatchCountsOnlyAcknowledgedEvents(t *testing.T) {
	server := newFakeBeatsServer(t)
	server.mu.Lock()
	server.noAck = true
	server.mu.Unlock()
	sender, err := NewBeatsSender(config.TargetConfig{Target: server.addr()})
	if err != nil {
		t.Fatalf("NewBeatsSender: %v", err)
	}
	defer sender.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	sent, err := sender.SendBatch(ctx, [][]byte{[]byte(`{"n":1}`), []byte(`{"n":2}`)})
	if err == nil {
		t.Fatal("SendBatch succeeded without ack")
	}
	if sent != 0 {
		t.Fatalf("sent = %d, want 0", sent)
	}
}

func TestBeatsSenderSendWindowAnnouncesExactSizeAndWaitsForAck(t *testing.T) {
	server := newFakeBeatsServer(t)
	sender, err := NewBeatsSender(config.TargetConfig{Target: server.addr()})
	if err != nil {
		t.Fatalf("NewBeatsSender: %v", err)
	}
	defer sender.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sent, err := sender.SendWindow(ctx, [][]byte{[]byte(`{"n":1}`), []byte(`{"n":2}`)})
	if err != nil {
		t.Fatalf("SendWindow: %v", err)
	}
	if sent != 2 {
		t.Fatalf("sent = %d, want 2", sent)
	}
	if got := server.count(); got != 2 {
		t.Fatalf("server received %d events before ack, want 2", got)
	}
	server.mu.Lock()
	windows := append([]uint32(nil), server.windows...)
	server.mu.Unlock()
	if len(windows) != 1 || windows[0] != 2 {
		t.Fatalf("announced windows = %v, want [2]", windows)
	}
}

func TestBeatsSenderSendWindowFailsWithoutAck(t *testing.T) {
	server := newFakeBeatsServer(t)
	server.mu.Lock()
	server.noAck = true
	server.mu.Unlock()
	sender, err := NewBeatsSender(config.TargetConfig{Target: server.addr()})
	if err != nil {
		t.Fatalf("NewBeatsSender: %v", err)
	}
	defer sender.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	sent, err := sender.SendWindow(ctx, [][]byte{[]byte(`{"n":1}`)})
	if err == nil {
		t.Fatal("SendWindow succeeded without ack")
	}
	if sent != 0 {
		t.Fatalf("sent = %d, want 0", sent)
	}
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
