package loadjob

import (
	"time"

	"epsgen/internal/executor"
)

const PlacementEventLimit = 200

type PlacementNode struct {
	HostID           int64
	Name             string
	Healthy          bool
	Fenceable        bool
	Resizable        bool
	Quarantined      bool
	QuarantinedUntil time.Time
	Draining         bool
	DrainedAt        time.Time
	HealthySince     time.Time
	UnhealthySince   time.Time
	FencedAt         time.Time
	Lease            *executor.LeaseStatus
	Slices           int
	PlannedEPS       float64
	ActualEPS        float64
}

type PlacementSlice struct {
	Slot       int
	RuntimeID  string
	HostID     int64
	HostName   string
	State      string
	Epoch      int64
	Rate       float64
	ActualEPS  float64
	Running    bool
	StopReason string
	Sent       uint64
	Errors     uint64
	UpdatedAt  time.Time
}

type PlacementJob struct {
	ID           int64
	Name         string
	Mode         string
	RuntimeJobID string
	State        string
	TotalRate    float64
	ActualEPS    float64
	Slices       []PlacementSlice
	Closed       SegmentTotals
}

type PlacementOverview struct {
	GeneratedAt time.Time
	Nodes       []PlacementNode
	Jobs        []PlacementJob
	Events      []PlacementEvent
}

const (
	AlertOffline     = "offline"
	AlertQuarantined = "quarantined"
)

type PlacementAlert struct {
	HostID int64
	Name   string
	Reason string
}

type PlacementAlerts struct {
	Total  int
	Usable int
	Alerts []PlacementAlert
}

func SummarizeNodes(nodes []PlacementNode) PlacementAlerts {
	summary := PlacementAlerts{Total: len(nodes)}
	for _, node := range nodes {
		switch {
		case node.Draining:
		case !node.Healthy:
			summary.Alerts = append(summary.Alerts, PlacementAlert{HostID: node.HostID, Name: node.Name, Reason: AlertOffline})
		case node.Quarantined:
			summary.Alerts = append(summary.Alerts, PlacementAlert{HostID: node.HostID, Name: node.Name, Reason: AlertQuarantined})
		default:
			summary.Usable++
		}
	}
	return summary
}
