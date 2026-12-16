package protocol

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"epsgen/internal/config"
)

type partialWriteConn struct {
	deadlines int
}

func (*partialWriteConn) Read([]byte) (int, error)          { return 0, errors.New("unsupported") }
func (*partialWriteConn) Write(payload []byte) (int, error) { return min(len(payload), 1), nil }
func (*partialWriteConn) Close() error                      { return nil }
func (*partialWriteConn) LocalAddr() net.Addr               { return nil }
func (*partialWriteConn) RemoteAddr() net.Addr              { return nil }
func (*partialWriteConn) SetDeadline(time.Time) error       { return nil }
func (*partialWriteConn) SetReadDeadline(time.Time) error   { return nil }
func (c *partialWriteConn) SetWriteDeadline(time.Time) error {
	c.deadlines++
	return nil
}

type observedWriteConn struct {
	net.Conn
	once    sync.Once
	started chan struct{}
}

func (c *observedWriteConn) Write(payload []byte) (int, error) {
	c.once.Do(func() { close(c.started) })
	return c.Conn.Write(payload)
}

func BenchmarkSyslogFrameBatchCopy(b *testing.B) {
	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: "udp",
		Target:    "127.0.0.1:514",
		UDP:       config.UDPConfig{MaxPayloadBytes: 2048, OversizePolicy: config.UDPOversizeTruncate},
	})
	if err != nil {
		b.Fatalf("new sender: %v", err)
	}
	defer sender.Close()

	const events = 128
	payload := []byte("<134>1 2026-01-01T00:00:00Z host-01 app 42 - - src=10.0.0.1 dst=10.0.0.2 port=514 bytes=2048 user=somebody session=0a1b2c3d hash=5f4dcc3b5aa765d61d8327deb882cf99")
	payloads := make([][]byte, events)
	for i := range payloads {
		payloads[i] = payload
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(payload)) * events)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if oversize := sender.frameBatch(payloads); oversize != nil {
			b.Fatalf("unexpected oversize: %v", oversize)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/events, "ns/event")
}

func TestStreamSendersOwnTheirDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	target := config.TargetConfig{
		Protocol:    "raw",
		Transport:   "tcp",
		Target:      listener.Addr().String(),
		SendTimeout: 1500 * time.Millisecond,
	}
	rawSender, err := NewRawSender(target)
	if err != nil {
		t.Fatalf("new raw sender: %v", err)
	}
	defer rawSender.Close()
	if rawSender.NeedsPerSendTimeout() {
		t.Fatal("raw stream must own its write deadline instead of taking a context per event")
	}
	if rawSender.stream == nil || rawSender.stream.writeTimeout != 1500*time.Millisecond {
		t.Fatalf("stream write timeout = %v, want the configured 1.5s", rawSender.stream.writeTimeout)
	}

	httpSender, err := NewHTTPSender(config.TargetConfig{
		Protocol:    "http",
		Transport:   "http",
		Target:      "127.0.0.1:1",
		SendTimeout: 1500 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new http sender: %v", err)
	}
	defer httpSender.Close()
	if httpSender.NeedsPerSendTimeout() {
		t.Fatal("http must own its timeout through the client instead of a context per event")
	}
	if httpSender.client.Timeout != 1500*time.Millisecond {
		t.Fatalf("http client timeout = %v, want the configured 1.5s", httpSender.client.Timeout)
	}

	fallback := config.TargetConfig{Protocol: "raw", Transport: "tcp", Target: listener.Addr().String()}
	plain, err := NewRawSender(fallback)
	if err != nil {
		t.Fatalf("new raw sender without a timeout: %v", err)
	}
	defer plain.Close()
	if plain.stream.writeTimeout != tcpStreamWriteDeadline {
		t.Fatalf("stream write timeout = %v, want the %s fallback", plain.stream.writeTimeout, tcpStreamWriteDeadline)
	}
}

func TestTCPStreamBatchUsesOneDeadline(t *testing.T) {
	conn := &partialWriteConn{}
	stream := &tcpStream{conn: conn, writeTimeout: time.Second}
	if err := stream.writeAll(context.Background(), []byte("batch")); err != nil {
		t.Fatalf("writeAll() error = %v", err)
	}
	if conn.deadlines != 1 {
		t.Fatalf("write deadlines = %d, want 1 for the whole batch", conn.deadlines)
	}
}

func TestTCPStreamBatchStopsOnContextCancellation(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	conn := &observedWriteConn{Conn: client, started: make(chan struct{})}
	stream := &tcpStream{conn: conn, writeTimeout: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- stream.writeAll(ctx, []byte("blocked"))
	}()
	<-conn.started
	started := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("writeAll() error = %v, want context cancellation", err)
		}
		if elapsed := time.Since(started); elapsed > 200*time.Millisecond {
			t.Fatalf("writeAll() stopped after %s, want prompt cancellation", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("writeAll() did not stop after context cancellation")
	}
}
