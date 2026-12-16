package uplinkserver_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/adapter/runner"
	runtimeadapter "epsgen/internal/adapter/runtime"
	"epsgen/internal/adapter/uplinkserver"
	"epsgen/internal/config"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/executor"
	"epsgen/internal/node"
	"epsgen/internal/node/generation"
	"epsgen/internal/servicepki"
	"epsgen/internal/uplink"
)

type fixture struct {
	authority *servicepki.Authority
	ca        *x509.CertPool
	server    *uplinkserver.Server
	pool      *runtimeadapter.Pool
	scripts   *runner.ScriptPool
	url       string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	authority := testAuthority(t)
	cert, ca, err := authority.ServerCertificate("epsgen-uplink-endpoint", uplinkserver.Addresses("", nil)...)
	if err != nil {
		t.Fatalf("ServerCertificate() error = %v", err)
	}
	pool := runtimeadapter.NewPool(nil, nil)
	server := uplinkserver.NewServer(ca, cert)
	scripts := runner.NewScriptPool()
	server.Register(uplink.RoleGenerator, pool.AttachUplink)
	server.Register(uplink.RoleScriptRunner, scripts.AttachUplink)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := server.Start(ctx, "127.0.0.1:0"); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(server.Close)
	return &fixture{authority: authority, ca: ca, server: server, pool: pool, scripts: scripts,
		url: "https://" + server.Addr().String()}
}

func (f *fixture) clientTLS(t *testing.T, commonName string) *tls.Config {
	t.Helper()
	bundle, err := f.authority.IssueServer(commonName, "localhost")
	if err != nil {
		t.Fatalf("IssueServer() error = %v", err)
	}
	cert, err := tls.X509KeyPair(bundle.Cert, bundle.Key)
	if err != nil {
		t.Fatalf("X509KeyPair() error = %v", err)
	}
	return &tls.Config{RootCAs: f.ca, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
}

func (f *fixture) runGenerator(t *testing.T, commonName string) *executor.Service {
	t.Helper()
	service := executor.New("uplink-test")
	ctx, cancel := context.WithCancel(context.Background())
	service.WatchLease(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		node.Run(ctx, node.Options{ConsoleURL: f.url, TLS: f.clientTLS(t, commonName), Label: "test-generator"},
			generation.NewRole(service))
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		service.StopAll()
	})
	return service
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGeneratorRunsLoadThroughUplink(t *testing.T) {
	f := newFixture(t)
	service := f.runGenerator(t, "epsgen-generator")
	waitFor(t, "the built-in generator to connect", func() bool { return f.pool.AvailableFor(0) })

	ctx := context.Background()
	cfg := udpConfig(t)
	status, err := f.pool.Start(ctx, cfg, executor.StartOptions{RuntimeID: "run-uplink", Workers: 1})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if status.ID != "run-uplink" || status.ExecutorHostID != 0 {
		t.Fatalf("Start() = %+v, want run-uplink on host 0", status)
	}
	waitFor(t, "telemetry to report generated events", func() bool {
		item, ok := f.pool.ByID("run-uplink")
		return ok && item.Running && item.Generated > 0 && len(item.Config.Sources) == 1
	})

	f.pool.RenewLeases(ctx)
	waitFor(t, "the lease to show up in telemetry", func() bool {
		nodes := f.pool.Nodes()
		return len(nodes) == 1 && nodes[0].Lease != nil && !nodes[0].Lease.Expired
	})

	stopped, err := f.pool.Stop(ctx, "run-uplink")
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if stopped.Running {
		t.Fatalf("Stop() = %+v, want a stopped assignment", stopped)
	}
	if worker := service.Status(); len(worker.Assignments) != 1 || worker.Assignments[0].Running {
		t.Fatalf("generator status = %+v, want run-uplink stopped on the node", worker.Assignments)
	}
}

func TestLeaseOmittingAssignmentRevokesIt(t *testing.T) {
	f := newFixture(t)
	service := f.runGenerator(t, "epsgen-generator")
	waitFor(t, "the generator to connect", func() bool { return f.pool.AvailableFor(0) })

	ctx := context.Background()
	request := executor.StartRequest{
		ID:   "orphan",
		Name: "orphan",
		Lease: &executor.Lease{
			Holder: "previous-console", Session: "old-session", TTLMS: 30000, RenewMS: 5000, Nonce: service.LeaseNonce(),
		},
	}
	cfg := udpConfig(t)
	target, _, _, err := executor.TargetFromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	request.Target = target
	request.Sources = cfg.Sources
	if _, err := service.Start(ctx, request); err != nil {
		t.Fatalf("direct Start() error = %v", err)
	}
	waitFor(t, "telemetry to report the orphan", func() bool {
		_, ok := f.pool.ByID("orphan")
		return ok
	})
	f.pool.RenewLeases(ctx)
	waitFor(t, "the orphan to be revoked", func() bool {
		worker := service.Status()
		return len(worker.Assignments) == 1 && !worker.Assignments[0].Running
	})
	if reason := service.Status().Assignments[0].StopReason; reason != executor.StopReasonLeaseRevoked {
		t.Fatalf("stop reason = %q, want %q", reason, executor.StopReasonLeaseRevoked)
	}
}

func TestAssignmentSurvivesReconnect(t *testing.T) {
	f := newFixture(t)
	service := executor.New("uplink-reconnect")
	serviceCtx, stopService := context.WithCancel(context.Background())
	t.Cleanup(stopService)
	service.WatchLease(serviceCtx)
	t.Cleanup(service.StopAll)
	tlsConfig := f.clientTLS(t, "epsgen-generator")

	first, stopFirst := context.WithCancel(context.Background())
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		node.Run(first, node.Options{ConsoleURL: f.url, TLS: tlsConfig, Label: "first"}, generation.NewRole(service))
	}()
	waitFor(t, "the first connection", func() bool { return f.pool.AvailableFor(0) })
	ctx := context.Background()
	if _, err := f.pool.Start(ctx, udpConfig(t), executor.StartOptions{RuntimeID: "run-reconnect", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	stopFirst()
	<-firstDone
	waitFor(t, "the console to notice the drop", func() bool { return !f.pool.AvailableFor(0) })

	second, stopSecond := context.WithCancel(context.Background())
	secondDone := make(chan struct{})
	t.Cleanup(func() {
		stopSecond()
		<-secondDone
	})
	go func() {
		defer close(secondDone)
		node.Run(second, node.Options{ConsoleURL: f.url, TLS: tlsConfig, Label: "second"}, generation.NewRole(service))
	}()
	waitFor(t, "the second connection", func() bool { return f.pool.AvailableFor(0) })
	f.pool.RenewLeases(ctx)
	waitFor(t, "the renewed lease", func() bool {
		nodes := f.pool.Nodes()
		return len(nodes) == 1 && nodes[0].Lease != nil && !nodes[0].Lease.Expired
	})
	item, ok := f.pool.ByID("run-reconnect")
	if !ok || !item.Running {
		t.Fatalf("run-reconnect = %+v, %t; a reconnect shorter than the lease must keep the load", item, ok)
	}
}

func TestUnknownHostIsRefused(t *testing.T) {
	f := newFixture(t)
	err := handshake(t, f, f.clientTLS(t, "epsgen-generator-7"), uplink.RoleGenerator)
	var refused *uplink.Error
	if !errors.As(err, &refused) || refused.Code != uplink.CodeRefused {
		t.Fatalf("handshake error = %v, want a refusal for an unregistered host", err)
	}
	if f.pool.AvailableFor(7) {
		t.Fatal("an unregistered host must not join the pool")
	}
}

func TestRoleMustMatchCertificate(t *testing.T) {
	f := newFixture(t)
	err := handshake(t, f, f.clientTLS(t, "epsgen-generator"), uplink.RoleScriptRunner)
	var refused *uplink.Error
	if !errors.As(err, &refused) {
		t.Fatalf("handshake error = %v, want a refusal when hello and certificate disagree", err)
	}
}

func TestSubprotocolAndVersionAreRequired(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name         string
		version      string
		subprotocols []string
	}{
		{name: "missing subprotocol", version: uplink.ProtocolVersion},
		{name: "missing version", subprotocols: []string{uplink.Subprotocol}},
		{name: "unsupported version", version: "2", subprotocols: []string{uplink.Subprotocol}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := handshakeWith(t, f, f.clientTLS(t, "epsgen-generator"), uplink.RoleGenerator, tc.version, tc.subprotocols)
			var refused *uplink.Error
			if !errors.As(err, &refused) || refused.Code != uplink.CodeRefused {
				t.Fatalf("handshake error = %v, want a protocol refusal", err)
			}
		})
	}
}

func TestForeignCertificateIsRejected(t *testing.T) {
	f := newFixture(t)
	foreign := testAuthority(t)
	bundle, err := foreign.IssueServer("epsgen-generator", "localhost")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(bundle.Cert, bundle.Key)
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig := &tls.Config{RootCAs: f.ca, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	if err := handshake(t, f, tlsConfig, uplink.RoleGenerator); err == nil {
		t.Fatal("a certificate from another CA must not open the uplink")
	}
}

func handshake(t *testing.T, f *fixture, tlsConfig *tls.Config, role string) error {
	return handshakeWith(t, f, tlsConfig, role, uplink.ProtocolVersion, []string{uplink.Subprotocol})
}

func handshakeWith(t *testing.T, f *fixture, tlsConfig *tls.Config, role string, version string, subprotocols []string) error {
	t.Helper()
	endpoint, err := node.Endpoint(f.url)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}},
		Subprotocols: subprotocols,
	})
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()
	hello := uplink.Hello{Role: role, Version: version, InstanceID: "probe"}
	if err := uplink.WriteEnvelope(ctx, conn, mustEnvelope(t, hello)); err != nil {
		return err
	}
	_, err = uplink.ReadEnvelope(ctx, conn, uplink.TypeWelcome)
	return err
}

func mustEnvelope(t *testing.T, hello uplink.Hello) uplink.Envelope {
	t.Helper()
	raw, err := uplink.Marshal(uplink.TypeHello, 0, hello)
	if err != nil {
		t.Fatal(err)
	}
	var envelope uplink.Envelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope
}

func udpConfig(t *testing.T) executor.Config {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	host, rawPort, _ := net.SplitHostPort(conn.LocalAddr().String())
	port, _ := strconv.Atoi(rawPort)
	return executor.Config{
		Name:     "demo",
		Duration: "forever",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: host, Port: port, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 200, Template: executor.TemplateConfig{Body: "hello"}},
		}},
	}
}

func testAuthority(t *testing.T) *servicepki.Authority {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "uplink test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	authority, err := servicepki.Load(config.ServicePKIConfig{CACertFile: certPath, CAKeyFile: keyPath})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return authority
}

func TestOnlyTheLatestIssuedCertificateIsAccepted(t *testing.T) {
	f := newFixture(t)
	name := domainremotehost.CertificateName(domainremotehost.ComponentGenerator, 7)
	if name != uplink.Identity(uplink.RoleGenerator, 7) {
		t.Fatalf("the console issues %q but the channel expects %q", name, uplink.Identity(uplink.RoleGenerator, 7))
	}
	stale := f.clientCert(t, name)
	current := f.clientCert(t, name)
	f.pool.SetSource(func(context.Context) ([]runtimeadapter.Target, error) {
		return []runtimeadapter.Target{{HostID: 7, Name: "gen-7", Installed: true, CertSerial: current.serial}}, nil
	})
	f.pool.Sync(context.Background())

	err := handshake(t, f, stale.tls, uplink.RoleGenerator)
	var refused *uplink.Error
	if !errors.As(err, &refused) {
		t.Fatalf("handshake with a superseded certificate = %v, want a refusal", err)
	}
	if err := handshake(t, f, current.tls, uplink.RoleGenerator); err != nil {
		t.Fatalf("handshake with the current certificate = %v", err)
	}
}

func TestBuiltInNodeMustPresentThePinnedCertificate(t *testing.T) {
	f := newFixture(t)
	pinned := f.clientCert(t, "epsgen-generator")
	other := f.clientCert(t, "epsgen-generator")
	certFile := filepath.Join(t.TempDir(), "generator.crt")
	if err := os.WriteFile(certFile, pinned.pem, 0o644); err != nil {
		t.Fatal(err)
	}
	f.server.PinLocal(uplink.RoleGenerator, certFile)

	err := handshake(t, f, other.tls, uplink.RoleGenerator)
	var refused *uplink.Error
	if !errors.As(err, &refused) {
		t.Fatalf("handshake with another built-in certificate = %v, want a refusal", err)
	}
	if err := handshake(t, f, pinned.tls, uplink.RoleGenerator); err != nil {
		t.Fatalf("handshake with the pinned certificate = %v", err)
	}
	if err := handshake(t, f, f.clientTLS(t, "epsgen-script-runner"), uplink.RoleScriptRunner); err != nil {
		t.Fatalf("an unpinned role must keep working: %v", err)
	}
}

func TestUnreadablePinRefusesTheBuiltInNode(t *testing.T) {
	f := newFixture(t)
	f.server.PinLocal(uplink.RoleGenerator, filepath.Join(t.TempDir(), "missing.crt"))
	err := handshake(t, f, f.clientCert(t, "epsgen-generator").tls, uplink.RoleGenerator)
	var refused *uplink.Error
	if !errors.As(err, &refused) {
		t.Fatalf("handshake with an unreadable pin = %v, want a refusal", err)
	}
}

type issuedCert struct {
	tls    *tls.Config
	serial string
	pem    []byte
}

func (f *fixture) clientCert(t *testing.T, commonName string) issuedCert {
	t.Helper()
	bundle, serial, err := f.authority.IssueClient(commonName)
	if err != nil {
		t.Fatalf("IssueClient() error = %v", err)
	}
	cert, err := tls.X509KeyPair(bundle.Cert, bundle.Key)
	if err != nil {
		t.Fatalf("X509KeyPair() error = %v", err)
	}
	return issuedCert{
		tls:    &tls.Config{RootCAs: f.ca, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13},
		serial: serial,
		pem:    bundle.Cert,
	}
}
