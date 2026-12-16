package executor

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/genapi"
)

func testWorkerSource(protocol string, transport string, port int, eps int) SourceConfig {
	return SourceConfig{
		Name: protocol,
		Type: protocol,
		Receiver: ReceiverConfig{
			Host:      "127.0.0.1",
			Port:      port,
			Transport: transport,
		},
		Sender: SenderConfig{
			Hostname: "worker-host",
		},
		Generation: GenerationConfig{
			EPS: float64(eps),
		},
	}
}

func TestWorkerAssignmentHTTPLifecycle(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer conn.Close()
	received := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 2048)
		if _, _, err := conn.ReadFrom(buf); err == nil {
			received <- struct{}{}
		}
	}()

	service := New("test-worker")
	defer service.StopAll()

	req := StartRequest{
		Lease:        testLease(),
		ID:           "a1",
		Name:         "assignment",
		Workers:      1,
		TemplateBody: "host={hostname}",
		Target: config.TargetConfig{
			Protocol:   "syslog",
			Target:     conn.LocalAddr().String(),
			Transport:  "udp",
			RatePerSec: 100,
		},
		Sources: []SourceConfig{testWorkerSource("syslog", "udp", conn.LocalAddr().(*net.UDPAddr).Port, 100)},
	}
	_, err = startWithNonce(service, req)
	if err != nil {
		t.Fatalf("start assignment: %v", err)
	}

	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("assignment did not send UDP payload")
	}

	status, err := service.Stop(context.Background(), "a1")
	if err != nil {
		t.Fatalf("stop assignment: %v", err)
	}
	if status.Running {
		t.Fatalf("assignment is still running")
	}
	if status.Sent == 0 {
		t.Fatalf("sent = 0, want at least one payload")
	}
	if status.RuntimeID != "a1" {
		t.Fatalf("runtime metadata = %q, want a1", status.RuntimeID)
	}
}

func TestStartRejectsMissingTarget(t *testing.T) {
	service := New("test-worker")
	_, err := startWithNonce(service, StartRequest{
		Lease:   testLease(),
		ID:      "bad",
		Workers: 1,
		Target: config.TargetConfig{
			Protocol: "syslog",
		},
	})
	if err == nil {
		t.Fatal("Start() error = nil, want missing target error")
	}
}

func TestWorkerStatusSortsNewestFirst(t *testing.T) {
	service := New("test-worker")
	service.assignments["old"] = &Assignment{id: "old", name: "old", startedAt: time.Now().Add(-time.Hour)}
	service.assignments["new"] = &Assignment{id: "new", name: "new", startedAt: time.Now()}
	status := service.Status()
	if len(status.Assignments) != 2 {
		t.Fatalf("assignments = %d", len(status.Assignments))
	}
	if status.Assignments[0].ID != "new" {
		t.Fatalf("first assignment = %q, want new", status.Assignments[0].ID)
	}
}

func TestWorkerStatusIncludesDefaultCapabilities(t *testing.T) {
	status := New("test-worker").Status()
	if len(status.Capabilities.Protocols) == 0 || len(status.Capabilities.Transports) == 0 {
		t.Fatalf("capabilities = %+v", status.Capabilities)
	}
	if !testStringSliceContains(status.Capabilities.Protocols, "jdbc") {
		t.Fatalf("protocols = %+v, want jdbc", status.Capabilities.Protocols)
	}
	if !testStringSliceContains(status.Capabilities.Protocols, "http") {
		t.Fatalf("protocols = %+v, want http", status.Capabilities.Protocols)
	}
	if !testStringSliceContains(status.Capabilities.Protocols, "snmptrap") {
		t.Fatalf("protocols = %+v, want snmptrap", status.Capabilities.Protocols)
	}
	if !testStringSliceContains(status.Capabilities.Transports, "jdbc") {
		t.Fatalf("transports = %+v, want jdbc", status.Capabilities.Transports)
	}
	if !testStringSliceContains(status.Capabilities.Transports, "http") {
		t.Fatalf("transports = %+v, want http", status.Capabilities.Transports)
	}
}

func testStringSliceContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestWorkerStartRestartsStoppedAssignmentID(t *testing.T) {
	service := New("worker-a")
	req := StartRequest{
		Lease:        testLease(),
		ID:           "loadjob-1",
		Name:         "first",
		Workers:      1,
		TemplateBody: "test",
		Target: config.TargetConfig{
			Name:      "first",
			Protocol:  "syslog",
			Target:    "127.0.0.1:1",
			Transport: "udp",
		},
		Sources: []SourceConfig{testWorkerSource("syslog", "udp", 1, 1)},
	}

	first, err := startWithNonce(service, req)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	if _, err := service.Stop(context.Background(), "loadjob-1"); err != nil {
		t.Fatalf("stop first: %v", err)
	}
	time.Sleep(time.Millisecond)

	req.Name = "second"
	req.Workers = 2
	second, err := startWithNonce(service, req)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if !second.Running || second.Name != "second" || second.Workers != 2 {
		t.Fatalf("second status = %+v", second)
	}
	if !second.StartedAt.After(first.StartedAt) {
		t.Fatalf("assignment was not restarted: first=%s second=%s", first.StartedAt, second.StartedAt)
	}
	if _, err := service.Stop(context.Background(), "loadjob-1"); err != nil {
		t.Fatalf("stop second: %v", err)
	}
}

func TestWorkerStartPreservesRuntimeID(t *testing.T) {
	service := New("worker-a")
	status, err := startWithNonce(service, StartRequest{
		Lease:        testLease(),
		ID:           "loadjob-1-run-abc",
		RuntimeID:    "loadjob-1-run-abc",
		Name:         "fenced",
		Workers:      1,
		TemplateBody: "test",
		Target: config.TargetConfig{
			Name:      "fenced",
			Protocol:  "syslog",
			Target:    "127.0.0.1:1",
			Transport: "udp",
		},
		Sources: []SourceConfig{testWorkerSource("syslog", "udp", 1, 1)},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer service.StopAll()
	if status.RuntimeID != "loadjob-1-run-abc" {
		t.Fatalf("runtime metadata = %q", status.RuntimeID)
	}
}

func TestRenderPayloadUsesSourceOverrides(t *testing.T) {
	payload := renderPayload(StartRequest{
		Target: config.TargetConfig{
			Protocol:  "syslog",
			Target:    "127.0.0.1:514",
			Transport: "udp",
		},
		TemplateBody: "host={hostname} action={event_action}",
	}, func() SourceConfig {
		source := testWorkerSource("syslog", "udp", 514, 1)
		source.Sender.Hostname = "source-host"
		source.Generation.FieldOverrides = map[string]any{"event_action": "login"}
		return source
	}(), 1)

	if !strings.Contains(payload, "host=source-host") || !strings.Contains(payload, "action=login") {
		t.Fatalf("payload = %q", payload)
	}
}

func TestRenderCompiledPayloadUsesTemplateOverrideRule(t *testing.T) {
	req := StartRequest{
		Target: config.TargetConfig{
			Protocol:  "syslog",
			Target:    "127.0.0.1:514",
			Transport: "udp",
		},
		TemplateBody: "{autotest_string}",
	}
	source := testWorkerSource("syslog", "udp", 514, 1)
	source.Generation.FieldOverrides = map[string]any{
		"autotest_string": map[string]any{
			"type":  "template",
			"value": "AUTOTEST_{rand.alnum:8}&FA&F",
		},
	}
	templates := compileStartTemplates(req)
	payload := renderCompiledPayload(req, templates, source, 1)
	if !strings.HasPrefix(payload, "AUTOTEST_") || !strings.HasSuffix(payload, "&FA&F") {
		t.Fatalf("payload = %q", payload)
	}
}

func TestWorkerStatusPrunesOldStoppedAssignments(t *testing.T) {
	service := New("worker-a")
	now := time.Now()
	service.assignments["old-stopped"] = &Assignment{
		id:        "old-stopped",
		name:      "old-stopped",
		startedAt: now.Add(-2 * stoppedAssignmentTTL),
		stoppedAt: now.Add(-stoppedAssignmentTTL - time.Second),
	}
	service.assignments["recent-stopped"] = &Assignment{
		id:        "recent-stopped",
		name:      "recent-stopped",
		startedAt: now.Add(-time.Minute),
		stoppedAt: now.Add(-time.Minute),
	}
	service.assignments["running"] = &Assignment{
		id:        "running",
		name:      "running",
		startedAt: now,
	}

	status := service.Status()
	seen := map[string]bool{}
	for _, assignment := range status.Assignments {
		seen[assignment.ID] = true
	}
	if seen["old-stopped"] {
		t.Fatalf("old stopped assignment was not pruned: %+v", status.Assignments)
	}
	if !seen["recent-stopped"] || !seen["running"] {
		t.Fatalf("unexpected assignments after prune: %+v", status.Assignments)
	}
}

func TestWorkerStartRejectsInvalidOverrideRules(t *testing.T) {
	service := New("worker-a")
	source := testWorkerSource("syslog", "udp", 514, 1)
	source.Generation.FieldOverrides = map[string]any{
		"broken": map[string]any{
			"type":  "template",
			"value": "X_{rand.unknown:4}",
		},
	}
	_, err := startWithNonce(service, StartRequest{
		Lease:        testLease(),
		ID:           "bad-overrides",
		Name:         "bad-overrides",
		Workers:      1,
		TemplateBody: "{broken}",
		Target: config.TargetConfig{
			Name:      "bad-overrides",
			Protocol:  "syslog",
			Target:    "127.0.0.1:1",
			Transport: "udp",
		},
		Sources: []SourceConfig{source},
	})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	if !strings.Contains(err.Error(), "field_overrides") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func startWithNonce(service *Service, req StartRequest) (AssignmentStatus, error) {
	if req.Lease != nil {
		lease := *req.Lease
		lease.Nonce = service.LeaseNonce()
		req.Lease = &lease
	}
	return service.Start(context.Background(), req)
}

func TestWireNeedsAllowedInterface(t *testing.T) {
	source := testSource("wire", 80, 10)
	source.Receiver.Host = "198.51.100.10"
	source.Receiver.Transport = "tcp"
	source.Wire = config.WireConfig{Interface: "ens224"}
	request := StartRequest{
		Lease:   testLease(),
		ID:      "wire",
		Workers: 1,
		Target:  config.TargetConfig{Protocol: "wire", Target: "198.51.100.10:80"},
		Sources: []SourceConfig{source},
	}
	_, err := startWithNonce(New("test-worker"), request)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Start() error = %v, want interface not allowed", err)
	}

	capabilities := DefaultCapabilities()
	capabilities.WireInterfaces = []string{" ens224 ", "ens224", ""}
	service := NewWithCapabilities("test-worker", capabilities)
	if got := service.capabilities.WireInterfaces; len(got) != 1 || got[0] != "ens224" {
		t.Fatalf("WireInterfaces = %v", got)
	}
	if !slices.Contains(service.capabilities.Protocols, "wire") {
		t.Fatalf("Protocols = %v, want wire", service.capabilities.Protocols)
	}
	if err := service.checkWireInterfaces(request.Target, request.Sources); err != nil {
		t.Fatalf("checkWireInterfaces() error = %v", err)
	}
	if slices.Contains(New("test-worker").capabilities.Protocols, "wire") {
		t.Fatal("generator without interfaces announces wire")
	}
}

func TestSendBatchNeedsAllowedWireInterface(t *testing.T) {
	source := testSource("wire", 80, 1)
	source.Receiver.Host = "198.51.100.10"
	source.Wire = config.WireConfig{Interface: "ens224"}
	source.Generation.Template = TemplateConfig{Body: "GET / HTTP/1.1"}
	_, err := New("test-worker").SendBatch(context.Background(), Config{Duration: "1s", Sources: []SourceConfig{source}}, 0, 1)
	var configErr *genapi.ConfigError
	if !errors.As(err, &configErr) || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("SendBatch() error = %v, want interface not allowed", err)
	}
}
