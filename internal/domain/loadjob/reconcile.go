package loadjob

import (
	"math"
	"sort"
	"time"

	"epsgen/internal/executor"
)

const (
	SliceRunning  = "running"
	SlicePending  = "pending"
	SliceStopping = "stopping"
	SliceDone     = "done"
)

const (
	EventPlaced      = "placed"
	EventRestarted   = "restarted"
	EventReleased    = "released"
	EventMoved       = "moved"
	EventStartFailed = "start_failed"
	EventResized     = "resized"
	EventDropped     = "dropped"
	EventCompleted   = "completed"
	EventStopped     = "stopped"
	EventConsoleLoss = "stopped_after_console_loss"
)

const (
	StepRestart   = "restart"
	StepRelease   = "release"
	StepPlace     = "place"
	StepRebalance = "rebalance"
	StepResize    = "resize"
	StepAdd       = "add"
	StepDrop      = "drop"
	StepComplete  = "complete"
)

const (
	ReleaseGrace    = 15 * time.Second
	RebalanceEvery  = time.Minute
	QuarantineAfter = 3
	QuarantineFor   = time.Minute
)

const (
	ReasonNodeRestarted = "node_restarted"
	ReasonNodeUnhealthy = "node_unhealthy"
	ReasonQuarantined   = "node_quarantined"
	ReasonRebalance     = "rebalance"
	ReasonEqualize      = "equalize"
	ReasonNodeJoined    = "node_joined"
	ReasonNodeLost      = "node_lost"
	ReasonNodeDrained   = "node_drained"
)

type PlacementEvent struct {
	ID           int64
	JobID        int64
	RuntimeJobID string
	At           time.Time
	Kind         string
	Slot         *int
	FromHostID   *int64
	ToHostID     *int64
	Rate         float64
	Reason       string
}

type Observation struct {
	Found      bool
	Running    bool
	StopReason string
}

type NodeView struct {
	HostID         int64
	Healthy        bool
	Fenceable      bool
	Quarantined    bool
	UnhealthySince time.Time
	HealthySince   time.Time
	FencedAt       time.Time
	Resizable      bool
	Draining       bool
}

type ReconcileInput struct {
	Policy        Policy
	Slices        []Slice
	Observed      map[int]Observation
	Seen          map[int]bool
	Nodes         []NodeView
	Now           time.Time
	Deadline      time.Time
	LastRebalance time.Time
	TotalRate     float64
	Counted       bool
}

type Step struct {
	Kind   string
	Slot   int
	From   int64
	To     int64
	Rate   float64
	Reason string
}

type Decision struct {
	Finish string
	Steps  []Step
}

func Reconcile(in ReconcileInput) Decision {
	nodes := make(map[int64]NodeView, len(in.Nodes))
	for _, node := range in.Nodes {
		nodes[node.HostID] = node
	}
	if finish := finishReason(in, nodes); finish != "" {
		return Decision{Finish: finish}
	}

	load := map[int64]int{}
	for _, slice := range in.Slices {
		if slice.State == SliceRunning {
			load[slice.HostID]++
		}
	}
	decision := Decision{}
	for _, slice := range in.Slices {
		node := nodes[slice.HostID]
		switch slice.State {
		case SliceRunning:
			if in.Counted && completed(in, slice, node) {
				decision.Steps = append(decision.Steps, Step{Kind: StepComplete, Slot: slice.Slot, From: slice.HostID})
				continue
			}
			if step, ok := runningStep(in, slice, node); ok {
				if step.Kind == StepRelease {
					load[slice.HostID]--
					if !node.Healthy && !in.Now.Before(node.FencedAt) {
						if direct, ok := homelessStep(in, nodes, slice, load); ok {
							if direct.Kind == StepPlace {
								load[direct.To]++
							}
							direct.Reason = step.Reason
							step = direct
						}
					}
				}
				decision.Steps = append(decision.Steps, step)
			}
		case SliceStopping:
			if node.Healthy {
				decision.Steps = append(decision.Steps, Step{Kind: StepRelease, Slot: slice.Slot, From: slice.HostID, Reason: ReasonNodeUnhealthy})
				continue
			}
			if in.Now.Before(node.FencedAt) {
				continue
			}
			fallthrough
		case SlicePending:
			if step, ok := homelessStep(in, nodes, slice, load); ok {
				if step.Kind == StepPlace {
					load[step.To]++
				}
				decision.Steps = append(decision.Steps, step)
			}
		}
	}
	if len(decision.Steps) > 0 || !in.Policy.Spread || in.Counted {
		return withEqualizeAfterDrops(in, nodes, decision)
	}
	if steps := equalizeSteps(in, nodes); len(steps) > 0 {
		decision.Steps = steps
		return decision
	}
	if in.Now.Sub(in.LastRebalance) < RebalanceEvery {
		return decision
	}
	if resizable(in, nodes) {
		decision.Steps = growSteps(in, nodes, load)
		return decision
	}
	if step, ok := rebalanceStep(in, nodes, load); ok {
		decision.Steps = append(decision.Steps, step)
	}
	return decision
}

func withEqualizeAfterDrops(in ReconcileInput, nodes map[int64]NodeView, decision Decision) Decision {
	dropped := map[int]bool{}
	for _, step := range decision.Steps {
		if step.Kind != StepDrop {
			return decision
		}
		dropped[step.Slot] = true
	}
	if len(dropped) == 0 {
		return decision
	}
	rest := make([]Slice, 0, len(in.Slices))
	for _, slice := range in.Slices {
		if !dropped[slice.Slot] {
			rest = append(rest, slice)
		}
	}
	remaining := in
	remaining.Slices = rest
	decision.Steps = append(decision.Steps, equalizeSteps(remaining, nodes)...)
	return decision
}

func homelessStep(in ReconcileInput, nodes map[int64]NodeView, slice Slice, load map[int64]int) (Step, bool) {
	candidates := placementCandidates(in.Policy, in.Nodes)
	for _, host := range candidates {
		if load[host] == 0 {
			return Step{Kind: StepPlace, Slot: slice.Slot, From: slice.HostID, To: host}, true
		}
	}
	if in.Policy.Spread && !in.Counted && len(in.Slices) > 1 && resizable(without(in, slice.Slot), nodes) {
		return Step{Kind: StepDrop, Slot: slice.Slot, From: slice.HostID, Reason: leaveReason(nodes[slice.HostID])}, true
	}
	if target, ok := placementTarget(in.Policy, in.Nodes, load); ok {
		return Step{Kind: StepPlace, Slot: slice.Slot, From: slice.HostID, To: target}, true
	}
	return Step{}, false
}

func without(in ReconcileInput, slot int) ReconcileInput {
	rest := make([]Slice, 0, len(in.Slices))
	for _, slice := range in.Slices {
		if slice.Slot != slot {
			rest = append(rest, slice)
		}
	}
	in.Slices = rest
	return in
}

func leaveReason(node NodeView) string {
	switch {
	case node.Draining:
		return ReasonNodeDrained
	case node.Quarantined:
		return ReasonQuarantined
	}
	return ReasonNodeLost
}

func resizable(in ReconcileInput, nodes map[int64]NodeView) bool {
	running := 0
	for _, slice := range in.Slices {
		if slice.State != SliceRunning {
			continue
		}
		node := nodes[slice.HostID]
		if !node.Healthy || !node.Resizable || !in.Observed[slice.Slot].Running {
			return false
		}
		running++
	}
	return running > 0
}

func rateTolerance(total float64) float64 {
	return math.Max(1e-9, total*1e-9)
}

func equalizeSteps(in ReconcileInput, nodes map[int64]NodeView) []Step {
	if in.TotalRate <= 0 || len(in.Slices) == 0 {
		return nil
	}
	for _, slice := range in.Slices {
		if slice.State != SliceRunning {
			return nil
		}
	}
	if !resizable(in, nodes) {
		return nil
	}
	target := in.TotalRate / float64(len(in.Slices))
	tolerance := rateTolerance(in.TotalRate)
	var down, up []Step
	for _, slice := range in.Slices {
		switch {
		case slice.Rate > target+tolerance:
			down = append(down, Step{Kind: StepResize, Slot: slice.Slot, From: slice.HostID, To: slice.HostID, Rate: target, Reason: ReasonEqualize})
		case slice.Rate < target-tolerance:
			up = append(up, Step{Kind: StepResize, Slot: slice.Slot, From: slice.HostID, To: slice.HostID, Rate: target, Reason: ReasonEqualize})
		}
	}
	return append(down, up...)
}

func growSteps(in ReconcileInput, nodes map[int64]NodeView, load map[int64]int) []Step {
	empty := settledEmptyNode(in, nodes, load)
	if empty < 0 || in.TotalRate <= 0 {
		return nil
	}
	target := in.TotalRate / float64(len(in.Slices)+1)
	steps := make([]Step, 0, len(in.Slices)+1)
	next := 0
	for _, slice := range in.Slices {
		steps = append(steps, Step{Kind: StepResize, Slot: slice.Slot, From: slice.HostID, To: slice.HostID, Rate: target, Reason: ReasonNodeJoined})
		if slice.Slot >= next {
			next = slice.Slot + 1
		}
	}
	return append(steps, Step{Kind: StepAdd, Slot: next, To: empty, Rate: target, Reason: ReasonNodeJoined})
}

func settledEmptyNode(in ReconcileInput, nodes map[int64]NodeView, load map[int64]int) int64 {
	for _, host := range placementCandidates(in.Policy, in.Nodes) {
		node := nodes[host]
		settled := !node.HealthySince.IsZero() && in.Now.Sub(node.HealthySince) >= RebalanceEvery
		if load[host] == 0 && settled {
			return host
		}
	}
	return -1
}

func finishReason(in ReconcileInput, nodes map[int64]NodeView) string {
	done := 0
	for _, slice := range in.Slices {
		if slice.State == SliceDone {
			done++
			continue
		}
		if slice.State != SliceRunning || !nodes[slice.HostID].Healthy {
			continue
		}
		observed := in.Observed[slice.Slot]
		if observed.Running {
			continue
		}
		if completed(in, slice, nodes[slice.HostID]) {
			if !in.Counted {
				return EventCompleted
			}
			done++
			continue
		}
		if !in.Seen[slice.Slot] {
			return EventConsoleLoss
		}
		if !in.Deadline.IsZero() && !in.Now.Before(in.Deadline) {
			return EventCompleted
		}
	}
	if in.Counted && len(in.Slices) > 0 && done == len(in.Slices) {
		return EventCompleted
	}
	return ""
}

func completed(in ReconcileInput, slice Slice, node NodeView) bool {
	observed := in.Observed[slice.Slot]
	return node.Healthy && observed.Found && !observed.Running && observed.StopReason == executor.StopReasonCompleted
}

func runningStep(in ReconcileInput, slice Slice, node NodeView) (Step, bool) {
	movable := in.Policy.Spread || slice.HostID != in.Policy.HostID
	if !node.Healthy {
		if movable && node.Fenceable && !node.UnhealthySince.IsZero() && in.Now.Sub(node.UnhealthySince) >= ReleaseGrace {
			return Step{Kind: StepRelease, Slot: slice.Slot, From: slice.HostID, Reason: ReasonNodeUnhealthy}, true
		}
		return Step{}, false
	}
	observed := in.Observed[slice.Slot]
	if node.Draining && movable && len(placementCandidates(in.Policy, in.Nodes)) > 0 {
		return Step{Kind: StepRelease, Slot: slice.Slot, From: slice.HostID, Reason: ReasonNodeDrained}, true
	}
	if observed.Running {
		return Step{}, false
	}
	if node.Quarantined {
		if movable {
			return Step{Kind: StepRelease, Slot: slice.Slot, From: slice.HostID, Reason: ReasonQuarantined}, true
		}
		return Step{}, false
	}
	reason := observed.StopReason
	if !observed.Found || reason == "" {
		reason = ReasonNodeRestarted
	}
	return Step{Kind: StepRestart, Slot: slice.Slot, From: slice.HostID, To: slice.HostID, Reason: reason}, true
}

func placementCandidates(policy Policy, nodes []NodeView) []int64 {
	health := make([]NodeHealth, 0, len(nodes))
	for _, node := range nodes {
		health = append(health, NodeHealth{HostID: node.HostID, Healthy: node.Healthy && !node.Quarantined && !node.Draining})
	}
	targets, err := policy.Targets(health)
	if err != nil {
		return nil
	}
	return targets
}

func placementTarget(policy Policy, nodes []NodeView, load map[int64]int) (int64, bool) {
	candidates := placementCandidates(policy, nodes)
	if len(candidates) == 0 {
		return 0, false
	}
	best := candidates[0]
	for _, host := range candidates[1:] {
		if load[host] < load[best] {
			best = host
		}
	}
	return best, true
}

func rebalanceStep(in ReconcileInput, nodes map[int64]NodeView, load map[int64]int) (Step, bool) {
	empty := settledEmptyNode(in, nodes, load)
	if empty < 0 {
		return Step{}, false
	}
	busiest, most := int64(-1), 1
	hosts := make([]int64, 0, len(load))
	for host := range load {
		hosts = append(hosts, host)
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i] < hosts[j] })
	for _, host := range hosts {
		if nodes[host].Healthy && load[host] > most {
			busiest, most = host, load[host]
		}
	}
	if busiest < 0 {
		return Step{}, false
	}
	slot := -1
	for _, slice := range in.Slices {
		if slice.State == SliceRunning && slice.HostID == busiest && slice.Slot > slot {
			slot = slice.Slot
		}
	}
	if slot < 0 {
		return Step{}, false
	}
	return Step{Kind: StepRebalance, Slot: slot, From: busiest, To: empty, Reason: ReasonRebalance}, true
}
