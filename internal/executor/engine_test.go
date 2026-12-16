package executor

import (
	"testing"

	"epsgen/internal/config"
)

const engineTestBody = `<134>1 {hostname} EPSGEN src={source_ip} host={host_ip} type={src_type} group={source_group} agent={agent_name}`

func engineTestPlan(t *testing.T, body string, overrides map[string]any) (RenderPlan, SourceConfig) {
	t.Helper()
	source := runnerTestSource("engine-host", "syslog", "udp", 100, 0)
	source.Sender.Hostname = "node-7.dc-1.example"
	source.Sender.SourceIP = "10.9.8.7"
	source.SourceGroup = "network"
	source.Generation.Template.Group = "pools"
	source.Generation.FieldOverrides = overrides
	target := config.TargetConfig{Name: "engine", Protocol: "syslog", Target: "127.0.0.1:514", Transport: "udp"}
	opts := EngineOptions{UseTargetProtocolFallback: true}
	input := EngineInput{TargetProtocol: "syslog", TemplateBody: body, Sources: []SourceConfig{source}}
	templates := CompileTemplates(input, opts)
	return BuildRenderPlan(target, input, templates, opts, source), source
}

func TestRenderPlanAppendMatchesRenderForOverrides(t *testing.T) {
	overrides := map[string]any{
		"source_ip":   "10.1.2.3",
		"custom_rule": map[string]any{"type": "template", "value": "svc-static"},
		"choice":      []any{"alpha", "beta"},
	}
	bodies := []string{
		engineTestBody,
		"{hostname}|{win_host}|{agent_name}|{src_type}",
		"{custom_rule}|{source_group}|{template_group}|{missing_token}",
		`{"host":"{hostname}","src":"{source_ip}","rule":"{custom_rule}"}`,
		"no placeholders at all",
	}
	for _, body := range bodies {
		plan, _ := engineTestPlan(t, body, overrides)
		for seed := int64(1); seed <= 8; seed++ {
			want := plan.Render(seed)
			got := string(plan.Append(nil, NewRenderGenerator(), seed))
			if got != want {
				t.Fatalf("body %q seed %d:\n append: %q\n render: %q", body, seed, got, want)
			}
		}
	}
}

func TestRenderPlanAppendMatchesRenderForTemplateGroups(t *testing.T) {
	source := runnerTestSource("grouped", "syslog", "udp", 100, 0)
	source.Sender.SourceIP = "10.9.8.7"
	source.SourceGroup = "pools"
	source.Generation.Template.Group = "pools"
	target := config.TargetConfig{Name: "engine", Protocol: "syslog", Target: "127.0.0.1:514", Transport: "udp"}
	opts := EngineOptions{UseTargetProtocolFallback: true}
	input := EngineInput{
		TargetProtocol: "syslog",
		Sources:        []SourceConfig{source},
		SourceTemplates: map[string][]string{
			"pools": {"pool-a-{hostname}", "pool-b-{source_ip}", "pool-c-{src_type}"},
		},
	}
	templates := CompileTemplates(input, opts)
	plan := BuildRenderPlan(target, input, templates, opts, source)
	seen := map[string]struct{}{}
	for seed := int64(1); seed <= 32; seed++ {
		want := plan.Render(seed)
		got := string(plan.Append(nil, NewRenderGenerator(), seed))
		if got != want {
			t.Fatalf("seed %d:\n append: %q\n render: %q", seed, got, want)
		}
		seen[got] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatalf("template group selection collapsed to %d variants", len(seen))
	}
}

func TestRenderPlanAppendReusesBufferAndKeepsPayloadsIntact(t *testing.T) {
	plan, _ := engineTestPlan(t, engineTestBody, nil)
	gen := NewRenderGenerator()
	arena := make([]byte, 0, 4096)
	spans := make([][2]int, 0, 8)
	for seed := int64(1); seed <= 8; seed++ {
		start := len(arena)
		arena = plan.Append(arena, gen, seed)
		arena = append(arena, 0)
		spans = append(spans, [2]int{start, len(arena) - 1})
	}
	if len(spans) != 8 {
		t.Fatalf("spans = %d", len(spans))
	}
	for index, span := range spans {
		payload := string(arena[span[0]:span[1]])
		want := plan.Render(int64(index + 1))
		if payload != want {
			t.Fatalf("event %d payload = %q, want %q", index, payload, want)
		}
	}
	if cap(arena) < len(arena) {
		t.Fatal("arena lost its capacity")
	}
}

func TestSendBatchKeepsPayloadBoundaries(t *testing.T) {
	plan, _ := engineTestPlan(t, engineTestBody, nil)
	gen := NewRenderGenerator()
	task := newSendBatch(nil, 0, nil)
	expected := make([]string, 0, 4)
	for seed := int64(1); seed <= 4; seed++ {
		start := len(task.arena)
		task.arena = plan.Append(task.arena, gen, seed)
		task.arena = append(task.arena, 0)
		task.spans = append(task.spans, [2]int{start, len(task.arena) - 1})
		expected = append(expected, plan.Render(seed))
	}
	payloads := task.payloads()
	if len(payloads) != len(expected) {
		t.Fatalf("payloads = %d, want %d", len(payloads), len(expected))
	}
	for index, payload := range payloads {
		if string(payload) != expected[index] {
			t.Fatalf("event %d payload = %q, want %q", index, payload, expected[index])
		}
	}
}

func TestSendBatchGapByteAbsorbsFramingNewline(t *testing.T) {
	task := newSendBatch(nil, 0, nil)
	task.appendPayload([]byte("first-event"))
	task.appendPayload([]byte("second-event"))

	payloads := task.payloads()
	if len(payloads) != 2 {
		t.Fatalf("payloads = %d, want 2", len(payloads))
	}
	framed := append(payloads[0], '\n')
	if string(framed) != "first-event\n" {
		t.Fatalf("framed payload = %q", framed)
	}
	if string(payloads[1]) != "second-event" {
		t.Fatalf("framing the first payload corrupted the second: %q", payloads[1])
	}
	if !bytesEqual(task.arena[task.spans[1][0]:task.spans[1][1]], []byte("second-event")) {
		t.Fatal("second payload span moved")
	}
}

func TestSendBatchEventCountMatchesSpans(t *testing.T) {
	task := newSendBatch(nil, 0, nil)
	for i := 0; i < 3; i++ {
		task.appendPayload([]byte("event"))
	}
	if got := task.eventCount(); got != 3 {
		t.Fatalf("eventCount = %d, want 3", got)
	}
	if got := len(task.firstPayload()); got != len("event") {
		t.Fatalf("firstPayload length = %d", got)
	}
}

func bytesEqual(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
