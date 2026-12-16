package executor

import (
	"context"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
)

func TestSendLatencyBucketsAreCumulative(t *testing.T) {
	stats := NewStats()
	stats.observeSend(50 * time.Microsecond)
	stats.observeSend(3 * time.Millisecond)
	stats.observeSend(2 * time.Second)

	snapshot := stats.Snapshot()
	if snapshot.SendCount != 3 {
		t.Fatalf("send count = %d, want 3", snapshot.SendCount)
	}
	wantSeconds := (50*time.Microsecond + 3*time.Millisecond + 2*time.Second).Seconds()
	if diff := snapshot.SendSeconds - wantSeconds; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("send seconds = %f, want %f", snapshot.SendSeconds, wantSeconds)
	}

	bounds := SendLatencyBounds()
	if len(snapshot.SendBuckets) != len(bounds) {
		t.Fatalf("buckets = %d, want %d", len(snapshot.SendBuckets), len(bounds))
	}
	for index, bound := range bounds {
		want := uint64(0)
		for _, observed := range []float64{0.00005, 0.003, 2} {
			if observed <= bound {
				want++
			}
		}
		if snapshot.SendBuckets[index] != want {
			t.Fatalf("bucket le=%g = %d, want %d", bound, snapshot.SendBuckets[index], want)
		}
	}
	if snapshot.SendBuckets[len(bounds)-1] != 3 {
		t.Fatalf("last bucket = %d, want every observation", snapshot.SendBuckets[len(bounds)-1])
	}
}

func TestPaceScaleSummaryAveragesObservations(t *testing.T) {
	stats := NewStats()
	stats.observePaceScale(1.0)
	stats.observePaceScale(0.5)
	stats.observePaceScale(0.1)

	snapshot := stats.Snapshot()
	if snapshot.PaceScaleCount != 3 {
		t.Fatalf("pace scale count = %d, want 3", snapshot.PaceScaleCount)
	}
	if diff := snapshot.PaceScaleSum - 1.6; diff > 1e-6 || diff < -1e-6 {
		t.Fatalf("pace scale sum = %f, want 1.6", snapshot.PaceScaleSum)
	}
}

func TestNilStatsIsInert(t *testing.T) {
	var stats *Stats
	stats.observeSend(time.Second)
	stats.observePaceScale(0.5)
	stats.registerPool(nil)
	stats.unregisterPool(nil)
	if snapshot := stats.Snapshot(); snapshot.SendCount != 0 || len(snapshot.SendBuckets) != len(SendLatencyBounds()) {
		t.Fatalf("nil stats produced %+v", snapshot)
	}
}

func TestStatsReportSenderQueueBacklog(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	source := runnerTestSource("stuck", "syslog", "tcp", 100, 0)
	source.Receiver.Host = "10.0.0.7"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stats := NewStats()
	pool := newSenderPool(ctx, config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Hour, RunnerHooks{}, stats, 1, nil)

	for i := 0; i < laneQueueBatches/2; i++ {
		if err := pool.Enqueue(source, "x"); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	snapshot := stats.Snapshot()
	if snapshot.QueueCapacity <= 0 {
		t.Fatalf("queue capacity = %d, want a registered lane", snapshot.QueueCapacity)
	}
	if snapshot.QueueDepth <= 0 {
		t.Fatalf("queue depth = %d, want the stuck backlog", snapshot.QueueDepth)
	}
	if snapshot.SenderLanes <= 0 {
		t.Fatalf("sender lanes = %d, want at least one", snapshot.SenderLanes)
	}

	pool.Close()
	if snapshot := stats.Snapshot(); snapshot.QueueCapacity != 0 || snapshot.SenderLanes != 0 {
		t.Fatalf("closed pool still reported %+v", snapshot)
	}
}
