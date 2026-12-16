package loadjob

import (
	"math"
	"sort"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/executor"
)

const (
	ExecutorModeSingle   = "single"
	ExecutorModeAll      = "all"
	ExecutorModeExternal = "external"
	ExecutorModeSet      = "set"
)

const legacyShardSeparator = "-x"

var ErrNoExecutorAvailable = domain.New(domain.KindUnavailable, "no_executor_available",
	"нет доступных хостов для запуска нагрузки")

var ErrExecutorSetEmpty = domain.New(domain.KindInvalid, "executor_set_empty",
	"выберите хотя бы один хост для запуска")

func NormalizeExecutorMode(mode string) (string, error) {
	switch normalized := strings.ToLower(strings.TrimSpace(mode)); normalized {
	case "":
		return ExecutorModeSingle, nil
	case ExecutorModeSingle, ExecutorModeAll, ExecutorModeExternal, ExecutorModeSet:
		return normalized, nil
	}
	return "", domain.Invalid("executor_mode must be one of %q, %q, %q, %q",
		ExecutorModeSingle, ExecutorModeAll, ExecutorModeExternal, ExecutorModeSet)
}

func NormalizeExecutorSelection(mode string, hostID int64, hostIDs []int64) (string, int64, []int64, error) {
	mode, err := NormalizeExecutorMode(mode)
	if err != nil {
		return "", 0, nil, err
	}
	switch mode {
	case ExecutorModeSingle:
		if hostID < 0 {
			hostID = 0
		}
		return mode, hostID, nil, nil
	case ExecutorModeSet:
		seen := map[int64]struct{}{}
		unique := make([]int64, 0, len(hostIDs))
		for _, id := range hostIDs {
			if id < 0 {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
		if len(unique) == 0 {
			return "", 0, nil, ErrExecutorSetEmpty
		}
		sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })
		return mode, 0, unique, nil
	}
	return mode, 0, nil, nil
}

func SplitConfig(cfg executor.Config, shards int) (executor.Config, executor.Config) {
	shard, rest := cfg, cfg
	if shards <= 1 {
		rest.Sources = nil
		rest.Schedule = nil
		return shard, rest
	}
	shardSources := make([]executor.SourceConfig, 0, len(cfg.Sources))
	restSources := make([]executor.SourceConfig, 0, len(cfg.Sources))
	for _, source := range cfg.Sources {
		eps := executor.SourceEPS(source)
		take := ShardRate(eps, shards)
		if take > 0 {
			shardSources = append(shardSources, executor.SetSourceEPS(source, take))
		}
		remaining := normalizeRate(eps - take)
		if remaining > 0 {
			restSources = append(restSources, executor.SetSourceEPS(source, remaining))
		}
	}
	shard.Sources = shardSources
	rest.Sources = restSources
	shard.Schedule, rest.Schedule = splitSchedule(cfg.Schedule, shards)
	return shard, rest
}

func ShardRate(total float64, shards int) float64 {
	if shards <= 1 || total <= 0 {
		return total
	}
	return normalizeRate(total / float64(shards))
}

func normalizeRate(rate float64) float64 {
	const precision = 1_000_000_000.0
	return math.Round(rate*precision) / precision
}

func splitSchedule(schedule *executor.Schedule, shards int) (*executor.Schedule, *executor.Schedule) {
	if schedule == nil {
		return nil, nil
	}
	shard := &executor.Schedule{Windows: make([]executor.ScheduleWindow, 0, len(schedule.Windows))}
	rest := &executor.Schedule{Windows: make([]executor.ScheduleWindow, 0, len(schedule.Windows))}
	for _, window := range schedule.Windows {
		take := ShardValue(window.TargetEPS, shards, 0)
		shardWindow := window
		shardWindow.TargetEPS = take
		restWindow := window
		restWindow.TargetEPS = window.TargetEPS - take
		shard.Windows = append(shard.Windows, shardWindow)
		rest.Windows = append(rest.Windows, restWindow)
	}
	return shard, rest
}

func ShardValue(total int, shards int, index int) int {
	if shards <= 1 || total <= 0 {
		return total
	}
	value := total / shards
	if index < total%shards {
		value++
	}
	return value
}

func MergeStatuses(items []executor.Status) executor.Status {
	merged := executor.Status{}
	summary := map[string]executor.ErrorSummary{}
	order := []string{}
	for index, item := range items {
		if index == 0 {
			merged.ExecutorHostID, merged.ExecutorHostName = item.ExecutorHostID, item.ExecutorHostName
			merged.ObservedAt = item.ObservedAt
		} else if item.ExecutorHostID != merged.ExecutorHostID {
			merged.ExecutorHostID, merged.ExecutorHostName = 0, ""
		}
		if item.ObservedAt.Before(merged.ObservedAt) {
			merged.ObservedAt = item.ObservedAt
		}
		merged.StopReason = FirstNonEmpty(merged.StopReason, item.StopReason)
		merged.Name = FirstNonEmpty(merged.Name, item.Name)
		merged.Target = FirstNonEmpty(merged.Target, item.Target)
		merged.Duration = FirstNonEmpty(merged.Duration, item.Duration)
		merged.TemplateName = FirstNonEmpty(merged.TemplateName, item.TemplateName)
		merged.LastError = FirstNonEmpty(merged.LastError, item.LastError)
		if len(merged.Config.Sources) == 0 {
			merged.Config = item.Config
		}
		merged.PlannedRate += item.PlannedRate
		merged.Workers += item.Workers
		merged.Generated += item.Generated
		merged.Sent += item.Sent
		merged.Dropped += item.Dropped
		merged.Errors += item.Errors
		if item.Sources > merged.Sources {
			merged.Sources = item.Sources
		}
		if item.Running {
			merged.Running = true
		}
		if item.RuntimeHealth != "" && item.RuntimeHealth != "running" {
			merged.RuntimeHealth = item.RuntimeHealth
		}
		if !item.StartedAt.IsZero() && (merged.StartedAt.IsZero() || item.StartedAt.Before(merged.StartedAt)) {
			merged.StartedAt = item.StartedAt
		}
		if item.StoppedAt.After(merged.StoppedAt) {
			merged.StoppedAt = item.StoppedAt
		}
		merged.ErrorSamples = append(merged.ErrorSamples, item.ErrorSamples...)
		for _, entry := range item.ErrorSummary {
			current, seen := summary[entry.Message]
			if !seen {
				order = append(order, entry.Message)
				summary[entry.Message] = entry
				continue
			}
			current.Count += entry.Count
			if entry.FirstSeen.Before(current.FirstSeen) {
				current.FirstSeen = entry.FirstSeen
			}
			if entry.LastSeen.After(current.LastSeen) {
				current.LastSeen = entry.LastSeen
				current.LastSource = entry.LastSource
				current.LastPayloadBytes = entry.LastPayloadBytes
			}
			if entry.MaxPayloadBytes > current.MaxPayloadBytes {
				current.MaxPayloadBytes = entry.MaxPayloadBytes
			}
			summary[entry.Message] = current
		}
	}
	if merged.Running {
		merged.StoppedAt = time.Time{}
		if merged.RuntimeHealth == "" {
			merged.RuntimeHealth = "running"
		}
	}
	for _, message := range order {
		merged.ErrorSummary = append(merged.ErrorSummary, summary[message])
	}
	sort.SliceStable(merged.ErrorSummary, func(i, j int) bool {
		return merged.ErrorSummary[i].Count > merged.ErrorSummary[j].Count
	})
	merged.ErrorSamples = TrimSamples(merged.ErrorSamples)
	merged.ErrorSummary = TrimSummary(merged.ErrorSummary)
	return merged
}

func ExecutorHostNames(items []executor.Status) []string {
	seen := map[string]struct{}{}
	names := make([]string, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.ExecutorHostName)
		if name == "" {
			name = BuiltinExecutorName
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

const BuiltinExecutorName = "встроенный генератор"
