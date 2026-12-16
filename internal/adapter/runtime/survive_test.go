package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/genapi"
)

func leasedGenerator(t *testing.T) (*executor.Service, func() *NodeMember) {
	t.Helper()
	service := newGenerator(t)
	return service, func() *NodeMember { return connectNode(t, service) }
}

func waitForStatus(t *testing.T, client *NodeMember, id string, done func(executor.Status) bool) executor.Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last executor.Status
	for time.Now().Before(deadline) {
		if status, ok := client.ByID(id); ok {
			last = status
			if done(status) {
				return status
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never reached the expected state, last = %+v", id, last)
	return last
}

func TestAssignmentSurvivesBackendRestart(t *testing.T) {
	_, newBackendClient := leasedGenerator(t)

	host, port := udpListener(t)
	cfg := testConfig(host, port, 200)

	before := newBackendClient()
	if _, err := before.Start(context.Background(), cfg, executor.StartOptions{RuntimeID: "run-survive", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _, _ = before.Stop(context.Background(), "run-survive") })
	waitForStatus(t, before, "run-survive", func(status executor.Status) bool { return status.Generated > 0 })

	// The backend process goes away and a fresh one comes up against the same generator.
	after := newBackendClient()
	listed := after.Statuses()
	if len(listed) != 1 || listed[0].ID != "run-survive" {
		t.Fatalf("Statuses() = %+v, want the restarted backend to still see run-survive", listed)
	}
	if !listed[0].Running {
		t.Fatal("assignment stopped when the backend went away, generation must outlive a restart shorter than the lease")
	}
	if len(listed[0].Config.Sources) != 0 {
		t.Fatal("a fresh backend cannot know the config yet, it must come from the database via Adopt")
	}

	if err := after.RenewLease(context.Background(), genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew); err != nil {
		t.Fatalf("RenewLease() error = %v", err)
	}
	if status, ok := after.ByID("run-survive"); !ok || !status.Running {
		t.Fatalf("status = %+v, the new console session must take the lease over and keep the load", status)
	}

	after.Adopt("run-survive", cfg)
	adopted := after.Statuses()
	if len(adopted) != 1 {
		t.Fatalf("Statuses() = %+v, want one entry", adopted)
	}
	if len(adopted[0].Config.Sources) != 1 {
		t.Fatalf("adopted status config = %+v, want the config restored", adopted[0].Config)
	}
	if adopted[0].Target == "" {
		t.Fatal("adopted status has no target, the UI would show a blank row")
	}
}

func TestAssignmentStopsWhenTheConsoleStopsRenewing(t *testing.T) {
	_, newBackendClient := leasedGenerator(t)
	host, port := udpListener(t)

	console := newBackendClient()
	if err := console.RenewLease(context.Background(), 300*time.Millisecond, genapi.DefaultLeaseRenew); err != nil {
		t.Fatalf("RenewLease() error = %v", err)
	}
	if _, err := console.Start(context.Background(), testConfig(host, port, 100), executor.StartOptions{RuntimeID: "run-lost", Workers: 1}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	stopped := waitForStatus(t, console, "run-lost", func(status executor.Status) bool { return !status.Running })
	if stopped.StopReason != genapi.StopReasonLeaseExpired {
		t.Fatalf("stop reason = %q, want %q", stopped.StopReason, genapi.StopReasonLeaseExpired)
	}
}

func TestRenewalStopsWhatTheConsoleLetGo(t *testing.T) {
	_, newBackendClient := leasedGenerator(t)
	host, port := udpListener(t)

	console := newBackendClient()
	if err := console.RenewLease(context.Background(), genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew); err != nil {
		t.Fatalf("RenewLease() error = %v", err)
	}
	for _, id := range []string{"run-kept", "run-dropped"} {
		if _, err := console.Start(context.Background(), testConfig(host, port, 100), executor.StartOptions{RuntimeID: id, Workers: 1}); err != nil {
			t.Fatalf("Start(%s) error = %v", id, err)
		}
	}
	console.lease.release("run-dropped")

	if err := console.RenewLease(context.Background(), genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew); err != nil {
		t.Fatalf("RenewLease() error = %v", err)
	}
	dropped := waitForStatus(t, console, "run-dropped", func(status executor.Status) bool { return !status.Running })
	if dropped.StopReason != genapi.StopReasonLeaseRevoked {
		t.Fatalf("stop reason = %q, want %q", dropped.StopReason, genapi.StopReasonLeaseRevoked)
	}
	if kept, ok := console.ByID("run-kept"); !ok || !kept.Running {
		t.Fatalf("run-kept = %+v, a leased assignment must keep running", kept)
	}
}

func TestTheConsoleRecoversFromAStaleNonce(t *testing.T) {
	_, newBackendClient := leasedGenerator(t)
	host, port := udpListener(t)
	console := newBackendClient()

	console.lease.observeNonce("forgotten", time.Now())
	if _, err := console.Start(context.Background(), testConfig(host, port, 50), executor.StartOptions{RuntimeID: "run-nonce", Workers: 1}); err != nil {
		t.Fatalf("Start() with a stale nonce = %v, the client must fetch a fresh one and retry", err)
	}
	console.lease.observeNonce("forgotten-again", time.Now())
	before := console.LeaseAnchor()
	if err := console.RenewLease(context.Background(), genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew); err != nil {
		t.Fatalf("RenewLease() with a stale nonce = %v", err)
	}
	console.lease.mu.Lock()
	nonce := console.lease.nonce
	console.lease.mu.Unlock()
	if nonce == "forgotten-again" || console.LeaseAnchor().Before(before) {
		t.Fatalf("nonce = %q, every nonce received from the node must replace the stale one and keep the anchor moving", nonce)
	}
}

func TestTheConsoleChangesTheRateOfALiveSlice(t *testing.T) {
	_, newBackendClient := leasedGenerator(t)
	host, port := udpListener(t)
	console := newBackendClient()
	if _, err := console.Start(context.Background(), testConfig(host, port, 100),
		executor.StartOptions{RuntimeID: "run-resize", Workers: 1, Epoch: 3}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if _, err := console.Resize(context.Background(), "run-resize", 40, 2); !errors.Is(err, genapi.ErrEpochMismatch) {
		t.Fatalf("Resize() of another epoch = %v, want ErrEpochMismatch", err)
	}
	status, err := console.Resize(context.Background(), "run-resize", 40, 3)
	if err != nil {
		t.Fatalf("Resize() error = %v", err)
	}
	if status.PlannedRate != 40 || !status.Running {
		t.Fatalf("status = %+v, want the slice still running at 40 EPS", status)
	}
}
