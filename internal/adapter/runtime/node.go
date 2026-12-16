package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	"epsgen/internal/genapi"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/node/generation"
	"epsgen/internal/uplink"
)

const (
	nodeCallTimeout       = 15 * time.Second
	telemetryStaleAfter   = 3 * time.Second
	hostMetricsStaleAfter = 15 * time.Second
)

var errNodeOffline = errors.New("generator node is not connected")

var errNoEventLimit = errors.New("generator node does not support an event limit, update it")

type NodeMember struct {
	base
	label string

	mu          sync.RWMutex
	peer        *uplink.Peer
	session     string
	telemetry   genapi.Telemetry
	telemetryAt time.Time
	host        hostmetrics.Snapshot
	hostAt      time.Time
	lastWorker  executor.WorkerStatus
	instanceID  string
}

func NewNodeMember(label string) *NodeMember {
	return &NodeMember{base: newBase(), label: label}
}

func (n *NodeMember) Bind(link uplink.Link) func() {
	var worker executor.WorkerStatus
	if err := uplink.Decode(link.Hello.State, &worker); err != nil {
		log.Printf("generator node %s: decode hello state: %v", n.label, err)
	}
	link.Peer.Handle(uplink.TypeTelemetry, func(_ context.Context, payload json.RawMessage) (any, error) {
		var telemetry genapi.Telemetry
		if err := uplink.Decode(payload, &telemetry); err != nil {
			return nil, err
		}
		n.storeTelemetry(link.Peer, telemetry)
		return nil, nil
	})

	now := time.Now()
	n.mu.Lock()
	previous := n.peer
	previousInstance := n.instanceID
	n.peer = link.Peer
	n.session = link.Session
	n.instanceID = link.Hello.InstanceID
	n.lastWorker = worker
	n.telemetry = genapi.Telemetry{Worker: worker}
	n.telemetryAt = now
	n.mu.Unlock()

	n.lease.observeNonce(worker.LeaseNonce, now)
	n.lease.seed(worker.Assignments)
	if previousInstance != "" && previousInstance != link.Hello.InstanceID {
		log.Printf("generator node %s: generator restarted instance=%s previous=%s, dropping cached assignment configs",
			n.label, link.Hello.InstanceID, previousInstance)
		n.configs.Clear()
	}
	if previous != nil && previous != link.Peer {
		previous.Close("replaced by a new connection")
	}
	log.Printf("generator node %s: connected session=%s instance=%s assignments=%d",
		n.label, link.Session, link.Hello.InstanceID, len(worker.Assignments))
	return func() { n.unbind(link.Peer) }
}

func (n *NodeMember) unbind(peer *uplink.Peer) {
	n.mu.Lock()
	if n.peer != peer {
		n.mu.Unlock()
		return
	}
	n.peer = nil
	n.mu.Unlock()
	log.Printf("generator node %s: disconnected: %v", n.label, peer.Err())
}

func (n *NodeMember) Close(reason string) {
	if peer := n.current(); peer != nil {
		peer.Close(reason)
	}
}

func (n *NodeMember) Connected() bool {
	return n.current() != nil
}

func (n *NodeMember) current() *uplink.Peer {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.peer
}

func (n *NodeMember) storeTelemetry(peer *uplink.Peer, telemetry genapi.Telemetry) {
	now := time.Now()
	n.mu.Lock()
	if n.peer != peer {
		n.mu.Unlock()
		return
	}
	previous := n.instanceID
	n.instanceID = telemetry.Worker.InstanceID
	n.telemetry = telemetry
	n.telemetryAt = now
	n.lastWorker = telemetry.Worker
	if !telemetry.Host.Empty() {
		n.host = telemetry.Host
		n.hostAt = now
	}
	n.mu.Unlock()
	n.lease.observeNonce(telemetry.Worker.LeaseNonce, now)
	if previous != "" && previous != telemetry.Worker.InstanceID {
		log.Printf("generator node %s: generator restarted instance=%s previous=%s, dropping cached assignment configs",
			n.label, telemetry.Worker.InstanceID, previous)
		n.configs.Clear()
	}
}

func (n *NodeMember) applyAssignment(status executor.AssignmentStatus) {
	if status.ID == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.telemetry.Worker.Assignments = upsertAssignment(n.telemetry.Worker.Assignments, status)
	n.lastWorker.Assignments = upsertAssignment(n.lastWorker.Assignments, status)
}

func upsertAssignment(assignments []executor.AssignmentStatus, status executor.AssignmentStatus) []executor.AssignmentStatus {
	out := make([]executor.AssignmentStatus, 0, len(assignments)+1)
	replaced := false
	for _, existing := range assignments {
		if existing.ID == status.ID {
			out = append(out, status)
			replaced = true
			continue
		}
		out = append(out, existing)
	}
	if !replaced {
		out = append(out, status)
	}
	return out
}

func (n *NodeMember) call(ctx context.Context, typ string, payload any, out any) error {
	peer := n.current()
	if peer == nil {
		return errNodeOffline
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, nodeCallTimeout)
		defer cancel()
	}
	return generation.RemoteErr(peer.Call(ctx, typ, payload, out))
}

func (n *NodeMember) refreshNonce(ctx context.Context) (executor.WorkerStatus, error) {
	var worker executor.WorkerStatus
	if err := n.call(ctx, uplink.TypeStatus, nil, &worker); err != nil {
		return executor.WorkerStatus{}, err
	}
	n.mu.Lock()
	n.lastWorker = worker
	n.telemetry.Worker = worker
	n.telemetryAt = time.Now()
	n.mu.Unlock()
	n.lease.observeNonce(worker.LeaseNonce, time.Now())
	return worker, nil
}

func (n *NodeMember) Start(ctx context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error) {
	if !n.Connected() {
		return executor.Status{}, errNodeOffline
	}
	worker, _ := n.worker()
	if cfg.MaxEvents > 0 && !worker.Capabilities.Supports(genapi.FeatureEventLimit) {
		return executor.Status{}, errNoEventLimit
	}
	if name, missing := worker.Capabilities.MissingWireInterface(cfg.Sources); missing {
		return executor.Status{}, fmt.Errorf("wire interface %q is not allowed on this generator node", name)
	}
	if !n.lease.hasNonce() {
		if _, err := n.refreshNonce(ctx); err != nil {
			return executor.Status{}, err
		}
	}
	request, err := n.leasedRequest(cfg, opts)
	if err != nil {
		return executor.Status{}, err
	}
	var status executor.AssignmentStatus
	err = n.call(ctx, uplink.TypeStart, request, &status)
	if errors.Is(err, genapi.ErrLeaseStale) {
		if _, refreshErr := n.refreshNonce(ctx); refreshErr == nil {
			request.Lease = n.lease.grant(request.ID, request.Epoch)
			err = n.call(ctx, uplink.TypeStart, request, &status)
		}
	}
	n.startSettled(request.ID, err)
	if err != nil {
		return executor.Status{}, err
	}
	n.configs.Store(status.ID, cfg)
	n.applyAssignment(status)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (n *NodeMember) Stop(ctx context.Context, runtimeID string) (executor.Status, error) {
	var status executor.AssignmentStatus
	err := n.call(ctx, uplink.TypeStop, uplink.StopRequest{ID: runtimeID}, &status)
	n.lease.release(runtimeID)
	if err != nil {
		return executor.Status{}, fmt.Errorf("unknown generator job %q: %w", runtimeID, err)
	}
	cfg, _ := n.config(runtimeID)
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = status.Name
	}
	n.configs.Delete(runtimeID)
	n.applyAssignment(status)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (n *NodeMember) StopAll() {
	n.lease.releaseAll()
	if err := n.call(context.Background(), uplink.TypeStopAll, nil, nil); err != nil {
		log.Printf("generator node %s: stop all: %v", n.label, err)
		return
	}
	if _, err := n.refreshNonce(context.Background()); err != nil {
		log.Printf("generator node %s: refresh status after stop all: %v", n.label, err)
	}
}

func (n *NodeMember) Resize(ctx context.Context, runtimeID string, eps float64, epoch int64) (executor.Status, error) {
	var status executor.AssignmentStatus
	request := generation.ResizeRequest{ID: runtimeID, ResizeRequest: genapi.ResizeRequest{PlannedTotalEPS: eps, Epoch: epoch}}
	if err := n.call(ctx, uplink.TypeResize, request, &status); err != nil {
		return executor.Status{}, err
	}
	n.applyAssignment(status)
	cfg, _ := n.config(runtimeID)
	return statusFromAssignment(cfg, status, time.Now()), nil
}

func (n *NodeMember) RenewLease(ctx context.Context, ttl time.Duration, renew time.Duration) error {
	if !n.Connected() {
		return errNodeOffline
	}
	if !n.lease.hasNonce() {
		if _, err := n.refreshNonce(ctx); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		renewal := n.lease.renewal(ttl, renew)
		var response genapi.LeaseResponse
		err := n.call(ctx, uplink.TypeLease, renewal.request, &response)
		if errors.Is(err, genapi.ErrLeaseStale) && attempt == 0 {
			if _, err := n.refreshNonce(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		n.lease.observeNonce(response.Nonce, time.Now())
		n.lease.settle(renewal, response)
		logLeaseResponse(n.label, response)
		return nil
	}
}

func (n *NodeMember) SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, _ int64) error {
	request := genapi.SendOneRequest{Config: cfg, SourceIndex: sourceIndex}
	return sendOneError(n.call(ctx, uplink.TypeSendOne, request, nil))
}

func (n *NodeMember) SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, _ int64) (int, error) {
	request := genapi.SendBatchRequest{Config: cfg, SourceIndex: sourceIndex, Count: count}
	var response genapi.SendBatchResponse
	if err := n.call(ctx, uplink.TypeSendBatch, request, &response); err != nil {
		return 0, sendOneError(err)
	}
	return response.Sent, nil
}

func (n *NodeMember) WireInterfaces() []string {
	worker, _ := n.worker()
	return append([]string(nil), worker.Capabilities.WireInterfaces...)
}

func (n *NodeMember) worker() (executor.WorkerStatus, time.Time) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.peer != nil && !n.telemetryAt.IsZero() && time.Since(n.telemetryAt) <= telemetryStaleAfter {
		return n.telemetry.Worker, n.telemetryAt
	}
	return n.lastWorker, n.telemetryAt
}

func (n *NodeMember) Statuses() []executor.Status {
	worker, observedAt := n.worker()
	result := make([]executor.Status, 0, len(worker.Assignments))
	for _, assignment := range worker.Assignments {
		cfg, _ := n.config(assignment.ID)
		result = append(result, statusFromAssignment(cfg, assignment, observedAt))
	}
	return result
}

func (n *NodeMember) ByID(runtimeID string) (executor.Status, bool) {
	if strings.TrimSpace(runtimeID) == "" {
		return executor.Status{}, false
	}
	for _, item := range n.Statuses() {
		if item.ID == runtimeID {
			return item, true
		}
	}
	return executor.Status{}, false
}

func (n *NodeMember) GenerationStats() []executor.GenerationStats {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.telemetry.Stats
}

func (n *NodeMember) Available() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.peer != nil && !n.telemetryAt.IsZero() && time.Since(n.telemetryAt) <= telemetryStaleAfter
}

func (n *NodeMember) AvailableFor(int64) bool { return n.Available() }

func (n *NodeMember) ExecutorName(int64) string { return "" }

func (n *NodeMember) Executors() []domainloadjob.ExecutorOption { return nil }

func (n *NodeMember) HostMetrics() (hostmetrics.Snapshot, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.hostAt.IsZero() || time.Since(n.hostAt) > hostMetricsStaleAfter {
		return hostmetrics.Snapshot{}, false
	}
	return n.host, true
}

func (n *NodeMember) StartTelemetry(context.Context) {}

func (n *NodeMember) SupportsLease() bool {
	worker, _ := n.worker()
	return worker.Capabilities.Supports(genapi.FeatureLease)
}

func (n *NodeMember) SupportsResize() bool {
	worker, _ := n.worker()
	return worker.Capabilities.Supports(genapi.FeatureRateUpdate)
}

func (n *NodeMember) LeaseStatus() *executor.LeaseStatus {
	worker, _ := n.worker()
	if worker.Lease == nil {
		return nil
	}
	copied := *worker.Lease
	return &copied
}

func (n *NodeMember) LeaseAnchor() time.Time {
	return n.lease.anchor()
}
