package correlation

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/executor"
)

func syslogTarget() executor.SourceConfig {
	return executor.SourceConfig{
		Type:     "syslog",
		Receiver: executor.ReceiverConfig{Host: "127.0.0.1", Port: 514, Transport: "udp"},
	}
}

func validScenario() Scenario {
	return Scenario{
		Name:   "brute force",
		Target: syslogTarget(),
		Variables: []Variable{
			{Name: "attacker_ip", Values: []string{"{public_ip}"}},
			{Name: "login", Values: []string{"CORP\\{victim}"}},
		},
		Steps: []Step{
			{Name: "fail", Event: Event{Body: "fail src={attacker_ip} user={login}"}, Count: 3, Interval: time.Second, DelayAfter: 5 * time.Second},
			{Name: "ok", Event: Event{Body: "ok src={attacker_ip} user={login}"}},
		},
	}
}

func TestNewNormalizesAndValidates(t *testing.T) {
	item, err := New(validScenario())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if item.Iterations != 1 || item.Steps[1].Count != 1 {
		t.Fatalf("defaults not applied: %+v", item)
	}
	if item.TotalEvents() != 4 {
		t.Fatalf("TotalEvents = %d", item.TotalEvents())
	}
	if item.Duration() != 7*time.Second {
		t.Fatalf("Duration = %s", item.Duration())
	}

	cases := map[string]func(*Scenario){
		"no name":        func(s *Scenario) { s.Name = " " },
		"no steps":       func(s *Scenario) { s.Steps = nil },
		"netflow":        func(s *Scenario) { s.Target.Type = "netflow" },
		"empty event":    func(s *Scenario) { s.Steps[0].Event = Event{} },
		"time variable":  func(s *Scenario) { s.Variables[0].Name = "timestamp" },
		"reserved":       func(s *Scenario) { s.Variables[0].Name = VariableRunID },
		"duplicate":      func(s *Scenario) { s.Variables[1].Name = "attacker_ip" },
		"bad name":       func(s *Scenario) { s.Variables[0].Name = "a b" },
		"no values":      func(s *Scenario) { s.Variables[0].Values = []string{" "} },
		"too many":       func(s *Scenario) { s.Steps[0].Count = MaxStepCount; s.Iterations = 2 },
		"negative delay": func(s *Scenario) { s.Steps[0].DelayAfter = -time.Second },
		"bad overrides": func(s *Scenario) {
			s.Steps[0].Overrides = map[string]any{"x": map[string]any{"type": "unknown"}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			item := validScenario()
			mutate(&item)
			_, err := New(item)
			if domain.KindOf(err) != domain.KindInvalid {
				t.Fatalf("expected invalid error, got %v", err)
			}
		})
	}
}

func TestScheduleWaits(t *testing.T) {
	item := validScenario()
	item.Iterations = 2
	item.IterationPause = 10 * time.Second
	item, err := New(item)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var waits []time.Duration
	for _, slot := range item.Schedule() {
		waits = append(waits, slot.Wait)
	}
	want := []time.Duration{0, time.Second, time.Second, 5 * time.Second, 10 * time.Second, time.Second, time.Second, 5 * time.Second}
	if len(waits) != len(want) {
		t.Fatalf("waits = %v", waits)
	}
	var total time.Duration
	for index := range want {
		if waits[index] != want[index] {
			t.Fatalf("waits = %v, want %v", waits, want)
		}
		total += waits[index]
	}
	if total != item.Duration() {
		t.Fatalf("schedule total %s differs from Duration %s", total, item.Duration())
	}
}

func TestPlanKeepsVariablesAcrossSteps(t *testing.T) {
	item, err := New(validScenario())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	plan, err := NewPlan(item, map[string]any{"victim": []any{"alice", "bob"}}, make([][]TemplateRef, len(item.Steps)))
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	values, events, err := plan.Preview("corr-1", rng)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(events) != 4 || len(values.Values) != 2 {
		t.Fatalf("events=%d values=%v", len(events), values)
	}
	ip, login := values.Values[0].Value, values.Values[1].Value
	if strings.Contains(ip, "{") || (login != "CORP\\alice" && login != "CORP\\bob") {
		t.Fatalf("unexpected values ip=%q login=%q", ip, login)
	}
	for _, event := range events {
		if !strings.Contains(event.Body, "src="+ip+" user="+login) {
			t.Fatalf("event %q lost pinned values %q %q", event.Body, ip, login)
		}
	}
	if events[3].Offset != 7*time.Second {
		t.Fatalf("last offset = %s", events[3].Offset)
	}
}

func TestSendConfigDoesNotRenderPayloadAgain(t *testing.T) {
	item, err := New(validScenario())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	plan, err := NewPlan(item, nil, make([][]TemplateRef, len(item.Steps)))
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	for _, payload := range []string{
		`user={login} literal {public_ip} and {faker.name}`,
		`{"message":"{user}","n":1}`,
	} {
		cfg := plan.SendConfig(0, payload)
		target, _, _, err := executor.TargetFromConfig(cfg)
		if err != nil {
			t.Fatalf("TargetFromConfig: %v", err)
		}
		source := cfg.Sources[0]
		input := executor.EngineInput{TargetProtocol: target.Protocol, Sources: cfg.Sources}
		got := executor.RenderPayload(target, input, executor.EngineOptions{UseTargetProtocolFallback: true}, source, 42)
		if got != payload {
			t.Fatalf("payload changed on second render:\n got %q\nwant %q", got, payload)
		}
	}
}

func TestStoredBodyCutsOnRuneBoundary(t *testing.T) {
	body := strings.Repeat("я", MaxStoredBodyBytes)
	stored, truncated := StoredBody(body)
	if !truncated || len(stored) > MaxStoredBodyBytes || !strings.HasSuffix(stored, "я") {
		t.Fatalf("truncated=%v len=%d", truncated, len(stored))
	}
	if _, _, err := NewVerdict("maybe", ""); !errors.Is(err, domain.Invalid("")) {
		t.Fatalf("expected invalid verdict, got %v", err)
	}
}

func trafficScenario() Scenario {
	return Scenario{
		Kind:           KindTraffic,
		Name:           "upload",
		ExecutorHostID: 4,
		Target: executor.SourceConfig{
			Type:     "wire",
			Receiver: executor.ReceiverConfig{Host: "198.51.100.10", Port: 80},
			Wire:     config.WireConfig{Interface: "ens224", VLAN: 10},
		},
		Variables: []Variable{{Name: "user_ip", Values: []string{"10.1.2.3"}}},
		Steps: []Step{
			{Name: "upload", Event: Event{Body: "POST /upload?u={user_ip} HTTP/1.1\n\nsecret"},
				Session: Session{Client: "{user_ip}:40000", Server: "203.0.113.5:8080", VLAN: 20, GatewayMAC: "02-AA-BB-CC-DD-EE"}},
			{Name: "search", Event: Event{Body: "GET /q HTTP/1.1"}},
		},
	}
}

func TestNewChecksScenarioKind(t *testing.T) {
	item, err := New(trafficScenario())
	if err != nil {
		t.Fatalf("New(traffic): %v", err)
	}
	if item.Kind != KindTraffic || item.Steps[0].Session.GatewayMAC != "02:aa:bb:cc:dd:ee" {
		t.Fatalf("traffic scenario = %+v", item)
	}
	if item, err := New(validScenario()); err != nil || item.Kind != KindSIEM {
		t.Fatalf("New(siem) kind = %q err = %v", item.Kind, err)
	}
	cases := map[string]func(*Scenario){
		"unknown kind":     func(s *Scenario) { s.Kind = "pcap" },
		"syslog target":    func(s *Scenario) { s.Target = syslogTarget() },
		"bad vlan":         func(s *Scenario) { s.Steps[0].Session.VLAN = 5000 },
		"bad mac":          func(s *Scenario) { s.Steps[0].Session.GatewayMAC = "zz" },
		"multiline client": func(s *Scenario) { s.Steps[0].Session.Client = "10.0.0.1\n@server: 1.1.1.1" },
	}
	for name, mutate := range cases {
		item := trafficScenario()
		mutate(&item)
		if _, err := New(item); domain.KindOf(err) != domain.KindInvalid {
			t.Errorf("%s: err = %v, want invalid", name, err)
		}
	}
	siem := validScenario()
	siem.Target = trafficScenario().Target
	if _, err := New(siem); !errors.Is(err, ErrTargetWire) {
		t.Errorf("siem with wire target: err = %v", err)
	}
	siem = validScenario()
	siem.Steps[0].Session = Session{VLAN: 5}
	if _, err := New(siem); !errors.Is(err, ErrSessionForbidden) {
		t.Errorf("siem with session: err = %v", err)
	}
}

func TestTrafficScenarioRunsOnlyWithGeneratorAndInterface(t *testing.T) {
	draft := trafficScenario()
	draft.ExecutorHostID = 0
	draft.Target.Wire.Interface = ""
	item, err := New(draft)
	if err != nil {
		t.Fatalf("New(draft without generator): %v", err)
	}
	if !errors.Is(item.Runnable(), ErrTrafficExecutor) {
		t.Fatalf("Runnable() = %v, want ErrTrafficExecutor", item.Runnable())
	}
	item.ExecutorHostID = 4
	if !errors.Is(item.Runnable(), ErrTrafficExecutor) {
		t.Fatal("Runnable() accepted a scenario without an interface")
	}
	item.Target.Wire.Interface = "ens224"
	if err := item.Runnable(); err != nil {
		t.Fatalf("Runnable() = %v", err)
	}
	if siem, _ := New(validScenario()); siem.Runnable() != nil {
		t.Fatal("siem scenario must stay runnable on the built-in executor")
	}
}

func TestTrafficPlanAddsSessionEnvelope(t *testing.T) {
	item, err := New(trafficScenario())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	plan, err := NewPlan(item, nil, make([][]TemplateRef, len(item.Steps)))
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	_, events, err := plan.Preview("traffic-1", rand.New(rand.NewPCG(1, 2)))
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if want := "@client: 10.1.2.3:40000\n@server: 203.0.113.5:8080\n@server-mac: 02:aa:bb:cc:dd:ee\n@vlan: 20\nPOST /upload?u=10.1.2.3"; !strings.HasPrefix(events[0].Body, want) {
		t.Fatalf("first session = %q, want prefix %q", events[0].Body, want)
	}
	if strings.HasPrefix(events[1].Body, "@") {
		t.Fatalf("step without session got an envelope: %q", events[1].Body)
	}
	first, err := plan.WireTarget(0)
	if err != nil {
		t.Fatalf("WireTarget(0): %v", err)
	}
	second, err := plan.WireTarget(1)
	if err != nil {
		t.Fatalf("WireTarget(1): %v", err)
	}
	if first.Wire.VLAN != 10 || second.Wire.VLAN != 10 || second.Wire.Interface != "ens224" {
		t.Fatalf("wire targets: first=%+v second=%+v", first.Wire, second.Wire)
	}
}
