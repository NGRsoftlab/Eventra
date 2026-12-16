package hostmetrics

import (
	"os"
	"runtime"
	"sync"
	"time"
)

const DefaultInterval = time.Second

type Process struct {
	PID        int     `json:"pid,omitempty"`
	RSSBytes   uint64  `json:"rss_bytes,omitempty"`
	HeapBytes  uint64  `json:"heap_bytes,omitempty"`
	Goroutines int     `json:"goroutines,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	CPUPercent float64 `json:"cpu_percent"`
}

type Snapshot struct {
	CollectedAt      time.Time `json:"collected_at"`
	Hostname         string    `json:"hostname,omitempty"`
	OS               string    `json:"os"`
	Arch             string    `json:"arch"`
	Kernel           string    `json:"kernel,omitempty"`
	Distribution     string    `json:"distribution,omitempty"`
	UptimeSeconds    float64   `json:"uptime_seconds,omitempty"`
	CPUCores         int       `json:"cpu_cores"`
	CPUPercent       float64   `json:"cpu_percent"`
	CPUUserPercent   float64   `json:"cpu_user_percent"`
	CPUSystemPercent float64   `json:"cpu_system_percent"`
	CPUIOWaitPercent float64   `json:"cpu_iowait_percent"`
	CPUStealPercent  float64   `json:"cpu_steal_percent"`
	Load1            float64   `json:"load1"`
	Load5            float64   `json:"load5"`
	Load15           float64   `json:"load15"`

	MemTotalBytes     uint64 `json:"mem_total_bytes"`
	MemAvailableBytes uint64 `json:"mem_available_bytes"`
	MemUsedBytes      uint64 `json:"mem_used_bytes"`
	MemCachedBytes    uint64 `json:"mem_cached_bytes,omitempty"`
	SwapTotalBytes    uint64 `json:"swap_total_bytes,omitempty"`
	SwapUsedBytes     uint64 `json:"swap_used_bytes,omitempty"`

	DiskPath       string `json:"disk_path,omitempty"`
	DiskTotalBytes uint64 `json:"disk_total_bytes,omitempty"`
	DiskFreeBytes  uint64 `json:"disk_free_bytes,omitempty"`

	Process Process `json:"process"`
	Partial bool    `json:"partial,omitempty"`
	Detail  string  `json:"detail,omitempty"`
}

func (s Snapshot) Empty() bool {
	return s.CollectedAt.IsZero()
}

func (s Snapshot) MemUsedPercent() float64 {
	if s.MemTotalBytes == 0 {
		return 0
	}
	return float64(s.MemUsedBytes) / float64(s.MemTotalBytes) * 100
}

func (s Snapshot) DiskUsedPercent() float64 {
	if s.DiskTotalBytes == 0 {
		return 0
	}
	return float64(s.DiskTotalBytes-s.DiskFreeBytes) / float64(s.DiskTotalBytes) * 100
}

type cpuSample struct {
	taken  bool
	total  float64
	idle   float64
	user   float64
	system float64
	iowait float64
	steal  float64
}

type procSample struct {
	taken   bool
	at      time.Time
	seconds float64
}

type Collector struct {
	mu       sync.Mutex
	interval time.Duration
	last     Snapshot
	lastAt   time.Time
	prevCPU  cpuSample
	prevProc procSample
}

func NewCollector() *Collector {
	return NewCollectorWithInterval(DefaultInterval)
}

func NewCollectorWithInterval(interval time.Duration) *Collector {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Collector{interval: interval}
}

func (c *Collector) Collect() Snapshot {
	if c == nil {
		return Snapshot{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !c.lastAt.IsZero() && now.Sub(c.lastAt) < c.interval {
		return c.last
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	snapshot := Snapshot{
		CollectedAt: now.UTC(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CPUCores:    runtime.NumCPU(),
		Process: Process{
			PID:        os.Getpid(),
			HeapBytes:  mem.HeapAlloc,
			Goroutines: runtime.NumGoroutine(),
		},
	}
	if name, err := os.Hostname(); err == nil {
		snapshot.Hostname = name
	}
	c.fill(&snapshot, now)

	c.last = snapshot
	c.lastAt = now
	return snapshot
}

func percent(delta float64, total float64) float64 {
	if total <= 0 || delta <= 0 {
		return 0
	}
	value := delta / total * 100
	if value > 100 {
		return 100
	}
	return value
}
