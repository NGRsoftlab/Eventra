package runtime

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/executor"
	"epsgen/internal/node"
	"epsgen/internal/node/generation"
	"epsgen/internal/uplink"
)

func connectNode(t *testing.T, service *executor.Service) *NodeMember {
	t.Helper()
	member := NewNodeMember("test")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{uplink.Subprotocol}})
		if err != nil {
			return
		}
		envelope, err := uplink.ReadEnvelope(r.Context(), conn, uplink.TypeHello)
		if err != nil {
			return
		}
		var hello uplink.Hello
		if err := uplink.Decode(envelope.Payload, &hello); err != nil {
			return
		}
		peer := uplink.NewPeer(conn)
		detach := member.Bind(uplink.Link{Peer: peer, Hello: hello, Session: "test"})
		defer detach()
		raw, err := uplink.Marshal(uplink.TypeWelcome, 0, uplink.Welcome{Session: "test", TelemetryMS: 100})
		if err != nil {
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageText, raw); err != nil {
			return
		}
		_ = peer.Run(context.Background())
	}))
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		node.Run(ctx, node.Options{ConsoleURL: server.URL, TLS: &tls.Config{RootCAs: roots}, Label: "test"},
			generation.NewRole(service))
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		server.Close()
	})
	deadline := time.Now().Add(10 * time.Second)
	for !member.Available() {
		if time.Now().After(deadline) {
			t.Fatal("the node never connected")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return member
}

func newGenerator(t *testing.T) *executor.Service {
	t.Helper()
	service := executor.New("test-generator")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	service.WatchLease(ctx)
	t.Cleanup(service.StopAll)
	return service
}
