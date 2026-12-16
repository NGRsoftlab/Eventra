package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/executor"
	"epsgen/internal/hostmetrics"
)

type fakeMember struct {
	mu          sync.Mutex
	name        string
	available   bool
	assignments map[string]executor.Status
	failStart   error
	failSend    error
	started     []executor.StartOptions
	stopped     []string
	sentTo      int
	adopted     map[string]executor.Config
	stats       []executor.GenerationStats
	telemetry   int
	host        hostmetrics.Snapshot
	delay       time.Duration
	renewals    []time.Duration
	failRenew   error
	anchor      time.Time
}

func newFakeMember(name string) *fakeMember {
	return &fakeMember{
		name:        name,
		available:   true,
		assignments: map[string]executor.Status{},
		adopted:     map[string]executor.Config{},
	}
}

func (f *fakeMember) Start(_ context.Context, cfg executor.Config, opts executor.StartOptions) (executor.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failStart != nil {
		return executor.Status{}, f.failStart
	}
	f.started = append(f.started, opts)
	id := opts.RuntimeID
	if id == "" {
		id = f.name + "-run"
	}
	status := executor.Status{ID: id, Name: cfg.Name, Running: true}
	f.assignments[id] = status
	return status, nil
}

func (f *fakeMember) Stop(_ context.Context, runtimeID string) (executor.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, ok := f.assignments[runtimeID]
	if !ok {
		return executor.Status{}, errors.New("unknown assignment")
	}
	f.stopped = append(f.stopped, runtimeID)
	delete(f.assignments, runtimeID)
	status.Running = false
	return status, nil
}

func (f *fakeMember) StopAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.assignments = map[string]executor.Status{}
}

func (f *fakeMember) Statuses() []executor.Status {
	f.wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]executor.Status, 0, len(f.assignments))
	for _, status := range f.assignments {
		out = append(out, status)
	}
	return out
}

func (f *fakeMember) ByID(runtimeID string) (executor.Status, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, ok := f.assignments[runtimeID]
	return status, ok
}

func (f *fakeMember) SendOne(context.Context, executor.Config, int, int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSend != nil {
		return f.failSend
	}
	f.sentTo++
	return nil
}

func (f *fakeMember) SendBatch(context.Context, executor.Config, int, int, int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSend != nil {
		return 0, f.failSend
	}
	f.sentTo++
	return 1, nil
}

func (f *fakeMember) Adopt(runtimeID string, cfg executor.Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adopted[runtimeID] = cfg
}

func (f *fakeMember) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.available
}

func (f *fakeMember) setAvailable(value bool) {
	f.mu.Lock()
	f.available = value
	f.mu.Unlock()
}

func (f *fakeMember) GenerationStats() []executor.GenerationStats {
	f.wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

func (f *fakeMember) wait() {
	f.mu.Lock()
	delay := f.delay
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
}

func (f *fakeMember) HostMetrics() (hostmetrics.Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.host, !f.host.Empty()
}

func (f *fakeMember) LeaseAnchor() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.anchor
}

func (f *fakeMember) RenewLease(_ context.Context, ttl time.Duration, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewals = append(f.renewals, ttl)
	return f.failRenew
}

func (f *fakeMember) SupportsLease() bool { return true }

func (f *fakeMember) SupportsResize() bool { return true }

func (f *fakeMember) LeaseStatus() *executor.LeaseStatus { return nil }

func (f *fakeMember) Resize(_ context.Context, runtimeID string, eps float64, _ int64) (executor.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, ok := f.assignments[runtimeID]
	if !ok {
		return executor.Status{}, executor.ErrAssignmentNotFound
	}
	status.PlannedRate = eps
	f.assignments[runtimeID] = status
	return status, nil
}

func (f *fakeMember) renewedWith() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Duration(nil), f.renewals...)
}

func (f *fakeMember) StartTelemetry(context.Context) {
	f.mu.Lock()
	f.telemetry++
	f.mu.Unlock()
}

func (f *fakeMember) telemetryStarts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.telemetry
}

type registry struct {
	mu      sync.Mutex
	members map[int64]*fakeMember
}

func newRegistry() *registry {
	return &registry{members: map[int64]*fakeMember{}}
}

func (r *registry) factory(target Target) Member {
	member := newFakeMember(target.Name)
	r.mu.Lock()
	r.members[target.HostID] = member
	r.mu.Unlock()
	return member
}

func (r *registry) get(hostID int64) *fakeMember {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.members[hostID]
}

func testPool(t *testing.T, targets ...Target) (*Pool, *fakeMember, *registry) {
	t.Helper()
	builtin := newFakeMember("local")
	created := newRegistry()
	pool := NewPool(builtin, func(context.Context) ([]Target, error) {
		return targets, nil
	})
	pool.factory = created.factory
	pool.Sync(context.Background())
	return pool, builtin, created
}

func TestPoolRoutesStartToTheChosenExecutor(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)

	status, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 2})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if status.ExecutorHostID != 2 || status.ExecutorHostName != "gen-2" {
		t.Fatalf("status = %+v", status)
	}
	if len(members.get(2).started) != 1 {
		t.Fatalf("gen-2 got %d starts", len(members.get(2).started))
	}
	if len(members.get(1).started) != 0 || len(builtin.started) != 0 {
		t.Fatal("the job must go only to the executor it names")
	}
}

func TestPoolRoutesHostZeroToTheBuiltInGenerator(t *testing.T) {
	pool, builtin, _ := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})

	status, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if status.ExecutorHostID != 0 || status.ExecutorHostName != "" {
		t.Fatalf("status = %+v", status)
	}
	if len(builtin.started) != 1 {
		t.Fatal("a job without an executor must go to the built-in generator")
	}
}

func TestPoolRefusesExecutorsItDoesNotHave(t *testing.T) {
	pool, _, _ := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})

	_, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 99})
	if !errors.Is(err, ErrExecutorUnregistered) {
		t.Fatalf("unknown executor = %v, want ErrExecutorUnregistered", err)
	}
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("kind = %v, want unavailable", domain.KindOf(err))
	}
}

func TestPoolStillTriesAnExecutorThatHasNotReportedYet(t *testing.T) {
	pool, _, members := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})

	members.get(1).setAvailable(false)

	status, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 1})
	if err != nil {
		t.Fatalf("start on a quiet executor = %v, it must be attempted", err)
	}
	if status.ExecutorHostID != 1 {
		t.Fatalf("status = %+v", status)
	}
}

func TestPoolReportsTheRealReasonAnExecutorRefused(t *testing.T) {
	pool, _, members := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})
	members.get(1).failStart = errors.New("connection refused")

	_, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 1})
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("kind = %v, want unavailable", domain.KindOf(err))
	}
	if !strings.Contains(err.Error(), "connection refused") || !strings.Contains(err.Error(), "gen-1") {
		t.Fatalf("error must name the executor and the cause, got %q", err)
	}
}

func TestPoolKeepsDomainErrorsFromTheExecutorIntact(t *testing.T) {
	pool, _, members := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})
	members.get(1).failSend = domain.Invalid("источник настроен неверно")

	err := pool.SendOne(context.Background(), executor.Config{Name: "job"}, 0, 1)
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("kind = %v, a bad config must stay a 400 rather than become an outage", domain.KindOf(err))
	}
}

func TestPoolStatusesAreMergedAndStamped(t *testing.T) {
	pool, _, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	if _, err := pool.Start(context.Background(), executor.Config{Name: "a"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 1}); err != nil {
		t.Fatalf("start a: %v", err)
	}
	if _, err := pool.Start(context.Background(), executor.Config{Name: "b"},
		executor.StartOptions{RuntimeID: "run-b", ExecutorHostID: 2}); err != nil {
		t.Fatalf("start b: %v", err)
	}

	byID := map[string]executor.Status{}
	for _, status := range pool.Statuses() {
		byID[status.ID] = status
	}
	if len(byID) != 2 {
		t.Fatalf("statuses = %+v", byID)
	}
	if byID["run-a"].ExecutorHostName != "gen-1" || byID["run-b"].ExecutorHostName != "gen-2" {
		t.Fatalf("statuses lost their executor: %+v", byID)
	}

	found, ok := pool.ByID("run-b")
	if !ok || found.ExecutorHostID != 2 {
		t.Fatalf("ByID = %+v ok=%t", found, ok)
	}
	if _, ok := pool.ByID("nope"); ok {
		t.Fatal("an unknown runtime id must not resolve")
	}
	_ = members
}

func TestPoolStopFindsTheOwnerEvenWhenItForgot(t *testing.T) {
	pool, _, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	if _, err := pool.Start(context.Background(), executor.Config{Name: "a"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 2}); err != nil {
		t.Fatalf("start: %v", err)
	}

	pool.mu.Lock()
	pool.owners = map[string]int64{}
	pool.mu.Unlock()

	status, err := pool.Stop(context.Background(), "run-a")
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if status.ExecutorHostID != 2 {
		t.Fatalf("stopped on %d, want 2", status.ExecutorHostID)
	}
	if len(members.get(2).stopped) != 1 {
		t.Fatal("the owning executor must have been asked to stop")
	}

	if _, err := pool.Stop(context.Background(), "ghost"); err == nil {
		t.Fatal("stopping an unknown assignment must fail")
	}
}

func TestPoolAvailabilityIsPerExecutor(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
	)
	if !pool.AvailableFor(1) || !pool.AvailableFor(0) {
		t.Fatal("both the executor and the built-in generator should be available")
	}
	members.get(1).setAvailable(false)
	if pool.AvailableFor(1) {
		t.Fatal("a down executor is not available")
	}
	if !pool.Available() {
		t.Fatal("the pool is still available while the built-in generator answers")
	}
	if pool.AvailableFor(99) {
		t.Fatal("an unregistered executor is never available")
	}

	builtin.setAvailable(false)
	if pool.Available() {
		t.Fatal("nothing answers, the pool must report itself unavailable")
	}
}

func TestPoolSyncTracksRegistrationsAndKeepsLiveClients(t *testing.T) {
	builtin := newFakeMember("local")
	created := newRegistry()
	targets := []Target{{HostID: 1, Name: "gen-1", Installed: true}}

	pool := NewPool(builtin,
		func(context.Context) ([]Target, error) { return targets, nil })
	pool.factory = created.factory

	pool.Sync(context.Background())
	first := created.get(1)
	if first == nil {
		t.Fatal("an installed executor must get a client")
	}

	pool.Sync(context.Background())
	if created.get(1) != first {
		t.Fatal("an unchanged executor must keep its client, otherwise telemetry restarts on every sync")
	}

	targets = append(targets, Target{HostID: 2, Name: "gen-2"})
	pool.Sync(context.Background())
	if _, ok := pool.member(2); ok {
		t.Fatal("an executor that is not installed yet must not get a client")
	}
	if pool.ExecutorName(2) != "gen-2" {
		t.Fatalf("name of a registered but uninstalled executor = %q", pool.ExecutorName(2))
	}

	targets[1].Installed = true
	pool.Sync(context.Background())
	if _, ok := pool.member(2); !ok {
		t.Fatal("once installed the executor joins the pool")
	}

	targets = targets[:1]
	pool.Sync(context.Background())
	if _, ok := pool.member(2); ok {
		t.Fatal("a removed executor must leave the pool")
	}
	if pool.ExecutorName(2) != "" {
		t.Fatal("a removed executor must not keep its name")
	}
}

func TestPoolStartsTelemetryForEveryMember(t *testing.T) {
	builtin := newFakeMember("local")
	created := newRegistry()
	pool := NewPool(builtin,
		func(context.Context) ([]Target, error) {
			return []Target{{HostID: 1, Name: "gen-1", Installed: true}}, nil
		})
	pool.factory = created.factory

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool.StartTelemetry(ctx)

	deadline := time.After(2 * time.Second)
	for {
		if member := created.get(1); builtin.telemetryStarts() > 0 && member != nil && member.telemetryStarts() > 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatal("telemetry was not started for every pool member")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestPoolSendOneAndAdoptFollowTheExecutor(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
	)
	if err := pool.SendOne(context.Background(), executor.Config{Name: "job"}, 0, 1); err != nil {
		t.Fatalf("send one: %v", err)
	}
	if members.get(1).sentTo != 1 || builtin.sentTo != 0 {
		t.Fatal("send-one must go to the named executor")
	}
	if err := pool.SendOne(context.Background(), executor.Config{Name: "job"}, 0, 0); err != nil {
		t.Fatalf("send one to builtin: %v", err)
	}
	if builtin.sentTo != 1 {
		t.Fatal("send-one without an executor must use the built-in generator")
	}

	if _, err := pool.Start(context.Background(), executor.Config{Name: "a"},
		executor.StartOptions{RuntimeID: "run-a", ExecutorHostID: 1}); err != nil {
		t.Fatalf("start: %v", err)
	}
	pool.mu.Lock()
	pool.owners = map[string]int64{}
	pool.mu.Unlock()

	pool.Adopt("run-a", executor.Config{Name: "a"})
	if _, ok := members.get(1).adopted["run-a"]; !ok {
		t.Fatal("adopt must reach the executor that actually runs the assignment")
	}
}

func TestPoolStopAllReachesEveryExecutor(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	for _, opts := range []executor.StartOptions{
		{RuntimeID: "run-a", ExecutorHostID: 1},
		{RuntimeID: "run-b", ExecutorHostID: 2},
		{RuntimeID: "run-c"},
	} {
		if _, err := pool.Start(context.Background(), executor.Config{Name: "job"}, opts); err != nil {
			t.Fatalf("start %s: %v", opts.RuntimeID, err)
		}
	}

	pool.StopAll()
	if len(pool.Statuses()) != 0 {
		t.Fatalf("statuses after stop-all = %+v", pool.Statuses())
	}
	if len(members.get(1).Statuses()) != 0 || len(members.get(2).Statuses()) != 0 || len(builtin.Statuses()) != 0 {
		t.Fatal("stop-all must reach every member")
	}
}

func TestPoolReclassifiesUnlabelledFailuresAsUnavailable(t *testing.T) {
	pool, _, members := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})
	members.get(1).failSend = domain.Internal(errors.New("dial tcp 10.0.0.1:8081: connect: connection refused"))

	err := pool.SendOne(context.Background(), executor.Config{Name: "job"}, 0, 1)
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("kind = %v, an unreachable executor is not our internal error", domain.KindOf(err))
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("the cause must survive: %q", err)
	}
	if !strings.Contains(err.Error(), "gen-1") {
		t.Fatalf("the executor must be named: %q", err)
	}
	if code := err.(*domain.Error).Code; code != "executor_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

func TestPoolNamesTheBuiltInGeneratorWhenItFails(t *testing.T) {
	pool, builtin, _ := testPool(t)
	builtin.failStart = domain.Internal(errors.New("no route to host"))

	_, err := pool.Start(context.Background(), executor.Config{Name: "job"},
		executor.StartOptions{RuntimeID: "run-a"})
	if domain.KindOf(err) != domain.KindUnavailable {
		t.Fatalf("kind = %v", domain.KindOf(err))
	}
	if !strings.Contains(err.Error(), "встроенный генератор") {
		t.Fatalf("error must say which generator refused: %q", err)
	}
}

func TestPoolStatusesQueryMembersInParallel(t *testing.T) {
	const memberDelay = 200 * time.Millisecond
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
		Target{HostID: 3, Name: "gen-3", Installed: true},
	)
	builtin.delay = memberDelay
	for _, hostID := range []int64{1, 2, 3} {
		members.get(hostID).delay = memberDelay
	}

	started := time.Now()
	pool.Statuses()
	elapsed := time.Since(started)

	if elapsed >= 4*memberDelay {
		t.Fatalf("Statuses() took %s for 4 members of %s each, want a parallel fan-out", elapsed, memberDelay)
	}
}

func TestPoolStatusesKeepsMemberOrder(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	builtin.assignments["local-run"] = executor.Status{ID: "local-run", Running: true}
	members.get(1).assignments["gen-1-run"] = executor.Status{ID: "gen-1-run", Running: true}
	members.get(2).assignments["gen-2-run"] = executor.Status{ID: "gen-2-run", Running: true}

	statuses := pool.Statuses()
	if len(statuses) != 3 {
		t.Fatalf("Statuses() returned %d statuses, want 3", len(statuses))
	}
	want := []string{"local-run", "gen-1-run", "gen-2-run"}
	for index, id := range want {
		if statuses[index].ID != id {
			t.Fatalf("statuses[%d].ID = %q, want %q", index, statuses[index].ID, id)
		}
	}
}

func TestPoolGenerationStatsQueriesMembersInParallel(t *testing.T) {
	const memberDelay = 200 * time.Millisecond
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	builtin.delay = memberDelay
	members.get(1).delay = memberDelay
	members.get(2).delay = memberDelay

	started := time.Now()
	pool.GenerationStats()
	elapsed := time.Since(started)

	if elapsed >= 3*memberDelay {
		t.Fatalf("GenerationStats() took %s for 3 members of %s each, want a parallel fan-out", elapsed, memberDelay)
	}
}

func TestPoolKeepsTheBuiltInGeneratorAsAnOrdinaryMember(t *testing.T) {
	pool, builtin, created := testPool(t,
		Target{HostID: 0, Name: "impostor", Installed: true},
		Target{HostID: 1, Name: "gen-1", Installed: true},
	)
	pool.Sync(context.Background())

	member, ok := pool.member(0)
	if !ok || member.runtime != builtin {
		t.Fatal("the built-in generator must stay member 0 whatever the registry says")
	}
	if created.get(0) != nil {
		t.Fatal("the registry must not replace the built-in generator with a client")
	}
	if pool.ExecutorName(0) != "" {
		t.Fatalf("built-in generator name = %q", pool.ExecutorName(0))
	}
	for _, option := range pool.Executors() {
		if option.ID == 0 {
			t.Fatalf("executors list must hold only registered hosts, got %+v", option)
		}
	}

	hosts := []int64{}
	for _, item := range pool.candidates() {
		hosts = append(hosts, item.hostID)
	}
	if len(hosts) != 2 || hosts[0] != 0 || hosts[1] != 1 {
		t.Fatalf("candidates = %v, want the built-in generator and gen-1", hosts)
	}
}

func TestPoolRenewsLeasesOnEveryMember(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
		Target{HostID: 2, Name: "gen-2", Installed: true},
	)
	members.get(1).failRenew = errors.New("connection refused")
	pool.SetLeasePolicy(LeasePolicy{TTL: 45 * time.Second, Renew: 3 * time.Second})

	pool.RenewLeases(context.Background())

	deadline := time.After(2 * time.Second)
	for {
		done := true
		for _, member := range []*fakeMember{builtin, members.get(1), members.get(2)} {
			if renewals := member.renewedWith(); len(renewals) != 1 || renewals[0] != 45*time.Second {
				done = false
			}
		}
		if done {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("renewals builtin=%v gen-1=%v gen-2=%v, want one 45s renewal each even when a node fails",
				builtin.renewedWith(), members.get(1).renewedWith(), members.get(2).renewedWith())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestPoolNodesListEveryMemberWithItsHealth(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 3, Name: "gen-3", Installed: true},
		Target{HostID: 4, Name: "gen-4"},
	)
	members.get(3).setAvailable(false)
	builtin.setAvailable(true)

	nodes := pool.Nodes()
	if len(nodes) != 2 {
		t.Fatalf("nodes = %+v, want the built-in node and the installed executor", nodes)
	}
	if nodes[0].HostID != 0 || !nodes[0].Healthy {
		t.Fatalf("first node = %+v, want the healthy built-in node", nodes[0])
	}
	if nodes[1].HostID != 3 || nodes[1].Name != "gen-3" || nodes[1].Healthy {
		t.Fatalf("second node = %+v, want gen-3 marked unhealthy", nodes[1])
	}
}

func TestPoolStopsAMovedSliceWhereItRuns(t *testing.T) {
	pool, builtin, members := testPool(t,
		Target{HostID: 1, Name: "gen-1", Installed: true},
	)
	builtin.assignments["job-s0"] = executor.Status{ID: "job-s0", Running: false}
	members.get(1).assignments["job-s0"] = executor.Status{ID: "job-s0", Running: true}
	pool.Statuses()

	status, err := pool.Stop(context.Background(), "job-s0")
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if status.ExecutorHostID != 1 {
		t.Fatalf("stopped on %d, a moved slice must be stopped where it runs, not where it stopped earlier", status.ExecutorHostID)
	}

	members.get(1).assignments["job-s1"] = executor.Status{ID: "job-s1", Running: true}
	if _, err := pool.StopOn(context.Background(), 0, "job-s1"); err == nil {
		t.Fatal("StopOn must not look for the assignment on other nodes")
	}
	if _, err := pool.StopOn(context.Background(), 1, "job-s1"); err != nil {
		t.Fatalf("StopOn: %v", err)
	}
	if _, err := pool.StopOn(context.Background(), 9, "job-s1"); !errors.Is(err, ErrExecutorUnregistered) {
		t.Fatalf("StopOn on an unknown node = %v, want ErrExecutorUnregistered", err)
	}
}

func TestPoolFencesANodeFromTheLastNonceItHandedOut(t *testing.T) {
	pool, _, members := testPool(t, Target{HostID: 1, Name: "gen-1", Installed: true})
	pool.SetLeasePolicy(LeasePolicy{TTL: 30 * time.Second, Renew: 5 * time.Second})
	window := 10*time.Second + 30*time.Second + executor.StopDrainTimeout

	if got := pool.FencedAt(1); !got.Equal(pool.startedAt.Add(window)) {
		t.Fatalf("FencedAt = %s, a node never heard from by this console is fenced from the console start", got)
	}
	heard := pool.startedAt.Add(time.Minute)
	members.get(1).anchor = heard
	if got := pool.FencedAt(1); !got.Equal(heard.Add(window)) {
		t.Fatalf("FencedAt = %s, want the last nonce plus two renew intervals, the ttl and the drain", got)
	}

	pool.SetSource(func(context.Context) ([]Target, error) { return nil, nil })
	pool.Sync(context.Background())
	if got := pool.FencedAt(1); !got.Equal(heard.Add(window)) {
		t.Fatalf("FencedAt = %s, a node that left the pool keeps its fence", got)
	}
}
