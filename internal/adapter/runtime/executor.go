package runtime

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	"epsgen/internal/genapi"
	"epsgen/internal/hostmetrics"
)

type base struct {
	configs sync.Map
	lease   *leaseBook
}

func newBase() base {
	return base{lease: newLeaseBook()}
}

func (b *base) leasedRequest(cfg executor.Config, opts executor.StartOptions) (executor.StartRequest, error) {
	request, err := startRequest(cfg, opts)
	if err != nil {
		return executor.StartRequest{}, err
	}
	request.Lease = b.lease.grant(request.ID, request.Epoch)
	return request, nil
}

func (b *base) startSettled(id string, err error) {
	if err != nil {
		b.lease.release(id)
		return
	}
	b.lease.confirm(id)
}

func (b *base) config(runtimeID string) (executor.Config, bool) {
	if value, ok := b.configs.Load(runtimeID); ok {
		if cfg, ok := value.(executor.Config); ok {
			return cfg, true
		}
	}
	return executor.Config{}, false
}

func (b *base) Adopt(runtimeID string, cfg executor.Config) {
	if strings.TrimSpace(runtimeID) == "" {
		return
	}
	b.configs.Store(runtimeID, cfg)
}

type Executor struct {
	base
	service *executor.Service
	host    *hostmetrics.Collector
}

func NewExecutor(service *executor.Service) *Executor {
	return &Executor{
		base:    newBase(),
		service: service,
		host:    hostmetrics.NewCollector(),
	}
}

func (e *Executor) HostMetrics() (hostmetrics.Snapshot, bool) {
	snapshot := e.host.Collect()
	return snapshot, !snapshot.Empty()
}

func (e *Executor) Start(ctx context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error) {
	e.lease.observeNonce(e.service.LeaseNonce(), time.Now())
	request, err := e.leasedRequest(cfg, opts)
	if err != nil {
		return executor.Status{}, err
	}
	status, err := e.service.Start(ctx, request)
	e.startSettled(request.ID, err)
	if err != nil {
		return executor.Status{}, err
	}
	e.configs.Store(status.ID, cfg)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (e *Executor) Stop(ctx context.Context, runtimeID string) (executor.Status, error) {
	status, err := e.service.Stop(ctx, runtimeID)
	e.lease.release(runtimeID)
	if err != nil {
		return executor.Status{}, fmt.Errorf("unknown generator job %q: %w", runtimeID, err)
	}
	cfg, _ := e.config(runtimeID)
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = status.Name
	}
	e.configs.Delete(runtimeID)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (e *Executor) StopAll() {
	e.lease.releaseAll()
	e.service.StopAll()
}

func (e *Executor) StartTelemetry(ctx context.Context) {
	e.service.WatchLease(ctx)
}

func (e *Executor) SupportsLease() bool { return true }

func (e *Executor) SupportsResize() bool { return true }

func (e *Executor) LeaseStatus() *executor.LeaseStatus {
	return e.service.Status().Lease
}

func (e *Executor) Resize(_ context.Context, runtimeID string, eps float64, epoch int64) (executor.Status, error) {
	status, err := e.service.Resize(runtimeID, executor.ResizeRequest{PlannedTotalEPS: eps, Epoch: epoch})
	if err != nil {
		return executor.Status{}, err
	}
	cfg, _ := e.config(runtimeID)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (e *Executor) LeaseAnchor() time.Time {
	return e.lease.anchor()
}

func (e *Executor) RenewLease(_ context.Context, ttl time.Duration, renew time.Duration) error {
	if e.lease.needsSeed() {
		e.lease.seed(e.service.Status().Assignments)
	}
	e.lease.observeNonce(e.service.LeaseNonce(), time.Now())
	renewal := e.lease.renewal(ttl, renew)
	response, err := e.service.Renew(renewal.request)
	if err != nil {
		return err
	}
	e.lease.observeNonce(response.Nonce, time.Now())
	e.lease.settle(renewal, response)
	logLeaseResponse("built-in generator", response)
	return nil
}

func (e *Executor) Available() bool { return true }

func (e *Executor) AvailableFor(int64) bool { return true }

func (e *Executor) ExecutorName(int64) string { return "" }

func (e *Executor) Executors() []domainloadjob.ExecutorOption { return nil }

func (e *Executor) SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, _ int64) error {
	return sendOneError(e.service.SendOne(ctx, cfg, sourceIndex))
}

func (e *Executor) SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, _ int64) (int, error) {
	sent, err := e.service.SendBatch(ctx, cfg, sourceIndex, count)
	return sent, sendOneError(err)
}

func sendOneError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, genapi.ErrSourceNotFound) {
		return domainloadjob.ErrSourceNotFound
	}
	var configErr *genapi.ConfigError
	if errors.As(err, &configErr) {
		return domain.Invalid("%s", configErr.Err.Error())
	}
	var sendErr *genapi.SendError
	if errors.As(err, &sendErr) {
		message := "не удалось отправить событие: "
		if sendErr.Stage == genapi.SendStageConnect {
			message = "не удалось подключиться к ресиверу: "
		}
		return domain.New(domain.KindUpstream, "send_failed", message+sendErr.Err.Error())
	}
	return domain.Internal(err)
}

func (e *Executor) Statuses() []executor.Status {
	worker := e.service.Status()
	observedAt := time.Now()
	result := make([]executor.Status, 0, len(worker.Assignments))
	for _, assignment := range worker.Assignments {
		cfg, _ := e.config(assignment.ID)
		result = append(result, statusFromAssignment(cfg, assignment, observedAt))
	}
	return result
}

func (e *Executor) ByID(runtimeID string) (executor.Status, bool) {
	if strings.TrimSpace(runtimeID) == "" {
		return executor.Status{}, false
	}
	for _, item := range e.Statuses() {
		if item.ID == runtimeID {
			return item, true
		}
	}
	return executor.Status{}, false
}

func (e *Executor) GenerationStats() []executor.GenerationStats {
	return e.service.GenerationStats()
}

func startRequest(cfg executor.Config, opts executor.StartOptions) (executor.StartRequest, error) {
	target, _, _, err := executor.TargetFromConfig(cfg)
	if err != nil {
		return executor.StartRequest{}, err
	}
	target.RatePerSec = executor.SourcesRateCeil(cfg.Sources)
	id := strings.TrimSpace(opts.RuntimeID)
	if id == "" {
		id = "gen-" + domainloadjob.RuntimeSuffix(time.Now().UTC())
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = id
	}
	return executor.StartRequest{
		ID:               id,
		RuntimeID:        id,
		Name:             cfg.Name,
		Target:           target,
		Sources:          cfg.Sources,
		TemplateBody:     cfg.TemplateBody,
		SourceTemplates:  cfg.SourceTemplates,
		PlaceholderCache: cfg.PlaceholderCache,
		Workers:          opts.Workers,
		Schedule:         cfg.Schedule,
		PlannedTotalEPS:  executor.PlannedRate(cfg),
		RampUpMS:         opts.RampUp.Milliseconds(),
		AdaptivePacing:   opts.AdaptivePacing,
		Epoch:            opts.Epoch,
		MaxEvents:        cfg.MaxEvents,
	}, nil
}

func statusFromAssignment(cfg executor.Config, assignment executor.AssignmentStatus, observedAt time.Time) executor.Status {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = assignment.Name
	}
	target := assignment.Target
	if strings.TrimSpace(target) == "" {
		target = sourceTarget(cfg)
	}
	sources := len(cfg.Sources)
	if sources == 0 {
		sources = assignment.Sources
	}
	health := assignment.Health
	if health == "" {
		health = "stopped"
		if assignment.Running {
			health = "running"
		}
	}
	return executor.Status{
		ID:            assignment.ID,
		Name:          cfg.Name,
		Config:        cfg,
		Target:        target,
		PlannedRate:   assignment.Rate,
		Duration:      durationLabel(cfg.Duration),
		TemplateName:  templateLabel(cfg),
		Sources:       sources,
		Workers:       assignment.Workers,
		Running:       assignment.Running,
		Generated:     assignment.Generated,
		Sent:          assignment.Sent,
		Dropped:       assignment.Dropped,
		Errors:        assignment.Errors,
		LastError:     assignment.LastError,
		ErrorSamples:  assignment.ErrorSamples,
		ErrorSummary:  assignment.ErrorSummary,
		RuntimeHealth: health,
		StopReason:    assignment.StopReason,
		Epoch:         assignment.Epoch,
		StartedAt:     assignment.StartedAt,
		StoppedAt:     assignment.StoppedAt,
		ObservedAt:    observedAt,
	}
}

func templateLabel(cfg executor.Config) string {
	if len(cfg.Sources) == 0 {
		return ""
	}
	source := cfg.Sources[0]
	return domainloadjob.FirstNonEmpty(executor.SourceTemplateGroup(source), executor.SourceTemplateName(source), cfg.TemplateName)
}

func sourceTarget(cfg executor.Config) string {
	if len(cfg.Sources) == 0 {
		return ""
	}
	source := cfg.Sources[0]
	host := strings.TrimSpace(source.Receiver.Host)
	port := source.Receiver.Port
	if host == "" || port <= 0 {
		return ""
	}
	return host + ":" + strconv.Itoa(port)
}

func durationLabel(value string) string {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	switch trimmed {
	case "", "0", "0s", "forever", "infinite", "never", "none":
		return "forever"
	}
	if parsed, err := time.ParseDuration(trimmed); err == nil && parsed == 0 {
		return "forever"
	}
	return value
}
