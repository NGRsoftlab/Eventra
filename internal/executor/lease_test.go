package executor

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/genapi"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1_800_000_000, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

func testLease() *Lease {
	return &Lease{Holder: "console", Session: "session-a", Seq: 1, TTLMS: genapi.DefaultLeaseTTL.Milliseconds()}
}

func leaseWith(service *Service, session string, seq uint64, ttl time.Duration) Lease {
	return Lease{Holder: "console", Session: session, Seq: seq, TTLMS: ttl.Milliseconds(), Nonce: service.LeaseNonce()}
}

func leasedService(t *testing.T) (*Service, *fakeClock, string) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := conn.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	clock := newFakeClock()
	service := New("lease-worker")
	service.now = clock.Now
	t.Cleanup(service.StopAll)
	return service, clock, conn.LocalAddr().String()
}

func startLeased(t *testing.T, service *Service, target string, id string, lease Lease, epoch int64) {
	t.Helper()
	if _, err := service.Start(context.Background(), leasedStart(target, id, lease, epoch)); err != nil {
		t.Fatalf("start %s: %v", id, err)
	}
}

func leasedStart(target string, id string, lease Lease, epoch int64) StartRequest {
	port := 0
	if addr, err := net.ResolveUDPAddr("udp", target); err == nil {
		port = addr.Port
	}
	return StartRequest{
		Lease:        &lease,
		Epoch:        epoch,
		ID:           id,
		Name:         id,
		Workers:      1,
		TemplateBody: "host={hostname}",
		Target: config.TargetConfig{
			Protocol:   "syslog",
			Target:     target,
			Transport:  "udp",
			RatePerSec: 50,
		},
		Sources: []SourceConfig{testWorkerSource("syslog", "udp", port, 50)},
	}
}

func waitStopped(t *testing.T, service *Service, id string) AssignmentStatus {
	t.Helper()
	service.mu.Lock()
	assignment := service.assignments[id]
	service.mu.Unlock()
	if assignment == nil {
		t.Fatalf("assignment %s is unknown", id)
	}
	select {
	case <-assignment.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("assignment %s is still running", id)
	}
	return assignment.Status()
}

func assignmentActive(service *Service, id string) bool {
	service.mu.Lock()
	assignment := service.assignments[id]
	service.mu.Unlock()
	return assignment != nil && assignment.active()
}

func TestStartRequiresALease(t *testing.T) {
	service := New("lease-worker")
	_, err := service.Start(context.Background(), StartRequest{
		ID:     "unleased",
		Target: config.TargetConfig{Protocol: "syslog", Target: "127.0.0.1:514", Transport: "udp", RatePerSec: 1},
	})
	if !errors.Is(err, ErrLeaseRequired) {
		t.Fatalf("Start() error = %v, want ErrLeaseRequired", err)
	}
}

func TestLeaseExpiryStopsEveryAssignment(t *testing.T) {
	service, clock, target := leasedService(t)
	lease := leaseWith(service, "session-a", 1, 30*time.Second)
	startLeased(t, service, target, "a1", lease, 0)
	startLeased(t, service, target, "a2", lease, 0)

	service.expireLease(clock.Advance(29 * time.Second))
	if !assignmentActive(service, "a1") || !assignmentActive(service, "a2") {
		t.Fatal("assignments must keep running while the lease is live")
	}

	service.expireLease(clock.Advance(2 * time.Second))
	for _, id := range []string{"a1", "a2"} {
		status := waitStopped(t, service, id)
		if status.StopReason != genapi.StopReasonLeaseExpired {
			t.Fatalf("%s stop reason = %q, want %q", id, status.StopReason, genapi.StopReasonLeaseExpired)
		}
	}
	if lease := service.Status().Lease; lease == nil || !lease.Expired || lease.RemainingMS != 0 {
		t.Fatalf("lease status = %+v, want expired", lease)
	}

	service.mu.Lock()
	retention := service.assignments["a1"].retention()
	service.mu.Unlock()
	if retention != stoppedLeaseExpiredTTL {
		t.Fatalf("retention = %s, want %s so a returning console can read the final counters", retention, stoppedLeaseExpiredTTL)
	}
}

func TestRenewalExtendsTheLease(t *testing.T) {
	service, clock, target := leasedService(t)
	startLeased(t, service, target, "a1", leaseWith(service, "session-a", 1, 30*time.Second), 0)

	clock.Advance(20 * time.Second)
	renewal := LeaseRequest{Lease: leaseWith(service, "session-a", 2, 30*time.Second), Assignments: []LeasedAssignment{{ID: "a1"}}}
	if _, err := service.Renew(renewal); err != nil {
		t.Fatalf("Renew() error = %v", err)
	}

	service.expireLease(clock.Advance(29 * time.Second))
	if !assignmentActive(service, "a1") {
		t.Fatal("the renewal must push the deadline to its own receipt plus ttl")
	}
	service.expireLease(clock.Advance(2 * time.Second))
	if status := waitStopped(t, service, "a1"); status.StopReason != genapi.StopReasonLeaseExpired {
		t.Fatalf("stop reason = %q", status.StopReason)
	}
}

func TestRenewalStopsAssignmentsTheConsoleNoLongerLists(t *testing.T) {
	service, _, target := leasedService(t)
	startLeased(t, service, target, "kept", leaseWith(service, "session-a", 1, 30*time.Second), 0)
	startLeased(t, service, target, "orphan", leaseWith(service, "session-a", 1, 30*time.Second), 0)

	same, err := service.Renew(LeaseRequest{Lease: leaseWith(service, "session-a", 1, 30*time.Second)})
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	if len(same.Stopped) != 0 {
		t.Fatalf("stopped = %v: a renewal taken before the start was granted must not stop it", same.Stopped)
	}

	response, err := service.Renew(LeaseRequest{
		Lease:       leaseWith(service, "session-a", 2, 30*time.Second),
		Assignments: []LeasedAssignment{{ID: "kept"}, {ID: "gone"}},
	})
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	if len(response.Stopped) != 1 || response.Stopped[0] != "orphan" {
		t.Fatalf("stopped = %v, want [orphan]", response.Stopped)
	}
	if len(response.Unknown) != 1 || response.Unknown[0] != "gone" {
		t.Fatalf("unknown = %v, want [gone]", response.Unknown)
	}
	if status := waitStopped(t, service, "orphan"); status.StopReason != genapi.StopReasonLeaseRevoked {
		t.Fatalf("stop reason = %q, want %q", status.StopReason, genapi.StopReasonLeaseRevoked)
	}
	if !assignmentActive(service, "kept") {
		t.Fatal("a listed assignment must keep running")
	}
}

func TestRenewalStopsAssignmentsOfAStaleEpoch(t *testing.T) {
	service, _, target := leasedService(t)
	startLeased(t, service, target, "slice", leaseWith(service, "session-a", 1, 30*time.Second), 2)

	response, err := service.Renew(LeaseRequest{
		Lease:       leaseWith(service, "session-a", 2, 30*time.Second),
		Assignments: []LeasedAssignment{{ID: "slice", Epoch: 3}},
	})
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	if len(response.Stopped) != 1 || response.Stopped[0] != "slice" {
		t.Fatalf("stopped = %v, want the slice of the old epoch", response.Stopped)
	}
	if status := waitStopped(t, service, "slice"); status.Epoch != 2 || status.StopReason != genapi.StopReasonLeaseRevoked {
		t.Fatalf("status = %+v", status)
	}
}

func TestANewConsoleSessionTakesOverWithoutStoppingListedWork(t *testing.T) {
	service, clock, target := leasedService(t)
	startLeased(t, service, target, "a1", leaseWith(service, "session-old", 40, 30*time.Second), 0)
	startLeased(t, service, target, "a2", leaseWith(service, "session-old", 41, 30*time.Second), 0)

	clock.Advance(10 * time.Second)
	response, err := service.Renew(LeaseRequest{
		Lease:       leaseWith(service, "session-new", 1, 30*time.Second),
		Assignments: []LeasedAssignment{{ID: "a1"}},
	})
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	if response.Stale {
		t.Fatal("a new session must take the lease over right away, a console restart shorter than ttl keeps the load")
	}
	if len(response.Stopped) != 1 || response.Stopped[0] != "a2" {
		t.Fatalf("stopped = %v, want only the assignment the new session does not know", response.Stopped)
	}
	if !assignmentActive(service, "a1") {
		t.Fatal("work listed by the new session must survive the takeover")
	}
	if lease := service.Status().Lease; lease == nil || lease.Session != "session-new" {
		t.Fatalf("lease = %+v, want the new session", lease)
	}
}

func TestAnOutOfOrderRenewalDoesNotExtendTheLease(t *testing.T) {
	service, clock, target := leasedService(t)
	startLeased(t, service, target, "a1", leaseWith(service, "session-a", 5, 30*time.Second), 0)

	clock.Advance(20 * time.Second)
	response, err := service.Renew(LeaseRequest{Lease: leaseWith(service, "session-a", 3, 30*time.Second)})
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	if !response.Stale || len(response.Stopped) != 0 {
		t.Fatalf("response = %+v, want a stale renewal that changes nothing", response)
	}

	service.expireLease(clock.Advance(11 * time.Second))
	if status := waitStopped(t, service, "a1"); status.StopReason != genapi.StopReasonLeaseExpired {
		t.Fatalf("stop reason = %q: the delayed renewal must not move the deadline the console counts from", status.StopReason)
	}
}

func TestAFreshLeaseRevivesTheNodeAfterExpiry(t *testing.T) {
	service, clock, target := leasedService(t)
	startLeased(t, service, target, "a1", leaseWith(service, "session-a", 1, 30*time.Second), 0)
	service.expireLease(clock.Advance(31 * time.Second))
	waitStopped(t, service, "a1")

	startLeased(t, service, target, "a2", leaseWith(service, "session-a", 2, 30*time.Second), 0)
	if !assignmentActive(service, "a2") {
		t.Fatal("a start with a fresh lease must run again after the console came back")
	}
	if lease := service.Status().Lease; lease == nil || lease.Expired {
		t.Fatalf("lease = %+v, want it live again", lease)
	}
}

func TestExplicitStopRecordsItsReason(t *testing.T) {
	service, _, target := leasedService(t)
	startLeased(t, service, target, "a1", leaseWith(service, "session-a", 1, 30*time.Second), 0)
	status, err := service.Stop(context.Background(), "a1")
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if status.StopReason != genapi.StopReasonRequested {
		t.Fatalf("stop reason = %q, want %q", status.StopReason, genapi.StopReasonRequested)
	}
}

func TestANonceOutlivesItsWindowAndIsRefused(t *testing.T) {
	service, clock, target := leasedService(t)
	stale := leaseWith(service, "session-a", 1, 30*time.Second)

	clock.Advance(genapi.NonceWindow(genapi.DefaultLeaseRenew) - time.Millisecond)
	startLeased(t, service, target, "in-window", stale, 0)

	clock.Advance(time.Millisecond)
	if _, err := service.Renew(LeaseRequest{Lease: stale}); !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("Renew() error = %v, a renewal that took longer than the window must not extend the lease", err)
	}
	late := stale
	late.Seq = 2
	_, err := service.Start(context.Background(), leasedStart(target, "late", late, 0))
	if !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("Start() error = %v, a start that arrives late must not run on a node the console gave up on", err)
	}
	if service.Status().Lease.RemainingMS != (30*time.Second - time.Millisecond).Milliseconds() {
		t.Fatalf("lease = %+v, the refused renewal must not move the deadline", service.Status().Lease)
	}
}

func TestTheNonceRotatesWithTheRenewInterval(t *testing.T) {
	service, clock, _ := leasedService(t)
	first := service.LeaseNonce()
	clock.Advance(genapi.DefaultLeaseRenew - time.Millisecond)
	if service.LeaseNonce() != first {
		t.Fatal("the nonce must stay the same within one renew interval")
	}
	clock.Advance(time.Millisecond)
	second := service.LeaseNonce()
	if second == first {
		t.Fatal("the nonce must rotate once a renew interval has passed")
	}
	if _, err := service.Renew(LeaseRequest{Lease: Lease{Holder: "console", Session: "s", Seq: 1, TTLMS: 30000, Nonce: first}}); err != nil {
		t.Fatalf("Renew() with the previous nonce = %v, a renewal built just before a rotation must still pass", err)
	}
}
