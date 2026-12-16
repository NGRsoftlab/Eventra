package loadjob

import (
	"errors"
	"math"
	"testing"

	"epsgen/internal/executor"
)

func healthyNodes(ids ...int64) []NodeHealth {
	nodes := make([]NodeHealth, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, NodeHealth{HostID: id, Healthy: true})
	}
	return nodes
}

func rateConfig(rates ...float64) executor.Config {
	cfg := executor.Config{}
	for _, rate := range rates {
		cfg.Sources = append(cfg.Sources, executor.SourceConfig{Name: "s", Generation: executor.GenerationConfig{EPS: rate}})
	}
	return cfg
}

func TestPlanWithoutExternalNodesIsOneSliceOnTheBuiltInNode(t *testing.T) {
	for name, policy := range map[string]Policy{"pinned": {HostID: 0}, "spread": {Spread: true}} {
		t.Run(name, func(t *testing.T) {
			slices, err := Plan(PlanSpec{Base: "job-run-1", Config: rateConfig(100), Policy: policy}, healthyNodes(0))
			if err != nil {
				t.Fatalf("Plan() error = %v", err)
			}
			if len(slices) != 1 {
				t.Fatalf("slices = %+v, want exactly one", slices)
			}
			slice := slices[0]
			if slice.Slot != 0 || slice.HostID != 0 || slice.RuntimeID != "job-run-1-s0" || slice.Rate != 100 {
				t.Fatalf("slice = %+v, want job-run-1-s0 on node 0 with the whole rate", slice)
			}
		})
	}
}

func TestPlanSpreadsEquallyOverHealthyNodes(t *testing.T) {
	cfg := rateConfig(10, 1)
	cfg.Schedule = &executor.Schedule{Windows: []executor.ScheduleWindow{{TargetEPS: 7}}}
	nodes := append(healthyNodes(5, 0, 2), NodeHealth{HostID: 9})

	slices, err := Plan(PlanSpec{Base: "b", Config: cfg, Policy: Policy{Spread: true}}, nodes)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if len(slices) != 3 {
		t.Fatalf("slices = %+v, want one per healthy node", slices)
	}
	total, windows := 0.0, 0
	for index, slice := range slices {
		wantHost := []int64{0, 2, 5}[index]
		if slice.Slot != index || slice.HostID != wantHost || slice.RuntimeID != SliceRuntimeID("b", index) {
			t.Fatalf("slice %d = %+v, want slot %d on node %d", index, slice, index, wantHost)
		}
		if len(slice.Config.Sources) != 2 {
			t.Fatalf("slice %d sources = %+v, every slice must carry every source", index, slice.Config.Sources)
		}
		total += slice.Rate
		windows += slice.Config.Schedule.Windows[0].TargetEPS
	}
	if math.Abs(total-11) > 1e-9 {
		t.Fatalf("slices add up to %g, want the job rate 11", total)
	}
	if windows != 7 {
		t.Fatalf("schedule windows add up to %d, want 7", windows)
	}
}

func TestPlanKeepsFractionalEPS(t *testing.T) {
	slices, err := Plan(PlanSpec{Base: "b", Config: rateConfig(0.05), Policy: Policy{Spread: true}}, healthyNodes(0, 1, 2))
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	total := 0.0
	for _, slice := range slices {
		if len(slice.Config.Sources) != 1 {
			t.Fatalf("slice %+v lost its source", slice)
		}
		total += slice.Rate
	}
	if len(slices) != 3 || math.Abs(total-0.05) > 1e-12 {
		t.Fatalf("slices = %d total = %.15g, want 3 slices adding up to 0.05", len(slices), total)
	}
}

func TestPlanRefusesWhenNothingCanCarryTheJob(t *testing.T) {
	down := []NodeHealth{{HostID: 0}, {HostID: 3}}
	if _, err := Plan(PlanSpec{Base: "b", Config: rateConfig(1), Policy: Policy{Spread: true}}, down); !errors.Is(err, ErrNoExecutorAvailable) {
		t.Fatalf("spread error = %v, want ErrNoExecutorAvailable", err)
	}
	if _, err := Plan(PlanSpec{Base: "b", Config: rateConfig(1), Policy: Policy{HostID: 3}}, append(down, healthyNodes(0)...)); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("pinned error = %v, want ErrExecutorUnavailable: a pinned job never moves to another node", err)
	}
}

func TestPlanIsStableOnTheSameInput(t *testing.T) {
	spec := PlanSpec{Base: "b", Config: rateConfig(9), Policy: Policy{Spread: true}}
	first, _ := Plan(spec, healthyNodes(4, 0, 1))
	second, _ := Plan(spec, healthyNodes(1, 4, 0))
	for index := range first {
		if first[index].RuntimeID != second[index].RuntimeID || first[index].HostID != second[index].HostID || first[index].Rate != second[index].Rate {
			t.Fatalf("plans differ at %d: %+v vs %+v", index, first[index], second[index])
		}
	}
}

func TestOwnsRuntimeIDKnowsSlicesAndOlderLayouts(t *testing.T) {
	cases := map[string]bool{
		"job-run-1":       true,
		"job-run-1-s0":    true,
		"job-run-1-s12":   true,
		"job-run-1-x5":    true,
		"job-run-1-s":     false,
		"job-run-1-sx":    false,
		"job-run-10":      false,
		"job-run-1-s0-s1": false,
	}
	for id, want := range cases {
		if got := OwnsRuntimeID("job-run-1", id); got != want {
			t.Fatalf("OwnsRuntimeID(job-run-1, %s) = %t, want %t", id, got, want)
		}
	}
}

func TestScaleConfigFollowsTheSliceRate(t *testing.T) {
	cfg := rateConfig(30, 10)
	cfg.Schedule = &executor.Schedule{Windows: []executor.ScheduleWindow{{TargetEPS: 40}}}
	scaled := ScaleConfig(cfg, 10)
	if rate := executor.PlannedRate(scaled); math.Abs(rate-10) > 1e-9 {
		t.Fatalf("scaled rate = %g, want 10", rate)
	}
	if scaled.Schedule.Windows[0].TargetEPS != 10 {
		t.Fatalf("scaled window = %d, want 10", scaled.Schedule.Windows[0].TargetEPS)
	}
	if executor.PlannedRate(cfg) != 40 {
		t.Fatal("scaling must not change the original config")
	}
}

func TestPolicyFollowsTheExecutorMode(t *testing.T) {
	nodes := healthyNodes(0, 2, 5, 9)
	cases := map[string]struct {
		job  Job
		want []int64
	}{
		"single":   {Job{ExecutorMode: ExecutorModeSingle, ExecutorHostID: 5}, []int64{5}},
		"all":      {Job{ExecutorMode: ExecutorModeAll}, []int64{0, 2, 5, 9}},
		"external": {Job{ExecutorMode: ExecutorModeExternal}, []int64{2, 5, 9}},
		"set":      {Job{ExecutorMode: ExecutorModeSet, ExecutorHostIDs: []int64{0, 9, 7}}, []int64{0, 9}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := tc.job.Policy().Targets(nodes)
			if err != nil {
				t.Fatalf("Targets() error = %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("targets = %v, want %v", got, tc.want)
			}
			for index := range got {
				if got[index] != tc.want[index] {
					t.Fatalf("targets = %v, want %v", got, tc.want)
				}
			}
		})
	}

	if _, err := (Job{ExecutorMode: ExecutorModeExternal}).Policy().Targets(healthyNodes(0)); !errors.Is(err, ErrNoExecutorAvailable) {
		t.Fatalf("external without external nodes = %v, want ErrNoExecutorAvailable", err)
	}
}

func TestNormalizeExecutorSelection(t *testing.T) {
	if _, _, _, err := NormalizeExecutorSelection(ExecutorModeSet, 0, []int64{-1}); !errors.Is(err, ErrExecutorSetEmpty) {
		t.Fatalf("set without hosts = %v, want ErrExecutorSetEmpty", err)
	}
	mode, host, ids, err := NormalizeExecutorSelection(" ALL ", 4, []int64{1})
	if err != nil || mode != ExecutorModeAll || host != 0 || ids != nil {
		t.Fatalf("all = %q %d %v %v", mode, host, ids, err)
	}
	mode, host, ids, err = NormalizeExecutorSelection("", 4, []int64{1})
	if err != nil || mode != ExecutorModeSingle || host != 4 || ids != nil {
		t.Fatalf("single = %q %d %v %v", mode, host, ids, err)
	}
}

func TestPlanSplitsTheEventLimitAcrossSlicesExactly(t *testing.T) {
	cfg := rateConfig(10)
	cfg.MaxEvents = 1000
	slices, err := Plan(PlanSpec{Base: "b", Config: cfg, Policy: Policy{Spread: true}}, healthyNodes(0, 1, 2))
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	total := uint64(0)
	for _, slice := range slices {
		if slice.MaxEvents < 333 || slice.MaxEvents > 334 || slice.Config.MaxEvents != slice.MaxEvents {
			t.Fatalf("slice = %+v, want an even share carried in its config", slice)
		}
		total += slice.MaxEvents
	}
	if total != 1000 {
		t.Fatalf("shares add up to %d, want exactly 1000", total)
	}
}

func TestPlanUsesNoMoreNodesThanThereAreEvents(t *testing.T) {
	cfg := rateConfig(10)
	cfg.MaxEvents = 2
	slices, err := Plan(PlanSpec{Base: "b", Config: cfg, Policy: Policy{Spread: true}}, healthyNodes(0, 1, 2))
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if len(slices) != 2 || slices[0].MaxEvents != 1 || slices[1].MaxEvents != 1 {
		t.Fatalf("slices = %+v, want two slices of one event, a zero quota would mean no limit", slices)
	}
}
