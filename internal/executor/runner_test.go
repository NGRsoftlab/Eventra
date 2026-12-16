package executor

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
)

type runnerFakeSender struct {
	send func(ctx context.Context, payload []byte) error
}

func (s runnerFakeSender) Send(ctx context.Context, payload []byte) error {
	return s.send(ctx, payload)
}

func (s runnerFakeSender) Close() error { return nil }

type runnerFakeBatchSender struct {
	sendBatch func(ctx context.Context, payloads [][]byte) (int, error)
}

func (s runnerFakeBatchSender) Send(ctx context.Context, payload []byte) error {
	_, err := s.sendBatch(ctx, [][]byte{payload})
	return err
}

func (s runnerFakeBatchSender) SendBatch(ctx context.Context, payloads [][]byte) (int, error) {
	return s.sendBatch(ctx, payloads)
}

func (s runnerFakeBatchSender) Close() error { return nil }

func runnerTestSource(hostname string, protocol string, transport string, eps int, sourcePort int) SourceConfig {
	return SourceConfig{
		Name: hostname,
		Type: protocol,
		Receiver: ReceiverConfig{
			Host:      "127.0.0.1",
			Port:      514,
			Transport: transport,
		},
		Sender: SenderConfig{
			Hostname:   hostname,
			SourcePort: sourcePort,
		},
		Generation: GenerationConfig{
			EPS: float64(eps),
		},
	}
}

func TestShardRateSharesPlanAndPinsFixedSourcePorts(t *testing.T) {
	plain := sourceBase{eps: 90}
	pinned := sourceBase{eps: 90, pinned: true}

	if got := plain.rate(3, 0); got != 30 {
		t.Fatalf("plain shard 0 rate = %g, want 30", got)
	}
	if got := plain.rate(3, 2); got != 30 {
		t.Fatalf("plain shard 2 rate = %g, want 30", got)
	}
	if got := plain.rate(1, 0); got != 90 {
		t.Fatalf("single shard rate = %g, want the whole 90", got)
	}
	if got := pinned.rate(3, 0); got != 90 {
		t.Fatalf("pinned shard 0 rate = %g, want unsplit 90", got)
	}
	if got := pinned.rate(3, 1); got != 0 {
		t.Fatalf("pinned source leaked to shard 1 with rate %g", got)
	}
}

func TestShardGroupAutoAndFixedLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plain := runnerTestSource("plain", "syslog", "tcp", 100, 0)
	pinned := runnerTestSource("pinned", "syslog", "tcp", 100, 2514)
	base := config.TargetConfig{Protocol: "syslog", Transport: "tcp"}

	auto := newShardGroup(ctx, RunnerConfig{Target: base, Sources: []SourceConfig{plain, pinned}}, RunnerHooks{})
	if auto.fixed {
		t.Fatal("auto shard group reported a fixed plan")
	}
	if auto.limit != runtime.GOMAXPROCS(0) {
		t.Fatalf("auto limit = %d, want GOMAXPROCS %d", auto.limit, runtime.GOMAXPROCS(0))
	}
	if !auto.growable {
		t.Fatal("a group with a plain source must be growable")
	}
	if auto.total != 200 {
		t.Fatalf("total rate = %g, want 200", auto.total)
	}
	if sources := auto.shardSources(2, 0); len(sources) != 2 || SourceEPS(sources[0]) != 50 || SourceEPS(sources[1]) != 100 {
		t.Fatalf("shard 0 sources = %+v, want a split plain source and the whole pinned one", sources)
	}
	if sources := auto.shardSources(2, 1); len(sources) != 1 || SourceEPS(sources[0]) != 50 {
		t.Fatalf("shard 1 sources = %+v, want only the split plain source", sources)
	}

	fixed := newShardGroup(ctx, RunnerConfig{Target: base, Sources: []SourceConfig{plain}, Workers: 3}, RunnerHooks{})
	if !fixed.fixed || fixed.limit != 3 {
		t.Fatalf("fixed group limit = %d fixed=%t, want 3/true", fixed.limit, fixed.fixed)
	}

	onlyPinned := newShardGroup(ctx, RunnerConfig{Target: base, Sources: []SourceConfig{pinned}}, RunnerHooks{})
	if onlyPinned.growable {
		t.Fatal("a group of pinned sources has nothing to parallelise")
	}
}

func TestShardGroupPinsFixedUDPSourcePort(t *testing.T) {
	source := runnerTestSource("netflow", "netflow", "udp", 5, 6212)
	group := newShardGroup(context.Background(), RunnerConfig{
		Target:  config.TargetConfig{Protocol: "netflow", Transport: "udp"},
		Sources: []SourceConfig{source},
		Workers: 8,
	}, RunnerHooks{})

	if len(group.bases) != 1 || !group.bases[0].pinned {
		t.Fatal("fixed UDP source port must pin the source to one shard")
	}
	if sources := group.shardSources(8, 0); len(sources) != 1 || SourceEPS(sources[0]) != 5 {
		t.Fatalf("pinned shard sources = %+v, want the whole source at 5 EPS", sources)
	}
	for id := 1; id < 8; id++ {
		if sources := group.shardSources(8, id); len(sources) != 0 {
			t.Fatalf("shard %d received pinned source: %+v", id, sources)
		}
	}
}

func TestFractionalEPSPacing(t *testing.T) {
	source := runnerTestSource("slow", "syslog", "udp", 1, 0)
	source.Generation.EPS = 0.05

	if got := PacingInterval(SourceEPS(source)); got != 20*time.Second {
		t.Fatalf("PacingInterval(0.05) = %s, want 20s", got)
	}
	base := sourceBase{eps: 0.05}
	if got := base.rate(2, 0); got != 0.025 {
		t.Fatalf("first shard EPS = %g, want 0.025", got)
	}
	if got := base.rate(2, 1); got != 0.025 {
		t.Fatalf("second shard EPS = %g, want 0.025", got)
	}
}

func TestRunGrowsShardsWhileBehindThePlan(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("shard count is capped at GOMAXPROCS, growth needs at least two")
	}
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error { return nil }}, nil
	}

	var peak atomic.Int64
	source := runnerTestSource("auto", "syslog", "udp", 40000, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "auto", Protocol: "syslog", Transport: "udp"},
		Sources:     []SourceConfig{source},
		SendTimeout: time.Second,
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string {
			time.Sleep(200 * time.Microsecond)
			return "x"
		},
		Shards: func(count int) {
			for {
				previous := peak.Load()
				if int64(count) <= previous || peak.CompareAndSwap(previous, int64(count)) {
					return
				}
			}
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if peak.Load() < 2 {
		t.Fatalf("shards never grew beyond %d while the plan was out of reach", peak.Load())
	}
}

func TestRunDoesNotGrowShardsWithoutDeliveries(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error {
			time.Sleep(300 * time.Millisecond)
			return errors.New("target down")
		}}, nil
	}

	var peak atomic.Int64
	source := runnerTestSource("dead", "syslog", "tcp", 40000, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "dead", Protocol: "syslog", Transport: "tcp"},
		Sources:     []SourceConfig{source},
		SendTimeout: 50 * time.Millisecond,
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string { return "x" },
		Shards: func(count int) {
			for {
				previous := peak.Load()
				if int64(count) <= previous || peak.CompareAndSwap(previous, int64(count)) {
					return
				}
			}
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if peak.Load() > 1 {
		t.Fatalf("shards grew to %d with zero deliveries, want the dead target to stay on a single shard", peak.Load())
	}
}

func TestRunStopsInsideLargeErrorBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var rendered atomic.Int64
	err := Run(ctx, RunnerConfig{
		Target: config.TargetConfig{
			Name:      "fast-errors",
			Protocol:  "invalid-protocol",
			Target:    "127.0.0.1:1",
			Transport: "udp",
		},
		Sources:     []SourceConfig{runnerTestSource("bad", "invalid-protocol", "udp", 100000, 0)},
		Workers:     1,
		SendTimeout: time.Millisecond,
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string {
			if rendered.Add(1) == 1 {
				cancel()
			}
			return "test"
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if count := rendered.Load(); count > 10 {
		t.Fatalf("rendered %d events after cancellation, want quick stop inside current batch", count)
	}
}

func TestRunSlowSenderDoesNotStarveOtherTargets(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	var slowSeen atomic.Int64
	var fastSent atomic.Int64
	newProtocolSender = func(target config.TargetConfig) (protocol.Sender, error) {
		switch target.Target {
		case "10.0.0.1:514":
			return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
				slowSeen.Add(1)
				<-ctx.Done()
				return ctx.Err()
			}}, nil
		case "10.0.0.2:514":
			return runnerFakeSender{send: func(context.Context, []byte) error {
				fastSent.Add(1)
				return nil
			}}, nil
		default:
			return nil, fmt.Errorf("unexpected target %q", target.Target)
		}
	}

	slow := runnerTestSource("slow", "syslog", "udp", 1000, 0)
	slow.Receiver.Host = "10.0.0.1"
	fast := runnerTestSource("fast", "syslog", "udp", 1000, 0)
	fast.Receiver.Host = "10.0.0.2"

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "isolation", Protocol: "syslog", Transport: "udp"},
		Sources:     []SourceConfig{slow, fast},
		Workers:     1,
		SendTimeout: 20 * time.Millisecond,
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string {
			return "test"
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if slowSeen.Load() == 0 {
		t.Fatal("slow sender was never exercised")
	}
	if fastSent.Load() == 0 {
		t.Fatal("fast sender starved while slow target was wedged")
	}
	if fastSent.Load() < slowSeen.Load()*5 {
		t.Fatalf("fast sent=%d, slow started=%d; expected fast to keep draining freely", fastSent.Load(), slowSeen.Load())
	}
}

func TestRunFanOutParallelHTTP(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	var active atomic.Int64
	var maxActive atomic.Int64
	newProtocolSender = func(target config.TargetConfig) (protocol.Sender, error) {
		if target.Protocol != "http" {
			return nil, fmt.Errorf("unexpected target %+v", target)
		}
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			current := active.Add(1)
			defer active.Add(-1)
			for {
				prev := maxActive.Load()
				if current <= prev || maxActive.CompareAndSwap(prev, current) {
					break
				}
			}
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	source := runnerTestSource("http", "http", "http", 1000, 0)
	source.Receiver.Host = "10.0.0.3"
	source.Receiver.Port = 8080
	source.HTTP = config.HTTPConfig{Scheme: "http", Method: "POST", Path: "/events"}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "http-fan", Protocol: "http", Transport: "http"},
		Sources:     []SourceConfig{source},
		Workers:     1,
		SendTimeout: time.Second,
	}, RunnerHooks{
		Render: func(SourceConfig, int64) string {
			return `{"ok":true}`
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if maxActive.Load() < 2 {
		t.Fatalf("max concurrent HTTP senders = %d, want fan-out (>=2)", maxActive.Load())
	}
}

func TestSenderPoolQueueOverflowFiresQueueDropped(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	var dropped, errs atomic.Int64
	hooks := RunnerHooks{
		QueueDropped: func(SourceConfig, int) { dropped.Add(1) },
		Error:        func(error, SourceConfig, int) { errs.Add(1) },
	}
	source := runnerTestSource("stuck", "syslog", "tcp", 100, 0)
	source.Receiver.Host = "10.0.0.4"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := NewSenderPool(ctx, config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Hour, hooks)
	defer pool.Close()

	for i := 0; i < 2048; i++ {
		err := pool.Enqueue(source, "x")
		if err != nil && errors.Is(err, ErrQueueFull) {
			callQueueDropped(hooks, source, 1)
		} else if err != nil {
			callError(hooks, err, source, 1)
		}
	}
	if dropped.Load() == 0 {
		t.Fatalf("expected queue drops, got 0 (errs=%d)", errs.Load())
	}
	if errs.Load() != 0 {
		t.Fatalf("queue overflows leaked into Error hook: %d (drops=%d)", errs.Load(), dropped.Load())
	}
}

func TestSenderPoolQueueOverflowFallsBackToErrorWhenNoQueueDroppedHook(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	var errs atomic.Int64
	hooks := RunnerHooks{
		Error: func(error, SourceConfig, int) { errs.Add(1) },
	}
	source := runnerTestSource("stuck", "syslog", "tcp", 100, 0)
	source.Receiver.Host = "10.0.0.4"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := NewSenderPool(ctx, config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Hour, hooks)
	defer pool.Close()

	for i := 0; i < 2048; i++ {
		if err := pool.Enqueue(source, "x"); err != nil {
			if errors.Is(err, ErrQueueFull) {
				callQueueDropped(hooks, source, 1)
			} else {
				callError(hooks, err, source, 1)
			}
		}
	}
	if errs.Load() == 0 {
		t.Fatalf("expected fallback Error invocations when QueueDropped is nil, got 0")
	}
}

func TestSenderRetryDelayGrowsExponentiallyUpToTheCap(t *testing.T) {
	for failures, want := range map[int]time.Duration{
		1:   senderRetryInitial,
		2:   2 * senderRetryInitial,
		3:   4 * senderRetryInitial,
		5:   16 * senderRetryInitial,
		6:   senderRetryMax,
		100: senderRetryMax,
	} {
		for range 50 {
			got := senderRetryDelay(failures)
			if got < want-want/10 || got > min(want+want/10, senderRetryMax) {
				t.Fatalf("senderRetryDelay(%d) = %s, want %s ±10%% capped at %s", failures, got, want, senderRetryMax)
			}
		}
	}
	if got := senderRetryDelay(0); got != 0 {
		t.Fatalf("senderRetryDelay(0) = %s, want no delay", got)
	}
}

func TestSenderPoolBacksOffRepeatedConnectFailures(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	attemptedAt := make(chan time.Time, 8)
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		attemptedAt <- time.Now()
		return nil, errors.New("connection refused")
	}

	source := runnerTestSource("unavailable", "syslog", "tcp", 100, 0)
	pool := NewSenderPool(context.Background(), config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Second, RunnerHooks{
		Error: func(error, SourceConfig, int) {},
	})
	for i := 0; i < laneQueueBatches/2; i++ {
		if err := pool.Enqueue(source, "x"); err != nil {
			t.Fatalf("Enqueue() error = %v", err)
		}
	}

	first := <-attemptedAt
	second := <-attemptedAt
	third := <-attemptedAt
	if gap := second.Sub(first); gap < senderRetryInitial*9/10 {
		t.Fatalf("second connect attempt after %s, want at least %s", gap, senderRetryInitial*9/10)
	}
	if gap := third.Sub(second); gap < 2*senderRetryInitial*9/10 {
		t.Fatalf("third connect attempt after %s, want the delay doubled", gap)
	}

	started := time.Now()
	pool.Close()
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("Close() took %s while reconnect backoff was active", elapsed)
	}
}

func TestSenderPoolCloseReturnsQueuedBatches(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	batches := newBatchPool(4)
	source := runnerTestSource("queued", "syslog", "tcp", 100, 0)
	pool := newSenderPool(context.Background(), config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Second, RunnerHooks{}, nil, 1, batches, source)
	for i := 0; i < cap(batches.inUse); i++ {
		if err := pool.Enqueue(source, "payload"); err != nil {
			t.Fatalf("Enqueue() error = %v", err)
		}
	}
	pool.Close()
	if got := len(batches.inUse); got != 0 {
		t.Fatalf("in-use batches after Close() = %d, want 0", got)
	}
}

func TestSenderPoolRecoversAfterConnectBackoff(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	var attempts atomic.Int64
	sent := make(chan struct{}, 32)
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		if attempts.Add(1) <= 2 {
			return nil, errors.New("connection refused")
		}
		return runnerFakeSender{send: func(context.Context, []byte) error {
			sent <- struct{}{}
			return nil
		}}, nil
	}

	source := runnerTestSource("recovering", "syslog", "tcp", 100, 0)
	pool := NewSenderPool(context.Background(), config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Second, RunnerHooks{
		Error: func(error, SourceConfig, int) {},
	})
	defer pool.Close()
	for i := 0; i < laneQueueBatches/2; i++ {
		if err := pool.Enqueue(source, "x"); err != nil {
			t.Fatalf("Enqueue() error = %v", err)
		}
	}

	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatalf("sender did not recover after %d connect attempts", attempts.Load())
	}
	<-sent
	if got := attempts.Load(); got != 3 {
		t.Fatalf("connect attempts = %d, want exactly 3 before sender reuse", got)
	}
}

func TestSenderPoolBacksOffBatchSendFailures(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	attemptedAt := make(chan time.Time)
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeBatchSender{sendBatch: func(context.Context, [][]byte) (int, error) {
			attemptedAt <- time.Now()
			return 0, errors.New("broken pipe")
		}}, nil
	}

	source := runnerTestSource("batch-unavailable", "syslog", "tcp", 100, 0)
	pool := NewSenderPool(context.Background(), config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, time.Second, RunnerHooks{
		Error: func(error, SourceConfig, int) {},
	})
	defer pool.Close()

	if err := pool.Enqueue(source, "first"); err != nil {
		t.Fatalf("first Enqueue() error = %v", err)
	}
	first := <-attemptedAt
	if err := pool.Enqueue(source, "second"); err != nil {
		t.Fatalf("second Enqueue() error = %v", err)
	}

	select {
	case second := <-attemptedAt:
		if gap := second.Sub(first); gap < 150*time.Millisecond {
			t.Fatalf("batch retry gap = %s, want exponential backoff", gap)
		}
	case <-time.After(time.Second):
		t.Fatal("batch sender was not retried")
	}
}

func TestWaitSenderRetryStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	started := time.Now()
	if waitSenderRetry(ctx, 10) {
		t.Fatal("waitSenderRetry() = true after context cancellation")
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("cancelled waitSenderRetry() took %s", elapsed)
	}
}

func TestPaceFactorRampUp(t *testing.T) {
	start := time.Unix(0, 0)
	rampUp := time.Second
	cases := []struct {
		elapsed time.Duration
		want    float64
		tol     float64
	}{
		{0, 0.0, 0.001},
		{100 * time.Millisecond, 0.1, 0.001},
		{500 * time.Millisecond, 0.5, 0.001},
		{rampUp, 1.0, 0.001},
		{2 * rampUp, 1.0, 0.001},
	}
	for _, tc := range cases {
		got := paceFactor(start, start.Add(tc.elapsed), rampUp, 1.0)
		if diff := got - tc.want; diff < -tc.tol || diff > tc.tol {
			t.Fatalf("paceFactor(elapsed=%s) = %f, want %f±%f", tc.elapsed, got, tc.want, tc.tol)
		}
	}
}

func TestPaceFactorAdaptiveCapsRamp(t *testing.T) {
	start := time.Unix(0, 0)

	got := paceFactor(start, start.Add(800*time.Millisecond), time.Second, 0.3)
	if got != 0.3 {
		t.Fatalf("paceFactor with low adaptive scale = %f, want 0.3", got)
	}
}

func TestPaceFactorNoRampWhenDisabled(t *testing.T) {
	start := time.Unix(0, 0)
	got := paceFactor(start, start.Add(time.Microsecond), 0, 1.0)
	if got != 1.0 {
		t.Fatalf("paceFactor with RampUp=0 = %f, want 1.0", got)
	}
}

func TestRunAdaptiveBackpressureThrottlesGeneratorOnSlowLane(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error {
			time.Sleep(2 * time.Millisecond)
			return nil
		}}, nil
	}

	var generated, sent, dropped atomic.Int64
	source := runnerTestSource("backpressure", "syslog", "tcp", 2000, 0)
	source.Receiver.Host = "10.0.0.5"

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "adaptive", Protocol: "syslog", Transport: "tcp"},
		Sources:     []SourceConfig{source},
		Workers:     1,
		SendTimeout: 200 * time.Millisecond,
	}, RunnerHooks{
		Render:       func(SourceConfig, int64) string { return "x" },
		Generated:    func(n uint64) { generated.Add(int64(n)) },
		Sent:         func(n uint64) { sent.Add(int64(n)) },
		QueueDropped: func(SourceConfig, int) { dropped.Add(1) },
		Error:        func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if generated.Load() == 0 {
		t.Fatalf("nothing was generated")
	}

	if dropped.Load() > sent.Load() {
		t.Fatalf("adaptive backpressure not engaging: drops=%d > sent=%d (generated=%d)",
			dropped.Load(), sent.Load(), generated.Load())
	}
}

func TestRunAdaptivePacingToggleControlsPaceScale(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(context.Context, []byte) error {
			time.Sleep(2 * time.Millisecond)
			return nil
		}}, nil
	}

	run := func(adaptivePacing bool) *Stats {
		stats := NewStats()
		source := runnerTestSource("toggle", "syslog", "tcp", 2000, 0)
		source.Receiver.Host = "10.0.0.6"

		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer cancel()
		err := Run(ctx, RunnerConfig{
			Target:         config.TargetConfig{Name: "adaptive", Protocol: "syslog", Transport: "tcp"},
			Sources:        []SourceConfig{source},
			Workers:        1,
			SendTimeout:    200 * time.Millisecond,
			AdaptivePacing: adaptivePacing,
			Stats:          stats,
		}, RunnerHooks{
			Render: func(SourceConfig, int64) string { return "x" },
			Error:  func(error, SourceConfig, int) {},
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		return stats
	}

	if got := run(true).Snapshot().PaceScaleCount; got == 0 {
		t.Fatal("adaptive pacing on: pace scale was never observed")
	}
	if got := run(false).Snapshot().PaceScaleCount; got != 0 {
		t.Fatalf("adaptive pacing off: pace scale observed %d times, want 0", got)
	}
}

func TestLaneParamsScaleByProtocol(t *testing.T) {
	cases := []struct {
		name        string
		target      config.TargetConfig
		eps         int
		wantLanes   int
		wantQueueAt int
	}{
		{"http-scales", config.TargetConfig{Protocol: "http", Transport: "http"}, 1000, 5, laneQueueBatches},
		{"jdbc-bounded-by-conns", config.TargetConfig{Protocol: "jdbc", Transport: "jdbc", JDBC: config.JDBCConfig{MaxOpenConns: 2}}, 1000, 2, laneQueueBatches},
		{"syslog-tcp-single-lane-at-low-eps", config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, 5000, 1, laneQueueBatches},
		{"syslog-tcp-fans-out-at-high-eps", config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, 180000, 4, laneQueueBatches},
		{"syslog-udp-fans-out", config.TargetConfig{Protocol: "syslog", Transport: "udp"}, 2000, 4, laneQueueBatches},
		{"beats-single-lane-at-low-eps", config.TargetConfig{Protocol: "beats", Transport: "tcp"}, 200, 1, laneQueueBatches},
		{"beats-fans-out-at-high-eps", config.TargetConfig{Protocol: "beats", Transport: "tcp"}, 2000, 2, laneQueueBatches},
		{"beats-caps-at-8-lanes", config.TargetConfig{Protocol: "beats", Transport: "tcp"}, 100000, 8, laneQueueBatches},
		{"unknown-protocol-defaults-to-1", config.TargetConfig{Protocol: "weird", Transport: "udp"}, 5000, 1, laneQueueBatches},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := runnerTestSource("x", tc.target.Protocol, tc.target.Transport, tc.eps, 0)
			start, max, queue := laneBounds(tc.target, source)
			if start != tc.wantLanes {
				t.Fatalf("start lanes = %d, want %d", start, tc.wantLanes)
			}
			if queue < tc.wantQueueAt {
				t.Fatalf("queue = %d, want at least %d", queue, tc.wantQueueAt)
			}
			if max < start {
				t.Fatalf("elastic bounds invalid: start=%d max=%d", start, max)
			}
		})
	}
}

func TestLaneParamsKeepFixedSourcePortOnOneLane(t *testing.T) {
	for _, tc := range []struct {
		name      string
		protocol  string
		transport string
	}{
		{name: "tcp", protocol: "syslog", transport: "tcp"},
		{name: "udp", protocol: "netflow", transport: "udp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := config.TargetConfig{Protocol: tc.protocol, Transport: tc.transport, Target: "127.0.0.1:514", SourcePort: 2514}
			source := runnerTestSource("pinned", tc.protocol, tc.transport, 400000, 2514)
			start, max, _ := laneBounds(target, source)
			if start != 1 || max != 1 {
				t.Fatalf("fixed source port lanes = start:%d max:%d, want a single lane", start, max)
			}
		})
	}

	plain := config.TargetConfig{Protocol: "syslog", Transport: "tcp", Target: "127.0.0.1:514"}
	if lanes := laneParallelism(plain, 400000); lanes < 2 {
		t.Fatalf("without a fixed source port lanes = %d, want fan-out", lanes)
	}
}

func TestLaneBoundsShareAcrossShards(t *testing.T) {
	if start, max := shareLaneBounds(4, 128, 1); start != 4 || max != 128 {
		t.Fatalf("single shard bounds = %d/%d, want them untouched", start, max)
	}
	if start, max := shareLaneBounds(4, 128, 22); start != 1 || max != 6 {
		t.Fatalf("shared bounds = %d/%d, want 1/6", start, max)
	}
	if start, max := shareLaneBounds(32, 128, 4); start != 8 || max != 32 {
		t.Fatalf("http-like bounds = %d/%d, want 8/32", start, max)
	}
	if start, max := shareLaneBounds(2, 1, 4); start != 1 || max != 1 {
		t.Fatalf("floor bounds = %d/%d, want a single lane", start, max)
	}
}

func TestBatchPoolBoundsReusableArenas(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const limit = 4
	batches := newBatchPool(limit)
	pool := newSenderPool(ctx, config.TargetConfig{Protocol: "syslog", Transport: "udp"}, time.Second, RunnerHooks{}, NewStats(), 1, batches)
	defer pool.Close()

	const arenaSize = 64 << 10
	arena := make([]byte, arenaSize)
	tasks := make([]*sendBatch, 0, limit)
	for range limit {
		task, ok := pool.acquireBatch(nil)
		if !ok {
			t.Fatal("acquire refused inside the batch limit")
		}
		task.arena = append(task.arena[:0], arena...)
		tasks = append(tasks, task)
	}
	if got := len(batches.inUse); got != limit {
		t.Fatalf("in-use batches = %d, want %d", got, limit)
	}

	blocked, stop := context.WithCancel(ctx)
	stop()
	if task, ok := batches.acquire(blocked, nil); ok || task != nil {
		t.Fatal("acquire must stop when the limit is full and the context is cancelled")
	}

	for _, task := range tasks {
		pool.releaseBatch(task)
	}
	if got := len(batches.inUse); got != 0 {
		t.Fatalf("in-use batches after release = %d, want 0", got)
	}
	if got := len(batches.free); got != limit {
		t.Fatalf("cached batches = %d, want %d", got, limit)
	}
	held := 0
	cached := make([]*sendBatch, 0, limit)
	for range limit {
		task := <-batches.free
		held += cap(task.arena)
		cached = append(cached, task)
	}
	for _, task := range cached {
		batches.free <- task
	}
	if held > limit*arenaSize*2 {
		t.Fatalf("cached arena capacity = %d, want a bounded reusable set", held)
	}
}

func TestBatchByteLimitAllowsOneOversizedEvent(t *testing.T) {
	task := &sendBatch{arena: make([]byte, maxBatchBytes+1)}
	if !batchCanGrow(task) {
		t.Fatal("an empty batch must accept its first event")
	}
	task.spans = append(task.spans, [2]int{0, len(task.arena)})
	if batchCanGrow(task) {
		t.Fatal("a batch at the byte limit must stop after an event")
	}
	task.arena = task.arena[:maxBatchBytes-1]
	if !batchCanGrow(task) {
		t.Fatal("a batch below the byte limit must accept another event")
	}
}

func TestQueueCapacityTracksObservedBatchSize(t *testing.T) {
	lanes := &targetLanes{queue: make(chan *sendBatch, laneQueueBatches)}
	if got := lanes.eventCapacity(); got != laneQueueBatches {
		t.Fatalf("empty queue capacity = %d, want %d", got, laneQueueBatches)
	}
	observeMax(&lanes.batch, 6)
	if got := lanes.eventCapacity(); got != laneQueueBatches*6 {
		t.Fatalf("large-payload capacity = %d, want %d", got, laneQueueBatches*6)
	}
	observeMax(&lanes.batch, 3)
	if got := lanes.eventCapacity(); got != laneQueueBatches*6 {
		t.Fatalf("capacity shrank to %d after a smaller batch", got)
	}
}

func TestRetireShardDropsTheHighestAndProtectsShardZero(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	base := config.TargetConfig{Protocol: "syslog", Transport: "udp"}
	group := newShardGroup(ctx, RunnerConfig{Target: base, Sources: []SourceConfig{runnerTestSource("auto", "syslog", "udp", 1000, 0)}}, RunnerHooks{})
	group.active[0] = make(chan struct{})
	group.active[1] = make(chan struct{})
	group.active[2] = make(chan struct{})
	group.nextID = 3

	if !group.retireShard() {
		t.Fatal("retire refused with three live shards")
	}
	if _, ok := group.active[2]; ok {
		t.Fatal("retire must drop the highest shard id")
	}
	if got := group.activeCount(); got != 2 {
		t.Fatalf("live shards = %d, want 2", got)
	}
	if !group.retireShard() || group.activeCount() != 1 {
		t.Fatal("second retire must leave a single shard")
	}
	if group.retireShard() {
		t.Fatal("the last shard must survive")
	}
	if _, ok := group.active[0]; !ok {
		t.Fatal("shard zero must survive, it owns the pinned sources")
	}
}

func TestRetireShardWaitsForTheQueueToDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	entered := make(chan struct{}, 64)
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeSender{send: func(ctx context.Context, _ []byte) error {
			entered <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}

	source := runnerTestSource("queued", "syslog", "udp", 1000, 0)
	base := config.TargetConfig{Protocol: "syslog", Transport: "udp"}
	pool := newSenderPool(ctx, base, time.Minute, RunnerHooks{}, NewStats(), 1, nil, source)
	defer pool.Close()

	group := newShardGroup(ctx, RunnerConfig{Target: base, Sources: []SourceConfig{source}}, RunnerHooks{})
	group.active[0] = make(chan struct{})
	group.active[1] = make(chan struct{})
	group.pools[1] = pool

	_, _, workers := pool.queueStats()
	for i := 0; i < workers; i++ {
		if err := pool.Enqueue(source, "busy"); err != nil {
			t.Fatalf("enqueue busy: %v", err)
		}
	}
	for i := 0; i < workers; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d lane workers picked up an event", i, workers)
		}
	}
	if err := pool.Enqueue(source, "held"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if group.retireShard() {
		t.Fatal("retire must wait while a shard still has events in flight")
	}
	if group.activeCount() != 2 {
		t.Fatalf("live shards = %d, want the candidate kept", group.activeCount())
	}
}

func TestSenderPoolUsesAggregateRateForSharedTarget(t *testing.T) {
	cases := []struct {
		name      string
		protocol  string
		transport string
		total     int
		wantStart int
		wantMax   int
	}{
		{name: "beats", protocol: "beats", transport: "tcp", total: 45000, wantStart: 8, wantMax: 45},
		{name: "syslog tcp", protocol: "syslog", transport: "tcp", total: 100000, wantStart: 2, wantMax: 2},
		{name: "raw tcp", protocol: "raw", transport: "tcp", total: 100000, wantStart: 2, wantMax: 2},
		{name: "syslog udp", protocol: "syslog", transport: "udp", total: 5000, wantStart: 4, wantMax: 10},
		{name: "raw udp", protocol: "raw", transport: "udp", total: 5000, wantStart: 4, wantMax: 10},
		{name: "http", protocol: "http", transport: "http", total: 1000, wantStart: 5, wantMax: 5},
		{name: "jdbc", protocol: "jdbc", transport: "jdbc", total: 1000, wantStart: 2, wantMax: 2},
		{name: "netflow", protocol: "netflow", transport: "udp", total: 5000, wantStart: 4, wantMax: 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orders := [][]int{
				{tc.total},
				{tc.total / 5, tc.total - tc.total/5},
				{tc.total - tc.total/5, tc.total / 5},
			}
			for orderIndex, rates := range orders {
				t.Run(fmt.Sprintf("order-%d", orderIndex), func(t *testing.T) {
					sources := make([]SourceConfig, 0, len(rates))
					for index, rate := range rates {
						sources = append(sources, aggregateTestSource(fmt.Sprintf("source-%d", index), tc.protocol, tc.transport, rate))
					}

					base := config.TargetConfig{Protocol: tc.protocol, Transport: tc.transport}
					pool := NewSenderPool(context.Background(), base, time.Second, RunnerHooks{}, sources...)
					defer pool.Close()

					lanes := onlyTargetLanes(t, pool)
					lanes.mu.Lock()
					count, minLanes, maxLanes := lanes.count, lanes.min, lanes.max
					lanes.mu.Unlock()
					if count != tc.wantStart || minLanes != tc.wantStart || maxLanes != tc.wantMax {
						t.Fatalf("lane bounds = count:%d min:%d max:%d, want count:%d min:%d max:%d",
							count, minLanes, maxLanes, tc.wantStart, tc.wantStart, tc.wantMax)
					}
					if got := cap(lanes.queue); got != laneQueueBatches {
						t.Fatalf("queue capacity = %d batches, want the fixed pipeline depth %d", got, laneQueueBatches)
					}
				})
			}
		})
	}
}

func TestSenderPoolKeepsDifferentSenderKeysSeparate(t *testing.T) {
	first := aggregateTestSource("first", "beats", "tcp", 10000)
	first.Beats.Namespace = "first"
	second := aggregateTestSource("second", "beats", "tcp", 20000)
	second.Beats.Namespace = "second"
	base := config.TargetConfig{Protocol: "beats", Transport: "tcp"}

	pool := NewSenderPool(context.Background(), base, time.Second, RunnerHooks{}, first, second)
	defer pool.Close()

	pool.mu.Lock()
	count := len(pool.lanes)
	capacities := make([]int, 0, count)
	for _, lanes := range pool.lanes {
		capacities = append(capacities, cap(lanes.queue))
	}
	pool.mu.Unlock()
	sort.Ints(capacities)
	if count != 2 {
		t.Fatalf("sender pools = %d, want 2", count)
	}
	if !slices.Equal(capacities, []int{laneQueueBatches, laneQueueBatches}) {
		t.Fatalf("queue capacities = %v, want [%d %d]", capacities, laneQueueBatches, laneQueueBatches)
	}
}

func TestSenderPoolAggregatesManySourcesForLaneBounds(t *testing.T) {
	const sources = 8
	many := make([]SourceConfig, 0, sources)
	for index := 1; index <= sources; index++ {
		many = append(many, aggregateTestSource(fmt.Sprintf("many-%d", index), "syslog", "udp", index*100))
	}
	pool := NewSenderPool(context.Background(), config.TargetConfig{Protocol: "syslog", Transport: "udp"}, time.Second, RunnerHooks{}, many...)
	defer pool.Close()

	lanes := onlyTargetLanes(t, pool)
	lanes.mu.Lock()
	count, minLanes, maxLanes := lanes.count, lanes.min, lanes.max
	lanes.mu.Unlock()
	if count != 4 || minLanes != 4 || maxLanes != 8 {
		t.Fatalf("lane bounds for %d sources = count:%d min:%d max:%d, want 4/4/8 from the aggregate 3600 eps", sources, count, minLanes, maxLanes)
	}
}

func TestRunManySourcesShareTargetRoughlyByEPS(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()

	var mu sync.Mutex
	counts := map[string]int{}
	newProtocolSender = func(target config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeBatchSender{sendBatch: func(_ context.Context, payloads [][]byte) (int, error) {
			mu.Lock()
			for _, payload := range payloads {
				counts[string(payload)]++
			}
			mu.Unlock()
			return len(payloads), nil
		}}, nil
	}

	const sources = 8
	rates := make([]int, 0, sources)
	sourcesCfg := make([]SourceConfig, 0, sources)
	for index := 1; index <= sources; index++ {
		name := fmt.Sprintf("src-%d", index)
		rates = append(rates, index*100)
		sourcesCfg = append(sourcesCfg, runnerTestSource(name, "syslog", "udp", index*100, 0))
	}

	const window = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	err := Run(ctx, RunnerConfig{
		Target:      config.TargetConfig{Name: "many", Protocol: "syslog", Transport: "udp"},
		Sources:     sourcesCfg,
		Workers:     1,
		SendTimeout: time.Second,
	}, RunnerHooks{
		Render: func(source SourceConfig, _ int64) string {
			return source.Name
		},
		Error: func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	total := 0
	for index := range rates {
		name := fmt.Sprintf("src-%d", index+1)
		got := counts[name]
		total += got
		if got == 0 {
			t.Fatalf("source %q starved: no events delivered", name)
		}
		if index > 0 && got <= counts[fmt.Sprintf("src-%d", index)] {
			t.Fatalf("counts not ordered by eps: src-%d=%d after src-%d=%d", index+1, got, index, counts[fmt.Sprintf("src-%d", index)])
		}
	}

	if ratio := counts["src-8"] / counts["src-1"]; ratio < 3 || ratio > 8 {
		t.Fatalf("fastest:slowest = %d:1, want roughly 8:1", ratio)
	}
	want := 0
	for _, rate := range rates {
		want += rate
	}
	want = want * int(window.Milliseconds()) / 1000
	if total < want*2/5 || total > want*8/5 {
		t.Fatalf("total delivered = %d, want within [%d, %d] of the planned %d", total, want*2/5, want*8/5, want)
	}
}

func aggregateTestSource(name string, protocolName string, transport string, eps int) SourceConfig {
	source := runnerTestSource(name, protocolName, transport, eps, 0)
	switch protocolName {
	case "http":
		source.HTTP = config.HTTPConfig{Scheme: transport, Method: "POST", Path: "/events"}
	case "jdbc":
		source.JDBC = config.JDBCConfig{
			Driver:       "postgres",
			Host:         "127.0.0.1",
			Database:     "events",
			Username:     "epsgen",
			MaxOpenConns: 2,
		}
	}
	return source
}

func onlyTargetLanes(t *testing.T, pool *SenderPool) *targetLanes {
	t.Helper()
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if len(pool.lanes) != 1 {
		t.Fatalf("sender pools = %d, want 1", len(pool.lanes))
	}
	for _, lanes := range pool.lanes {
		return lanes
	}
	return nil
}

func TestLanePlansMatchProtocolContracts(t *testing.T) {
	cases := []struct {
		name      string
		target    config.TargetConfig
		eps       int
		wantStart int
		wantMax   int
	}{
		{"http-start-caps-at-32", config.TargetConfig{Protocol: "http"}, 20000, 32, 100},
		{"http-max-caps-at-128", config.TargetConfig{Protocol: "http"}, 100000, 32, 128},
		{"jdbc-default-cap-8", config.TargetConfig{Protocol: "jdbc"}, 1000, 8, 8},
		{"jdbc-clamped-by-conns", config.TargetConfig{Protocol: "jdbc", JDBC: config.JDBCConfig{MaxOpenConns: 2}}, 1000, 2, 2},
		{"jdbc-conns-above-cap-ignored", config.TargetConfig{Protocol: "jdbc", JDBC: config.JDBCConfig{MaxOpenConns: 20}}, 1000, 8, 8},
		{"netflow", config.TargetConfig{Protocol: "netflow"}, 2000, 4, 4},
		{"beats-start-caps-at-8", config.TargetConfig{Protocol: "beats"}, 20000, 8, 20},
		{"beats-max-caps-at-64", config.TargetConfig{Protocol: "beats"}, 200000, 8, 64},
		{"wire-start-caps-at-8", config.TargetConfig{Protocol: "wire"}, 20000, 8, 10},
		{"wire-max-caps-at-32", config.TargetConfig{Protocol: "wire"}, 200000, 8, 32},
		{"syslog-tcp-fans-out", config.TargetConfig{Protocol: "syslog", Transport: "tcp"}, 180000, 4, 4},
		{"raw-tcp-mirrors-syslog", config.TargetConfig{Protocol: "raw", Transport: "tcp"}, 180000, 4, 4},
		{"syslog-udp-fans-out", config.TargetConfig{Protocol: "syslog", Transport: "udp"}, 2000, 4, 4},
		{"raw-udp-mirrors-syslog", config.TargetConfig{Protocol: "raw", Transport: "udp"}, 2000, 4, 4},
		{"unknown-protocol-single-lane", config.TargetConfig{Protocol: "weird"}, 5000, 1, 1},
		{"fixed-source-port-single-lane", config.TargetConfig{Protocol: "http", SourcePort: 2514}, 5000, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, max, _ := laneBoundsForRate(tc.target, tc.eps)
			if start != tc.wantStart || max != tc.wantMax {
				t.Fatalf("lanes = %d/%d, want %d/%d", start, max, tc.wantStart, tc.wantMax)
			}
		})
	}
}

func TestLaneQueueDepthDoesNotScaleWithEPS(t *testing.T) {
	for range []int{1, 50, 1300, 20000, 250000, 1_000_000} {
		if got := laneQueueSize(); got != laneQueueBatches {
			t.Fatalf("queue depth = %d, want %d", got, laneQueueBatches)
		}
	}
}

func TestRunStopsExactlyAtTheEventLimitAndSendsTheTail(t *testing.T) {
	oldNewSender := newProtocolSender
	defer func() { newProtocolSender = oldNewSender }()
	newProtocolSender = func(config.TargetConfig) (protocol.Sender, error) {
		return runnerFakeBatchSender{sendBatch: func(_ context.Context, payloads [][]byte) (int, error) {
			time.Sleep(time.Millisecond)
			return len(payloads), nil
		}}, nil
	}

	const limit = 12345
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var generated, sent atomic.Uint64
	err := Run(ctx, RunnerConfig{
		Target: config.TargetConfig{Name: "limited", Protocol: "syslog", Transport: "udp"},
		Sources: []SourceConfig{
			runnerTestSource("a", "syslog", "udp", 30000, 0),
			runnerTestSource("b", "syslog", "udp", 20000, 0),
		},
		SendTimeout: time.Second,
		MaxEvents:   limit,
	}, RunnerHooks{
		Render:    func(SourceConfig, int64) string { return "x" },
		Generated: func(n uint64) { generated.Add(n) },
		Sent:      func(n uint64) { sent.Add(n) },
		Error:     func(error, SourceConfig, int) {},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("Run() kept going until the safety timeout instead of stopping at the limit")
	}
	if got := generated.Load(); got != limit {
		t.Fatalf("generated = %d, want exactly %d", got, limit)
	}
	if got := sent.Load(); got != limit {
		t.Fatalf("sent = %d, want the whole tail of %d delivered before the run ends", got, limit)
	}
}

func TestEventQuotaGrantsNoMoreThanTheLimit(t *testing.T) {
	quota := newEventQuota(10)
	if got := quota.take(7); got != 7 {
		t.Fatalf("first take = %d, want 7", got)
	}
	if got := quota.take(7); got != 3 {
		t.Fatalf("second take = %d, want the remaining 3", got)
	}
	if !quota.spent() {
		t.Fatal("quota is not spent after granting the whole limit")
	}
	quota.refund(2)
	if quota.spent() || quota.take(5) != 2 {
		t.Fatal("refunded events were not granted again")
	}
	var unlimited *eventQuota
	if unlimited.take(1000) != 1000 || unlimited.spent() {
		t.Fatal("a nil quota must not limit generation")
	}
}
