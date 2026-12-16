package remotehost

import (
	"time"

	domainremotehost "epsgen/internal/domain/remotehost"
)

type HostRequest struct {
	Name           string   `json:"name"`
	Host           string   `json:"host"`
	SSHPort        int      `json:"ssh_port"`
	Username       string   `json:"username"`
	Password       *string  `json:"password,omitempty"`
	WireInterfaces []string `json:"wire_interfaces,omitempty"`
}

type HostResponse struct {
	ID                       int64      `json:"id"`
	Local                    bool       `json:"local"`
	Name                     string     `json:"name"`
	Host                     string     `json:"host"`
	SSHPort                  int        `json:"ssh_port"`
	Username                 string     `json:"username"`
	HasSecret                bool       `json:"has_secret"`
	State                    string     `json:"state"`
	BinarySHA256             string     `json:"binary_sha256,omitempty"`
	Outdated                 bool       `json:"outdated"`
	LastError                string     `json:"last_error,omitempty"`
	LastSeenAt               *time.Time `json:"last_seen_at,omitempty"`
	ScriptRunnerState        string     `json:"script_runner_state"`
	ScriptRunnerBinarySHA256 string     `json:"script_runner_binary_sha256,omitempty"`
	ScriptRunnerOutdated     bool       `json:"script_runner_outdated"`
	ScriptRunnerLastError    string     `json:"script_runner_last_error,omitempty"`
	ScriptRunnerLastSeenAt   *time.Time `json:"script_runner_last_seen_at,omitempty"`
	WireInterfaces           []string   `json:"wire_interfaces"`
	SortOrder                int        `json:"sort_order"`
	CreatedByUser            string     `json:"created_by_username,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
	ActiveRunID              string     `json:"active_run_id,omitempty"`
	ActiveRunAction          string     `json:"active_run_action,omitempty"`
}

type HostListResponse struct {
	Items                       []HostResponse `json:"items"`
	Count                       int            `json:"count"`
	BinaryAvailable             bool           `json:"binary_available"`
	BinaryPath                  string         `json:"binary_path,omitempty"`
	BinarySHA256                string         `json:"binary_sha256,omitempty"`
	Outdated                    int            `json:"outdated"`
	ScriptRunnerBinaryAvailable bool           `json:"script_runner_binary_available"`
	ScriptRunnerBinaryPath      string         `json:"script_runner_binary_path,omitempty"`
	ScriptRunnerBinarySHA256    string         `json:"script_runner_binary_sha256,omitempty"`
}

type ProcessMetricsResponse struct {
	PID        int     `json:"pid,omitempty"`
	RSSBytes   uint64  `json:"rss_bytes,omitempty"`
	HeapBytes  uint64  `json:"heap_bytes,omitempty"`
	Goroutines int     `json:"goroutines,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	CPUPercent float64 `json:"cpu_percent"`
}

type MetricsResponse struct {
	HostID    int64  `json:"host_id"`
	Name      string `json:"name"`
	Local     bool   `json:"local"`
	Available bool   `json:"available"`

	CollectedAt      *time.Time `json:"collected_at,omitempty"`
	Hostname         string     `json:"hostname,omitempty"`
	OS               string     `json:"os,omitempty"`
	Arch             string     `json:"arch,omitempty"`
	Kernel           string     `json:"kernel,omitempty"`
	Distribution     string     `json:"distribution,omitempty"`
	UptimeSeconds    float64    `json:"uptime_seconds,omitempty"`
	CPUCores         int        `json:"cpu_cores,omitempty"`
	CPUPercent       float64    `json:"cpu_percent"`
	CPUUserPercent   float64    `json:"cpu_user_percent"`
	CPUSystemPercent float64    `json:"cpu_system_percent"`
	CPUIOWaitPercent float64    `json:"cpu_iowait_percent"`
	CPUStealPercent  float64    `json:"cpu_steal_percent"`
	Load1            float64    `json:"load1"`
	Load5            float64    `json:"load5"`
	Load15           float64    `json:"load15"`

	MemTotalBytes     uint64  `json:"mem_total_bytes,omitempty"`
	MemAvailableBytes uint64  `json:"mem_available_bytes,omitempty"`
	MemUsedBytes      uint64  `json:"mem_used_bytes,omitempty"`
	MemCachedBytes    uint64  `json:"mem_cached_bytes,omitempty"`
	MemUsedPercent    float64 `json:"mem_used_percent"`
	SwapTotalBytes    uint64  `json:"swap_total_bytes,omitempty"`
	SwapUsedBytes     uint64  `json:"swap_used_bytes,omitempty"`

	DiskPath        string  `json:"disk_path,omitempty"`
	DiskTotalBytes  uint64  `json:"disk_total_bytes,omitempty"`
	DiskFreeBytes   uint64  `json:"disk_free_bytes,omitempty"`
	DiskUsedPercent float64 `json:"disk_used_percent"`

	Process ProcessMetricsResponse `json:"process"`
	Partial bool                   `json:"partial,omitempty"`
	Detail  string                 `json:"detail,omitempty"`
}

type MetricsListResponse struct {
	Items     []MetricsResponse `json:"items"`
	Count     int               `json:"count"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type PreflightResponse struct {
	Reachable   bool   `json:"reachable"`
	OS          string `json:"os,omitempty"`
	Arch        string `json:"arch,omitempty"`
	Systemd     bool   `json:"systemd"`
	Root        bool   `json:"root"`
	Sudo        bool   `json:"sudo"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Error       string `json:"error,omitempty"`
}

type HealthResponse struct {
	HostID    int64     `json:"host_id"`
	Reachable bool      `json:"reachable"`
	Error     string    `json:"error,omitempty"`
	LatencyMS int64     `json:"latency_ms,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

type HealthListResponse struct {
	Items []HealthResponse `json:"items"`
	Count int              `json:"count"`
}

type StateResponse struct {
	Hosts  HostListResponse   `json:"hosts"`
	Health HealthListResponse `json:"health"`
	Runs   RunListResponse    `json:"runs"`
}

type ActionRequest struct {
	Action    string `json:"action"`
	Component string `json:"component"`
}

type StepResponse struct {
	Name       string     `json:"name"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type RunResponse struct {
	ID                string         `json:"id"`
	HostID            int64          `json:"host_id"`
	HostName          string         `json:"host_name"`
	Action            string         `json:"action"`
	Component         string         `json:"component"`
	Status            string         `json:"status"`
	Error             string         `json:"error,omitempty"`
	LogTail           string         `json:"log_tail,omitempty"`
	Steps             []StepResponse `json:"steps"`
	StartedByUsername string         `json:"started_by_username,omitempty"`
	StartedAt         *time.Time     `json:"started_at,omitempty"`
	FinishedAt        *time.Time     `json:"finished_at,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

type RunEnvelope struct {
	Run RunResponse `json:"run"`
}

type RunListResponse struct {
	Items []RunResponse `json:"items"`
	Count int           `json:"count"`
}

type DeletedResponse struct {
	Deleted bool `json:"deleted"`
}

func wireInterfaces(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func hostResponse(host domainremotehost.Host, currentSHA256 string, scriptRunnerSHA256 ...string) HostResponse {
	runnerSHA := ""
	if len(scriptRunnerSHA256) > 0 {
		runnerSHA = scriptRunnerSHA256[0]
	}
	return HostResponse{
		ID:                       host.ID,
		Local:                    host.Local,
		Name:                     host.Name,
		Host:                     host.Host,
		SSHPort:                  host.SSHPort,
		Username:                 host.Username,
		HasSecret:                host.HasSecret,
		State:                    host.State,
		BinarySHA256:             host.BinarySHA256,
		Outdated:                 host.Outdated(currentSHA256),
		LastError:                host.LastError,
		LastSeenAt:               host.LastSeenAt,
		ScriptRunnerState:        host.ScriptRunnerState,
		ScriptRunnerBinarySHA256: host.ScriptRunnerBinarySHA256,
		ScriptRunnerOutdated:     host.ScriptRunnerInstalled() && runnerSHA != "" && host.ScriptRunnerBinarySHA256 != "" && host.ScriptRunnerBinarySHA256 != runnerSHA,
		ScriptRunnerLastError:    host.ScriptRunnerLastError,
		ScriptRunnerLastSeenAt:   host.ScriptRunnerLastSeenAt,
		WireInterfaces:           wireInterfaces(host.WireInterfaces),
		SortOrder:                host.SortOrder,
		CreatedByUser:            host.CreatedByUsername,
		CreatedAt:                host.CreatedAt,
		UpdatedAt:                host.UpdatedAt,
	}
}

func metricsResponse(metrics domainremotehost.Metrics) MetricsResponse {
	response := MetricsResponse{
		HostID:    metrics.HostID,
		Name:      metrics.Name,
		Local:     metrics.Local,
		Available: metrics.Available,
	}
	if !metrics.Available {
		return response
	}
	snapshot := metrics.Snapshot
	collected := snapshot.CollectedAt
	response.CollectedAt = &collected
	response.Hostname = snapshot.Hostname
	response.OS = snapshot.OS
	response.Arch = snapshot.Arch
	response.Kernel = snapshot.Kernel
	response.Distribution = snapshot.Distribution
	response.UptimeSeconds = snapshot.UptimeSeconds
	response.CPUCores = snapshot.CPUCores
	response.CPUPercent = snapshot.CPUPercent
	response.CPUUserPercent = snapshot.CPUUserPercent
	response.CPUSystemPercent = snapshot.CPUSystemPercent
	response.CPUIOWaitPercent = snapshot.CPUIOWaitPercent
	response.CPUStealPercent = snapshot.CPUStealPercent
	response.Load1 = snapshot.Load1
	response.Load5 = snapshot.Load5
	response.Load15 = snapshot.Load15
	response.MemTotalBytes = snapshot.MemTotalBytes
	response.MemAvailableBytes = snapshot.MemAvailableBytes
	response.MemUsedBytes = snapshot.MemUsedBytes
	response.MemCachedBytes = snapshot.MemCachedBytes
	response.MemUsedPercent = snapshot.MemUsedPercent()
	response.SwapTotalBytes = snapshot.SwapTotalBytes
	response.SwapUsedBytes = snapshot.SwapUsedBytes
	response.DiskPath = snapshot.DiskPath
	response.DiskTotalBytes = snapshot.DiskTotalBytes
	response.DiskFreeBytes = snapshot.DiskFreeBytes
	response.DiskUsedPercent = snapshot.DiskUsedPercent()
	response.Process = ProcessMetricsResponse{
		PID:        snapshot.Process.PID,
		RSSBytes:   snapshot.Process.RSSBytes,
		HeapBytes:  snapshot.Process.HeapBytes,
		Goroutines: snapshot.Process.Goroutines,
		Threads:    snapshot.Process.Threads,
		CPUPercent: snapshot.Process.CPUPercent,
	}
	response.Partial = snapshot.Partial
	response.Detail = snapshot.Detail
	return response
}

func preflightResponse(info domainremotehost.Preflight) PreflightResponse {
	return PreflightResponse{
		Reachable:   info.Reachable,
		OS:          info.OS,
		Arch:        info.Arch,
		Systemd:     info.Systemd,
		Root:        info.Root,
		Sudo:        info.Sudo,
		Fingerprint: info.Fingerprint,
		Error:       info.Error,
	}
}

func healthResponse(health domainremotehost.Health) HealthResponse {
	return HealthResponse{
		HostID:    health.HostID,
		Reachable: health.Reachable,
		Error:     health.Error,
		LatencyMS: health.LatencyMS,
		CheckedAt: health.CheckedAt,
	}
}

func runResponse(run domainremotehost.Run) RunResponse {
	steps := make([]StepResponse, 0, len(run.Steps))
	for _, step := range run.Steps {
		steps = append(steps, StepResponse{
			Name:       step.Name,
			Title:      step.Title,
			Status:     step.Status,
			Error:      step.Error,
			StartedAt:  step.StartedAt,
			FinishedAt: step.FinishedAt,
		})
	}
	return RunResponse{
		ID:                run.ID,
		HostID:            run.HostID,
		HostName:          run.HostName,
		Action:            run.Action,
		Component:         run.Component,
		Status:            run.Status,
		Error:             run.Error,
		LogTail:           run.LogTail,
		Steps:             steps,
		StartedByUsername: run.StartedByUsername,
		StartedAt:         run.StartedAt,
		FinishedAt:        run.FinishedAt,
		CreatedAt:         run.CreatedAt,
		UpdatedAt:         run.UpdatedAt,
	}
}
