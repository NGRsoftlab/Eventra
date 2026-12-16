package executor

import (
	"math"
	"sync"
	"time"
)

const pacerCreditLimit = adaptiveCheckInterval

type sourcePacer struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func newSourcePacer(start time.Time) *sourcePacer {
	return &sourcePacer{last: start}
}

func (p *sourcePacer) take(now time.Time, rate float64, share float64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit := creditLimit(rate)
	if elapsed := now.Sub(p.last); elapsed > 0 {
		if elapsed > limit {
			elapsed = limit
		}
		if rate > 0 {
			p.tokens += rate * elapsed.Seconds()
		}
		p.last = now
	}
	if ceiling := math.Max(1, rate*limit.Seconds()); p.tokens > ceiling {
		p.tokens = ceiling
	}
	if share <= 0 {
		return 0
	}
	if share > 1 {
		share = 1
	}
	batch := int(p.tokens * share)
	if batch <= 0 {
		return 0
	}
	p.tokens -= float64(batch)
	return batch
}

func creditLimit(rate float64) time.Duration {
	if rate <= 0 {
		return pacerCreditLimit
	}
	return max(pacerCreditLimit, IntervalForRate(rate))
}
