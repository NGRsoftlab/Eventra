package executor

import (
	"strings"
	"testing"
	"time"
)

func TestEvaluateSLAPasses(t *testing.T) {
	status := Status{
		PlannedRate: 1000,
		Sent:        9500,
		Errors:      10,
		Dropped:     5,
		StartedAt:   time.Unix(0, 0),
		StoppedAt:   time.Unix(10, 0),
	}
	thresholds := Thresholds{MinThroughputPct: 90, MaxErrorRatePct: 1, MaxDropRatePct: 1}
	v := EvaluateSLA(status, thresholds)
	if !v.Passed || len(v.Violations) != 0 {
		t.Fatalf("expected pass, got %+v", v)
	}
}

func TestEvaluateSLAFailsOnThroughput(t *testing.T) {
	status := Status{
		PlannedRate: 1000,
		Sent:        5000,
		StartedAt:   time.Unix(0, 0),
		StoppedAt:   time.Unix(10, 0),
	}
	v := EvaluateSLA(status, Thresholds{MinThroughputPct: 90})
	if v.Passed {
		t.Fatalf("expected fail")
	}
	if len(v.Violations) != 1 || !strings.Contains(v.Violations[0], "throughput") {
		t.Fatalf("expected throughput violation, got %+v", v.Violations)
	}
}

func TestEvaluateSLAFailsOnErrorRate(t *testing.T) {
	status := Status{Sent: 900, Errors: 100, StartedAt: time.Unix(0, 0), StoppedAt: time.Unix(10, 0)}
	v := EvaluateSLA(status, Thresholds{MaxErrorRatePct: 5})
	if v.Passed || len(v.Violations) != 1 || !strings.Contains(v.Violations[0], "error rate") {
		t.Fatalf("expected error rate violation, got %+v", v)
	}
}

func TestEvaluateSLAFailsOnDropRate(t *testing.T) {
	status := Status{Sent: 900, Dropped: 100, StartedAt: time.Unix(0, 0), StoppedAt: time.Unix(10, 0)}
	v := EvaluateSLA(status, Thresholds{MaxDropRatePct: 5})
	if v.Passed || len(v.Violations) != 1 || !strings.Contains(v.Violations[0], "drop rate") {
		t.Fatalf("expected drop rate violation, got %+v", v)
	}
}

func TestEvaluateSLASkipsWhenStillRunning(t *testing.T) {
	status := Status{Sent: 0, PlannedRate: 1000, StartedAt: time.Unix(0, 0)}
	v := EvaluateSLA(status, Thresholds{MinThroughputPct: 90})
	if !v.Passed {
		t.Fatalf("expected pass when StoppedAt zero, got %+v", v)
	}
}
