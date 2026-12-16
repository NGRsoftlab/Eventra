package runtime

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

func newGeneratorPair(t *testing.T) (*NodeMember, *Executor) {
	t.Helper()
	local := NewExecutor(newGenerator(t))
	return connectNode(t, local.service), local
}

func udpListener(t *testing.T) (string, int) {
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
	return host, port
}

func testConfig(host string, port int, eps int) executor.Config {
	return executor.Config{
		Name:     "demo",
		Duration: "forever",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: host, Port: port, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: float64(eps), Template: executor.TemplateConfig{Body: "hello"}},
		}},
	}
}

func TestNodeStartStopMatchesInProcess(t *testing.T) {
	client, _ := newGeneratorPair(t)
	host, port := udpListener(t)
	cfg := testConfig(host, port, 5)

	status, err := client.Start(context.Background(), cfg, executor.StartOptions{RuntimeID: "run-1", Workers: 1})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if status.ID != "run-1" || !status.Running {
		t.Fatalf("start status = %+v, want running run-1", status)
	}
	if status.Name != "demo" {
		t.Fatalf("status name = %q, want the config name to survive the wire", status.Name)
	}

	listed := client.Statuses()
	if len(listed) != 1 || listed[0].ID != "run-1" {
		t.Fatalf("Statuses() = %+v, want one run-1", listed)
	}
	if found, ok := client.ByID("run-1"); !ok || found.ID != "run-1" {
		t.Fatalf("ByID() = %+v ok=%t, want run-1", found, ok)
	}
	if !listed[0].Running {
		t.Fatal("assignment stopped as soon as the start request returned: its lifetime must not be tied to the start call")
	}

	stopped, err := client.Stop(context.Background(), "run-1")
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if stopped.Running {
		t.Fatalf("stopped status = %+v, want not running", stopped)
	}
}

func TestNodeStartedAssignmentKeepsGenerating(t *testing.T) {
	client, _ := newGeneratorPair(t)
	host, port := udpListener(t)

	if _, err := client.Start(context.Background(), testConfig(host, port, 200), executor.StartOptions{RuntimeID: "run-live", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _, _ = client.Stop(context.Background(), "run-live") })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		listed := client.Statuses()
		if len(listed) == 1 && listed[0].Generated > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("assignment generated nothing after the start request completed")
}

func TestNodeCarriesConfigThroughStatus(t *testing.T) {
	client, _ := newGeneratorPair(t)
	host, port := udpListener(t)
	cfg := testConfig(host, port, 5)

	if _, err := client.Start(context.Background(), cfg, executor.StartOptions{RuntimeID: "run-cfg", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _, _ = client.Stop(context.Background(), "run-cfg") })

	listed := client.Statuses()
	if len(listed) != 1 {
		t.Fatalf("Statuses() = %+v, want one entry", listed)
	}
	if len(listed[0].Config.Sources) != 1 {
		t.Fatalf("status config = %+v, want the cached config attached", listed[0].Config)
	}
	if listed[0].Target != net.JoinHostPort(host, strconv.Itoa(port)) {
		t.Fatalf("target = %q, want %s:%d", listed[0].Target, host, port)
	}
}

func TestNodeRejectsInvalidConfig(t *testing.T) {
	client, _ := newGeneratorPair(t)
	cfg := testConfig("127.0.0.1", 514, 5)
	cfg.Sources[0].Generation.Template.Body = ""

	_, err := client.Start(context.Background(), cfg, executor.StartOptions{RuntimeID: "run-bad", Workers: 1})
	if err == nil {
		t.Fatal("Start() error = nil, want a validation failure")
	}
}

func TestNodeStopUnknownAssignment(t *testing.T) {
	client, _ := newGeneratorPair(t)

	_, err := client.Stop(context.Background(), "missing")
	if !errors.Is(err, executor.ErrAssignmentNotFound) {
		t.Fatalf("Stop() error = %v, want ErrAssignmentNotFound to survive the wire", err)
	}
}

func TestNodeSendOneDelivers(t *testing.T) {
	client, _ := newGeneratorPair(t)
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = conn.Close() }()
	host, rawPort, _ := net.SplitHostPort(conn.LocalAddr().String())
	port, _ := strconv.Atoi(rawPort)

	if err := client.SendOne(context.Background(), testConfig(host, port, 1), 0, 0); err != nil {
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
	if got := strings.TrimSpace(string(buffer[:read])); got != "hello" {
		t.Fatalf("payload = %q, want %q", got, "hello")
	}
}

func TestNodeSendOneMapsUnknownSourceLikeInProcess(t *testing.T) {
	client, local := newGeneratorPair(t)
	cfg := testConfig("127.0.0.1", 514, 1)

	remoteErr := client.SendOne(context.Background(), cfg, 7, 0)
	localErr := local.SendOne(context.Background(), cfg, 7, 0)

	if !errors.Is(remoteErr, domainloadjob.ErrSourceNotFound) {
		t.Fatalf("remote error = %v, want domain ErrSourceNotFound", remoteErr)
	}
	if domain.KindOf(remoteErr) != domain.KindOf(localErr) {
		t.Fatalf("remote kind = %q, local kind = %q, want them equal",
			domain.KindOf(remoteErr), domain.KindOf(localErr))
	}
}

func TestNodeSendOneMapsInvalidConfigLikeInProcess(t *testing.T) {
	client, local := newGeneratorPair(t)
	cfg := testConfig("127.0.0.1", 514, 1)
	cfg.Sources[0].Generation.Template.Body = ""

	remoteErr := client.SendOne(context.Background(), cfg, 0, 0)
	localErr := local.SendOne(context.Background(), cfg, 0, 0)

	if domain.KindOf(remoteErr) != domain.KindInvalid {
		t.Fatalf("remote error = %v, want invalid", remoteErr)
	}
	if domain.KindOf(remoteErr) != domain.KindOf(localErr) {
		t.Fatalf("remote kind = %q, local kind = %q, want them equal",
			domain.KindOf(remoteErr), domain.KindOf(localErr))
	}
}

func TestNodeStopAllClearsAssignments(t *testing.T) {
	client, _ := newGeneratorPair(t)
	host, port := udpListener(t)

	if _, err := client.Start(context.Background(), testConfig(host, port, 5), executor.StartOptions{RuntimeID: "run-a", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	client.StopAll()

	for _, status := range client.Statuses() {
		if status.Running {
			t.Fatalf("assignment %s still running after StopAll", status.ID)
		}
	}
}
