package genapi

import (
	"errors"
	"slices"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/hostmetrics"
)

var ErrAssignmentNotFound = errors.New("assignment not found")

type StartRequest struct {
	ID               string                        `json:"id"`
	RuntimeID        string                        `json:"runtime_id,omitempty"`
	Name             string                        `json:"name"`
	Target           config.TargetConfig           `json:"target"`
	Sources          []SourceConfig                `json:"sources"`
	TemplateBody     string                        `json:"template_body"`
	SourceTemplates  map[string][]string           `json:"source_templates"`
	PlaceholderCache config.PlaceholderCacheConfig `json:"placeholder_cache"`
	Workers          int                           `json:"workers,omitempty"`
	Schedule         *Schedule                     `json:"schedule,omitempty"`
	PlannedTotalEPS  float64                       `json:"planned_total_eps,omitempty"`
	RampUpMS         int64                         `json:"ramp_up_ms,omitempty"`
	AdaptivePacing   bool                          `json:"adaptive_pacing,omitempty"`
	Epoch            int64                         `json:"epoch,omitempty"`
	MaxEvents        uint64                        `json:"max_events,omitempty"`
	Lease            *Lease                        `json:"lease,omitempty"`
}

type WorkerStatus struct {
	ID           string             `json:"id"`
	InstanceID   string             `json:"instance_id"`
	StartedAt    time.Time          `json:"started_at"`
	Capabilities WorkerCapabilities `json:"capabilities"`
	Lease        *LeaseStatus       `json:"lease,omitempty"`
	LeaseNonce   string             `json:"lease_nonce,omitempty"`
	Assignments  []AssignmentStatus `json:"assignments"`
}

type WorkerCapabilities struct {
	Protocols      []string `json:"protocols,omitempty"`
	Transports     []string `json:"transports,omitempty"`
	Features       []string `json:"features,omitempty"`
	WireInterfaces []string `json:"wire_interfaces,omitempty"`
}

func (c WorkerCapabilities) Supports(feature string) bool {
	for _, item := range c.Features {
		if item == feature {
			return true
		}
	}
	return false
}

func (c WorkerCapabilities) MissingWireInterface(sources []SourceConfig) (string, bool) {
	for _, source := range sources {
		kind := strings.ToLower(strings.TrimSpace(source.Type))
		var name string
		switch kind {
		case "wire":
			name = strings.TrimSpace(source.Wire.Interface)
		case "wireload":
			name = strings.TrimSpace(source.WireLoad.Interface)
		default:
			continue
		}
		if !slices.Contains(c.WireInterfaces, name) {
			return name, true
		}
	}
	return "", false
}

type AssignmentStatus struct {
	ID           string         `json:"id"`
	RuntimeID    string         `json:"runtime_id,omitempty"`
	Name         string         `json:"name"`
	Running      bool           `json:"running"`
	Target       string         `json:"target"`
	Protocol     string         `json:"protocol"`
	Transport    string         `json:"transport"`
	Workers      int            `json:"workers"`
	Rate         float64        `json:"rate"`
	Sources      int            `json:"sources"`
	Generated    uint64         `json:"generated"`
	Sent         uint64         `json:"sent"`
	Dropped      uint64         `json:"dropped,omitempty"`
	Errors       uint64         `json:"errors"`
	LastError    string         `json:"last_error,omitempty"`
	ErrorSamples []ErrorSample  `json:"error_samples,omitempty"`
	ErrorSummary []ErrorSummary `json:"error_summary,omitempty"`
	Health       string         `json:"health,omitempty"`
	Epoch        int64          `json:"epoch,omitempty"`
	StopReason   string         `json:"stop_reason,omitempty"`
	StartedAt    time.Time      `json:"started_at"`
	StoppedAt    time.Time      `json:"stopped_at,omitempty"`
}

type GenerationStats struct {
	ID        string        `json:"id"`
	RuntimeID string        `json:"runtime_id,omitempty"`
	Name      string        `json:"name"`
	Target    string        `json:"target"`
	Protocol  string        `json:"protocol"`
	Transport string        `json:"transport"`
	Running   bool          `json:"running"`
	Stats     StatsSnapshot `json:"stats"`
}

type Telemetry struct {
	Worker WorkerStatus         `json:"worker"`
	Stats  []GenerationStats    `json:"stats,omitempty"`
	Host   hostmetrics.Snapshot `json:"host"`
}
