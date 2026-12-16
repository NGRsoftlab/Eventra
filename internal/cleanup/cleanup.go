package cleanup

import (
	"context"
	"time"

	"epsgen/internal/safego"
)

const Tick = time.Minute

type Policy struct {
	TTL      time.Duration
	Interval time.Duration
}

func (p Policy) Valid() bool {
	return p.TTL > 0 && p.Interval > 0
}

type Source func() Policy

func Start(ctx context.Context, source Source, prune func(context.Context, time.Duration)) {
	if ctx == nil || source == nil || prune == nil {
		return
	}
	safego.Go("cleanup loop", func() {
		var last time.Time
		for {
			wait := Tick
			policy := source()
			if policy.Valid() {
				if last.IsZero() || time.Since(last) >= policy.Interval {
					safego.Run("cleanup prune", func() { prune(ctx, policy.TTL) })
					last = time.Now()
				}
				if policy.Interval < wait {
					wait = policy.Interval
				}
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	})
}
