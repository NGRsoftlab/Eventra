package loadjob

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/executor"
)

const sliceSeparator = "-s"

var ErrExecutorUnavailable = domain.New(domain.KindUnavailable, "executor_unavailable",
	"выбранный executor недоступен: не установлен, снят с хоста или не отвечает")

type Policy struct {
	Spread         bool
	HostID         int64
	ExcludeBuiltin bool
	HostIDs        []int64
}

const builtinHostID int64 = 0

func (j Job) Policy() Policy {
	switch j.ExecutorMode {
	case ExecutorModeAll:
		return Policy{Spread: true}
	case ExecutorModeExternal:
		return Policy{Spread: true, ExcludeBuiltin: true}
	case ExecutorModeSet:
		return Policy{Spread: true, HostIDs: append([]int64(nil), j.ExecutorHostIDs...)}
	}
	return Policy{HostID: j.ExecutorHostID}
}

func (p Policy) admits(hostID int64) bool {
	if p.ExcludeBuiltin && hostID == builtinHostID {
		return false
	}
	if len(p.HostIDs) == 0 {
		return true
	}
	for _, id := range p.HostIDs {
		if id == hostID {
			return true
		}
	}
	return false
}

type NodeHealth struct {
	HostID    int64
	Name      string
	Healthy   bool
	Fenceable bool
	Resizable bool
	Lease     *executor.LeaseStatus
}

type Slice struct {
	JobID     int64
	Slot      int
	RuntimeID string
	HostID    int64
	Rate      float64
	Epoch     int64
	State     string
	MaxEvents uint64
	UpdatedAt time.Time
	Config    executor.Config
}

type PlanSpec struct {
	Base   string
	Config executor.Config
	Policy Policy
}

func Plan(spec PlanSpec, nodes []NodeHealth) ([]Slice, error) {
	hosts, err := spec.Policy.Targets(nodes)
	if err != nil {
		return nil, err
	}
	if limit := spec.Config.MaxEvents; limit > 0 && uint64(len(hosts)) > limit {
		hosts = hosts[:limit]
	}
	slices := make([]Slice, 0, len(hosts))
	rest := spec.Config
	slot := 0
	for index, host := range hosts {
		share, remainder := SplitConfig(rest, len(hosts)-index)
		rest = remainder
		if len(share.Sources) == 0 {
			continue
		}
		slices = append(slices, Slice{
			Slot:      slot,
			RuntimeID: SliceRuntimeID(spec.Base, slot),
			HostID:    host,
			Rate:      executor.PlannedRate(share),
			Epoch:     1,
			State:     SliceRunning,
			Config:    share,
		})
		slot++
	}
	if len(slices) == 0 {
		return nil, ErrNoExecutorAvailable
	}
	SplitEvents(spec.Config.MaxEvents, slices)
	return slices, nil
}

func SplitEvents(total uint64, slices []Slice) {
	if total == 0 || len(slices) == 0 {
		return
	}
	rate := 0.0
	for _, slice := range slices {
		rate += slice.Rate
	}
	given := uint64(0)
	remainders := make([]float64, len(slices))
	for index, slice := range slices {
		exact := float64(total) / float64(len(slices))
		if rate > 0 {
			exact = float64(total) * slice.Rate / rate
		}
		share := min(uint64(exact), total-given)
		remainders[index] = exact - float64(share)
		slices[index].MaxEvents = share
		given += share
	}
	order := make([]int, len(slices))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(i, j int) bool { return remainders[order[i]] > remainders[order[j]] })
	for index := 0; given < total; index = (index + 1) % len(order) {
		slices[order[index]].MaxEvents++
		given++
	}
	for index := range slices {
		slices[index].Config.MaxEvents = slices[index].MaxEvents
	}
}

func (p Policy) Targets(nodes []NodeHealth) ([]int64, error) {
	healthy := make([]int64, 0, len(nodes))
	for _, node := range nodes {
		if node.Healthy && (!p.Spread || p.admits(node.HostID)) {
			healthy = append(healthy, node.HostID)
		}
	}
	sort.Slice(healthy, func(i, j int) bool { return healthy[i] < healthy[j] })
	if p.Spread {
		if len(healthy) == 0 {
			return nil, ErrNoExecutorAvailable
		}
		return healthy, nil
	}
	for _, host := range healthy {
		if host == p.HostID {
			return []int64{host}, nil
		}
	}
	return nil, ErrExecutorUnavailable
}

func WithoutNode(nodes []NodeHealth, hostID int64) []NodeHealth {
	out := make([]NodeHealth, 0, len(nodes))
	for _, node := range nodes {
		if node.HostID == hostID {
			node.Healthy = false
		}
		out = append(out, node)
	}
	return out
}

func SliceRuntimeID(base string, slot int) string {
	if strings.TrimSpace(base) == "" {
		return ""
	}
	return base + sliceSeparator + strconv.Itoa(slot)
}

func OwnsRuntimeID(base string, runtimeID string) bool {
	if strings.TrimSpace(base) == "" || strings.TrimSpace(runtimeID) == "" {
		return false
	}
	if runtimeID == base {
		return true
	}
	for _, separator := range []string{sliceSeparator, legacyShardSeparator} {
		if suffix, ok := strings.CutPrefix(runtimeID, base+separator); ok && digits(suffix) {
			return true
		}
	}
	return false
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func ScaleConfig(cfg executor.Config, rate float64) executor.Config {
	total := executor.PlannedRate(cfg)
	if total <= 0 || rate <= 0 || rate == total {
		return cfg
	}
	factor := rate / total
	scaled := cfg
	scaled.Sources = make([]executor.SourceConfig, 0, len(cfg.Sources))
	for _, source := range cfg.Sources {
		scaled.Sources = append(scaled.Sources, executor.SetSourceEPS(source, normalizeRate(executor.SourceEPS(source)*factor)))
	}
	if cfg.Schedule != nil {
		schedule := &executor.Schedule{Windows: make([]executor.ScheduleWindow, 0, len(cfg.Schedule.Windows))}
		for _, window := range cfg.Schedule.Windows {
			window.TargetEPS = int(math.Round(float64(window.TargetEPS) * factor))
			schedule.Windows = append(schedule.Windows, window)
		}
		scaled.Schedule = schedule
	}
	return scaled
}
