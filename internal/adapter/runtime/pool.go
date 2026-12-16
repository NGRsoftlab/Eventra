package runtime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/executor"
	"epsgen/internal/genapi"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/safego"
	"epsgen/internal/uplink"
)

const DefaultPoolSyncInterval = 30 * time.Second

var ErrExecutorUnknown = domain.New(domain.KindNotFound, "executor_unknown",
	"выбранный executor не зарегистрирован")

var ErrExecutorUnregistered = domain.New(domain.KindUnavailable, "executor_unavailable",
	"выбранный executor не установлен или снят с хоста")

type Member interface {
	Start(ctx context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error)
	Stop(ctx context.Context, runtimeID string) (executor.Status, error)
	StopAll()
	Statuses() []executor.Status
	ByID(runtimeID string) (executor.Status, bool)
	SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error
	SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, executorHostID int64) (int, error)
	Adopt(runtimeID string, cfg executor.Config)
	Available() bool
	GenerationStats() []executor.GenerationStats
	StartTelemetry(ctx context.Context)
	HostMetrics() (hostmetrics.Snapshot, bool)
	RenewLease(ctx context.Context, ttl time.Duration, renew time.Duration) error
	SupportsLease() bool
	LeaseAnchor() time.Time
	Resize(ctx context.Context, runtimeID string, eps float64, epoch int64) (executor.Status, error)
	SupportsResize() bool
	LeaseStatus() *executor.LeaseStatus
}

type Target struct {
	HostID     int64
	Name       string
	Installed  bool
	CertSerial string
}

type TargetSource func(ctx context.Context) ([]Target, error)

type poolMember struct {
	target       Target
	runtime      Member
	cancel       context.CancelFunc
	builtin      bool
	renewing     atomic.Bool
	leaseFailing atomic.Bool
}

type uplinkBinder interface {
	Bind(link uplink.Link) func()
	Close(reason string)
}

type Pool struct {
	source  TargetSource
	factory func(Target) Member

	mu      sync.RWMutex
	baseCtx context.Context
	members map[int64]*poolMember
	names   map[int64]string
	owners  map[string]int64

	lease        LeasePolicy
	leaseChanged chan struct{}
	startedAt    time.Time
	anchors      map[int64]time.Time
}

func NewPool(builtin Member, source TargetSource) *Pool {
	if builtin == nil {
		builtin = NewNodeMember("built-in")
	}
	pool := &Pool{
		source:  source,
		baseCtx: context.Background(),
		members: map[int64]*poolMember{
			domainremotehost.LocalID: {
				target:  Target{HostID: domainremotehost.LocalID, Installed: true},
				runtime: builtin,
				builtin: true,
			},
		},
		names:        map[int64]string{},
		owners:       map[string]int64{},
		lease:        DefaultLeasePolicy(),
		leaseChanged: make(chan struct{}, 1),
		startedAt:    time.Now(),
		anchors:      map[int64]time.Time{},
	}
	pool.factory = func(target Target) Member { return NewNodeMember(target.Name) }
	return pool
}

func (p *Pool) SetSource(source TargetSource) {
	p.mu.Lock()
	p.source = source
	p.mu.Unlock()
}

func (p *Pool) targetSource() TargetSource {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.source
}

func (p *Pool) StartTelemetry(ctx context.Context) {
	p.mu.Lock()
	p.baseCtx = ctx
	members := p.snapshotMembers()
	p.mu.Unlock()

	for _, member := range members {
		p.startMember(ctx, member)
	}
	safego.Go("runtime pool sync", func() { p.syncLoop(ctx) })
	safego.Go("runtime pool lease", func() { p.leaseLoop(ctx) })
}

func (p *Pool) syncLoop(ctx context.Context) {
	p.Sync(ctx)
	ticker := time.NewTicker(DefaultPoolSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.Sync(ctx)
		}
	}
}

func (p *Pool) Sync(ctx context.Context) {
	source := p.targetSource()
	if source == nil {
		return
	}
	targets, err := source(ctx)
	if err != nil {
		return
	}

	wanted := map[int64]Target{}
	names := map[int64]string{}
	for _, target := range targets {
		names[target.HostID] = target.Name
		if target.Installed {
			wanted[target.HostID] = target
		}
	}

	p.mu.Lock()
	p.names = names
	baseCtx := p.baseCtx
	var (
		started []*poolMember
		dropped []*poolMember
	)
	for hostID, member := range p.members {
		if member.builtin {
			delete(names, hostID)
			continue
		}
		if target, keep := wanted[hostID]; keep {
			member.target = target
			continue
		}
		delete(p.members, hostID)
		p.anchors[hostID] = member.runtime.LeaseAnchor()
		dropped = append(dropped, member)
	}
	for hostID, target := range wanted {
		if _, exists := p.members[hostID]; exists {
			continue
		}
		member := &poolMember{target: target, runtime: p.factory(target)}
		p.members[hostID] = member
		started = append(started, member)
	}
	p.mu.Unlock()

	for _, member := range dropped {
		if member.cancel != nil {
			member.cancel()
		}
		if binder, ok := member.runtime.(uplinkBinder); ok {
			binder.Close("executor is no longer installed on this host")
		}
		log.Printf("runtime pool: executor %q left the pool", member.label())
	}
	for _, member := range started {
		p.startMember(baseCtx, member)
		log.Printf("runtime pool: executor %q joined the pool", member.label())
	}
}

func (p *Pool) AttachUplink(ctx context.Context, hostID int64, link uplink.Link) (func(), error) {
	binder, err := p.binder(hostID, link.Serial)
	if err != nil && hostID != domainremotehost.LocalID {
		p.Sync(ctx)
		binder, err = p.binder(hostID, link.Serial)
	}
	if err != nil {
		return nil, err
	}
	return binder.Bind(link), nil
}

func (p *Pool) binder(hostID int64, serial string) (uplinkBinder, error) {
	member, ok := p.member(hostID)
	if !ok {
		return nil, fmt.Errorf("executor host %d is not installed", hostID)
	}
	if expected := member.target.CertSerial; expected != "" && !strings.EqualFold(expected, serial) {
		return nil, fmt.Errorf("executor host %d presented certificate %s, the console issued %s", hostID, serial, expected)
	}
	binder, ok := member.runtime.(uplinkBinder)
	if !ok {
		return nil, fmt.Errorf("executor host %d runs in process and takes no uplink", hostID)
	}
	return binder, nil
}

func (p *Pool) UplinkConnected(hostID int64) bool {
	member, ok := p.member(hostID)
	if !ok {
		return false
	}
	node, ok := member.runtime.(*NodeMember)
	return ok && node.Connected()
}

func (p *Pool) WireInterfaces(hostID int64) ([]string, bool) {
	member, ok := p.member(hostID)
	if !ok {
		return nil, false
	}
	node, ok := member.runtime.(*NodeMember)
	if !ok || !node.Connected() {
		return nil, false
	}
	return node.WireInterfaces(), true
}

func (p *Pool) startMember(ctx context.Context, member *poolMember) {
	if ctx == nil {
		ctx = context.Background()
	}
	memberCtx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	member.cancel = cancel
	p.mu.Unlock()
	member.runtime.StartTelemetry(memberCtx)
}

func (p *Pool) snapshotMembers() []*poolMember {
	out := make([]*poolMember, 0, len(p.members))
	for _, member := range p.members {
		out = append(out, member)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].target.HostID < out[j].target.HostID })
	return out
}

func (p *Pool) allMembers() []*poolMember {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snapshotMembers()
}

func (p *Pool) member(hostID int64) (*poolMember, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	member, ok := p.members[hostID]
	return member, ok
}

func (p *Pool) route(hostID int64) (Member, string, error) {
	member, ok := p.member(hostID)
	if !ok {
		return nil, p.ExecutorName(hostID), ErrExecutorUnregistered
	}
	return member.runtime, member.target.Name, nil
}

func executorFailure(name string, err error) error {
	if err == nil {
		return nil
	}
	cause := err
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		if domainErr.Kind != domain.KindInternal {
			return err
		}
		if domainErr.Err != nil {
			cause = domainErr.Err
		}
	}
	label := "встроенный генератор"
	if name != "" {
		label = fmt.Sprintf("executor %q", name)
	}
	return domain.New(domain.KindUnavailable, "executor_unavailable",
		fmt.Sprintf("%s не принял запрос: %v", label, cause))
}

func (p *Pool) rememberOwner(runtimeID string, hostID int64) {
	if strings.TrimSpace(runtimeID) == "" {
		return
	}
	p.mu.Lock()
	p.owners[runtimeID] = hostID
	p.mu.Unlock()
}

func (p *Pool) forgetOwner(runtimeID string) {
	p.mu.Lock()
	delete(p.owners, runtimeID)
	p.mu.Unlock()
}

func (p *Pool) owner(runtimeID string) (int64, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	hostID, ok := p.owners[runtimeID]
	return hostID, ok
}

func (p *Pool) Start(ctx context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error) {
	runtime, name, err := p.route(opts.ExecutorHostID)
	if err != nil {
		return executor.Status{}, err
	}
	status, err := runtime.Start(ctx, cfg, opts)
	if err != nil {
		return executor.Status{}, executorFailure(name, err)
	}
	p.rememberOwner(status.ID, opts.ExecutorHostID)
	return stamp(status, opts.ExecutorHostID, name), nil
}

func (p *Pool) StopOn(ctx context.Context, executorHostID int64, runtimeID string) (executor.Status, error) {
	runtime, name, err := p.route(executorHostID)
	if err != nil {
		return executor.Status{}, err
	}
	status, err := runtime.Stop(ctx, runtimeID)
	if err != nil {
		return executor.Status{}, err
	}
	if owner, ok := p.owner(runtimeID); ok && owner == executorHostID {
		p.forgetOwner(runtimeID)
	}
	return stamp(status, executorHostID, name), nil
}

func (p *Pool) ResizeOn(ctx context.Context, executorHostID int64, runtimeID string, eps float64,
	epoch int64) (executor.Status, error) {
	runtime, name, err := p.route(executorHostID)
	if err != nil {
		return executor.Status{}, err
	}
	status, err := runtime.Resize(ctx, runtimeID, eps, epoch)
	if err != nil {
		return executor.Status{}, executorFailure(name, err)
	}
	return stamp(status, executorHostID, name), nil
}

func (p *Pool) Stop(ctx context.Context, runtimeID string) (executor.Status, error) {
	if hostID, ok := p.owner(runtimeID); ok {
		runtime, name, err := p.route(hostID)
		if err == nil {
			status, stopErr := runtime.Stop(ctx, runtimeID)
			if stopErr == nil {
				p.forgetOwner(runtimeID)
				return stamp(status, hostID, name), nil
			}
		}
	}
	var lastErr error
	for _, candidate := range p.candidates() {
		status, err := candidate.runtime.Stop(ctx, runtimeID)
		if err == nil {
			p.forgetOwner(runtimeID)
			return stamp(status, candidate.hostID, candidate.name), nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = ErrExecutorUnknown
	}
	return executor.Status{}, lastErr
}

type candidate struct {
	hostID  int64
	name    string
	runtime Member
}

func (p *Pool) candidates() []candidate {
	members := p.allMembers()
	out := make([]candidate, 0, len(members))
	for _, member := range members {
		out = append(out, candidate{hostID: member.target.HostID, name: member.target.Name, runtime: member.runtime})
	}
	return out
}

func (p *Pool) StopAll() {
	var wg sync.WaitGroup
	for _, item := range p.candidates() {
		item := item
		safego.GoWait(&wg, "runtime pool stop all", func() { item.runtime.StopAll() })
	}
	wg.Wait()
	p.mu.Lock()
	p.owners = map[string]int64{}
	p.mu.Unlock()
}

func (p *Pool) Statuses() []executor.Status {
	items := p.candidates()
	collected := make([][]executor.Status, len(items))
	var wg sync.WaitGroup
	for index, item := range items {
		index, item := index, item
		safego.GoWait(&wg, "runtime pool statuses", func() {
			collected[index] = item.runtime.Statuses()
		})
	}
	wg.Wait()

	result := []executor.Status{}
	owners := map[string]int64{}
	running := map[string]bool{}
	for index, item := range items {
		for _, status := range collected[index] {
			if _, seen := owners[status.ID]; !seen || (status.Running && !running[status.ID]) {
				owners[status.ID] = item.hostID
				running[status.ID] = status.Running
			}
			result = append(result, stamp(status, item.hostID, item.name))
		}
	}
	p.mu.Lock()
	for runtimeID, hostID := range owners {
		p.owners[runtimeID] = hostID
	}
	p.mu.Unlock()
	return result
}

func (p *Pool) ByID(runtimeID string) (executor.Status, bool) {
	if strings.TrimSpace(runtimeID) == "" {
		return executor.Status{}, false
	}
	for _, status := range p.Statuses() {
		if status.ID == runtimeID {
			return status, true
		}
	}
	return executor.Status{}, false
}

func (p *Pool) SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error {
	runtime, name, err := p.route(executorHostID)
	if err != nil {
		return err
	}
	return executorFailure(name, runtime.SendOne(ctx, cfg, sourceIndex, executorHostID))
}

func (p *Pool) SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, executorHostID int64) (int, error) {
	runtime, name, err := p.route(executorHostID)
	if err != nil {
		return 0, err
	}
	sent, err := runtime.SendBatch(ctx, cfg, sourceIndex, count, executorHostID)
	return sent, executorFailure(name, err)
}

func (p *Pool) Adopt(runtimeID string, cfg executor.Config) {
	if hostID, ok := p.owner(runtimeID); ok {
		if runtime, _, err := p.route(hostID); err == nil {
			runtime.Adopt(runtimeID, cfg)
			return
		}
	}
	for _, item := range p.candidates() {
		if _, found := item.runtime.ByID(runtimeID); found {
			item.runtime.Adopt(runtimeID, cfg)
			p.rememberOwner(runtimeID, item.hostID)
			return
		}
	}
}

func (p *Pool) HostMetrics(executorHostID int64) (hostmetrics.Snapshot, bool) {
	member, _, err := p.route(executorHostID)
	if err != nil {
		return hostmetrics.Snapshot{}, false
	}
	return member.HostMetrics()
}

func (p *Pool) ExecutorName(executorHostID int64) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.names[executorHostID]
}

func (p *Pool) Executors() []domainloadjob.ExecutorOption {
	p.mu.RLock()
	options := make([]domainloadjob.ExecutorOption, 0, len(p.names))
	for hostID, name := range p.names {
		_, installed := p.members[hostID]
		options = append(options, domainloadjob.ExecutorOption{ID: hostID, Name: name, Available: installed})
	}
	members := p.snapshotMembers()
	p.mu.RUnlock()

	live := map[int64]bool{}
	wire := map[int64][]string{}
	for _, member := range members {
		live[member.target.HostID] = member.runtime.Available()
		if node, ok := member.runtime.(*NodeMember); ok {
			wire[member.target.HostID] = node.WireInterfaces()
		}
	}
	for index := range options {
		if options[index].Available {
			options[index].Available = live[options[index].ID]
		}
		options[index].WireInterfaces = wire[options[index].ID]
	}
	sort.Slice(options, func(i, j int) bool { return options[i].ID < options[j].ID })
	return options
}

func (p *Pool) Nodes() []domainloadjob.NodeHealth {
	members := p.allMembers()
	nodes := make([]domainloadjob.NodeHealth, 0, len(members))
	for _, member := range members {
		nodes = append(nodes, domainloadjob.NodeHealth{
			HostID:    member.target.HostID,
			Name:      member.target.Name,
			Healthy:   member.runtime.Available(),
			Fenceable: member.runtime.SupportsLease(),
			Resizable: member.runtime.SupportsResize(),
			Lease:     member.runtime.LeaseStatus(),
		})
	}
	return nodes
}

func (p *Pool) FencedAt(executorHostID int64) time.Time {
	policy := p.leasePolicy()
	p.mu.RLock()
	anchor := p.startedAt
	if remembered := p.anchors[executorHostID]; remembered.After(anchor) {
		anchor = remembered
	}
	member, ok := p.members[executorHostID]
	p.mu.RUnlock()
	if ok {
		if last := member.runtime.LeaseAnchor(); last.After(anchor) {
			anchor = last
		}
	}
	return anchor.Add(genapi.NonceWindow(policy.Renew) + policy.TTL + executor.StopDrainTimeout)
}

func (p *Pool) Available() bool {
	for _, item := range p.candidates() {
		if item.runtime.Available() {
			return true
		}
	}
	return false
}

func (p *Pool) AvailableFor(executorHostID int64) bool {
	member, ok := p.member(executorHostID)
	if !ok {
		return false
	}
	return member.runtime.Available()
}

func (p *Pool) GenerationStats() []executor.GenerationStats {
	items := p.candidates()
	collected := make([][]executor.GenerationStats, len(items))
	var wg sync.WaitGroup
	for index, item := range items {
		index, item := index, item
		safego.GoWait(&wg, "runtime pool generation stats", func() {
			collected[index] = item.runtime.GenerationStats()
		})
	}
	wg.Wait()

	result := []executor.GenerationStats{}
	for _, stats := range collected {
		result = append(result, stats...)
	}
	return result
}

func stamp(status executor.Status, hostID int64, name string) executor.Status {
	status.ExecutorHostID = hostID
	status.ExecutorHostName = name
	return status
}
