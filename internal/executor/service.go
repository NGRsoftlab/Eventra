package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"runtime/pprof"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/executor/payloadcache"
	"epsgen/internal/genapi"
	"epsgen/internal/render"
	"epsgen/internal/safego"
)

const stoppedAssignmentTTL = 10 * time.Minute

const stopDrainTimeout = 10 * time.Second

const StopDrainTimeout = stopDrainTimeout

type Service struct {
	mu           sync.Mutex
	id           string
	instanceID   string
	startedAt    time.Time
	capabilities WorkerCapabilities
	assignments  map[string]*Assignment
	batches      *batchPool
	lease        leaseState
	nonces       nonceState
	now          func() time.Time
}

type Assignment struct {
	mu          sync.Mutex
	id          string
	name        string
	request     StartRequest
	currentRate atomic.Uint64
	rateScale   atomic.Uint64
	generated   atomic.Uint64
	sent        atomic.Uint64
	shards      atomic.Int64
	dropped     atomic.Uint64
	errors      errorTracker
	stats       *Stats
	startedAt   time.Time
	stoppedAt   time.Time
	stopReason  string
	cancel      context.CancelFunc
	done        chan struct{}
	batches     *batchPool
}

func New(id string) *Service {
	return NewWithCapabilities(id, DefaultCapabilities())
}

func NewWithCapabilities(id string, capabilities WorkerCapabilities) *Service {
	id = strings.TrimSpace(id)
	if id == "" {
		id = fmt.Sprintf("worker-%d", time.Now().UnixNano())
	}
	capabilities = normalizeCapabilities(capabilities)
	return &Service{
		id:           id,
		instanceID:   newInstanceID(),
		startedAt:    time.Now().UTC(),
		capabilities: capabilities,
		assignments:  map[string]*Assignment{},
		batches:      newBatchPool(maxInFlightBatches),
		now:          time.Now,
	}
}

func (s *Service) ID() string {
	return s.id
}

func (s *Service) InstanceID() string {
	return s.instanceID
}

func newInstanceID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "instance-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func DefaultCapabilities() WorkerCapabilities {
	return WorkerCapabilities{
		Protocols:  []string{"syslog", "raw", "beats", "netflow", "jdbc", "http", "kafka", "snmptrap"},
		Transports: []string{"tcp", "tls", "udp", "jdbc", "http", "https", "kafka"},
		Features:   []string{genapi.FeatureLease, genapi.FeatureRateUpdate, genapi.FeatureEventLimit},
	}
}

func normalizeCapabilities(capabilities WorkerCapabilities) WorkerCapabilities {
	capabilities.Protocols = normalizeList(capabilities.Protocols)
	if len(capabilities.Protocols) == 0 {
		capabilities.Protocols = []string{"syslog", "raw", "beats", "netflow", "jdbc", "http", "kafka", "snmptrap"}
	}
	capabilities.Transports = normalizeList(capabilities.Transports)
	if len(capabilities.Transports) == 0 {
		capabilities.Transports = []string{"tcp", "tls", "udp", "jdbc", "http", "https", "kafka"}
	}
	capabilities.Features = normalizeList(append(capabilities.Features, genapi.FeatureLease, genapi.FeatureRateUpdate, genapi.FeatureEventLimit))
	capabilities.WireInterfaces = normalizeInterfaces(capabilities.WireInterfaces)
	if len(capabilities.WireInterfaces) > 0 {
		capabilities.Protocols = normalizeList(append(capabilities.Protocols, "wire", "wireload"))
		capabilities.Transports = normalizeList(append(capabilities.Transports, "wire"))
	}
	return capabilities
}

func normalizeInterfaces(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" && !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	if len(result) == 0 {
		return nil
	}
	sort.Strings(result)
	return result
}

func (s *Service) SendOne(ctx context.Context, cfg Config, sourceIndex int) error {
	_, err := s.SendBatch(ctx, cfg, sourceIndex, 1)
	return err
}

func (s *Service) SendBatch(ctx context.Context, cfg Config, sourceIndex int, count int) (int, error) {
	if sourceIndex >= 0 && sourceIndex < len(cfg.Sources) {
		if name, missing := s.capabilities.MissingWireInterface(cfg.Sources[sourceIndex : sourceIndex+1]); missing {
			return 0, &genapi.ConfigError{Err: fmt.Errorf("wire interface %q is not allowed on this generator", name)}
		}
	}
	return SendBatch(ctx, cfg, sourceIndex, count)
}

func (s *Service) checkWireInterfaces(base config.TargetConfig, sources []SourceConfig) error {
	for index, source := range sources {
		if !isWireProtocol(source.Type) && !isWireLoadProtocol(source.Type) {
			continue
		}
		effective, err := EffectiveTarget(base, source)
		if err != nil {
			return fmt.Errorf("sources[%d]: %w", index, err)
		}
		name := effective.Wire.Interface
		if isWireLoadProtocol(source.Type) {
			name = effective.WireLoad.Interface
		}
		if !slices.Contains(s.capabilities.WireInterfaces, name) {
			return fmt.Errorf("sources[%d].%s: interface %q is not allowed on this generator", index, strings.ToLower(strings.TrimSpace(source.Type)), name)
		}
	}
	return nil
}

func normalizeList(values []string) []string {
	result := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		value = strings.TrimSpace(strings.ToLower(value))
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func (s *Service) Start(parent context.Context, req StartRequest) (AssignmentStatus, error) {
	if err := validLease(req.Lease); err != nil {
		return AssignmentStatus{}, err
	}
	if strings.TrimSpace(req.ID) == "" {
		req.ID = fmt.Sprintf("assignment-%d", time.Now().UnixNano())
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = req.ID
	}
	if strings.TrimSpace(req.RuntimeID) == "" {
		req.RuntimeID = req.ID
	}
	target, err := normalizeTarget(req)
	if err != nil {
		return AssignmentStatus{}, err
	}
	req.Target = target
	if err := ValidateSources(target, req.Sources); err != nil {
		return AssignmentStatus{}, err
	}
	if err := s.checkWireInterfaces(target, req.Sources); err != nil {
		return AssignmentStatus{}, err
	}
	if err := ValidateTemplateInput(startEngineInput(req)); err != nil {
		return AssignmentStatus{}, err
	}
	now := s.now()
	s.mu.Lock()
	if err := s.checkNonceLocked(*req.Lease, now); err != nil {
		s.mu.Unlock()
		return AssignmentStatus{}, err
	}
	s.applyLeaseLocked(*req.Lease, now)
	if !s.lease.liveAt(now) {
		s.mu.Unlock()
		return AssignmentStatus{}, fmt.Errorf("lease of session %s has expired: %w", req.Lease.Session, ErrLeaseRequired)
	}
	s.pruneStoppedAssignmentsLocked(time.Now().UTC())
	if existing, ok := s.assignments[req.ID]; ok {
		if existing.stoppedAtSnapshot().IsZero() {
			s.mu.Unlock()
			return existing.Status(), nil
		}
	}
	ctx, cancel := context.WithCancel(parent)
	if target.Duration.Duration > 0 {
		ctx, cancel = context.WithTimeout(parent, target.Duration.Duration)
	}
	assignment := &Assignment{
		id:        req.ID,
		name:      req.Name,
		request:   req,
		stats:     NewStats(),
		startedAt: time.Now().UTC(),
		cancel:    cancel,
		done:      make(chan struct{}),
		batches:   s.batches,
	}
	assignment.currentRate.Store(math.Float64bits(plannedRate(req)))
	assignment.rateScale.Store(math.Float64bits(1))
	assignment.shards.Store(int64(initialShards(req.Workers)))
	s.assignments[assignment.id] = assignment
	s.mu.Unlock()
	log.Printf(
		"executor: assignment started id=%s runtime_id=%s name=%q target=%q protocol=%s transport=%s rate=%g shards=%s sources=%d duration=%s max_events=%d",
		assignment.id, req.RuntimeID, req.Name, target.Target, target.Protocol, target.Transport,
		plannedRate(req), shardPlanLabel(req.Workers), len(req.Sources), target.Duration.Duration, req.MaxEvents,
	)
	safego.GoWith("executor assignment "+assignment.id, func() {
		pprof.Do(ctx, pprof.Labels("assignment_id", assignment.id, "assignment_name", assignment.name), func(ctx context.Context) {
			assignment.run(ctx)
		})
	}, func(err error) {
		assignment.recordError(err, SourceConfig{}, 0)
	})
	return assignment.Status(), nil
}

func (s *Service) Stop(ctx context.Context, id string) (AssignmentStatus, error) {
	s.mu.Lock()
	assignment, ok := s.assignments[id]
	s.mu.Unlock()
	if !ok {
		log.Printf("executor: stop requested for unknown assignment id=%s", id)
		return AssignmentStatus{}, fmt.Errorf("unknown assignment %q: %w", id, ErrAssignmentNotFound)
	}
	log.Printf("executor: assignment stop requested id=%s name=%q", assignment.id, assignment.name)
	assignment.markStopReason(genapi.StopReasonRequested)
	assignment.stop(ctx)
	return assignment.Status(), nil
}

func (s *Service) StopAll() {
	s.mu.Lock()
	assignments := make([]*Assignment, 0, len(s.assignments))
	for _, assignment := range s.assignments {
		assignments = append(assignments, assignment)
	}
	s.mu.Unlock()
	if len(assignments) > 0 {
		log.Printf("executor: stopping all assignments count=%d", len(assignments))
	}
	var wg sync.WaitGroup
	for _, assignment := range assignments {
		safego.GoWait(&wg, "executor stop assignment "+assignment.id, func() {
			assignment.markStopReason(genapi.StopReasonRequested)
			assignment.stop(context.Background())
		})
	}
	wg.Wait()
}

func (a *Assignment) stop(ctx context.Context) {
	a.cancel()
	drain, cancelDrain := context.WithTimeout(ctx, stopDrainTimeout)
	defer cancelDrain()
	select {
	case <-a.done:
	case <-drain.Done():
		log.Printf("executor: assignment stop left draining in background id=%s name=%q: %v",
			a.id, a.name, drain.Err())
	}
}

func (s *Service) Status() WorkerStatus {
	s.mu.Lock()
	s.pruneStoppedAssignmentsLocked(time.Now().UTC())
	assignments := make([]*Assignment, 0, len(s.assignments))
	for _, assignment := range s.assignments {
		assignments = append(assignments, assignment)
	}
	lease := s.leaseStatusLocked(s.now())
	nonce := s.nonces.issue(s.now())
	s.mu.Unlock()
	status := WorkerStatus{
		ID:           s.id,
		InstanceID:   s.instanceID,
		StartedAt:    s.startedAt,
		Capabilities: s.capabilities,
		Lease:        lease,
		LeaseNonce:   nonce,
		Assignments:  make([]AssignmentStatus, 0, len(assignments)),
	}
	for _, assignment := range assignments {
		status.Assignments = append(status.Assignments, assignment.Status())
	}
	sort.Slice(status.Assignments, func(i, j int) bool {
		return status.Assignments[i].StartedAt.After(status.Assignments[j].StartedAt)
	})
	return status
}

func (s *Service) GenerationStats() []GenerationStats {
	s.mu.Lock()
	assignments := make([]*Assignment, 0, len(s.assignments))
	for _, assignment := range s.assignments {
		assignments = append(assignments, assignment)
	}
	s.mu.Unlock()

	out := make([]GenerationStats, 0, len(assignments))
	for _, assignment := range assignments {
		out = append(out, GenerationStats{
			ID:        assignment.id,
			RuntimeID: assignment.request.RuntimeID,
			Name:      assignment.name,
			Target:    assignment.request.Target.Target,
			Protocol:  assignment.request.Target.Protocol,
			Transport: assignment.request.Target.Transport,
			Running:   assignment.stoppedAtSnapshot().IsZero(),
			Stats:     assignment.stats.Snapshot(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Service) pruneStoppedAssignmentsLocked(now time.Time) {
	for id, assignment := range s.assignments {
		stoppedAt := assignment.stoppedAtSnapshot()
		if stoppedAt.IsZero() {
			continue
		}
		if now.Sub(stoppedAt) >= assignment.retention() {
			delete(s.assignments, id)
		}
	}
}

func (a *Assignment) stoppedAtSnapshot() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stoppedAt
}

func (a *Assignment) Status() AssignmentStatus {
	rate := math.Float64frombits(a.currentRate.Load())
	generated := a.generated.Load()
	sent := a.sent.Load()
	dropped := a.dropped.Load()
	a.mu.Lock()
	status := AssignmentStatus{
		ID:         a.id,
		RuntimeID:  a.request.RuntimeID,
		Name:       a.name,
		Running:    a.stoppedAt.IsZero(),
		Target:     a.request.Target.Target,
		Protocol:   a.request.Target.Protocol,
		Transport:  a.request.Target.Transport,
		Workers:    a.workerCount(),
		Rate:       rate,
		Sources:    len(a.request.Sources),
		Generated:  generated,
		Sent:       sent,
		Dropped:    dropped,
		Epoch:      a.request.Epoch,
		StopReason: a.stopReason,
		StartedAt:  a.startedAt,
		StoppedAt:  a.stoppedAt,
	}
	a.mu.Unlock()

	status.Errors = a.errors.Total()
	status.LastError = a.errors.LastError()
	status.ErrorSamples = a.errors.SnapshotSamples()
	status.ErrorSummary = a.errors.SnapshotSummary()
	return status
}

func (a *Assignment) run(ctx context.Context) {
	defer a.cancel()
	defer func() {
		a.mu.Lock()
		if a.stoppedAt.IsZero() {
			a.stoppedAt = time.Now().UTC()
		}
		if a.stopReason == "" {
			a.stopReason = genapi.StopReasonCompleted
		}
		a.mu.Unlock()
		status := a.Status()
		log.Printf(
			"executor: assignment finished id=%s runtime_id=%s name=%q generated=%d sent=%d dropped=%d errors=%d duration=%s last_error=%q",
			status.ID, status.RuntimeID, status.Name, status.Generated, status.Sent, status.Dropped, status.Errors,
			status.StoppedAt.Sub(status.StartedAt).Truncate(time.Millisecond), status.LastError,
		)
		close(a.done)
	}()

	renderer := payloadcache.New(a.request.PlaceholderCache)
	cacheEnabled := config.PlaceholderCacheEnabled(a.request.PlaceholderCache)
	if isWireLoadProtocol(a.request.Target.Protocol) {
		if err := a.runWireLoad(ctx); err != nil {
			a.recordError(err, wireLoadSource(a.request.Sources), 0)
		}
		return
	}
	engineInput := startEngineInput(a.request)
	templates := CompileTemplates(engineInput, startEngineOptions)
	renderCompiled := func(source SourceConfig, seed int64) string {
		return RenderCompiledPayload(a.request.Target, engineInput, templates, startEngineOptions, source, seed)
	}
	cacheKey := func(source SourceConfig) string {
		return RenderCacheKey(engineInput, startEngineOptions, source)
	}
	err := Run(ctx, RunnerConfig{
		Target:          a.request.Target,
		Sources:         a.request.Sources,
		Workers:         a.request.Workers,
		SendTimeout:     1 * time.Second,
		RampUp:          time.Duration(a.request.RampUpMS) * time.Millisecond,
		AdaptivePacing:  a.request.AdaptivePacing,
		Schedule:        a.request.Schedule,
		PlannedTotalEPS: a.request.PlannedTotalEPS,
		MaxEvents:       a.request.MaxEvents,
		RateScale:       a.scale,
		Stats:           a.stats,
		batches:         a.batches,
	}, RunnerHooks{
		PrepareAppend: func(source SourceConfig, gen *render.Generator) func(dst []byte, seed int64) []byte {
			plan := BuildRenderPlan(a.request.Target, engineInput, templates, startEngineOptions, source)
			appendCompiled := func(dst []byte, seed int64) []byte {
				return plan.Append(dst, gen, seed)
			}
			if !cacheEnabled {
				return appendCompiled
			}
			key := cacheKey(source)
			return func(dst []byte, seed int64) []byte {
				return renderer.Append(key, seed, dst, appendCompiled)
			}
		},
		PrepareSource: func(source SourceConfig) func(seed int64) string {
			plan := BuildRenderPlan(a.request.Target, engineInput, templates, startEngineOptions, source)
			if !cacheEnabled {
				return plan.Render
			}
			key := cacheKey(source)
			return func(seed int64) string {
				return renderer.Render(key, seed, plan.Render)
			}
		},
		RenderWithCacheKey: func(source SourceConfig, sourceCacheKey string, seed int64) string {
			if !cacheEnabled {
				return renderCompiled(source, seed)
			}
			return renderer.Render(sourceCacheKey, seed, func(seed int64) string {
				return renderCompiled(source, seed)
			})
		},
		RenderCacheKey: cacheKey,
		RateChanged: func(rate float64) {
			a.currentRate.Store(math.Float64bits(rate * a.scale()))
		},
		Generated: func(n uint64) {
			a.generated.Add(n)
		},
		Sent: func(n uint64) {
			a.sent.Add(n)
		},
		QueueDropped: func(SourceConfig, int) {
			a.dropped.Add(1)
		},
		Shards: func(count int) {
			a.shards.Store(int64(count))
		},
		Error: a.recordError,
	})
	if err != nil {
		a.recordError(err, SourceConfig{}, 0)
	}
}

func (a *Assignment) scale() float64 {
	return math.Float64frombits(a.rateScale.Load())
}

func (s *Service) Resize(id string, req ResizeRequest) (AssignmentStatus, error) {
	s.mu.Lock()
	assignment, ok := s.assignments[id]
	s.mu.Unlock()
	if !ok || !assignment.active() {
		return AssignmentStatus{}, fmt.Errorf("assignment %q is not running: %w", id, ErrAssignmentNotFound)
	}
	if req.Epoch != 0 && req.Epoch != assignment.request.Epoch {
		return AssignmentStatus{}, fmt.Errorf("assignment %q runs epoch %d, not %d: %w",
			id, assignment.request.Epoch, req.Epoch, ErrEpochMismatch)
	}
	if req.PlannedTotalEPS <= 0 || math.IsInf(req.PlannedTotalEPS, 0) || math.IsNaN(req.PlannedTotalEPS) {
		return AssignmentStatus{}, &genapi.ConfigError{Err: fmt.Errorf("planned_total_eps must be positive")}
	}
	planned := plannedRate(assignment.request)
	assignment.rateScale.Store(math.Float64bits(req.PlannedTotalEPS / planned))
	assignment.currentRate.Store(math.Float64bits(req.PlannedTotalEPS))
	log.Printf("executor: assignment resized id=%s name=%q rate=%g planned=%g", assignment.id, assignment.name,
		req.PlannedTotalEPS, planned)
	return assignment.Status(), nil
}

func initialShards(workers int) int {
	if workers > 0 {
		return workers
	}
	return 1
}

func shardPlanLabel(workers int) string {
	if workers > 0 {
		return strconv.Itoa(workers) + " fixed"
	}
	return "auto"
}

func (a *Assignment) workerCount() int {
	if count := int(a.shards.Load()); count > 0 {
		return count
	}
	return initialShards(a.request.Workers)
}

func (a *Assignment) recordError(err error, source SourceConfig, payloadBytes int) {
	outcome := a.errors.Record(err, source, payloadBytes)
	if !outcome.ShouldLog {
		return
	}
	log.Printf(
		"executor assignment error name=%q id=%s total_errors=%d error_count=%d source_ip=%q source_type=%q payload_bytes=%d error=%q",
		a.name, a.id, outcome.Total, outcome.Count,
		source.Sender.SourceIP, SourceKind(source), payloadBytes, outcome.Message,
	)
}

func normalizeTarget(req StartRequest) (config.TargetConfig, error) {
	target := req.Target
	target.Name = firstNonEmpty(target.Name, req.Name, req.ID)
	target.Protocol = strings.TrimSpace(strings.ToLower(firstNonEmpty(target.Protocol, "syslog")))
	target.Transport = strings.TrimSpace(strings.ToLower(target.Transport))
	if target.Transport == "" {
		target.Transport = DefaultTransport(target.Protocol)
	}
	if strings.TrimSpace(target.Target) == "" {
		return config.TargetConfig{}, fmt.Errorf("target is required")
	}
	if target.RatePerSec <= 0 {
		target.RatePerSec = SourcesRateCeil(req.Sources)
	}
	if target.RatePerSec <= 0 {
		target.RatePerSec = 1
	}
	NormalizeNetFlow(&target.NetFlow)
	if strings.EqualFold(target.Protocol, "http") {
		httpCfg, err := NormalizeHTTP(target.HTTP, target.Transport)
		if err != nil {
			return config.TargetConfig{}, err
		}
		target.HTTP = httpCfg
		target.Transport = httpCfg.Scheme
	}
	if strings.EqualFold(target.Protocol, "kafka") {
		if err := NormalizeKafka(&target.Kafka); err != nil {
			return config.TargetConfig{}, err
		}
		target.Transport = "kafka"
	}
	if strings.EqualFold(target.Protocol, "syslog") {
		if err := NormalizeSyslog(&target.Syslog, target.Transport); err != nil {
			return config.TargetConfig{}, err
		}
	}
	if strings.EqualFold(target.Protocol, "snmptrap") {
		if err := NormalizeSNMP(&target.SNMP); err != nil {
			return config.TargetConfig{}, err
		}
		target.Transport = "udp"
	}
	return target, nil
}

func plannedRate(req StartRequest) float64 {
	if rate := SourcesRate(req.Sources); rate > 0 {
		return rate
	}
	if req.Target.RatePerSec > 0 {
		return float64(req.Target.RatePerSec)
	}
	return 1
}

type compiledStartTemplates = CompiledTemplates

var startEngineOptions = EngineOptions{
	UseTargetProtocolFallback: true,
}

func startEngineInput(req StartRequest) EngineInput {
	return EngineInput{
		TargetProtocol:  req.Target.Protocol,
		TemplateBody:    req.TemplateBody,
		SourceTemplates: req.SourceTemplates,
		Sources:         req.Sources,
	}
}

func renderPayload(req StartRequest, source SourceConfig, seed int64) string {
	return RenderPayload(req.Target, startEngineInput(req), startEngineOptions, source, seed)
}

func renderCompiledPayload(req StartRequest, templates compiledStartTemplates, source SourceConfig, seed int64) string {
	return RenderCompiledPayload(req.Target, startEngineInput(req), templates, startEngineOptions, source, seed)
}

func compileStartTemplates(req StartRequest) compiledStartTemplates {
	return CompileTemplates(startEngineInput(req), startEngineOptions)
}
