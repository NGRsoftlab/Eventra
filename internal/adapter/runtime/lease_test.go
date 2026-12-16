package runtime

import (
	"testing"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/genapi"
)

func leasedIDs(renewal leaseRenewal) []string {
	out := make([]string, 0, len(renewal.request.Assignments))
	for _, item := range renewal.request.Assignments {
		out = append(out, item.ID)
	}
	return out
}

func TestLeaseBookKeepsAStartInFlight(t *testing.T) {
	book := newLeaseBook()
	book.seed(nil)

	granted := book.grant("run-a", 0)
	renewal := book.renewal(genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew)
	if renewal.request.Seq <= granted.Seq {
		t.Fatalf("renewal seq = %d, start seq = %d: a renewal taken after the grant must outrank it", renewal.request.Seq, granted.Seq)
	}
	if ids := leasedIDs(renewal); len(ids) != 1 || ids[0] != "run-a" {
		t.Fatalf("leased = %v, want the start that is still in flight", ids)
	}

	book.confirm("run-a")
	book.settle(renewal, genapi.LeaseResponse{Unknown: []string{"run-a"}})
	if ids := book.ids(); len(ids) != 1 {
		t.Fatalf("ids = %v: the node may see the renewal before the start, an unconfirmed entry must stay", ids)
	}

	next := book.renewal(genapi.DefaultLeaseTTL, genapi.DefaultLeaseRenew)
	book.settle(next, genapi.LeaseResponse{Unknown: []string{"run-a"}})
	if ids := book.ids(); len(ids) != 0 {
		t.Fatalf("ids = %v: a confirmed assignment the node no longer runs must be forgotten", ids)
	}
}

func TestLeaseBookSeedsFromWhatTheNodeRuns(t *testing.T) {
	book := newLeaseBook()
	if !book.needsSeed() {
		t.Fatal("a fresh book must learn the node's work before its first renewal")
	}
	book.seed([]executor.AssignmentStatus{
		{ID: "run-live", Running: true, Epoch: 4},
		{ID: "run-done", Running: false},
	})
	renewal := book.renewal(time.Minute, genapi.DefaultLeaseRenew)
	if len(renewal.request.Assignments) != 1 || renewal.request.Assignments[0] != (genapi.LeasedAssignment{ID: "run-live", Epoch: 4}) {
		t.Fatalf("leased = %+v, want only the running assignment with its epoch", renewal.request.Assignments)
	}
	if renewal.request.TTLMS != time.Minute.Milliseconds() || renewal.request.Holder == "" || renewal.request.Session == "" {
		t.Fatalf("lease = %+v", renewal.request.Lease)
	}
	if grant := book.grant("run-next", 0); grant.TTLMS != time.Minute.Milliseconds() {
		t.Fatalf("grant ttl = %d, want the ttl of the last renewal", grant.TTLMS)
	}
}
