package loadjob

import (
	"strings"
	"sync"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/orchestrator"
)

const (
	rateWindow     = 5 * time.Second
	rateMinWindow  = time.Second
	rateHistory    = 15 * time.Second
	rateStaleAfter = 10 * time.Second
)

type rateSample struct {
	sent uint64
	at   time.Time
}

type rateTracker struct {
	mu      sync.RWMutex
	history map[string][]rateSample
}

func newRateTracker() *rateTracker {
	return &rateTracker{history: map[string][]rateSample{}}
}

func (t *rateTracker) Sample(status *orchestrator.Status, now time.Time) {
	if t == nil || status == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	seen := map[string]struct{}{}
	for _, reservation := range status.Reservations {
		key := reservationKey(reservation)
		if key == "" {
			continue
		}
		seen[key] = struct{}{}
		if reservation.ObservedAt.IsZero() {
			continue
		}
		t.record(key, reservation.Sent, reservation.ObservedAt)
	}

	for key := range t.history {
		if _, ok := seen[key]; ok {
			continue
		}
		delete(t.history, key)
	}
}

func (t *rateTracker) Apply(status *orchestrator.Status, now time.Time) {
	if t == nil || status == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	status.Usage.ActualEPS = 0
	for index := range status.Reservations {
		key := reservationKey(status.Reservations[index])
		if key == "" {
			continue
		}
		rate := rateFrom(t.history[key], now)
		status.Reservations[index].ActualEPS = rate
		status.Usage.ActualEPS += rate
	}
}

func (t *rateTracker) record(key string, sent uint64, at time.Time) {
	samples := t.history[key]
	if len(samples) > 0 {
		last := samples[len(samples)-1]
		if !at.After(last.at) {
			return
		}
		if sent < last.sent {
			t.history[key] = []rateSample{{sent: sent, at: at}}
			return
		}
	}
	samples = append(samples, rateSample{sent: sent, at: at})
	cutoff := at.Add(-rateHistory)
	drop := 0
	for drop < len(samples)-1 && samples[drop].at.Before(cutoff) {
		drop++
	}
	if drop > 0 {
		samples = append(samples[:0], samples[drop:]...)
	}
	t.history[key] = samples
}

func rateFrom(samples []rateSample, now time.Time) int {
	if len(samples) < 2 {
		return 0
	}
	newest := samples[len(samples)-1]
	if now.Sub(newest.at) > rateStaleAfter {
		return 0
	}
	cutoff := newest.at.Add(-rateWindow)
	oldest := samples[0]
	for _, sample := range samples[:len(samples)-1] {
		if sample.at.After(cutoff) {
			break
		}
		oldest = sample
	}
	span := newest.at.Sub(oldest.at)
	if span < rateMinWindow || newest.sent < oldest.sent {
		return 0
	}
	return int(float64(newest.sent-oldest.sent)/span.Seconds() + 0.5)
}

func reservationKey(item orchestrator.Reservation) string {
	return strings.TrimSpace(item.Kind + "-" + domainloadjob.FirstNonEmpty(item.ID, item.Name))
}
