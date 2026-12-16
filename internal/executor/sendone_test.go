package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/genapi"
	"epsgen/internal/protocol"
)

func sendOneUDPSource(host string, port int, eps int, body string) SourceConfig {
	return SourceConfig{
		Name: "demo",
		Type: "syslog",
		Receiver: ReceiverConfig{
			Host:      host,
			Port:      port,
			Transport: "udp",
		},
		Generation: GenerationConfig{
			EPS:      float64(eps),
			Template: TemplateConfig{Body: body},
		},
	}
}

func sendOneListenUDP(t *testing.T) (*net.UDPConn, string, int) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	host, rawPort, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatalf("port: %v", err)
	}
	return conn.(*net.UDPConn), host, port
}

func TestSendOneDeliversSelectedSource(t *testing.T) {
	conn, host, port := sendOneListenUDP(t)
	cfg := Config{
		Name: "demo",
		Sources: []SourceConfig{
			sendOneUDPSource("127.0.0.1", 1, 1, "first"),
			sendOneUDPSource(host, port, 5, "second"),
		},
	}

	if err := SendOne(context.Background(), cfg, 1); err != nil {
		t.Fatalf("SendOne() error = %v", err)
	}

	buffer := make([]byte, 4096)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	read, _, err := conn.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got := strings.TrimSpace(string(buffer[:read])); got != "second" {
		t.Fatalf("payload = %q, want %q", got, "second")
	}
}

func TestSendOneDeliversShiftedTimestamp(t *testing.T) {
	conn, host, port := sendOneListenUDP(t)
	cfg := Config{
		Name:    "demo",
		Sources: []SourceConfig{sendOneUDPSource(host, port, 1, "<134>1 {timestamp:-3} host epsgen - - - shifted")},
	}
	before := time.Now().UTC().Add(-3 * time.Hour)

	if err := SendOne(context.Background(), cfg, 0); err != nil {
		t.Fatalf("SendOne() error = %v", err)
	}

	buffer := make([]byte, 4096)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	read, _, err := conn.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	after := time.Now().UTC().Add(-3 * time.Hour)
	fields := strings.Fields(string(buffer[:read]))
	if len(fields) < 2 {
		t.Fatalf("payload = %q", buffer[:read])
	}
	timestamp, err := time.Parse(time.RFC3339Nano, fields[1])
	if err != nil {
		t.Fatalf("parse timestamp from %q: %v", buffer[:read], err)
	}
	if timestamp.Before(before) || timestamp.After(after) {
		t.Fatalf("timestamp = %s, want between %s and %s", timestamp, before, after)
	}
}

func TestSendOneWorksWithoutEPS(t *testing.T) {
	conn, host, port := sendOneListenUDP(t)
	cfg := Config{
		Name:    "demo",
		Sources: []SourceConfig{sendOneUDPSource(host, port, 0, "zero eps")},
	}

	if err := SendOne(context.Background(), cfg, 0); err != nil {
		t.Fatalf("SendOne() error = %v", err)
	}

	buffer := make([]byte, 4096)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	if _, _, err := conn.ReadFrom(buffer); err != nil {
		t.Fatalf("read: %v", err)
	}
}

func TestSendOneRejectsUnknownSource(t *testing.T) {
	cfg := Config{Sources: []SourceConfig{sendOneUDPSource("127.0.0.1", 514, 1, "body")}}

	err := SendOne(context.Background(), cfg, 3)
	if !errors.Is(err, genapi.ErrSourceNotFound) {
		t.Fatalf("SendOne() error = %v, want ErrSourceNotFound", err)
	}
}

func TestSendOneRejectsSourceWithoutTemplate(t *testing.T) {
	cfg := Config{Sources: []SourceConfig{sendOneUDPSource("127.0.0.1", 514, 1, "")}}

	err := SendOne(context.Background(), cfg, 0)
	var cfgErr *genapi.ConfigError
	if !errors.As(err, &cfgErr) {
		t.Fatalf("SendOne() error = %v, want *genapi.ConfigError", err)
	}
}

func TestSendOneReportsConnectFailure(t *testing.T) {
	failing := errors.New("dial failed")
	original := newProtocolSender
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) { return nil, failing }
	t.Cleanup(func() { newProtocolSender = original })

	cfg := Config{Sources: []SourceConfig{sendOneUDPSource("127.0.0.1", 514, 1, "body")}}

	err := SendOne(context.Background(), cfg, 0)
	var sendErr *genapi.SendError
	if !errors.As(err, &sendErr) {
		t.Fatalf("SendOne() error = %v, want *genapi.SendError", err)
	}
	if sendErr.Stage != genapi.SendStageConnect {
		t.Fatalf("stage = %q, want %q", sendErr.Stage, genapi.SendStageConnect)
	}
	if !errors.Is(err, failing) {
		t.Fatalf("SendOne() error = %v, want it to carry %v", err, failing)
	}
}

func TestSendOneReportsDeliverFailure(t *testing.T) {
	failing := errors.New("write failed")
	original := newProtocolSender
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error { return failing }}, nil
	}
	t.Cleanup(func() { newProtocolSender = original })

	cfg := Config{Sources: []SourceConfig{sendOneUDPSource("127.0.0.1", 514, 1, "body")}}

	err := SendOne(context.Background(), cfg, 0)
	var sendErr *genapi.SendError
	if !errors.As(err, &sendErr) {
		t.Fatalf("SendOne() error = %v, want *genapi.SendError", err)
	}
	if sendErr.Stage != genapi.SendStageDeliver {
		t.Fatalf("stage = %q, want %q", sendErr.Stage, genapi.SendStageDeliver)
	}
}

func TestSendOneHTTPInsecureSkipVerifyFromJSON(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	host, rawPort, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	decode := func(insecure bool) Config {
		t.Helper()
		raw := fmt.Sprintf(`{"sources":[{"name":"demo","type":"http","receiver":{"host":%q,"port":%d},`+
			`"generation":{"eps":1,"template":{"body":"payload"}},`+
			`"http":{"scheme":"https","method":"POST","path":"/","insecure_skip_verify":%t}}]}`,
			host, port, insecure)
		var cfg Config
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return cfg
	}

	if err := SendOne(context.Background(), decode(false), 0); err == nil {
		t.Fatal("SendOne() error = nil, want certificate verification failure")
	}
	if err := SendOne(context.Background(), decode(true), 0); err != nil {
		t.Fatalf("SendOne() error = %v", err)
	}
}

func TestSendBatchDeliversEveryEvent(t *testing.T) {
	conn, host, port := sendOneListenUDP(t)
	cfg := Config{
		Name:    "demo",
		Sources: []SourceConfig{sendOneUDPSource(host, port, 1, "batched {source_ip}")},
	}

	sent, err := SendBatch(context.Background(), cfg, 0, 3)
	if err != nil {
		t.Fatalf("SendBatch() error = %v", err)
	}
	if sent != 3 {
		t.Fatalf("sent = %d, want 3", sent)
	}

	buffer := make([]byte, 4096)
	for index := 0; index < 3; index++ {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("deadline: %v", err)
		}
		read, _, err := conn.ReadFrom(buffer)
		if err != nil {
			t.Fatalf("read %d: %v", index, err)
		}
		if got := strings.TrimSpace(string(buffer[:read])); !strings.HasPrefix(got, "batched ") {
			t.Fatalf("payload %d = %q", index, got)
		}
	}
}

func TestSendBatchRefusesCountAboveTheCap(t *testing.T) {
	cfg := Config{Sources: []SourceConfig{sendOneUDPSource("127.0.0.1", 514, 1, "body")}}

	sent, err := SendBatch(context.Background(), cfg, 0, MaxSendBatch+1)
	if sent != 0 {
		t.Fatalf("sent = %d, want 0", sent)
	}
	var configErr *genapi.ConfigError
	if !errors.As(err, &configErr) {
		t.Fatalf("SendBatch() error = %v, want ConfigError", err)
	}
}
