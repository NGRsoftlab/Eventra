package executor

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
	"epsgen/internal/safego"
)

var ErrQueueFull = fmt.Errorf("sender queue full")

var newProtocolSender = protocol.NewSender

const (
	laneQueueBatches   = 16
	maxBatchEvents     = 512
	maxBatchBytes      = 256 << 10
	maxInFlightBatches = 256
	senderRetryInitial = 200 * time.Millisecond
	senderRetryMax     = 5 * time.Second
	idlePollInterval   = 10 * time.Millisecond
)

type sendBatch struct {
	source     *SourceConfig
	sourcePort int
	arena      []byte
	spans      [][2]int
	bufs       [][]byte
	pool       *batchPool
}

var sendBatchPool = sync.Pool{New: func() any { return &sendBatch{} }}

func acquireSendBatch() *sendBatch {
	return sendBatchPool.Get().(*sendBatch)
}

func (b *sendBatch) release() {
	if b.pool != nil {
		b.pool.release(b)
		return
	}
	resetSendBatch(b)
	sendBatchPool.Put(b)
}

func resetSendBatch(b *sendBatch) {
	b.source = nil
	b.sourcePort = 0
	b.arena = b.arena[:0]
	b.spans = b.spans[:0]
	b.bufs = b.bufs[:0]
	b.pool = nil
}

func (b *sendBatch) appendPayload(payload []byte) {
	start := len(b.arena)
	b.arena = append(b.arena, payload...)
	b.arena = append(b.arena, 0)
	b.spans = append(b.spans, [2]int{start, len(b.arena) - 1})
}

func (b *sendBatch) payloads() [][]byte {
	if cap(b.bufs) < len(b.spans) {
		b.bufs = make([][]byte, len(b.spans))
	} else {
		b.bufs = b.bufs[:len(b.spans)]
	}
	for i, span := range b.spans {
		b.bufs[i] = b.arena[span[0]:span[1]]
	}
	return b.bufs
}

func (b *sendBatch) eventCount() int {
	return len(b.spans)
}

func (b *sendBatch) firstPayload() []byte {
	if len(b.spans) == 0 {
		return nil
	}
	span := b.spans[0]
	return b.arena[span[0]:span[1]]
}

func newSendBatch(source *SourceConfig, sourcePort int, payload []byte) *sendBatch {
	task := acquireSendBatch()
	task.source = source
	task.sourcePort = sourcePort
	if payload != nil {
		task.appendPayload(payload)
	}
	return task
}

type batchPool struct {
	inUse chan struct{}
	free  chan *sendBatch
}

func newBatchPool(limit int) *batchPool {
	if limit < 1 {
		limit = 1
	}
	return &batchPool{
		inUse: make(chan struct{}, limit),
		free:  make(chan *sendBatch, limit),
	}
}

func (p *batchPool) acquire(ctx context.Context, stop <-chan struct{}) (*sendBatch, bool) {
	select {
	case p.inUse <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	case <-stop:
		return nil, false
	}
	var task *sendBatch
	select {
	case task = <-p.free:
	default:
		task = &sendBatch{}
	}
	task.pool = p
	return task, true
}

func (p *batchPool) release(task *sendBatch) {
	resetSendBatch(task)
	select {
	case p.free <- task:
	default:
	}
	<-p.inUse
}

type SenderPool struct {
	base    config.TargetConfig
	timeout time.Duration
	hooks   RunnerHooks
	stats   *Stats

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	queued  atomic.Int64
	held    atomic.Int64
	shards  int
	batches *batchPool

	mu    sync.Mutex
	lanes map[string]*targetLanes
}

type targetLanes struct {
	queue  chan *sendBatch
	retire chan struct{}
	target config.TargetConfig
	queued atomic.Int64
	batch  atomic.Int64

	mu    sync.Mutex
	count int
	min   int
	max   int
}

type senderPlan struct {
	target config.TargetConfig
	eps    float64
}

func NewSenderPool(parent context.Context, base config.TargetConfig, timeout time.Duration, hooks RunnerHooks, sources ...SourceConfig) *SenderPool {
	return newSenderPool(parent, base, timeout, hooks, nil, 1, newBatchPool(maxInFlightBatches), sources...)
}

func newSenderPool(parent context.Context, base config.TargetConfig, timeout time.Duration, hooks RunnerHooks, stats *Stats, shards int, batches *batchPool, sources ...SourceConfig) *SenderPool {
	ctx, cancel := context.WithCancel(parent)
	if shards < 1 {
		shards = 1
	}
	if batches == nil {
		batches = newBatchPool(maxInFlightBatches)
	}
	pool := &SenderPool{
		base:    base,
		timeout: timeout,
		hooks:   hooks,
		stats:   stats,
		ctx:     ctx,
		cancel:  cancel,
		shards:  shards,
		batches: batches,
		lanes:   map[string]*targetLanes{},
	}
	stats.registerPool(pool)
	pool.prepare(sources)
	return pool
}

func (p *SenderPool) prepare(sources []SourceConfig) {
	for _, plan := range planSenderPools(p.base, sources) {
		p.lanesForRate(plan.target, plan.eps)
	}
}

func planSenderPools(base config.TargetConfig, sources []SourceConfig) map[string]senderPlan {
	plans := make(map[string]senderPlan)
	for _, source := range sources {
		eps := SourceEPS(source)
		if eps <= 0 {
			continue
		}
		target, err := EffectiveTarget(base, source)
		if err != nil {
			continue
		}
		key := target.SenderKey()
		plan := plans[key]
		plan.target = target
		plan.eps += eps
		plans[key] = plan
	}
	return plans
}

func (p *SenderPool) Enqueue(source SourceConfig, payload string) error {
	lanes, sourcePort, err := p.resolve(source)
	if err != nil {
		return err
	}
	task, ok := p.acquireBatch(nil)
	if !ok {
		return p.ctx.Err()
	}
	task.source = &source
	task.sourcePort = sourcePort
	task.appendPayload([]byte(payload))
	if err := p.enqueueTo(lanes, task); err != nil {
		p.releaseBatch(task)
		return err
	}
	return nil
}

func (p *SenderPool) resolve(source SourceConfig) (*targetLanes, int, error) {
	target, err := EffectiveTarget(p.base, source)
	if err != nil {
		return nil, 0, err
	}
	return p.lanesFor(target, source), target.SourcePort, nil
}

func (p *SenderPool) enqueueTo(lanes *targetLanes, task *sendBatch) error {
	events := int64(task.eventCount())
	p.queued.Add(events)
	lanes.queued.Add(events)
	observeMax(&lanes.batch, events)
	select {
	case <-p.ctx.Done():
		p.queued.Add(-events)
		lanes.queued.Add(-events)
		return p.ctx.Err()
	case lanes.queue <- task:
		return nil
	default:
		p.queued.Add(-events)
		lanes.queued.Add(-events)
		return ErrQueueFull
	}
}

func observeMax(value *atomic.Int64, candidate int64) {
	for {
		current := value.Load()
		if candidate <= current || value.CompareAndSwap(current, candidate) {
			return
		}
	}
}

func (p *SenderPool) acquireBatch(stop <-chan struct{}) (*sendBatch, bool) {
	task, ok := p.batches.acquire(p.ctx, stop)
	if ok {
		p.held.Add(1)
	}
	return task, ok
}

func (p *SenderPool) releaseBatch(task *sendBatch) {
	p.held.Add(-1)
	task.release()
}

func (p *SenderPool) waitIdle(ctx context.Context) {
	ticker := time.NewTicker(idlePollInterval)
	defer ticker.Stop()
	for p.held.Load() > 0 {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *SenderPool) Close() {
	p.cancel()
	p.wg.Wait()
	p.drainQueues()
	p.stats.unregisterPool(p)
}

func (p *SenderPool) drainQueues() {
	p.mu.Lock()
	lanes := make([]*targetLanes, 0, len(p.lanes))
	for _, lane := range p.lanes {
		lanes = append(lanes, lane)
	}
	p.mu.Unlock()
	for _, lane := range lanes {
	drain:
		for {
			select {
			case task := <-lane.queue:
				events := int64(task.eventCount())
				p.queued.Add(-events)
				lane.queued.Add(-events)
				p.releaseBatch(task)
			default:
				break drain
			}
		}
	}
}

func (p *SenderPool) queueStats() (depth, capacity, lanes int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	depth = int(p.queued.Load())
	for _, lane := range p.lanes {
		capacity += lane.eventCapacity()
		lane.mu.Lock()
		lanes += lane.count
		lane.mu.Unlock()
	}
	return depth, capacity, lanes
}

func (p *SenderPool) QueueDepth(source SourceConfig) (current int, capacity int) {
	target, err := EffectiveTarget(p.base, source)
	if err != nil {
		return 0, 0
	}
	key := target.SenderKey()
	p.mu.Lock()
	lanes, ok := p.lanes[key]
	p.mu.Unlock()
	if !ok {
		return 0, 0
	}
	return int(lanes.queued.Load()), lanes.eventCapacity()
}

func (l *targetLanes) eventCapacity() int {
	events := int(l.batch.Load())
	if events < 1 {
		events = 1
	}
	return cap(l.queue) * events
}

func (p *SenderPool) lanesFor(target config.TargetConfig, source SourceConfig) *targetLanes {
	return p.lanesForRate(target, SourceEPS(source))
}

func (p *SenderPool) lanesForRate(target config.TargetConfig, eps float64) *targetLanes {
	if target.SendTimeout <= 0 {
		target.SendTimeout = p.timeout
	}
	key := target.SenderKey()
	p.mu.Lock()
	defer p.mu.Unlock()
	if lanes, ok := p.lanes[key]; ok {
		return lanes
	}
	start, max, queueSize := laneBoundsForRate(target, ratePlanningValue(eps))
	start, max = shareLaneBounds(start, max, p.shards)
	lanes := &targetLanes{
		queue:  make(chan *sendBatch, queueSize),
		retire: make(chan struct{}, max),
		target: target,
		min:    start,
		max:    max,
	}
	p.lanes[key] = lanes
	for i := 0; i < start; i++ {
		p.startLane(lanes)
	}
	safego.GoWait(&p.wg, "executor lane controller", func() { p.runController(lanes) })
	return lanes
}

func (p *SenderPool) startLane(lanes *targetLanes) {
	lanes.mu.Lock()
	if lanes.count >= lanes.max {
		lanes.mu.Unlock()
		return
	}
	lanes.count++
	lanes.mu.Unlock()
	safego.GoWaitWith(&p.wg, "executor sender lane", func() { p.runLane(lanes) }, func(err error) {
		callError(p.hooks, err, SourceConfig{}, 0)
	})
}

func (p *SenderPool) runController(lanes *targetLanes) {
	pprof.SetGoroutineLabels(p.ctx)
	high, low := laneWatermarks(cap(lanes.queue))
	ticker := time.NewTicker(laneControllerInterval)
	defer ticker.Stop()
	lowTicks := 0
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			backlog := len(lanes.queue)
			lanes.mu.Lock()
			count := lanes.count
			lanes.mu.Unlock()
			switch {
			case backlog >= high && count < lanes.max:
				p.startLane(lanes)
				lowTicks = 0
			case backlog <= low && count > lanes.min:
				lowTicks++
				if lowTicks >= laneScaleDownGraceTicks {
					select {
					case lanes.retire <- struct{}{}:
					default:
					}
					lowTicks = 0
				}
			default:
				lowTicks = 0
			}
		}
	}
}

func (p *SenderPool) runLane(lanes *targetLanes) {
	pprof.SetGoroutineLabels(p.ctx)
	defer func() {
		lanes.mu.Lock()
		lanes.count--
		lanes.mu.Unlock()
	}()
	var (
		sender        protocol.Sender
		reuseAllowed  bool
		sourceIPAware bool
		failures      int
		pending       *sendBatch
		group         []*sendBatch
		payloads      [][]byte
	)
	defer func() {
		if pending != nil {
			p.releaseBatch(pending)
		}
		if sender != nil {
			_ = sender.Close()
		}
	}()
	for {
		task := pending
		pending = nil
		if task == nil {
			select {
			case <-p.ctx.Done():
				return
			case <-lanes.retire:
				return
			case task = <-lanes.queue:
				p.dequeued(lanes, task)
			}
		}
		if sender == nil {
			s, err := newProtocolSender(lanes.target)
			if err != nil {
				callError(p.hooks, err, *task.source, len(task.firstPayload()))
				p.releaseBatch(task)
				failures++
				if !waitSenderRetry(p.ctx, failures) {
					return
				}
				continue
			}
			sender = s
			reuseAllowed = protocol.AllowsPayloadReuse(sender)
			_, sourceIPAware = sender.(protocol.SourceIPSender)
		}

		var err error
		if bs, ok := protocol.AsBatchSender(sender); ok && batchable(task, sourceIPAware) {
			group, pending = p.collectLaneBatch(lanes, append(group[:0], task), sourceIPAware)
			payloads, err = p.sendLaneBatch(bs, group, payloads, reuseAllowed)
			for index, grouped := range group {
				p.releaseBatch(grouped)
				group[index] = nil
			}
		} else {
			err = p.sendLaneEvents(task, sender, reuseAllowed)
			p.releaseBatch(task)
		}
		if err == nil {
			failures = 0
			continue
		}
		if isShutdownError(p.ctx, err) {
			return
		}
		_ = sender.Close()
		sender = nil
		failures++
		if !waitSenderRetry(p.ctx, failures) {
			return
		}
	}
}

func (p *SenderPool) dequeued(lanes *targetLanes, task *sendBatch) {
	events := int64(task.eventCount())
	p.queued.Add(-events)
	lanes.queued.Add(-events)
}

func batchable(task *sendBatch, sourceIPAware bool) bool {
	return task.source.Sender.SourceIP == "" || !sourceIPAware
}

func (p *SenderPool) collectLaneBatch(lanes *targetLanes, group []*sendBatch, sourceIPAware bool) ([]*sendBatch, *sendBatch) {
	events, bytes := 0, 0
	for _, task := range group {
		events += task.eventCount()
		bytes += len(task.arena)
	}
	for events < maxBatchEvents && bytes < maxBatchBytes {
		select {
		case task := <-lanes.queue:
			p.dequeued(lanes, task)
			if !batchable(task, sourceIPAware) {
				return group, task
			}
			group = append(group, task)
			events += task.eventCount()
			bytes += len(task.arena)
		default:
			return group, nil
		}
	}
	return group, nil
}

func (p *SenderPool) sendLaneBatch(bs protocol.BatchSender, group []*sendBatch, payloads [][]byte, reuseAllowed bool) ([][]byte, error) {
	payloads = payloads[:0]
	for _, task := range group {
		payloads = append(payloads, task.payloads()...)
	}
	batch := payloads
	if !reuseAllowed {
		batch = copyPayloads(batch)
	}
	startedAt := time.Now()
	n, err := bs.SendBatch(p.ctx, batch)
	p.stats.observeSend(time.Since(startedAt))
	callSent(p.hooks, uint64(n))
	clear(payloads)
	if err != nil {
		if isShutdownError(p.ctx, err) {
			return payloads, err
		}
		callError(p.hooks, err, *group[0].source, 0)
		return payloads, err
	}
	return payloads, nil
}

func copyPayloads(payloads [][]byte) [][]byte {
	out := make([][]byte, len(payloads))
	for i, payload := range payloads {
		out[i] = append([]byte(nil), payload...)
	}
	return out
}

func (p *SenderPool) sendLaneEvents(task *sendBatch, sender protocol.Sender, reuseAllowed bool) error {
	for _, span := range task.spans {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		payload := task.arena[span[0]:span[1]]
		if !reuseAllowed {
			payload = append([]byte(nil), payload...)
		}
		startedAt := time.Now()
		err := SendPayloadWithTimeout(p.ctx, p.timeout, sender, payload, task.source, task.sourcePort)
		p.stats.observeSend(time.Since(startedAt))
		if err != nil {
			if isShutdownError(p.ctx, err) {
				return err
			}
			callError(p.hooks, err, *task.source, len(payload))
			if protocol.IsOversize(err) {
				continue
			}
			return err
		}
		callSent(p.hooks, 1)
	}
	return nil
}

func waitSenderRetry(ctx context.Context, failures int) bool {
	delay := senderRetryDelay(failures)
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func senderRetryDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	delay := senderRetryMax
	if shift := failures - 1; shift < 5 {
		delay = min(senderRetryInitial<<shift, senderRetryMax)
	}
	spread := int64(delay / 10)
	return min(delay+time.Duration(rand.Int64N(2*spread+1)-spread), senderRetryMax)
}

const (
	laneControllerInterval  = 50 * time.Millisecond
	laneScaleDownGraceTicks = 6
	laneBacklogHighWater    = 4096
	laneBacklogLowWater     = 256
)

func laneWatermarks(queueCap int) (high, low int) {
	high = laneBacklogHighWater / maxBatchEvents
	if half := queueCap / 2; half < high {
		high = half
	}
	low = laneBacklogLowWater / maxBatchEvents
	if quarter := queueCap / 4; quarter < low {
		low = quarter
	}
	if high < 1 {
		high = 1
	}
	if low < 1 {
		low = 1
	}
	return high, low
}

func laneBounds(target config.TargetConfig, source SourceConfig) (start, max, queueSize int) {
	return laneBoundsForRate(target, ratePlanningValue(SourceEPS(source)))
}

func ratePlanningValue(rate float64) int {
	if rate <= 0 {
		return 0
	}
	if rate >= float64(math.MaxInt) {
		return math.MaxInt
	}
	return int(math.Ceil(rate))
}

func laneBoundsForRate(target config.TargetConfig, eps int) (start, max, queueSize int) {
	return laneParallelism(target, eps), laneMaxParallelism(target, eps), laneQueueSize()
}

func laneQueueSize() int {
	return laneQueueBatches
}

type lanePlan struct {
	ratePerLane int
	startMax    int
	ceilingMax  int
}

var lanePlans = map[string]lanePlan{
	"http":       {200, 32, 128},
	"jdbc":       {100, 8, 8},
	"netflow":    {500, 4, 64},
	"beats":      {1000, 8, 64},
	"wire":       {2000, 8, 32},
	"syslog":     {50000, 4, 64},
	"syslog|udp": {500, 4, 128},
	"raw":        {50000, 4, 64},
	"raw|udp":    {500, 4, 128},
}

func lanePlanFor(target config.TargetConfig) lanePlan {
	single := lanePlan{0, 1, 1}
	if fixedSourcePort(target) {
		return single
	}
	name := strings.ToLower(strings.TrimSpace(target.Protocol))
	if name == "syslog" || name == "raw" {
		if strings.EqualFold(strings.TrimSpace(target.Transport), "udp") {
			name += "|udp"
		}
	}
	plan, ok := lanePlans[name]
	if !ok {
		return single
	}
	if name == "jdbc" && target.JDBC.MaxOpenConns > 0 && target.JDBC.MaxOpenConns < plan.startMax {
		plan.startMax = target.JDBC.MaxOpenConns
		plan.ceilingMax = plan.startMax
	}
	return plan
}

func laneParallelism(target config.TargetConfig, eps int) int {
	plan := lanePlanFor(target)
	return scaledParallelism(eps, plan.ratePerLane, plan.startMax)
}

func laneMaxParallelism(target config.TargetConfig, eps int) int {
	plan := lanePlanFor(target)
	if plan.ceilingMax <= plan.startMax {
		return laneParallelism(target, eps)
	}
	return scaledParallelism(eps, plan.ratePerLane, plan.ceilingMax)
}

func fixedSourcePort(target config.TargetConfig) bool {
	return target.SourcePort > 0
}

func shareLaneBounds(start, max, shards int) (int, int) {
	if shards <= 1 {
		return start, max
	}
	start = sharedLaneCount(start, shards)
	max = sharedLaneCount(max, shards)
	if max < start {
		max = start
	}
	return start, max
}

func sharedLaneCount(value int, shards int) int {
	if value <= 0 {
		return 1
	}
	scaled := (value + shards - 1) / shards
	if scaled < 1 {
		return 1
	}
	return scaled
}

func scaledParallelism(eps int, ratePerLane int, maxLanes int) int {
	if maxLanes <= 0 {
		return 1
	}
	if ratePerLane <= 0 || eps <= 0 {
		return 1
	}
	lanes := (eps + ratePerLane - 1) / ratePerLane
	if lanes < 1 {
		return 1
	}
	if lanes > maxLanes {
		return maxLanes
	}
	return lanes
}

func SendPayload(ctx context.Context, sender protocol.Sender, payload []byte, source *SourceConfig, sourcePort int) error {
	if source != nil && source.Sender.SourceIP != "" {
		if sourceSender, ok := sender.(protocol.SourceIPSender); ok {
			return sourceSender.SendFrom(ctx, payload, source.Sender.SourceIP, sourcePort)
		}
	}
	return sender.Send(ctx, payload)
}

func SendPayloadWithTimeout(ctx context.Context, timeout time.Duration, sender protocol.Sender, payload []byte, source *SourceConfig, sourcePort int) error {
	sendCtx := ctx
	cancel := func() {}
	if senderNeedsPerSendTimeout(sender) {
		sendCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	err := SendPayload(sendCtx, sender, payload, source, sourcePort)
	cancel()
	return err
}

func senderNeedsPerSendTimeout(sender protocol.Sender) bool {
	timeoutAware, ok := sender.(protocol.TimeoutAwareSender)
	if !ok {
		return true
	}
	return timeoutAware.NeedsPerSendTimeout()
}
