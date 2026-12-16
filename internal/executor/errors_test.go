package executor

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func summaryBySource(summaries []ErrorSummary) map[string]ErrorSummary {
	out := map[string]ErrorSummary{}
	for _, item := range summaries {
		out[item.LastSource.Name+"|"+item.Message] = item
	}
	return out
}

func TestErrorTrackerBucketsBySourceAndType(t *testing.T) {
	var tr errorTracker
	srcA := SourceConfig{Name: "syslog-a", Type: "syslog"}
	srcB := SourceConfig{Name: "syslog-b", Type: "syslog"}

	tr.Record(errors.New("dial tcp 1.2.3.4:514: connection refused"), srcA, 100)
	tr.Record(errors.New("dial tcp 5.6.7.8:514: connection refused"), srcA, 250)
	tr.Record(errors.New("dial tcp 9.9.9.9:514: connection refused"), srcB, 50)

	got := summaryBySource(tr.SnapshotSummary())
	if len(got) != 2 {
		t.Fatalf("expected 2 buckets (one per source), got %d: %#v", len(got), got)
	}

	a, ok := got["syslog-a|dial tcp: connection refused"]
	if !ok {
		t.Fatal("missing bucket for syslog-a")
	}
	if a.Count != 2 {
		t.Errorf("syslog-a count = %d, want 2", a.Count)
	}
	if a.MaxPayloadBytes != 250 {
		t.Errorf("syslog-a max payload = %d, want 250", a.MaxPayloadBytes)
	}
	if a.LastSource.Type != "syslog" {
		t.Errorf("syslog-a type = %q, want syslog", a.LastSource.Type)
	}

	b, ok := got["syslog-b|dial tcp: connection refused"]
	if !ok {
		t.Fatal("missing bucket for syslog-b")
	}
	if b.Count != 1 {
		t.Errorf("syslog-b count = %d, want 1", b.Count)
	}
}

func TestMergeErrorSummariesKeepsSourcesSeparate(t *testing.T) {
	srcA := ErrorSource{Name: "syslog-a", Type: "syslog"}
	srcB := ErrorSource{Name: "syslog-b", Type: "syslog"}
	groupA := []ErrorSummary{{Message: "dial tcp: connection refused", Count: 3, LastSource: srcA}}
	groupB := []ErrorSummary{{Message: "dial tcp: connection refused", Count: 5, LastSource: srcB}}

	merged := MergeErrorSummaries(groupA, groupB)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged buckets, got %d: %#v", len(merged), merged)
	}

	got := summaryBySource(merged)
	if got["syslog-a|dial tcp: connection refused"].Count != 3 {
		t.Errorf("syslog-a merged count = %d, want 3", got["syslog-a|dial tcp: connection refused"].Count)
	}
	if got["syslog-b|dial tcp: connection refused"].Count != 5 {
		t.Errorf("syslog-b merged count = %d, want 5", got["syslog-b|dial tcp: connection refused"].Count)
	}
}

func TestErrorTrackerKeepsOnlySourceIdentity(t *testing.T) {
	var tr errorTracker
	source := SourceConfig{Name: "beats-1", Type: "beats"}
	source.Receiver.Host = "10.0.0.5"
	source.Receiver.Port = 5044
	source.Generation.Template.Body = "{user} logged in"
	source.Generation.FieldOverrides = map[string]any{"user": "{username}"}

	tr.Record(errors.New("write tcp 10.0.0.1:1->10.0.0.5:5044: broken pipe"), source, 64)

	raw, err := json.Marshal(Status{ErrorSamples: tr.SnapshotSamples(), ErrorSummary: tr.SnapshotSummary()})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"field_overrides", "generation", "logged in"} {
		if strings.Contains(string(raw), field) {
			t.Fatalf("error report carries %s: %s", field, raw)
		}
	}
	want := ErrorSource{Name: "beats-1", Type: "beats", Receiver: ErrorReceiver{Host: "10.0.0.5", Port: 5044}}
	if got := tr.SnapshotSummary()[0].LastSource; got != want {
		t.Fatalf("last source = %+v, want %+v", got, want)
	}
}
