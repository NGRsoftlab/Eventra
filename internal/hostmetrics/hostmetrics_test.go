package hostmetrics

import (
	"runtime"
	"testing"
	"time"
)

func TestCollectFillsTheBasics(t *testing.T) {
	snapshot := NewCollector().Collect()

	if snapshot.Empty() {
		t.Fatal("expected a stamped snapshot")
	}
	if snapshot.OS != runtime.GOOS || snapshot.Arch != runtime.GOARCH {
		t.Fatalf("expected the running platform, got %s/%s", snapshot.OS, snapshot.Arch)
	}
	if snapshot.CPUCores < 1 {
		t.Fatalf("expected at least one core, got %d", snapshot.CPUCores)
	}
	if snapshot.Process.Goroutines < 1 || snapshot.Process.PID < 1 {
		t.Fatalf("expected process details, got %+v", snapshot.Process)
	}
}

func TestCollectReusesTheSnapshotWithinTheInterval(t *testing.T) {
	collector := NewCollectorWithInterval(time.Minute)

	first := collector.Collect()
	second := collector.Collect()

	if !first.CollectedAt.Equal(second.CollectedAt) {
		t.Fatalf("expected the cached snapshot, got %s and %s", first.CollectedAt, second.CollectedAt)
	}
}

func TestPercentagesStayInRange(t *testing.T) {
	snapshot := Snapshot{MemTotalBytes: 200, MemUsedBytes: 50, DiskTotalBytes: 400, DiskFreeBytes: 100}

	if got := snapshot.MemUsedPercent(); got != 25 {
		t.Fatalf("expected 25%% memory use, got %v", got)
	}
	if got := snapshot.DiskUsedPercent(); got != 75 {
		t.Fatalf("expected 75%% disk use, got %v", got)
	}
	if got := (Snapshot{}).MemUsedPercent(); got != 0 {
		t.Fatalf("expected no division by zero, got %v", got)
	}
}
