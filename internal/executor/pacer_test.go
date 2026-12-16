package executor

import (
	"testing"
	"time"
)

func TestPacerHoldsTheRateWhicheverShardTakes(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	pacer := newSourcePacer(start)
	taken := map[int]int{}
	now := start
	for tick := 0; tick < 1000; tick++ {
		now = now.Add(time.Millisecond)
		shard := tick % 3
		if shard == 2 && tick > 300 {
			continue
		}
		taken[shard] += pacer.take(now, 1000, 1)
	}
	total := taken[0] + taken[1] + taken[2]
	if total < 998 || total > 1000 {
		t.Fatalf("taken = %v (%d), want a second worth of 1000 EPS whoever takes it", taken, total)
	}
	if taken[2] >= taken[0] {
		t.Fatalf("taken = %v, a shard that stopped taking must leave its share to the others", taken)
	}
}

func TestPacerDropsCreditBeyondTheLimit(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	pacer := newSourcePacer(start)
	got := pacer.take(start.Add(10*time.Second), 1000, 1)
	if want := int(1000 * pacerCreditLimit.Seconds()); got != want {
		t.Fatalf("take after a stall = %d, want only %d: a stall must not turn into a burst", got, want)
	}
}

func TestPacerKeepsFractionalRates(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	pacer := newSourcePacer(start)
	total := 0
	now := start
	for second := 0; second < 100; second++ {
		for tick := 0; tick < 10; tick++ {
			now = now.Add(100 * time.Millisecond)
			total += pacer.take(now, 0.05, 1)
		}
	}
	if total != 5 {
		t.Fatalf("events over 100 s at 0.05 EPS = %d, want 5", total)
	}
}

func TestPacerHoldsLowRatesAtTheirPacingInterval(t *testing.T) {
	for _, rate := range []float64{0.1, 0.5} {
		start := time.Unix(1_800_000_000, 0)
		pacer := newSourcePacer(start)
		interval := PacingInterval(rate)
		total := 0
		for now := start.Add(interval); !now.After(start.Add(10 * time.Minute)); now = now.Add(interval) {
			total += pacer.take(now, rate, 1)
		}
		if want := int(rate * 600); total < want-1 || total > want {
			t.Fatalf("events over 10 min at %.1f EPS ticking every %s = %d, want %d", rate, interval, total, want)
		}
		if got := pacer.take(start.Add(time.Hour), rate, 1); got != 1 {
			t.Fatalf("take after a stall at %.1f EPS = %d, want 1", rate, got)
		}
	}
}

func TestPacerSharesOnlyPartOfTheCreditWithACongestedShard(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	pacer := newSourcePacer(start)
	if got := pacer.take(start.Add(100*time.Millisecond), 1000, 0.5); got != 50 {
		t.Fatalf("congested take = %d, want half of the 100 available", got)
	}
	if got := pacer.take(start.Add(100*time.Millisecond), 1000, 1); got != 50 {
		t.Fatalf("free take = %d, want the 50 the congested shard left", got)
	}
}
