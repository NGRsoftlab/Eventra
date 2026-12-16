package executor

import (
	"math"
	"sync/atomic"
)

type eventQuota struct {
	left atomic.Int64
}

func newEventQuota(limit uint64) *eventQuota {
	if limit == 0 {
		return nil
	}
	quota := &eventQuota{}
	quota.left.Store(int64(min(limit, math.MaxInt64)))
	return quota
}

func (q *eventQuota) take(n int) int {
	if q == nil {
		return n
	}
	for {
		left := q.left.Load()
		if left <= 0 || n <= 0 {
			return 0
		}
		granted := min(int64(n), left)
		if q.left.CompareAndSwap(left, left-granted) {
			return int(granted)
		}
	}
}

func (q *eventQuota) refund(n int) {
	if q == nil || n <= 0 {
		return
	}
	q.left.Add(int64(n))
}

func (q *eventQuota) spent() bool {
	return q != nil && q.left.Load() <= 0
}
