package loadjob

import (
	"sort"
	"strings"
	"time"

	"epsgen/internal/executor"
)

type Segment struct {
	ID           int64
	JobID        int64
	RuntimeJobID string
	Slot         int
	Epoch        int64
	HostID       int64
	HostName     string
	PlannedRate  float64
	Generated    uint64
	Sent         uint64
	Dropped      uint64
	Errors       uint64
	StopReason   string
	StartedAt    time.Time
	StoppedAt    time.Time
}

type SegmentTotals struct {
	Generated uint64
	Sent      uint64
	Dropped   uint64
	Errors    uint64
	Hosts     []string
}

func (t SegmentTotals) AddTo(status executor.Status) executor.Status {
	status.Generated += t.Generated
	status.Sent += t.Sent
	status.Dropped += t.Dropped
	status.Errors += t.Errors
	return status
}

func SegmentOf(slice Slice, runtimeJobID string, hostName string, status executor.Status, reason string, at time.Time) Segment {
	stoppedAt := status.StoppedAt
	if stoppedAt.IsZero() {
		stoppedAt = at
	}
	startedAt := status.StartedAt
	if startedAt.IsZero() {
		startedAt = stoppedAt
	}
	return Segment{
		JobID:        slice.JobID,
		RuntimeJobID: runtimeJobID,
		Slot:         slice.Slot,
		Epoch:        slice.Epoch,
		HostID:       slice.HostID,
		HostName:     hostName,
		PlannedRate:  slice.Rate,
		Generated:    status.Generated,
		Sent:         status.Sent,
		Dropped:      status.Dropped,
		Errors:       status.Errors,
		StopReason:   FirstNonEmpty(status.StopReason, reason),
		StartedAt:    startedAt,
		StoppedAt:    stoppedAt,
	}
}

func MergeHostNames(groups ...[]string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, group := range groups {
		for _, name := range group {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}
