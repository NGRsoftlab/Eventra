package uplinkserver

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/safego"
	"epsgen/internal/servicetls"
	"epsgen/internal/uplink"
)

const (
	telemetryInterval = time.Second
	maxConnections    = 4096
)

type Attacher func(ctx context.Context, hostID int64, link uplink.Link) (func(), error)

type Server struct {
	ca   *x509.CertPool
	cert tls.Certificate

	mu          sync.RWMutex
	attach      map[string]Attacher
	local       map[string]string
	baseCtx     context.Context
	server      *http.Server
	listener    net.Listener
	connections atomic.Int64
}

func NewServer(ca *x509.CertPool, cert tls.Certificate) *Server {
	return &Server{ca: ca, cert: cert, attach: map[string]Attacher{}, local: map[string]string{}, baseCtx: context.Background()}
}

func (s *Server) PinLocal(role string, certFile string) {
	s.mu.Lock()
	s.local[role] = certFile
	s.mu.Unlock()
}

func (s *Server) checkLocal(role string, hostID int64, serial string) error {
	if hostID != 0 {
		return nil
	}
	s.mu.RLock()
	certFile, pinned := s.local[role]
	s.mu.RUnlock()
	if !pinned {
		return nil
	}
	expected, err := servicetls.CertificateSerial(certFile)
	if err != nil {
		return fmt.Errorf("built-in %s certificate: %w", role, err)
	}
	if !strings.EqualFold(expected, serial) {
		return fmt.Errorf("built-in %s presented certificate %s, expected %s", role, serial, expected)
	}
	return nil
}

func (s *Server) Register(role string, attach Attacher) {
	s.mu.Lock()
	s.attach[role] = attach
	s.mu.Unlock()
}

func (s *Server) attacher(role string) (Attacher, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	attach, ok := s.attach[role]
	return attach, ok
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+uplink.Path, s.connect)
	return mux
}

func (s *Server) Start(ctx context.Context, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen for nodes on %s: %w", addr, err)
	}
	server := &http.Server{
		Handler:           s.Handler(),
		TLSConfig:         servicetls.IdentityServerConfig(s.ca, s.cert),
		ReadHeaderTimeout: uplink.HandshakeTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	s.mu.Lock()
	s.baseCtx = ctx
	s.server = server
	s.listener = listener
	s.mu.Unlock()
	safego.Go("uplink listener", func() {
		log.Printf("epsgen: uplink listening on %s", listener.Addr())
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("epsgen: uplink listener failed: %v", err)
		}
	})
	return nil
}

func (s *Server) Addr() net.Addr {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

func (s *Server) Close() {
	s.mu.RLock()
	server := s.server
	s.mu.RUnlock()
	if server != nil {
		_ = server.Close()
	}
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	if !s.acquireConnection() {
		http.Error(w, "too many node connections", http.StatusServiceUnavailable)
		return
	}
	defer s.connections.Add(-1)
	role, hostID, serial, err := identity(r, s.ca)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{uplink.Subprotocol}})
	if err != nil {
		return
	}
	if conn.Subprotocol() != uplink.Subprotocol {
		uplink.Refuse(r.Context(), conn, "subprotocol "+uplink.Subprotocol+" is required")
		return
	}
	ctx := r.Context()
	label := uplink.Identity(role, hostID)
	envelope, err := uplink.ReadEnvelope(ctx, conn, uplink.TypeHello)
	if err != nil {
		uplink.Refuse(ctx, conn, "hello expected: "+err.Error())
		return
	}
	var hello uplink.Hello
	if err := uplink.Decode(envelope.Payload, &hello); err != nil {
		uplink.Refuse(ctx, conn, "decode hello: "+err.Error())
		return
	}
	if hello.Version != uplink.ProtocolVersion {
		uplink.Refuse(ctx, conn, fmt.Sprintf("protocol version %q is not supported, expected %q", hello.Version, uplink.ProtocolVersion))
		return
	}
	if hello.Role != role {
		uplink.Refuse(ctx, conn, fmt.Sprintf("certificate is issued to %s, hello says %s", role, hello.Role))
		return
	}
	attach, ok := s.attacher(role)
	if !ok {
		uplink.Refuse(ctx, conn, "the console does not accept "+role+" nodes yet")
		return
	}
	if err := s.checkLocal(role, hostID, serial); err != nil {
		log.Printf("epsgen: node %s refused: %v", label, err)
		uplink.Refuse(ctx, conn, err.Error())
		return
	}

	peer := uplink.NewPeer(conn)
	link := uplink.Link{Peer: peer, Hello: hello, Session: newSession(), Serial: serial}
	detach, err := attach(ctx, hostID, link)
	if err != nil {
		log.Printf("epsgen: node %s refused: %v", label, err)
		uplink.Refuse(ctx, conn, err.Error())
		return
	}
	defer detach()
	welcome := uplink.Welcome{
		Session: link.Session, HostID: hostID, Version: uplink.ProtocolVersion, TelemetryMS: telemetryInterval.Milliseconds(),
	}
	raw, err := uplink.Marshal(uplink.TypeWelcome, 0, welcome)
	if err != nil {
		peer.Close("encode welcome")
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, uplink.HandshakeTimeout)
	err = conn.Write(writeCtx, websocket.MessageText, raw)
	cancel()
	if err != nil {
		peer.Close("write welcome")
		return
	}
	log.Printf("epsgen: node %s connected from %s session=%s version=%s", label, r.RemoteAddr, link.Session, hello.Version)
	peer.KeepAlive(uplink.DefaultPingInterval)
	err = peer.Run(s.context())
	log.Printf("epsgen: node %s session=%s closed: %v", label, link.Session, err)
}

func (s *Server) context() context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseCtx
}

func (s *Server) acquireConnection() bool {
	for {
		current := s.connections.Load()
		if current >= maxConnections {
			return false
		}
		if s.connections.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

func identity(r *http.Request, ca *x509.CertPool) (string, int64, string, error) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", 0, "", errors.New("client certificate is required")
	}
	raw := make([][]byte, 0, len(r.TLS.PeerCertificates))
	for _, certificate := range r.TLS.PeerCertificates {
		raw = append(raw, certificate.Raw)
	}
	certificate, err := servicetls.VerifyIdentity(ca, raw)
	if err != nil {
		return "", 0, "", err
	}
	role, hostID, ok := uplink.ParseIdentity(certificate.Subject.CommonName)
	if !ok {
		return "", 0, "", fmt.Errorf("certificate %q is not a node identity", certificate.Subject.CommonName)
	}
	return role, hostID, certificate.SerialNumber.Text(16), nil
}

func newSession() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("s%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func Addresses(publicURL string, configured []string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[strings.ToLower(value)] {
			return
		}
		seen[strings.ToLower(value)] = true
		out = append(out, value)
	}
	if parsed, err := url.Parse(strings.TrimSpace(publicURL)); err == nil {
		add(parsed.Hostname())
	}
	for _, value := range configured {
		add(value)
	}
	add("epsgen")
	add("localhost")
	add("127.0.0.1")
	if name, err := os.Hostname(); err == nil {
		add(name)
	}
	return out
}
