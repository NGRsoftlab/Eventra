package executor

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/genapi"
)

const sendLatencyBucketCount = genapi.SendLatencyBucketCount

var sendLatencyBounds = genapi.SendLatencyBounds()

type sendLatency struct {
	counts [sendLatencyBucketCount]atomic.Uint64
	sum    atomic.Uint64
	total  atomic.Uint64
}

func (h *sendLatency) observe(d time.Duration) {
	if d < 0 {
		d = 0
	}
	index := sort.SearchFloat64s(sendLatencyBounds, d.Seconds())
	if index < sendLatencyBucketCount {
		h.counts[index].Add(1)
	}
	h.sum.Add(uint64(d))
	h.total.Add(1)
}

func (h *sendLatency) snapshot() (buckets []uint64, seconds float64, total uint64) {
	buckets = make([]uint64, sendLatencyBucketCount)
	cumulative := uint64(0)
	for i := range h.counts {
		cumulative += h.counts[i].Load()
		buckets[i] = cumulative
	}
	return buckets, time.Duration(h.sum.Load()).Seconds(), h.total.Load()
}

type Stats struct {
	mu    sync.Mutex
	pools map[*SenderPool]struct{}

	paceScaleSum   atomic.Uint64
	paceScaleCount atomic.Uint64
	send           sendLatency
}

const paceScaleScale = 1000

func NewStats() *Stats {
	return &Stats{pools: map[*SenderPool]struct{}{}}
}

func (s *Stats) registerPool(pool *SenderPool) {
	if s == nil || pool == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pools == nil {
		s.pools = map[*SenderPool]struct{}{}
	}
	s.pools[pool] = struct{}{}
}

func (s *Stats) unregisterPool(pool *SenderPool) {
	if s == nil || pool == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pools, pool)
}

func (s *Stats) observePaceScale(scale float64) {
	if s == nil {
		return
	}
	if scale < 0 {
		scale = 0
	}
	s.paceScaleSum.Add(uint64(scale*paceScaleScale + 0.5))
	s.paceScaleCount.Add(1)
}

func (s *Stats) observeSend(d time.Duration) {
	if s == nil {
		return
	}
	s.send.observe(d)
}

func (s *Stats) Snapshot() StatsSnapshot {
	if s == nil {
		return StatsSnapshot{SendBuckets: make([]uint64, sendLatencyBucketCount)}
	}
	snapshot := StatsSnapshot{
		PaceScaleSum:   float64(s.paceScaleSum.Load()) / paceScaleScale,
		PaceScaleCount: s.paceScaleCount.Load(),
	}
	snapshot.SendBuckets, snapshot.SendSeconds, snapshot.SendCount = s.send.snapshot()

	s.mu.Lock()
	pools := make([]*SenderPool, 0, len(s.pools))
	for pool := range s.pools {
		pools = append(pools, pool)
	}
	s.mu.Unlock()

	for _, pool := range pools {
		depth, capacity, lanes := pool.queueStats()
		snapshot.QueueDepth += depth
		snapshot.QueueCapacity += capacity
		snapshot.SenderLanes += lanes
	}
	return snapshot
}
