package system

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

const errorReasonsPerReservation = 10

const errorReasonMaxLen = 200

func writePrometheusMetrics(w io.Writer, status orchestrator.Status, jobs []executor.Status,
	generation []executor.GenerationStats, hosts []domainremotehost.Metrics) {
	generationByID := make(map[string]executor.GenerationStats, len(generation))
	for _, item := range generation {
		generationByID[item.ID] = item
	}
	jobsByID := make(map[string]executor.Status, len(jobs))
	for _, job := range jobs {
		jobsByID[job.ID] = job
	}

	writeRuntimeMetrics(w, status, generationByID)
	writeReservationMetrics(w, status.Reservations, jobsByID, generationByID)
	writeHostMetrics(w, hosts, time.Now())
}

func writeRuntimeMetrics(w io.Writer, status orchestrator.Status, generation map[string]executor.GenerationStats) {
	writeGauge(w, "epsgen_runtime_load_jobs",
		"Total number of configured load jobs.", nil,
		float64(status.Usage.LoadJobs))
	writeGauge(w, "epsgen_runtime_running_load_jobs",
		"Number of currently running load jobs.", nil,
		float64(status.Usage.RunningLoadJobs))
	writeGauge(w, "epsgen_runtime_target_rate",
		"Aggregated configured target rate across reservations (events per second).", nil,
		float64(status.Usage.TotalRate))
	writeGauge(w, "epsgen_runtime_actual_eps",
		"Aggregated actual events per second across reservations.", nil,
		float64(status.Usage.ActualEPS))
	writeGauge(w, "epsgen_runtime_workers",
		"Total number of workers across all executors.", nil,
		float64(status.Usage.Workers))

	queueDepth, queueCapacity := 0, 0
	for _, reservation := range status.Reservations {
		item, ok := generation[reservation.ID]
		if !ok {
			continue
		}
		queueDepth += item.Stats.QueueDepth
		queueCapacity += item.Stats.QueueCapacity
	}
	writeGauge(w, "epsgen_runtime_queue_depth",
		"Events rendered but not yet handed to a sender, summed over running reservations.", nil,
		float64(queueDepth))
	writeGauge(w, "epsgen_runtime_queue_capacity",
		"Total sender queue capacity of running reservations.", nil,
		float64(queueCapacity))
}

func writeReservationMetrics(
	w io.Writer,
	reservations []orchestrator.Reservation,
	jobs map[string]executor.Status,
	generation map[string]executor.GenerationStats,
) {
	type sample struct {
		labels labels
		value  float64
	}
	newSamples := func() []sample { return make([]sample, 0, len(reservations)) }

	info := newSamples()
	rate := newSamples()
	actualEPS := newSamples()
	ratePerWorker := newSamples()
	workers := newSamples()
	sources := newSamples()
	generated := newSamples()
	sent := newSamples()
	dropped := newSamples()
	errs := newSamples()
	startedAt := newSamples()
	queueDepth := newSamples()
	queueCapacity := newSamples()
	senderLanes := newSamples()
	paceScaleSum := newSamples()
	paceScaleCount := newSamples()
	sendBuckets := make([]sample, 0, len(reservations)*(len(executor.SendLatencyBounds())+1))
	sendSeconds := newSamples()
	sendCount := newSamples()
	errorReasons := make([]sample, 0, len(reservations)*errorReasonsPerReservation)

	bounds := executor.SendLatencyBounds()

	for _, r := range reservations {
		id := labels{{"reservation_id", r.ID}}
		item := generation[r.ID]
		infoLabels := labels{
			{"reservation_id", r.ID},
			{"reservation_name", r.Name},
			{"reservation_kind", r.Kind},
			{"state", r.State},
			{"target", item.Target},
			{"protocol", item.Protocol},
			{"transport", item.Transport},
		}
		info = append(info, sample{infoLabels, 1})
		rate = append(rate, sample{id, float64(r.Rate)})
		actualEPS = append(actualEPS, sample{id, float64(r.ActualEPS)})
		ratePerWorker = append(ratePerWorker, sample{id, float64(r.RatePerWorker)})
		workers = append(workers, sample{id, float64(r.Workers)})
		sources = append(sources, sample{id, float64(r.Sources)})
		generated = append(generated, sample{id, float64(r.Generated)})
		sent = append(sent, sample{id, float64(r.Sent)})
		dropped = append(dropped, sample{id, float64(r.Dropped)})
		errs = append(errs, sample{id, float64(r.Errors)})
		if !r.StartedAt.IsZero() {
			startedAt = append(startedAt, sample{id, float64(r.StartedAt.UnixNano()) / 1e9})
		}

		stats := item.Stats
		queueDepth = append(queueDepth, sample{id, float64(stats.QueueDepth)})
		queueCapacity = append(queueCapacity, sample{id, float64(stats.QueueCapacity)})
		senderLanes = append(senderLanes, sample{id, float64(stats.SenderLanes)})
		paceScaleSum = append(paceScaleSum, sample{id, stats.PaceScaleSum})
		paceScaleCount = append(paceScaleCount, sample{id, float64(stats.PaceScaleCount)})

		for index, bound := range bounds {
			count := uint64(0)
			if index < len(stats.SendBuckets) {
				count = stats.SendBuckets[index]
			}
			sendBuckets = append(sendBuckets, sample{
				labels{{"reservation_id", r.ID}, {"le", strconv.FormatFloat(bound, 'g', -1, 64)}},
				float64(count),
			})
		}
		sendBuckets = append(sendBuckets, sample{
			labels{{"reservation_id", r.ID}, {"le", "+Inf"}},
			float64(stats.SendCount),
		})
		sendSeconds = append(sendSeconds, sample{id, stats.SendSeconds})
		sendCount = append(sendCount, sample{id, float64(stats.SendCount)})

		for _, reason := range topErrorReasons(jobs[r.ID].ErrorSummary) {
			errorReasons = append(errorReasons, sample{
				labels{{"reservation_id", r.ID}, {"reason", reason.message}},
				float64(reason.count),
			})
		}
	}

	writeGroup := func(name, help, typ string, samples []sample) {
		writeHeader(w, name, help, typ)
		for _, s := range samples {
			writeSample(w, name, s.labels, s.value)
		}
	}
	writeSamples := func(name string, samples []sample) {
		for _, s := range samples {
			writeSample(w, name, s.labels, s.value)
		}
	}

	writeGroup("epsgen_reservation_info", "Reservation descriptive metadata (name, kind, state, target, protocol, transport). Always 1; join via on(reservation_id) group_left().", "gauge", info)
	writeGroup("epsgen_reservation_target_rate", "Configured target rate of the reservation (events per second).", "gauge", rate)
	writeGroup("epsgen_reservation_actual_eps", "Measured actual events per second of the reservation.", "gauge", actualEPS)
	writeGroup("epsgen_reservation_rate_per_worker", "Configured rate share per worker for the reservation.", "gauge", ratePerWorker)
	writeGroup("epsgen_reservation_workers", "Number of workers serving the reservation.", "gauge", workers)
	writeGroup("epsgen_reservation_sources", "Number of sources backing the reservation.", "gauge", sources)
	writeGroup("epsgen_reservation_started_at_seconds", "Unix timestamp of the moment the reservation started; subtract from time() for uptime.", "gauge", startedAt)
	writeGroup("epsgen_reservation_generated_total", "Cumulative number of events generated for the reservation.", "counter", generated)
	writeGroup("epsgen_reservation_sent_total", "Cumulative number of events sent for the reservation.", "counter", sent)
	writeGroup("epsgen_reservation_dropped_total", "Cumulative number of events dropped because the sender queue was full.", "counter", dropped)
	writeGroup("epsgen_reservation_errors_total", "Cumulative number of errors for the reservation.", "counter", errs)
	writeGroup("epsgen_reservation_errors_by_reason_total",
		fmt.Sprintf("Cumulative errors of the reservation split by message, limited to the %d most frequent reasons.", errorReasonsPerReservation),
		"counter", errorReasons)
	writeGroup("epsgen_reservation_queue_depth", "Events rendered but not yet handed to a sender.", "gauge", queueDepth)
	writeGroup("epsgen_reservation_queue_capacity", "Capacity of the sender queues; compare with the depth to see how close the reservation is to dropping.", "gauge", queueCapacity)
	writeGroup("epsgen_reservation_sender_lanes", "Number of sender goroutines currently draining the queues of the reservation.", "gauge", senderLanes)

	writeHeader(w, "epsgen_reservation_pace_scale",
		"Adaptive pace factor applied by the generator: 1 means it emits the configured EPS, less means it throttles itself because the sender queues are backing up. Use rate(_sum)/rate(_count).",
		"summary")
	writeSamples("epsgen_reservation_pace_scale_sum", paceScaleSum)
	writeSamples("epsgen_reservation_pace_scale_count", paceScaleCount)

	writeHeader(w, "epsgen_reservation_send_duration_seconds",
		"Time spent inside a single send call of the reservation. One observation is one call, so a batched send counts once.",
		"histogram")
	writeSamples("epsgen_reservation_send_duration_seconds_bucket", sendBuckets)
	writeSamples("epsgen_reservation_send_duration_seconds_sum", sendSeconds)
	writeSamples("epsgen_reservation_send_duration_seconds_count", sendCount)
}

type errorReason struct {
	message string
	count   uint64
}

func topErrorReasons(summary []executor.ErrorSummary) []errorReason {
	if len(summary) == 0 {
		return nil
	}
	totals := map[string]uint64{}
	for _, item := range summary {
		message := strings.TrimSpace(item.Message)
		if message == "" {
			continue
		}
		if len(message) > errorReasonMaxLen {
			message = message[:errorReasonMaxLen]
		}
		totals[message] += item.Count
	}
	reasons := make([]errorReason, 0, len(totals))
	for message, count := range totals {
		reasons = append(reasons, errorReason{message: message, count: count})
	}
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].count == reasons[j].count {
			return reasons[i].message < reasons[j].message
		}
		return reasons[i].count > reasons[j].count
	})
	if len(reasons) > errorReasonsPerReservation {
		reasons = reasons[:errorReasonsPerReservation]
	}
	return reasons
}

type label struct {
	name  string
	value string
}

type labels []label

func writeHeader(w io.Writer, name, help, typ string) {
	_, _ = fmt.Fprintf(w, "# HELP %s %s\n", name, escapeHelp(help))
	_, _ = fmt.Fprintf(w, "# TYPE %s %s\n", name, typ)
}

func writeSample(w io.Writer, name string, l labels, value float64) {
	pairs := make([]string, 0, len(l))
	for _, kv := range l {
		if kv.value == "" {
			continue
		}
		pairs = append(pairs, fmt.Sprintf(`%s="%s"`, kv.name, escapeLabelValue(kv.value)))
	}
	sort.Strings(pairs)
	if len(pairs) == 0 {
		_, _ = fmt.Fprintf(w, "%s %s\n", name, formatFloat(value))
		return
	}
	_, _ = fmt.Fprintf(w, "%s{%s} %s\n", name, strings.Join(pairs, ","), formatFloat(value))
}

func writeGauge(w io.Writer, name, help string, l labels, value float64) {
	writeHeader(w, name, help, "gauge")
	writeSample(w, name, l, value)
}

func escapeLabelValue(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

func escapeHelp(v string) string {
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	return r.Replace(v)
}

func formatFloat(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%g", v)
}

func writeHostMetrics(w io.Writer, hosts []domainremotehost.Metrics, now time.Time) {
	type sample struct {
		labels labels
		value  float64
	}
	newSamples := func() []sample { return make([]sample, 0, len(hosts)) }

	info := newSamples()
	up := newSamples()
	age := newSamples()
	cores := newSamples()
	cpuUsage := newSamples()
	cpuUser := newSamples()
	cpuSystem := newSamples()
	cpuIOWait := newSamples()
	cpuSteal := newSamples()
	load1 := newSamples()
	load5 := newSamples()
	load15 := newSamples()
	uptime := newSamples()
	memTotal := newSamples()
	memUsed := newSamples()
	memAvailable := newSamples()
	memCached := newSamples()
	memRatio := newSamples()
	swapTotal := newSamples()
	swapUsed := newSamples()
	diskTotal := newSamples()
	diskFree := newSamples()
	diskRatio := newSamples()
	procCPU := newSamples()
	procResident := newSamples()
	procHeap := newSamples()
	procGoroutines := newSamples()
	procThreads := newSamples()

	for _, host := range hosts {
		hostID := strconv.FormatInt(host.HostID, 10)
		id := labels{{"executor_id", hostID}}
		snapshot := host.Snapshot
		info = append(info, sample{labels{
			{"executor_id", hostID},
			{"executor_name", host.Name},
			{"hostname", snapshot.Hostname},
			{"os", snapshot.OS},
			{"arch", snapshot.Arch},
			{"kernel", snapshot.Kernel},
			{"distribution", snapshot.Distribution},
			{"builtin", strconv.FormatBool(host.Local)},
		}, 1})
		up = append(up, sample{id, boolValue(host.Available)})
		if !host.Available {
			continue
		}

		age = append(age, sample{id, now.Sub(snapshot.CollectedAt).Seconds()})
		cores = append(cores, sample{id, float64(snapshot.CPUCores)})
		cpuUsage = append(cpuUsage, sample{id, snapshot.CPUPercent / 100})
		cpuUser = append(cpuUser, sample{id, snapshot.CPUUserPercent / 100})
		cpuSystem = append(cpuSystem, sample{id, snapshot.CPUSystemPercent / 100})
		cpuIOWait = append(cpuIOWait, sample{id, snapshot.CPUIOWaitPercent / 100})
		cpuSteal = append(cpuSteal, sample{id, snapshot.CPUStealPercent / 100})
		load1 = append(load1, sample{id, snapshot.Load1})
		load5 = append(load5, sample{id, snapshot.Load5})
		load15 = append(load15, sample{id, snapshot.Load15})
		uptime = append(uptime, sample{id, snapshot.UptimeSeconds})
		memTotal = append(memTotal, sample{id, float64(snapshot.MemTotalBytes)})
		memUsed = append(memUsed, sample{id, float64(snapshot.MemUsedBytes)})
		memAvailable = append(memAvailable, sample{id, float64(snapshot.MemAvailableBytes)})
		memCached = append(memCached, sample{id, float64(snapshot.MemCachedBytes)})
		memRatio = append(memRatio, sample{id, snapshot.MemUsedPercent() / 100})
		swapTotal = append(swapTotal, sample{id, float64(snapshot.SwapTotalBytes)})
		swapUsed = append(swapUsed, sample{id, float64(snapshot.SwapUsedBytes)})

		disk := labels{{"executor_id", hostID}, {"path", snapshot.DiskPath}}
		diskTotal = append(diskTotal, sample{disk, float64(snapshot.DiskTotalBytes)})
		diskFree = append(diskFree, sample{disk, float64(snapshot.DiskFreeBytes)})
		diskRatio = append(diskRatio, sample{disk, snapshot.DiskUsedPercent() / 100})

		procCPU = append(procCPU, sample{id, snapshot.Process.CPUPercent / 100})
		procResident = append(procResident, sample{id, float64(snapshot.Process.RSSBytes)})
		procHeap = append(procHeap, sample{id, float64(snapshot.Process.HeapBytes)})
		procGoroutines = append(procGoroutines, sample{id, float64(snapshot.Process.Goroutines)})
		procThreads = append(procThreads, sample{id, float64(snapshot.Process.Threads)})
	}

	writeGroup := func(name, help string, samples []sample) {
		writeHeader(w, name, help, "gauge")
		for _, s := range samples {
			writeSample(w, name, s.labels, s.value)
		}
	}

	writeGroup("epsgen_executor_info", "Executor host metadata (name, hostname, os, arch, kernel, distribution, builtin). Always 1; join via on(executor_id) group_left().", info)
	writeGroup("epsgen_executor_up", "1 when the executor reports host metrics, 0 when it is not installed or stays silent.", up)
	writeGroup("epsgen_executor_metrics_age_seconds", "Age of the last host snapshot received from the executor.", age)
	writeGroup("epsgen_executor_cpu_cores", "Number of logical CPU cores on the executor host.", cores)
	writeGroup("epsgen_executor_cpu_usage_ratio", "Share of CPU time spent outside idle on the executor host, 0 to 1.", cpuUsage)
	writeGroup("epsgen_executor_cpu_user_ratio", "Share of CPU time spent in user mode, 0 to 1.", cpuUser)
	writeGroup("epsgen_executor_cpu_system_ratio", "Share of CPU time spent in kernel mode, 0 to 1.", cpuSystem)
	writeGroup("epsgen_executor_cpu_iowait_ratio", "Share of CPU time waiting for I/O, 0 to 1.", cpuIOWait)
	writeGroup("epsgen_executor_cpu_steal_ratio", "Share of CPU time stolen by the hypervisor, 0 to 1.", cpuSteal)
	writeGroup("epsgen_executor_load1", "One minute load average of the executor host.", load1)
	writeGroup("epsgen_executor_load5", "Five minute load average of the executor host.", load5)
	writeGroup("epsgen_executor_load15", "Fifteen minute load average of the executor host.", load15)
	writeGroup("epsgen_executor_uptime_seconds", "Uptime of the executor host.", uptime)
	writeGroup("epsgen_executor_memory_total_bytes", "Total RAM of the executor host.", memTotal)
	writeGroup("epsgen_executor_memory_used_bytes", "RAM in use on the executor host, total minus available.", memUsed)
	writeGroup("epsgen_executor_memory_available_bytes", "RAM available for new allocations on the executor host.", memAvailable)
	writeGroup("epsgen_executor_memory_cached_bytes", "Page cache and buffers on the executor host.", memCached)
	writeGroup("epsgen_executor_memory_used_ratio", "Share of RAM in use on the executor host, 0 to 1.", memRatio)
	writeGroup("epsgen_executor_swap_total_bytes", "Total swap of the executor host.", swapTotal)
	writeGroup("epsgen_executor_swap_used_bytes", "Swap in use on the executor host.", swapUsed)
	writeGroup("epsgen_executor_disk_total_bytes", "Size of the probed filesystem on the executor host.", diskTotal)
	writeGroup("epsgen_executor_disk_free_bytes", "Free space of the probed filesystem on the executor host.", diskFree)
	writeGroup("epsgen_executor_disk_used_ratio", "Share of the probed filesystem in use, 0 to 1.", diskRatio)
	writeGroup("epsgen_executor_process_cpu_ratio", "CPU share consumed by the generator process itself, 1 means one saturated core.", procCPU)
	writeGroup("epsgen_executor_process_resident_bytes", "Resident memory of the generator process.", procResident)
	writeGroup("epsgen_executor_process_heap_bytes", "Go heap in use by the generator process.", procHeap)
	writeGroup("epsgen_executor_process_goroutines", "Goroutines running inside the generator process.", procGoroutines)
	writeGroup("epsgen_executor_process_threads", "OS threads of the generator process.", procThreads)
}

func boolValue(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
