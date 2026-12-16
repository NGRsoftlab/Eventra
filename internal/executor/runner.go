package executor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/render"
	"epsgen/internal/safego"
)

type RunnerConfig struct {
	Target      config.TargetConfig
	Sources     []SourceConfig
	Workers     int
	SendTimeout time.Duration

	RampUp time.Duration

	AdaptivePacing bool

	Schedule        *Schedule
	PlannedTotalEPS float64
	MaxEvents       uint64
	RateScale       func() float64

	Stats *Stats

	compiledSchedule []compiledWindow
	batches          *batchPool
}

const DefaultAssignmentRampUp = 3 * time.Second

const (
	adaptiveCheckInterval = 200 * time.Millisecond
	adaptiveHighWater     = 0.7
	adaptiveLowWater      = 0.3
	adaptiveStep          = 0.1
	adaptiveMinScale      = 0.1

	shardControlInterval = 250 * time.Millisecond
	shardBehindRatio     = 0.1
	shardComfortRatio    = 0.95
	shardComfortWindows  = 20
	shardWindowDecay     = 0.5
)

type RunnerHooks struct {
	Render             func(source SourceConfig, seed int64) string
	RenderWithCacheKey func(source SourceConfig, cacheKey string, seed int64) string
	PrepareSource      func(source SourceConfig) func(seed int64) string
	PrepareAppend      func(source SourceConfig, gen *render.Generator) func(dst []byte, seed int64) []byte
	RenderCacheKey     func(source SourceConfig) string
	RateChanged        func(rate float64)
	Generated          func(n uint64)
	Sent               func(n uint64)
	Error              func(err error, source SourceConfig, payloadBytes int)
	Shards             func(count int)

	QueueDropped func(source SourceConfig, payloadBytes int)
}

func Run(ctx context.Context, cfg RunnerConfig, hooks RunnerHooks) error {
	if hooks.Render == nil && hooks.RenderWithCacheKey == nil && hooks.PrepareSource == nil && hooks.PrepareAppend == nil {
		return fmt.Errorf("render hook is required")
	}
	if cfg.SendTimeout <= 0 {
		cfg.SendTimeout = 5 * time.Second
	}
	if !SourcesHaveEPS(cfg.Sources) {
		return fmt.Errorf("sources must define positive generation.eps")
	}
	if cfg.PlannedTotalEPS <= 0 {
		cfg.PlannedTotalEPS = SourcesRate(cfg.Sources)
	}
	cfg.compiledSchedule = compileSchedule(cfg.Schedule, cfg.PlannedTotalEPS)
	callRateChanged(hooks, SourcesRate(cfg.Sources))

	group := newShardGroup(ctx, cfg, hooks)
	group.run()
	return nil
}

type sourceBase struct {
	source        SourceConfig
	eps           float64
	pinned        bool
	pacer         *sourcePacer
	lanes         *targetLanes
	sourcePort    int
	render        func(seed int64) string
	appendPayload func(dst []byte, seed int64) []byte
	cacheKey      string
}

func (b sourceBase) rate(shards int, shardID int) float64 {
	if b.pinned {
		if shardID != 0 {
			return 0
		}
		return b.eps
	}
	if shards <= 1 {
		return b.eps
	}
	return b.eps / float64(shards)
}

type shardState struct {
	adaptiveScale  float64
	nextAdaptiveAt time.Time
}

type shardGroup struct {
	ctx   context.Context
	cfg   RunnerConfig
	hooks RunnerHooks

	bases    []sourceBase
	total    float64
	limit    int
	fixed    bool
	growable bool

	startedAt time.Time

	mu     sync.Mutex
	active map[int]chan struct{}
	pools  map[int]*SenderPool
	nextID int
	wg     sync.WaitGroup

	emitted atomic.Uint64
	sent    atomic.Uint64
	batches *batchPool
	quota   *eventQuota
}

func newShardGroup(ctx context.Context, cfg RunnerConfig, hooks RunnerHooks) *shardGroup {
	batches := cfg.batches
	if batches == nil {
		batches = newBatchPool(maxInFlightBatches)
	}
	group := &shardGroup{
		ctx:       ctx,
		cfg:       cfg,
		hooks:     hooks,
		active:    map[int]chan struct{}{},
		pools:     map[int]*SenderPool{},
		startedAt: time.Now(),
		batches:   batches,
		quota:     newEventQuota(cfg.MaxEvents),
	}
	userHooks := hooks
	hooks.Sent = func(n uint64) {
		group.sent.Add(n)
		callSent(userHooks, n)
	}
	group.hooks = hooks
	for _, source := range cfg.Sources {
		eps := SourceEPS(source)
		if eps <= 0 {
			continue
		}
		base := sourceBase{
			source: source,
			eps:    eps,
			pinned: FixedSourcePort(source, cfg.Target),
			pacer:  newSourcePacer(group.startedAt),
		}
		if hooks.PrepareSource != nil {
			base.render = hooks.PrepareSource(source)
		}
		if hooks.RenderCacheKey != nil {
			base.cacheKey = hooks.RenderCacheKey(source)
		}
		if !base.pinned {
			group.growable = true
		}
		group.bases = append(group.bases, base)
		group.total += eps
	}
	if cfg.Workers > 0 {
		group.limit = cfg.Workers
		group.fixed = true
	} else {
		group.limit = runtime.GOMAXPROCS(0)
		if group.limit < 1 {
			group.limit = 1
		}
	}
	return group
}

func (g *shardGroup) run() {
	if len(g.bases) == 0 {
		return
	}
	initial := 1
	if g.fixed {
		initial = g.limit
	}
	for i := 0; i < initial; i++ {
		g.addShard()
	}
	if !g.fixed && g.growable {
		g.control()
	}
	g.wg.Wait()
}

func (g *shardGroup) control() {
	ticker := time.NewTicker(shardControlInterval)
	defer ticker.Stop()
	windowStart := time.Now()
	expected := 0.0
	emitted := 0.0
	delivered := 0.0
	lastEmitted := uint64(0)
	lastSent := uint64(0)
	comfort := 0
	for {
		select {
		case <-g.ctx.Done():
			return
		case <-ticker.C:
		}
		if g.quota.spent() {
			return
		}
		now := time.Now()
		elapsed := now.Sub(windowStart).Seconds()
		windowStart = now
		if elapsed <= 0 {
			continue
		}
		total := g.emitted.Load()
		delta := float64(total - lastEmitted)
		lastEmitted = total
		sentTotal := g.sent.Load()
		sentDelta := float64(sentTotal - lastSent)
		lastSent = sentTotal

		factor := g.factorAt(now, 1.0)
		expected = expected*shardWindowDecay + g.total*factor*elapsed
		emitted = emitted*shardWindowDecay + delta
		delivered = delivered*shardWindowDecay + sentDelta
		if expected < 1 {
			continue
		}
		if emitted < expected*(1-shardBehindRatio) {
			if delivered < 1 {
				continue
			}
			g.growBy(expected / max(emitted, 1))
			comfort = 0
			continue
		}
		if emitted < expected*shardComfortRatio {
			comfort = 0
			continue
		}
		comfort++
		if comfort < shardComfortWindows {
			continue
		}
		if g.retireShard() {
			comfort = 0
		}
	}
}

func (g *shardGroup) retireShard() bool {
	g.mu.Lock()
	if len(g.active) <= 1 {
		g.mu.Unlock()
		return false
	}
	candidate := -1
	for id := range g.active {
		if id == 0 {
			continue
		}
		if id > candidate {
			candidate = id
		}
	}
	if candidate < 0 {
		g.mu.Unlock()
		return false
	}
	pool := g.pools[candidate]
	stop := g.active[candidate]
	g.mu.Unlock()

	if pool != nil {
		if depth, _, _ := pool.queueStats(); depth > 0 {
			return false
		}
	}

	g.mu.Lock()
	if _, ok := g.active[candidate]; !ok {
		g.mu.Unlock()
		return false
	}
	delete(g.active, candidate)
	count := len(g.active)
	g.mu.Unlock()

	close(stop)
	callShards(g.hooks, count)
	return true
}

func (g *shardGroup) registerPool(id int, pool *SenderPool) {
	g.mu.Lock()
	g.pools[id] = pool
	g.mu.Unlock()
}

func (g *shardGroup) unregisterPool(id int) {
	g.mu.Lock()
	delete(g.pools, id)
	g.mu.Unlock()
}

func (g *shardGroup) growBy(needed float64) int {
	current := g.activeCount()
	if current < 1 {
		current = 1
	}
	extra := int(math.Ceil(needed)) - 1
	if extra < 1 {
		extra = 1
	}
	if extra > current {
		extra = current
	}
	added := 0
	for i := 0; i < extra; i++ {
		if !g.addShard() {
			break
		}
		added++
	}
	return added
}

func (g *shardGroup) addShard() bool {
	g.mu.Lock()
	if len(g.active) >= g.limit {
		g.mu.Unlock()
		return false
	}
	id := g.nextID
	g.nextID++
	stop := make(chan struct{})
	g.active[id] = stop
	count := len(g.active)
	g.mu.Unlock()

	callShards(g.hooks, count)
	safego.GoWaitWith(&g.wg, "executor generation shard", func() {
		g.runShard(id, stop)
	}, func(err error) {
		callError(g.hooks, err, SourceConfig{}, 0)
	})
	return true
}

func (g *shardGroup) shardDone(id int) {
	g.mu.Lock()
	_, existed := g.active[id]
	delete(g.active, id)
	count := len(g.active)
	g.mu.Unlock()
	if existed && count > 0 {
		callShards(g.hooks, count)
	}
}

func (g *shardGroup) activeCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.active)
}

func (g *shardGroup) runShard(id int, stop chan struct{}) {
	pprof.SetGoroutineLabels(g.ctx)
	defer g.shardDone(id)

	shards := g.activeCount()
	if shards < 1 {
		shards = 1
	}
	pool := newSenderPool(g.ctx, g.cfg.Target, g.cfg.SendTimeout, g.hooks, g.cfg.Stats, shards, g.batches, g.shardSources(shards, id)...)
	defer pool.Close()
	g.registerPool(id, pool)
	defer g.unregisterPool(id)

	bases := make([]sourceBase, 0, len(g.bases))
	for _, base := range g.bases {
		lanes, sourcePort, err := pool.resolve(base.source)
		if err != nil {
			callError(g.hooks, err, base.source, 0)
			continue
		}
		base.lanes = lanes
		base.sourcePort = sourcePort
		bases = append(bases, base)
	}
	if len(bases) == 0 {
		return
	}
	if g.hooks.PrepareAppend != nil {
		gen := NewRenderGenerator()
		for index := range bases {
			bases[index].appendPayload = g.hooks.PrepareAppend(bases[index].source, gen)
		}
	}

	states := make([]shardState, len(bases))
	for index := range states {
		states[index].adaptiveScale = 1.0
		states[index].nextAdaptiveAt = g.startedAt.Add(adaptiveCheckInterval)
	}
	interval := PacingInterval(g.total)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
		}
		if g.quota.spent() {
			pool.waitIdle(g.ctx)
			return
		}
		now := time.Now()
		produced := 0.0
		for index := range bases {
			if g.ctx.Err() != nil {
				return
			}
			base := &bases[index]
			if base.pinned && id != 0 {
				continue
			}
			state := &states[index]
			fill := 0.0
			if capacity := cap(base.lanes.queue); capacity > 0 {
				fill = float64(len(base.lanes.queue)) / float64(capacity)
			}
			if !now.Before(state.nextAdaptiveAt) {
				if g.cfg.AdaptivePacing {
					switch {
					case fill > adaptiveHighWater:
						state.adaptiveScale = max(adaptiveMinScale, state.adaptiveScale-adaptiveStep)
					case fill < adaptiveLowWater && state.adaptiveScale < 1.0:
						state.adaptiveScale = min(1.0, state.adaptiveScale+adaptiveStep)
					}
					g.cfg.Stats.observePaceScale(state.adaptiveScale)
				}
				state.nextAdaptiveAt = now.Add(adaptiveCheckInterval)
			}
			batch := base.pacer.take(now, base.eps*g.factorAt(now, 1.0), state.adaptiveScale)
			if batch <= 0 {
				continue
			}
			produced += float64(g.emit(pool, base, state, batch, now, index, stop))
			if g.ctx.Err() != nil {
				return
			}
		}
		if produced > 0 {
			g.emitted.Add(uint64(produced))
		}
	}
}

func (g *shardGroup) factorAt(now time.Time, adaptiveScale float64) float64 {
	factor := paceFactor(g.startedAt, now, g.cfg.RampUp, adaptiveScale)
	factor *= scheduleScaleAt(g.cfg.compiledSchedule, now)
	if g.cfg.RateScale != nil {
		if scale := g.cfg.RateScale(); scale >= 0 {
			factor *= scale
		}
	}
	return factor
}

func (g *shardGroup) shardSources(shards int, shardID int) []SourceConfig {
	out := make([]SourceConfig, 0, len(g.bases))
	for _, base := range g.bases {
		rate := base.rate(shards, shardID)
		if rate <= 0 {
			continue
		}
		out = append(out, SetSourceEPS(base.source, rate))
	}
	return out
}

func (g *shardGroup) emit(pool *SenderPool, base *sourceBase, state *shardState, batch int, now time.Time, index int, stop <-chan struct{}) int {
	generated := 0
	seedBase := now.UnixNano() + int64(index)*(int64(batch)+1)
	for generated < batch {
		if g.ctx.Err() != nil {
			break
		}
		if len(base.lanes.queue) >= cap(base.lanes.queue) {
			if g.cfg.AdaptivePacing {
				state.adaptiveScale = max(adaptiveMinScale, state.adaptiveScale-adaptiveStep)
				state.nextAdaptiveAt = now.Add(adaptiveCheckInterval)
			}
			break
		}
		size := g.quota.take(min(batch-generated, maxBatchEvents))
		if size == 0 {
			break
		}
		task, ok := pool.acquireBatch(stop)
		if !ok {
			g.quota.refund(size)
			break
		}
		task.source = &base.source
		task.sourcePort = base.sourcePort
		rendered := 0
		for i := 0; i < size; i++ {
			if g.ctx.Err() != nil {
				break
			}
			if !batchCanGrow(task) {
				break
			}
			seed := seedBase + int64(generated+rendered)
			start := len(task.arena)
			switch {
			case base.appendPayload != nil:
				task.arena = base.appendPayload(task.arena, seed)
			case base.render != nil:
				task.arena = append(task.arena, base.render(seed)...)
			case g.hooks.RenderWithCacheKey != nil:
				task.arena = append(task.arena, g.hooks.RenderWithCacheKey(base.source, base.cacheKey, seed)...)
			default:
				task.arena = append(task.arena, g.hooks.Render(base.source, seed)...)
			}
			task.arena = append(task.arena, 0)
			task.spans = append(task.spans, [2]int{start, len(task.arena) - 1})
			rendered++
		}
		g.quota.refund(size - rendered)
		if rendered == 0 {
			pool.releaseBatch(task)
			break
		}
		generated += rendered
		if err := pool.enqueueTo(base.lanes, task); err != nil {
			payloadBytes := len(task.firstPayload())
			events := task.eventCount()
			pool.releaseBatch(task)
			if isShutdownError(g.ctx, err) || pool.ctx.Err() != nil {
				break
			}
			if errors.Is(err, ErrQueueFull) {
				for i := 0; i < events; i++ {
					callQueueDropped(g.hooks, base.source, payloadBytes)
				}
				if g.cfg.AdaptivePacing {
					state.adaptiveScale = max(adaptiveMinScale, state.adaptiveScale-adaptiveStep)
					state.nextAdaptiveAt = now.Add(adaptiveCheckInterval)
				}
				break
			}
			callError(g.hooks, err, base.source, payloadBytes)
		}
	}
	callGenerated(g.hooks, uint64(generated))
	return generated
}

func batchCanGrow(task *sendBatch) bool {
	return task.eventCount() == 0 || len(task.arena) < maxBatchBytes
}

func callShards(hooks RunnerHooks, count int) {
	if hooks.Shards != nil {
		hooks.Shards(count)
	}
}

func IntervalForRate(rate float64) time.Duration {
	if rate <= 0 {
		rate = 1
	}
	seconds := float64(time.Second) / rate
	if seconds >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	interval := time.Duration(seconds)
	if interval <= 0 {
		return time.Nanosecond
	}
	return interval
}

func PacingInterval(rate float64) time.Duration {
	if rate <= 10 {
		return IntervalForRate(rate)
	}
	return 10 * time.Millisecond
}

func isShutdownError(parent context.Context, err error) bool {
	return parent.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

func paceFactor(runStart time.Time, now time.Time, rampUp time.Duration, adaptiveScale float64) float64 {
	factor := adaptiveScale
	if rampUp > 0 {
		elapsed := now.Sub(runStart)
		if elapsed < rampUp {
			ramp := float64(elapsed) / float64(rampUp)
			if ramp < factor {
				factor = ramp
			}
		}
	}
	if factor < 0 {
		return 0
	}
	return factor
}

func callGenerated(hooks RunnerHooks, n uint64) {
	if n > 0 && hooks.Generated != nil {
		hooks.Generated(n)
	}
}

func callRateChanged(hooks RunnerHooks, rate float64) {
	if hooks.RateChanged != nil {
		hooks.RateChanged(rate)
	}
}

func callSent(hooks RunnerHooks, n uint64) {
	if n > 0 && hooks.Sent != nil {
		hooks.Sent(n)
	}
}

func callError(hooks RunnerHooks, err error, source SourceConfig, payloadBytes int) {
	if hooks.Error != nil {
		hooks.Error(err, source, payloadBytes)
	}
}

func callQueueDropped(hooks RunnerHooks, source SourceConfig, payloadBytes int) {
	if hooks.QueueDropped != nil {
		hooks.QueueDropped(source, payloadBytes)
		return
	}
	callError(hooks, ErrQueueFull, source, payloadBytes)
}

type compiledWindow struct {
	startMin int
	endMin   int
	wrap     bool
	loc      *time.Location
	scale    float64
}

func compileSchedule(schedule *Schedule, plannedTotal float64) []compiledWindow {
	if schedule == nil || len(schedule.Windows) == 0 {
		return nil
	}
	if plannedTotal <= 0 {
		plannedTotal = 1
	}
	out := make([]compiledWindow, 0, len(schedule.Windows))
	for _, window := range schedule.Windows {
		startMin, ok := parseDayMinutes(window.Start)
		if !ok {
			continue
		}
		endMin, ok := parseDayMinutes(window.End)
		if !ok {
			continue
		}
		if window.TargetEPS < 0 {
			continue
		}
		loc := resolveLocation(window.TZ)
		scale := float64(window.TargetEPS) / plannedTotal
		if scale > 1 {
			scale = 1
		}
		if scale < 0 {
			scale = 0
		}
		out = append(out, compiledWindow{
			startMin: startMin,
			endMin:   endMin,
			wrap:     endMin <= startMin,
			loc:      loc,
			scale:    scale,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func scheduleScaleAt(windows []compiledWindow, at time.Time) float64 {
	if len(windows) == 0 {
		return 1.0
	}
	scale := 1.0
	matched := false
	for _, window := range windows {
		local := at.In(window.loc)
		minutes := local.Hour()*60 + local.Minute()
		if !windowActive(window, minutes) {
			continue
		}
		if !matched || window.scale < scale {
			scale = window.scale
			matched = true
		}
	}
	return scale
}

func windowActive(window compiledWindow, minutes int) bool {
	if window.wrap {
		return minutes >= window.startMin || minutes < window.endMin
	}
	return minutes >= window.startMin && minutes < window.endMin
}

func resolveLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.Local
	}
	if loc, ok := parseUTCOffset(tz); ok {
		return loc
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.Local
}

func parseUTCOffset(value string) (*time.Location, bool) {
	s := strings.ToUpper(strings.TrimSpace(value))
	switch {
	case strings.HasPrefix(s, "UTC"):
		s = s[3:]
	case strings.HasPrefix(s, "GMT"):
		s = s[3:]
	default:
		return nil, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return time.UTC, true
	}
	sign := 1
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		sign = -1
		s = s[1:]
	default:
		return nil, false
	}
	hours, mins := 0, 0
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		h, errH := strconv.Atoi(s[:idx])
		m, errM := strconv.Atoi(s[idx+1:])
		if errH != nil || errM != nil {
			return nil, false
		}
		hours, mins = h, m
	} else {
		h, err := strconv.Atoi(s)
		if err != nil {
			return nil, false
		}
		hours = h
	}
	if hours < 0 || hours > 14 || mins < 0 || mins > 59 {
		return nil, false
	}
	offset := sign * (hours*3600 + mins*60)
	if offset == 0 {
		return time.UTC, true
	}
	name := fmt.Sprintf("UTC%+03d:%02d", sign*hours, mins)
	return time.FixedZone(name, offset), true
}

func parseDayMinutes(value string) (int, bool) {
	value = strings.TrimSpace(value)
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 {
		return 0, false
	}
	hours, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || hours < 0 || hours > 23 {
		return 0, false
	}
	minutes, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || minutes < 0 || minutes > 59 {
		return 0, false
	}
	return hours*60 + minutes, true
}
