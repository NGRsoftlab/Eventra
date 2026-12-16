package system

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/executor"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/orchestrator"
)

func renderMetrics(t *testing.T, status orchestrator.Status, jobs []executor.Status, generation []executor.GenerationStats) string {
	t.Helper()
	var buf bytes.Buffer
	writePrometheusMetrics(&buf, status, jobs, generation, nil)
	return buf.String()
}

func renderHostMetrics(t *testing.T, hosts []domainremotehost.Metrics, now time.Time) string {
	t.Helper()
	var buf bytes.Buffer
	writeHostMetrics(&buf, hosts, now)
	return buf.String()
}

func requireLine(t *testing.T, body string, line string) {
	t.Helper()
	for _, candidate := range strings.Split(body, "\n") {
		if candidate == line {
			return
		}
	}
	t.Fatalf("missing exposition line %q in:\n%s", line, body)
}

func generationFixture() (orchestrator.Status, []executor.Status, []executor.GenerationStats) {
	started := time.Unix(1700000000, 0).UTC()
	status := orchestrator.Status{
		Settings: orchestrator.Settings{RampUp: 30 * time.Second},
		Usage:    orchestrator.Usage{LoadJobs: 1, TotalRate: 500, ActualEPS: 480, Workers: 2},
		Reservations: []orchestrator.Reservation{{
			Kind: "load_job", ID: "gen-1", Name: "syslog burst", State: "running",
			Rate: 500, ActualEPS: 480, RatePerWorker: 250, Workers: 2, Sources: 3,
			Generated: 1000, Sent: 950, Dropped: 40, Errors: 10, StartedAt: started,
		}},
	}
	jobs := []executor.Status{{
		ID:   "gen-1",
		Name: "syslog burst",
		ErrorSummary: []executor.ErrorSummary{
			{Message: "write tcp: connection reset by peer", Count: 7},
			{Message: "dial tcp: i/o timeout", Count: 3},
		},
	}}
	buckets := make([]uint64, len(executor.SendLatencyBounds()))
	for i := range buckets {
		buckets[i] = 5
	}
	generation := []executor.GenerationStats{{
		ID: "gen-1", Name: "syslog burst", Target: "10.0.0.1:514",
		Protocol: "syslog", Transport: "tcp", Running: true,
		Stats: executor.StatsSnapshot{
			QueueDepth: 128, QueueCapacity: 1024, SenderLanes: 4,
			PaceScaleSum: 7.5, PaceScaleCount: 10,
			SendBuckets: buckets, SendSeconds: 0.25, SendCount: 5,
		},
	}}
	return status, jobs, generation
}

func TestMetricsExposeGenerationPath(t *testing.T) {
	status, jobs, generation := generationFixture()
	body := renderMetrics(t, status, jobs, generation)

	requireLine(t, body, `epsgen_reservation_dropped_total{reservation_id="gen-1"} 40`)
	requireLine(t, body, `epsgen_reservation_queue_depth{reservation_id="gen-1"} 128`)
	requireLine(t, body, `epsgen_reservation_queue_capacity{reservation_id="gen-1"} 1024`)
	requireLine(t, body, `epsgen_reservation_sender_lanes{reservation_id="gen-1"} 4`)
	requireLine(t, body, `epsgen_reservation_pace_scale_sum{reservation_id="gen-1"} 7.5`)
	requireLine(t, body, `epsgen_reservation_pace_scale_count{reservation_id="gen-1"} 10`)
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_sum{reservation_id="gen-1"} 0.25`)
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_count{reservation_id="gen-1"} 5`)
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_bucket{le="+Inf",reservation_id="gen-1"} 5`)
	requireLine(t, body, `epsgen_reservation_started_at_seconds{reservation_id="gen-1"} 1700000000`)
	requireLine(t, body, `epsgen_runtime_queue_depth 128`)
	requireLine(t, body, `epsgen_runtime_queue_capacity 1024`)

	requireLine(t, body, `epsgen_reservation_errors_by_reason_total{reason="write tcp: connection reset by peer",reservation_id="gen-1"} 7`)
	requireLine(t, body, `epsgen_reservation_errors_by_reason_total{reason="dial tcp: i/o timeout",reservation_id="gen-1"} 3`)

	if !strings.Contains(body, `protocol="syslog"`) || !strings.Contains(body, `transport="tcp"`) || !strings.Contains(body, `target="10.0.0.1:514"`) {
		t.Fatalf("reservation info lost the target labels:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE epsgen_reservation_send_duration_seconds histogram") {
		t.Fatalf("send duration is not declared as a histogram:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE epsgen_reservation_pace_scale summary") {
		t.Fatalf("pace scale is not declared as a summary:\n%s", body)
	}
}

func TestMetricsHistogramBucketsCoverEveryBound(t *testing.T) {
	status, jobs, generation := generationFixture()
	body := renderMetrics(t, status, jobs, generation)

	for _, bound := range executor.SendLatencyBounds() {
		requireLine(t, body, fmt.Sprintf(
			`epsgen_reservation_send_duration_seconds_bucket{le="%s",reservation_id="gen-1"} 5`,
			strconv.FormatFloat(bound, 'g', -1, 64)))
	}
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_bucket{le="+Inf",reservation_id="gen-1"} 5`)
}

func TestMetricsCapErrorReasonCardinality(t *testing.T) {
	status, jobs, generation := generationFixture()
	summary := make([]executor.ErrorSummary, 0, 50)
	for i := 0; i < 50; i++ {
		summary = append(summary, executor.ErrorSummary{Message: fmt.Sprintf("reason %02d", i), Count: uint64(i + 1)})
	}
	jobs[0].ErrorSummary = summary

	body := renderMetrics(t, status, jobs, generation)
	count := strings.Count(body, "epsgen_reservation_errors_by_reason_total{")
	if count != errorReasonsPerReservation {
		t.Fatalf("exported %d error reasons, want the %d most frequent", count, errorReasonsPerReservation)
	}
	if !strings.Contains(body, `reason="reason 49"`) {
		t.Fatalf("most frequent reason was dropped:\n%s", body)
	}
	if strings.Contains(body, `reason="reason 00"`) {
		t.Fatalf("least frequent reason survived the cap:\n%s", body)
	}
}

func TestMetricsTolerateMissingGenerationStats(t *testing.T) {
	status, jobs, _ := generationFixture()
	body := renderMetrics(t, status, jobs, nil)

	requireLine(t, body, `epsgen_reservation_queue_depth{reservation_id="gen-1"} 0`)
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_count{reservation_id="gen-1"} 0`)
	requireLine(t, body, `epsgen_reservation_send_duration_seconds_bucket{le="0.0001",reservation_id="gen-1"} 0`)
}

func TestHostMetricsAreExposedPerExecutor(t *testing.T) {
	now := time.Unix(1700000060, 0).UTC()
	body := renderHostMetrics(t, []domainremotehost.Metrics{
		{
			HostID: 0, Name: "epsgen", Local: true, Available: true,
			Snapshot: hostmetrics.Snapshot{
				CollectedAt: now.Add(-2 * time.Second), Hostname: "epsgen-01", OS: "linux", Arch: "amd64",
				CPUCores: 8, CPUPercent: 42.5, Load1: 1.5,
				MemTotalBytes: 1000, MemUsedBytes: 250, DiskPath: "/", DiskTotalBytes: 400, DiskFreeBytes: 100,
				Process: hostmetrics.Process{RSSBytes: 128, Goroutines: 33},
			},
		},
		{HostID: 7, Name: "gen-1"},
	}, now)

	requireLine(t, body, `epsgen_executor_info{arch="amd64",builtin="true",executor_id="0",executor_name="epsgen",hostname="epsgen-01",os="linux"} 1`)
	requireLine(t, body, `epsgen_executor_up{executor_id="0"} 1`)
	requireLine(t, body, `epsgen_executor_up{executor_id="7"} 0`)
	requireLine(t, body, `epsgen_executor_metrics_age_seconds{executor_id="0"} 2`)
	requireLine(t, body, `epsgen_executor_cpu_cores{executor_id="0"} 8`)
	requireLine(t, body, `epsgen_executor_cpu_usage_ratio{executor_id="0"} 0.425`)
	requireLine(t, body, `epsgen_executor_memory_used_ratio{executor_id="0"} 0.25`)
	requireLine(t, body, `epsgen_executor_disk_used_ratio{executor_id="0",path="/"} 0.75`)
	requireLine(t, body, `epsgen_executor_process_goroutines{executor_id="0"} 33`)
	requireLine(t, body, `epsgen_executor_load1{executor_id="0"} 1.5`)

	if strings.Contains(body, `epsgen_executor_cpu_usage_ratio{executor_id="7"`) {
		t.Fatalf("an executor without metrics must not emit gauges: %s", body)
	}
}
