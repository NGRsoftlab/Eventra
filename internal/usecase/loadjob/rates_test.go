package loadjob

import (
	"testing"
	"time"

	"epsgen/internal/orchestrator"
)

func rateStatus(startedAt time.Time, sent uint64, observedAt time.Time) orchestrator.Status {
	return orchestrator.Status{
		Usage: orchestrator.Usage{TotalRate: 100, LoadJobs: 1, Workers: 1},
		Reservations: []orchestrator.Reservation{{
			Kind:       "load_job",
			ID:         "job-1",
			Name:       "job-1",
			State:      "running",
			Rate:       100,
			Workers:    1,
			Sources:    1,
			Sent:       sent,
			StartedAt:  startedAt,
			ObservedAt: observedAt,
		}},
	}
}

func actualEPS(t *testing.T, tracker *rateTracker, startedAt time.Time, at time.Time) int {
	t.Helper()
	status := rateStatus(startedAt, 0, at)
	tracker.Apply(&status, at)
	if status.Usage.ActualEPS != status.Reservations[0].ActualEPS {
		t.Fatalf("usage %d differs from reservation %d", status.Usage.ActualEPS, status.Reservations[0].ActualEPS)
	}
	return status.Usage.ActualEPS
}

func TestRateTrackerAveragesOverWindow(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	if got := actualEPS(t, tracker, startedAt, startedAt); got != 0 {
		t.Fatalf("actual eps without samples = %d, want 0", got)
	}

	for step := 0; step <= 10; step++ {
		at := startedAt.Add(time.Duration(step) * time.Second)
		status := rateStatus(startedAt, uint64(step*100), at)
		tracker.Sample(&status, at)
	}

	at := startedAt.Add(10 * time.Second)
	if got := actualEPS(t, tracker, startedAt, at); got != 100 {
		t.Fatalf("actual eps = %d, want 100", got)
	}
}

func TestRateTrackerIgnoresReadCadence(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	for step := 0; step <= 10; step++ {
		observedAt := startedAt.Add(time.Duration(step) * 500 * time.Millisecond)
		status := rateStatus(startedAt, uint64(step*1000), observedAt)
		tracker.Sample(&status, observedAt.Add(120*time.Millisecond))
	}

	newest := startedAt.Add(5 * time.Second)
	for _, offset := range []time.Duration{0, 130 * time.Millisecond, 470 * time.Millisecond, 910 * time.Millisecond} {
		if got := actualEPS(t, tracker, startedAt, newest.Add(offset)); got != 2000 {
			t.Fatalf("actual eps read at +%s = %d, want 2000", offset, got)
		}
	}
}

func TestRateTrackerSampleIsIndependentOfReaders(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	for step := 0; step <= 6; step++ {
		at := startedAt.Add(time.Duration(step) * time.Second)
		status := rateStatus(startedAt, uint64(step*100), at)
		tracker.Sample(&status, at)
	}
	at := startedAt.Add(6 * time.Second)
	before := actualEPS(t, tracker, startedAt, at)

	for reader := 0; reader < 20; reader++ {
		actualEPS(t, tracker, startedAt, at.Add(time.Duration(reader)*11*time.Millisecond))
	}
	if after := actualEPS(t, tracker, startedAt, at); after != before {
		t.Fatalf("actual eps drifted from %d to %d after repeated reads", before, after)
	}
}

func TestRateTrackerDropsStaleAndRestartedCounters(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	for step := 0; step <= 6; step++ {
		at := startedAt.Add(time.Duration(step) * time.Second)
		status := rateStatus(startedAt, uint64(step*100), at)
		tracker.Sample(&status, at)
	}
	stale := startedAt.Add(6*time.Second + rateStaleAfter + time.Second)
	if got := actualEPS(t, tracker, startedAt, stale); got != 0 {
		t.Fatalf("stale actual eps = %d, want 0", got)
	}

	restartAt := startedAt.Add(20 * time.Second)
	status := rateStatus(startedAt, 10, restartAt)
	tracker.Sample(&status, restartAt)
	if got := actualEPS(t, tracker, startedAt, restartAt); got != 0 {
		t.Fatalf("actual eps right after a counter reset = %d, want 0", got)
	}
}

func TestRateTrackerSkipsSamplesWithoutObservationTime(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	for step := 0; step <= 6; step++ {
		at := startedAt.Add(time.Duration(step) * time.Second)
		status := rateStatus(startedAt, uint64(step*100), time.Time{})
		tracker.Sample(&status, at)
	}
	at := startedAt.Add(6 * time.Second)
	if got := actualEPS(t, tracker, startedAt, at); got != 0 {
		t.Fatalf("actual eps from undated samples = %d, want 0", got)
	}
	if len(tracker.history["load_job-job-1"]) != 0 {
		t.Fatalf("tracker stored undated samples: %+v", tracker.history)
	}
}

func TestRateTrackerForgetsMissingReservations(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	status := rateStatus(startedAt, 0, startedAt)
	tracker.Sample(&status, startedAt)
	empty := orchestrator.Status{}
	tracker.Sample(&empty, startedAt.Add(time.Second))

	if len(tracker.history) != 0 {
		t.Fatalf("tracker kept state for a vanished reservation: %+v", tracker.history)
	}
}

func TestRateTrackerTrimsHistory(t *testing.T) {
	tracker := newRateTracker()
	startedAt := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)

	for step := 0; step <= 120; step++ {
		at := startedAt.Add(time.Duration(step) * 500 * time.Millisecond)
		status := rateStatus(startedAt, uint64(step*1000), at)
		tracker.Sample(&status, at)
	}
	samples := tracker.history["load_job-job-1"]
	if len(samples) == 0 {
		t.Fatal("tracker dropped every sample")
	}
	span := samples[len(samples)-1].at.Sub(samples[0].at)
	if span > rateHistory {
		t.Fatalf("history spans %s, want at most %s", span, rateHistory)
	}
	if span < rateWindow {
		t.Fatalf("history spans %s, too short for a %s window", span, rateWindow)
	}
}
