package loadjob

import (
	"testing"
	"time"

	"epsgen/internal/executor"
)

var reconcileNow = time.Unix(1_800_000_000, 0).UTC()

func runningSlices(hosts ...int64) []Slice {
	slices := make([]Slice, 0, len(hosts))
	for slot, host := range hosts {
		slices = append(slices, Slice{Slot: slot, RuntimeID: SliceRuntimeID("b", slot), HostID: host, Rate: 10, Epoch: 1, State: SliceRunning})
	}
	return slices
}

func liveNodes(ids ...int64) []NodeView {
	nodes := make([]NodeView, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, NodeView{HostID: id, Healthy: true, Fenceable: true, HealthySince: reconcileNow.Add(-time.Hour)})
	}
	return nodes
}

func allAlive(slices []Slice) (map[int]Observation, map[int]bool) {
	observed, seen := map[int]Observation{}, map[int]bool{}
	for _, slice := range slices {
		observed[slice.Slot] = Observation{Found: true, Running: true}
		seen[slice.Slot] = true
	}
	return observed, seen
}

func spreadInput(slices []Slice, nodes []NodeView) ReconcileInput {
	observed, seen := allAlive(slices)
	return ReconcileInput{
		Policy:   Policy{Spread: true},
		Slices:   slices,
		Observed: observed,
		Seen:     seen,
		Nodes:    nodes,
		Now:      reconcileNow,
	}
}

func TestReconcileLeavesAHealthyLayoutAlone(t *testing.T) {
	decision := Reconcile(spreadInput(runningSlices(0, 1, 2), liveNodes(0, 1, 2)))
	if decision.Finish != "" || len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want nothing to do", decision)
	}
}

func TestReconcileTellsConsoleLossFromANodeRestart(t *testing.T) {
	in := spreadInput(runningSlices(0), liveNodes(0))
	in.Observed[0] = Observation{Found: true, StopReason: executor.StopReasonLeaseExpired}

	in.Seen[0] = false
	if decision := Reconcile(in); decision.Finish != EventConsoleLoss {
		t.Fatalf("decision = %+v, a slice never seen alive by this console died while it was away", decision)
	}

	in.Seen[0] = true
	decision := Reconcile(in)
	if decision.Finish != "" || len(decision.Steps) != 1 || decision.Steps[0].Kind != StepRestart {
		t.Fatalf("decision = %+v, a slice that died while the console watched is restarted", decision)
	}
}

func TestReconcileFinishesACompletedOrOverdueJob(t *testing.T) {
	in := spreadInput(runningSlices(0), liveNodes(0))
	in.Observed[0] = Observation{Found: true, StopReason: executor.StopReasonCompleted}
	if decision := Reconcile(in); decision.Finish != EventCompleted {
		t.Fatalf("decision = %+v, want completed", decision)
	}

	in.Observed[0] = Observation{}
	in.Deadline = reconcileNow.Add(-time.Second)
	if decision := Reconcile(in); decision.Finish != EventCompleted {
		t.Fatalf("decision = %+v, a lost slice past the job deadline is not restarted", decision)
	}
}

func TestReconcileReleasesOnlyAfterTheGraceAndOnlyFenceableNodes(t *testing.T) {
	nodes := liveNodes(0, 1)
	nodes[1] = NodeView{HostID: 1, Fenceable: true, UnhealthySince: reconcileNow.Add(-ReleaseGrace + time.Second), FencedAt: reconcileNow.Add(time.Minute)}
	in := spreadInput(runningSlices(0, 1), nodes)
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want a short silence tolerated", decision)
	}

	in.Nodes[1].UnhealthySince = reconcileNow.Add(-ReleaseGrace)
	decision := Reconcile(in)
	if len(decision.Steps) != 1 || decision.Steps[0] != (Step{Kind: StepRelease, Slot: 1, From: 1, Reason: ReasonNodeUnhealthy}) {
		t.Fatalf("decision = %+v, want slot 1 released", decision)
	}

	in.Nodes[1].Fenceable = false
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, a node without leases may still be sending: never move its slice", decision)
	}
}

func TestReconcileNeverMovesAPinnedSlice(t *testing.T) {
	in := spreadInput(runningSlices(3), []NodeView{{HostID: 3, Fenceable: true, UnhealthySince: reconcileNow.Add(-time.Hour)}})
	in.Policy = Policy{HostID: 3}
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want the pinned slice to wait", decision)
	}
}

func TestReconcilePlacesAReleasedSliceAfterTheFenceOnTheLeastLoadedNode(t *testing.T) {
	slices := runningSlices(0, 0, 2, 1)
	slices[3].State = SliceStopping
	silent := NodeView{HostID: 1, Fenceable: true, UnhealthySince: reconcileNow.Add(-time.Minute), FencedAt: reconcileNow.Add(time.Second)}
	in := spreadInput(slices, append(liveNodes(0, 2), silent))
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want the fence respected", decision)
	}

	in.Nodes[2].FencedAt = reconcileNow
	decision := Reconcile(in)
	if len(decision.Steps) != 1 || decision.Steps[0] != (Step{Kind: StepPlace, Slot: 3, From: 1, To: 2}) {
		t.Fatalf("decision = %+v, want slot 3 placed on node 2", decision)
	}
}

func TestReconcileRebalancesOntoANodeThatSettled(t *testing.T) {
	nodes := liveNodes(0, 4)
	in := spreadInput(runningSlices(0, 0), nodes)
	in.Nodes[1].HealthySince = reconcileNow.Add(-RebalanceEvery + time.Second)
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, a node that just came back must settle first", decision)
	}

	in.Nodes[1].HealthySince = reconcileNow.Add(-RebalanceEvery)
	decision := Reconcile(in)
	if len(decision.Steps) != 1 || decision.Steps[0] != (Step{Kind: StepRebalance, Slot: 1, From: 0, To: 4, Reason: ReasonRebalance}) {
		t.Fatalf("decision = %+v, want the highest slot of the busiest node moved", decision)
	}

	in.LastRebalance = reconcileNow.Add(-RebalanceEvery + time.Second)
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want at most one rebalance per interval", decision)
	}
}

func TestReconcileConfirmsAReleaseWhenTheNodeAnswersAgain(t *testing.T) {
	slices := runningSlices(0, 1)
	slices[1].State = SliceStopping
	in := spreadInput(slices, liveNodes(0, 1))
	decision := Reconcile(in)
	if len(decision.Steps) != 1 || decision.Steps[0].Kind != StepRelease || decision.Steps[0].From != 1 {
		t.Fatalf("decision = %+v, a released slice on a node that answers again is stopped there for sure", decision)
	}
}

func resizableNodes(ids ...int64) []NodeView {
	nodes := liveNodes(ids...)
	for index := range nodes {
		nodes[index].Resizable = true
	}
	return nodes
}

func TestReconcileDropsALostSliceAndGivesItsRateToTheRest(t *testing.T) {
	slices := runningSlices(0, 2, 5)
	slices[2].State = SliceStopping
	silent := NodeView{HostID: 5, Fenceable: true, Resizable: true, UnhealthySince: reconcileNow.Add(-time.Minute), FencedAt: reconcileNow}
	in := spreadInput(slices, append(resizableNodes(0, 2), silent))
	in.TotalRate = 30

	decision := Reconcile(in)
	if len(decision.Steps) != 3 || decision.Steps[0].Kind != StepDrop || decision.Steps[0].Slot != 2 {
		t.Fatalf("decision = %+v, want the fenced slice dropped instead of doubling up a node", decision)
	}
	for _, step := range decision.Steps[1:] {
		if step.Kind != StepResize || step.Rate != 15 {
			t.Fatalf("step = %+v, want the slices left raised to 15 EPS in the same pass", step)
		}
	}
}

func TestReconcileEqualizesDownBeforeUp(t *testing.T) {
	slices := runningSlices(0, 1, 2)
	slices[0].Rate, slices[1].Rate, slices[2].Rate = 20, 5, 5
	in := spreadInput(slices, resizableNodes(0, 1, 2))
	in.TotalRate = 30
	decision := Reconcile(in)
	if len(decision.Steps) != 3 || decision.Steps[0].Slot != 0 || decision.Steps[0].Rate != 10 {
		t.Fatalf("decision = %+v, want the oversized slice lowered first", decision)
	}
}

func TestReconcileGrowsOntoASettledNodeByShrinkingFirst(t *testing.T) {
	slices := runningSlices(0, 2)
	slices[0].Rate, slices[1].Rate = 15, 15
	in := spreadInput(slices, resizableNodes(0, 2, 7))
	in.TotalRate = 30

	decision := Reconcile(in)
	if len(decision.Steps) != 3 {
		t.Fatalf("decision = %+v, want two resizes and an added slice", decision)
	}
	for _, step := range decision.Steps[:2] {
		if step.Kind != StepResize || step.Rate != 10 {
			t.Fatalf("step = %+v, want the running slices lowered to 10 first", step)
		}
	}
	if add := decision.Steps[2]; add.Kind != StepAdd || add.To != 7 || add.Slot != 2 || add.Rate != 10 {
		t.Fatalf("add = %+v, want slot 2 on node 7 at 10 EPS", add)
	}

	in.LastRebalance = reconcileNow.Add(-time.Second)
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, want at most one growth per interval", decision)
	}
}

func TestReconcileSkipsTheWaitWhenTheSilentNodeIsAlreadyFenced(t *testing.T) {
	silent := NodeView{HostID: 5, Fenceable: true, Resizable: true, UnhealthySince: reconcileNow.Add(-time.Minute), FencedAt: reconcileNow}
	in := spreadInput(runningSlices(0, 2, 5), append(resizableNodes(0, 2), silent))
	in.TotalRate = 30
	decision := Reconcile(in)
	if len(decision.Steps) != 3 || decision.Steps[0].Kind != StepDrop || decision.Steps[0].Slot != 2 {
		t.Fatalf("decision = %+v, a slice on a node that is surely silent is dropped right away", decision)
	}
	for _, step := range decision.Steps[1:] {
		if step.Kind != StepResize || step.Rate != 15 {
			t.Fatalf("step = %+v, want the slices left raised to 15 EPS", step)
		}
	}
}

func TestReconcileTellsWhyADrainedNodeLostItsSlice(t *testing.T) {
	slices := runningSlices(0, 2)
	slices[1].State = SlicePending
	nodes := resizableNodes(0, 2)
	nodes[1].Draining = true
	in := spreadInput(slices, nodes)
	in.TotalRate = 20
	decision := Reconcile(in)
	if len(decision.Steps) == 0 || decision.Steps[0].Kind != StepDrop || decision.Steps[0].Reason != ReasonNodeDrained {
		t.Fatalf("decision = %+v, want the slice dropped because its node was drained", decision)
	}
}

func countedInput(slices []Slice, nodes []NodeView) ReconcileInput {
	in := spreadInput(slices, nodes)
	in.Counted = true
	return in
}

func TestReconcileWaitsForEverySliceToSpendItsEvents(t *testing.T) {
	in := countedInput(runningSlices(0, 1), liveNodes(0, 1))
	in.Observed[0] = Observation{Found: true, StopReason: executor.StopReasonCompleted}
	decision := Reconcile(in)
	if decision.Finish != "" || len(decision.Steps) != 1 || decision.Steps[0].Kind != StepComplete || decision.Steps[0].Slot != 0 {
		t.Fatalf("decision = %+v, want slice 0 marked done while slice 1 still sends", decision)
	}

	in.Slices[0].State = SliceDone
	if decision := Reconcile(in); decision.Finish != "" || len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, a done slice is neither restarted nor finishes the job alone", decision)
	}

	in.Observed[1] = Observation{Found: true, StopReason: executor.StopReasonCompleted}
	if decision := Reconcile(in); decision.Finish != EventCompleted {
		t.Fatalf("decision = %+v, want the job completed once every slice spent its events", decision)
	}
}

func TestReconcileKeepsTheLayoutOfACountedJob(t *testing.T) {
	nodes := resizableNodes(0, 1, 2)
	in := countedInput(runningSlices(0, 1), nodes)
	in.TotalRate = 20
	in.LastRebalance = reconcileNow.Add(-time.Hour)
	if decision := Reconcile(in); len(decision.Steps) != 0 {
		t.Fatalf("decision = %+v, a counted job does not grow onto a new node", decision)
	}

	nodes = resizableNodes(0, 1)
	nodes[1] = NodeView{HostID: 1, Fenceable: true, Resizable: true, UnhealthySince: reconcileNow.Add(-time.Hour), FencedAt: reconcileNow.Add(-time.Minute)}
	in = countedInput(runningSlices(0, 1), nodes)
	in.TotalRate = 20
	if dropped := Reconcile(spreadInput(in.Slices, nodes)); len(dropped.Steps) == 0 || dropped.Steps[0].Kind != StepDrop {
		t.Fatalf("decision = %+v, the duration-limited job drops the lost slice, the counted one must not", dropped)
	}
	decision := Reconcile(in)
	if len(decision.Steps) != 1 || decision.Steps[0].Kind != StepPlace || decision.Steps[0].To != 0 {
		t.Fatalf("decision = %+v, a lost slice of a counted job moves with its events instead of being dropped", decision)
	}
}
