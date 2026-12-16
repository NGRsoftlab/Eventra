package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func defaultBeatsMetadata() beatsMetadata {
	return newBeatsMetadata(config.BeatsConfig{})
}

func metadataField(t *testing.T, payload []byte) map[string]string {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(payload, &doc); err != nil {
		t.Fatalf("payload is not a JSON object: %v (%s)", err, payload)
	}
	raw, ok := doc["@metadata"]
	if !ok {
		t.Fatalf("payload is missing @metadata: %s", payload)
	}
	var meta map[string]string
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("@metadata is not an object: %v", err)
	}
	return meta
}

func TestEnsureBeatsPayloadWinlogbeatMetadata(t *testing.T) {
	input := []byte(`{"message":"hi","agent":{"type":"winlogbeat","version":"8.5.3"}}`)
	meta := metadataField(t, ensureBeatsPayload(input, defaultBeatsMetadata()))
	if meta["beat"] != "winlogbeat" || meta["version"] != "8.5.3" || meta["type"] != "_doc" {
		t.Fatalf("winlogbeat metadata = %v, want beat=winlogbeat version=8.5.3 type=_doc", meta)
	}
	if _, ok := meta["namespace"]; ok {
		t.Fatalf("winlogbeat metadata = %v, want no default namespace", meta)
	}
	if _, ok := meta["production"]; ok {
		t.Fatalf("winlogbeat metadata = %v, want no production field", meta)
	}
}

func TestEnsureBeatsPayloadJSONWithoutAgentDefaultsToWinlogbeat(t *testing.T) {
	input := []byte(`{"common_message":"line","tags":"aggregated_smtp"}`)
	out := ensureBeatsPayload(input, defaultBeatsMetadata())
	meta := metadataField(t, out)
	if meta["beat"] != "winlogbeat" || meta["version"] != "8.19.22" || meta["type"] != "_doc" {
		t.Fatalf("metadata = %v, want beat=winlogbeat version=8.19.22 type=_doc", meta)
	}
	if _, ok := meta["namespace"]; ok {
		t.Fatalf("metadata = %v, want no default namespace", meta)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := doc["common_message"]; !ok {
		t.Fatalf("common_message was dropped: %s", out)
	}
}

func TestEnsureBeatsPayloadRawTextWrappedAsWinlogbeat(t *testing.T) {
	out := ensureBeatsPayload([]byte("plain syslog line, not json"), defaultBeatsMetadata())
	meta := metadataField(t, out)
	if meta["beat"] != "winlogbeat" || meta["version"] != "8.19.22" {
		t.Fatalf("metadata = %v, want beat=winlogbeat version=8.19.22", meta)
	}
	if _, ok := meta["namespace"]; ok {
		t.Fatalf("metadata = %v, want no default namespace", meta)
	}
	var doc struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if doc.Message != "plain syslog line, not json" {
		t.Fatalf("message = %q, want raw text preserved", doc.Message)
	}
}

func TestEnsureBeatsPayloadNamespaceIsIndependentFromBeat(t *testing.T) {
	meta := newBeatsMetadata(config.BeatsConfig{Namespace: "ms-exchange"})
	fields := metadataField(t, ensureBeatsPayload([]byte("2026-08-10,MAIL04,line"), meta))
	if fields["namespace"] != "ms-exchange" {
		t.Fatalf("namespace = %q, want ms-exchange", fields["namespace"])
	}
	if fields["beat"] != "winlogbeat" || fields["version"] != "8.19.22" {
		t.Fatalf("metadata = %v, want beat=winlogbeat version=8.19.22 untouched by namespace", fields)
	}
}

func TestEnsureBeatsPayloadConfigOverridesAgentField(t *testing.T) {
	meta := newBeatsMetadata(config.BeatsConfig{
		Beat:      "winlogbeat",
		Version:   "8.5.3",
		Namespace: "ad-security",
	})
	input := []byte(`{"message":"hi","agent":{"type":"filebeat","version":"7"}}`)
	fields := metadataField(t, ensureBeatsPayload(input, meta))
	if fields["beat"] != "winlogbeat" || fields["version"] != "8.5.3" {
		t.Fatalf("metadata = %v, want loadjob values to win over agent.*", fields)
	}
	if fields["namespace"] != "ad-security" {
		t.Fatalf("metadata = %v, want namespace=ad-security", fields)
	}
}

func TestEnsureBeatsPayloadPartialConfigKeepsAgentVersion(t *testing.T) {
	meta := newBeatsMetadata(config.BeatsConfig{Namespace: "ad-security"})
	input := []byte(`{"message":"hi","agent":{"type":"winlogbeat","version":"8.5.3"}}`)
	fields := metadataField(t, ensureBeatsPayload(input, meta))
	if fields["beat"] != "winlogbeat" || fields["version"] != "8.5.3" {
		t.Fatalf("metadata = %v, want agent.* preserved when loadjob leaves them empty", fields)
	}
	if fields["namespace"] != "ad-security" {
		t.Fatalf("namespace = %q, want ad-security", fields["namespace"])
	}
}

func TestEnsureBeatsPayloadReplacesExistingMetadata(t *testing.T) {
	input := []byte(` {"message":"hi","@metadata":{"beat":"old"},"nested":{"value":1}} `)
	out := ensureBeatsPayload(input, newBeatsMetadata(config.BeatsConfig{Beat: "filebeat", Version: "8.0"}))
	if count := strings.Count(string(out), `"@metadata"`); count != 1 {
		t.Fatalf("metadata field count = %d, want 1: %s", count, out)
	}
	fields := metadataField(t, out)
	if fields["beat"] != "filebeat" || fields["version"] != "8.0" {
		t.Fatalf("metadata = %v, want configured values", fields)
	}
	if !bytes.Contains(out, []byte(`"nested":{"value":1}`)) {
		t.Fatalf("unrelated JSON was rewritten: %s", out)
	}
}

func plainMessage(t *testing.T, payload []byte) string {
	t.Helper()
	var doc struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil {
		t.Fatalf("plain payload is not JSON: %v (%s)", err, payload)
	}
	if doc.Type != "epsgen" {
		t.Fatalf("type = %q, want epsgen", doc.Type)
	}
	return doc.Message
}

func TestEnsureBeatsPayloadPlainCompactsMultilineJSON(t *testing.T) {
	input := []byte("{\n  \"user\": \"a b\",\n  \"path\": \"C:\\\\Temp\\\\x\",\n  \"quote\": \"say \\\"hi\\\"\",\n  \"agent\": {\"type\": \"filebeat\"},\n  \"list\": [1, 2]\n}\n")
	meta := newBeatsMetadata(config.BeatsConfig{Codec: config.BeatsCodecPlain})
	out := ensureBeatsPayload(input, meta)
	message := plainMessage(t, out)
	want := `{"user":"a b","path":"C:\\Temp\\x","quote":"say \"hi\"","agent":{"type":"filebeat"},"list":[1,2]}`
	if message != want {
		t.Fatalf("message = %s, want %s", message, want)
	}
	var original, compacted any
	if json.Unmarshal(input, &original) != nil || json.Unmarshal([]byte(message), &compacted) != nil {
		t.Fatalf("message is not valid JSON: %s", message)
	}
	fields := metadataField(t, out)
	if fields["beat"] != "winlogbeat" {
		t.Fatalf("metadata = %v, want agent ignored in plain codec", fields)
	}
}

func TestEnsureBeatsPayloadPlainKeepsTextAsIs(t *testing.T) {
	input := []byte("line one\n\tline \"two\" \\ end\x01")
	meta := newBeatsMetadata(config.BeatsConfig{Codec: config.BeatsCodecPlain, Beat: "filebeat", Version: "8.0"})
	out := ensureBeatsPayload(input, meta)
	if message := plainMessage(t, out); message != string(input) {
		t.Fatalf("message = %q, want %q", message, input)
	}
	if fields := metadataField(t, out); fields["beat"] != "filebeat" || fields["version"] != "8.0" {
		t.Fatalf("metadata = %v, want configured values", fields)
	}
}

func TestAppendBeatsPlainPayloadReusesBuffer(t *testing.T) {
	payload := []byte("{\n  \"message\": \"" + strings.Repeat("x", 4096) + "\"\n}")
	meta := newBeatsMetadata(config.BeatsConfig{Codec: config.BeatsCodecPlain})
	dst := make([]byte, 0, 2*len(payload)+len(meta.withoutAgent)+64)
	allocations := testing.AllocsPerRun(100, func() {
		dst = appendBeatsPayload(dst[:0], payload, meta)
	})
	if allocations != 0 {
		t.Fatalf("appendBeatsPayload(plain) allocations = %.2f, want 0 with reusable buffer", allocations)
	}
}

func TestAppendBeatsPayloadReusesBuffer(t *testing.T) {
	payload := append([]byte(`{"message":"`), bytes.Repeat([]byte("x"), 64*1024)...)
	payload = append(payload, []byte(`"}`)...)
	meta := newBeatsMetadata(config.BeatsConfig{Beat: "filebeat", Version: "8.0"})
	dst := make([]byte, 0, len(payload)+len(meta.withoutAgent)+32)
	allocations := testing.AllocsPerRun(100, func() {
		dst = appendBeatsPayload(dst[:0], payload, meta)
	})
	if allocations != 0 {
		t.Fatalf("appendBeatsPayload() allocations = %.2f, want 0 with reusable buffer", allocations)
	}
	if !json.Valid(dst) {
		t.Fatalf("appendBeatsPayload() produced invalid JSON")
	}
}

func BenchmarkAppendBeatsPayload(b *testing.B) {
	payload := append([]byte(`{"message":"`), bytes.Repeat([]byte("x"), 64*1024)...)
	payload = append(payload, []byte(`"}`)...)
	meta := newBeatsMetadata(config.BeatsConfig{Beat: "filebeat", Version: "8.0"})
	dst := make([]byte, 0, len(payload)+len(meta.withoutAgent)+32)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for range b.N {
		dst = appendBeatsPayload(dst[:0], payload, meta)
	}
}
