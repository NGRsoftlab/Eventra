package genapi

import (
	"encoding/json"
	"fmt"
	"time"

	"epsgen/internal/config"
)

type Config struct {
	Name             string                        `json:"-"`
	Duration         string                        `json:"duration"`
	MaxEvents        uint64                        `json:"max_events"`
	Repeat           bool                          `json:"repeat"`
	TemplateName     string                        `json:"-"`
	TemplatePath     string                        `json:"-"`
	TemplateBody     string                        `json:"-"`
	SourceTemplates  map[string][]string           `json:"-"`
	PlaceholderCache config.PlaceholderCacheConfig `json:"placeholder_cache"`
	Sources          []SourceConfig                `json:"sources"`
	TLS              config.TLSConfig              `json:"tls"`
	NetFlow          config.NetFlowConfig          `json:"-"`
	Thresholds       *Thresholds                   `json:"thresholds,omitempty"`
	Schedule         *Schedule                     `json:"schedule,omitempty"`
}

type Thresholds struct {
	MinThroughputPct float64 `json:"min_throughput_pct,omitempty"`
	MaxErrorRatePct  float64 `json:"max_error_rate_pct,omitempty"`
	MaxDropRatePct   float64 `json:"max_drop_rate_pct,omitempty"`
}

type Schedule struct {
	Windows []ScheduleWindow `json:"windows,omitempty"`
}

type ScheduleWindow struct {
	Start     string `json:"start"`
	End       string `json:"end"`
	TargetEPS int    `json:"target_eps"`
	TZ        string `json:"tz,omitempty"`
}

type Verdict struct {
	Passed     bool     `json:"passed"`
	Violations []string `json:"violations,omitempty"`
}

type StartOptions struct {
	RuntimeID      string
	Workers        int
	RampUp         time.Duration
	AdaptivePacing bool
	ExecutorHostID int64
	Epoch          int64
}

type Status struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Config        Config         `json:"config"`
	Target        string         `json:"target"`
	PlannedRate   float64        `json:"planned_rate"`
	Duration      string         `json:"duration"`
	TemplateName  string         `json:"template_name,omitempty"`
	Sources       int            `json:"sources"`
	Workers       int            `json:"workers"`
	Running       bool           `json:"running"`
	Generated     uint64         `json:"generated"`
	Sent          uint64         `json:"sent"`
	Dropped       uint64         `json:"dropped,omitempty"`
	Errors        uint64         `json:"errors"`
	LastError     string         `json:"last_error,omitempty"`
	RuntimeHealth string         `json:"runtime_health,omitempty"`
	StopReason    string         `json:"stop_reason,omitempty"`
	Epoch         int64          `json:"epoch,omitempty"`
	ErrorSamples  []ErrorSample  `json:"error_samples,omitempty"`
	ErrorSummary  []ErrorSummary `json:"error_summary,omitempty"`
	StartedAt     time.Time      `json:"started_at"`
	StoppedAt     time.Time      `json:"stopped_at,omitempty"`
	ObservedAt    time.Time      `json:"-"`

	ExecutorHostID   int64  `json:"executor_host_id,omitempty"`
	ExecutorHostName string `json:"executor_host_name,omitempty"`
}

type configJSON struct {
	Duration         string                  `json:"duration,omitempty"`
	MaxEvents        uint64                  `json:"max_events,omitempty"`
	Repeat           bool                    `json:"repeat,omitempty"`
	Sources          []SourceConfig          `json:"sources,omitempty"`
	PlaceholderCache *placeholderCacheConfig `json:"placeholder_cache,omitempty"`
	TLS              *tlsConfigJSON          `json:"tls,omitempty"`
	Thresholds       *Thresholds             `json:"thresholds,omitempty"`
	Schedule         *Schedule               `json:"schedule,omitempty"`
}

type placeholderCacheConfig struct {
	Mode     string `json:"mode,omitempty"`
	PoolSize int    `json:"pool_size,omitempty"`
}

type tlsConfigJSON struct {
	Enabled            bool   `json:"enabled,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
	ServerName         string `json:"server_name,omitempty"`
}

func (cfg Config) MarshalJSON() ([]byte, error) {
	wire := configJSON{
		Duration:   cfg.Duration,
		MaxEvents:  cfg.MaxEvents,
		Repeat:     cfg.Repeat,
		Sources:    cfg.Sources,
		Thresholds: cfg.Thresholds,
		Schedule:   cfg.Schedule,
	}
	if !isZeroPlaceholderCacheConfig(cfg.PlaceholderCache) {
		wire.PlaceholderCache = &placeholderCacheConfig{
			Mode:     cfg.PlaceholderCache.Mode,
			PoolSize: cfg.PlaceholderCache.PoolSize,
		}
	}
	if !cfg.TLS.IsZero() {
		wire.TLS = &tlsConfigJSON{
			Enabled:            cfg.TLS.Enabled,
			InsecureSkipVerify: cfg.TLS.InsecureSkipVerify,
			ServerName:         cfg.TLS.ServerName,
		}
	}
	return json.Marshal(wire)
}

func isZeroPlaceholderCacheConfig(cache config.PlaceholderCacheConfig) bool {
	return cache.Mode == "" && cache.PoolSize == 0
}

func EvaluateSLA(status Status, thresholds Thresholds) Verdict {
	verdict := Verdict{Passed: true}
	durationSec := status.StoppedAt.Sub(status.StartedAt).Seconds()
	if !status.StoppedAt.IsZero() && durationSec > 0 && thresholds.MinThroughputPct > 0 && status.PlannedRate > 0 {
		achieved := float64(status.Sent) / durationSec
		minRequired := status.PlannedRate * thresholds.MinThroughputPct / 100
		if achieved < minRequired {
			verdict.Passed = false
			verdict.Violations = append(verdict.Violations,
				fmt.Sprintf("throughput %.2f/s below %.1f%% of planned %g/s", achieved, thresholds.MinThroughputPct, status.PlannedRate))
		}
	}
	if thresholds.MaxErrorRatePct > 0 && status.Sent+status.Errors > 0 {
		rate := 100 * float64(status.Errors) / float64(status.Sent+status.Errors)
		if rate > thresholds.MaxErrorRatePct {
			verdict.Passed = false
			verdict.Violations = append(verdict.Violations,
				fmt.Sprintf("error rate %.2f%% exceeds %.2f%%", rate, thresholds.MaxErrorRatePct))
		}
	}
	if thresholds.MaxDropRatePct > 0 && status.Sent+status.Dropped > 0 {
		rate := 100 * float64(status.Dropped) / float64(status.Sent+status.Dropped)
		if rate > thresholds.MaxDropRatePct {
			verdict.Passed = false
			verdict.Violations = append(verdict.Violations,
				fmt.Sprintf("drop rate %.2f%% exceeds %.2f%%", rate, thresholds.MaxDropRatePct))
		}
	}
	return verdict
}

func PlannedRate(cfg Config) float64 {
	if rate := SourcesRate(cfg.Sources); rate > 0 {
		return rate
	}
	return 0
}

func LoadJobConfigFromConfig(cfg Config) LoadJobConfig {
	sources := append([]SourceConfig(nil), cfg.Sources...)
	return LoadJobConfig{
		Duration:         cfg.Duration,
		Repeat:           cfg.Repeat,
		PlaceholderCache: cfg.PlaceholderCache,
		TLS:              cfg.TLS,
		Sources:          sources,
	}
}
