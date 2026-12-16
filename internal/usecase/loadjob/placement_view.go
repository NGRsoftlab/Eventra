package loadjob

import (
	"context"
	"errors"
	"sort"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

func (s *Service) Placement(ctx context.Context, jobID int64) (domainloadjob.PlacementOverview, error) {
	now := s.now()
	overview := domainloadjob.PlacementOverview{GeneratedAt: now}
	jobs, err := s.repo.List(ctx)
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return overview, err
	}
	grouped, err := s.slicesByJob(ctx)
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return overview, err
	}
	statuses := s.runtime.Statuses()
	actual := map[string]float64{}
	for _, reservation := range s.orchestrationStatus(now).Reservations {
		actual[statusKey(reservation.ID, reservation.ExecutorHostID)] = float64(reservation.ActualEPS)
	}
	totals := s.segmentTotals(ctx, jobs)
	nodes := s.nodeViews(ctx, now)

	for _, job := range jobs {
		slices := grouped[job.ID]
		if job.State != domainloadjob.StateRunning && len(slices) == 0 {
			continue
		}
		item := domainloadjob.PlacementJob{
			ID:           job.ID,
			Name:         job.Name,
			Mode:         job.ExecutorMode,
			RuntimeJobID: job.RuntimeJobID,
			State:        job.State,
			Closed:       totals[job.RuntimeJobID],
		}
		if cfg, err := job.Configuration(); err == nil {
			item.TotalRate = executor.PlannedRate(cfg)
		}
		for _, slice := range slices {
			view := domainloadjob.PlacementSlice{
				Slot:      slice.Slot,
				RuntimeID: slice.RuntimeID,
				HostID:    slice.HostID,
				HostName:  s.executorLabel(slice.HostID),
				State:     slice.State,
				Epoch:     slice.Epoch,
				Rate:      slice.Rate,
				UpdatedAt: slice.UpdatedAt,
				ActualEPS: actual[statusKey(slice.RuntimeID, slice.HostID)],
			}
			if status, ok := findStatus(statuses, slice.RuntimeID, slice.HostID); ok {
				view.Running = status.Running
				view.StopReason = status.StopReason
				view.Sent = status.Sent
				view.Errors = status.Errors
			}
			item.ActualEPS += view.ActualEPS
			item.Slices = append(item.Slices, view)
			node, ok := nodes[slice.HostID]
			if !ok {
				node = &domainloadjob.PlacementNode{HostID: slice.HostID, Name: s.executorLabel(slice.HostID),
					FencedAt: s.runtime.FencedAt(slice.HostID)}
				nodes[slice.HostID] = node
			}
			if slice.State == domainloadjob.SliceRunning {
				node.Slices++
				node.PlannedEPS += slice.Rate
				node.ActualEPS += view.ActualEPS
			}
		}
		overview.Jobs = append(overview.Jobs, item)
	}
	sort.Slice(overview.Jobs, func(i, j int) bool { return overview.Jobs[i].Name < overview.Jobs[j].Name })

	for _, node := range nodes {
		overview.Nodes = append(overview.Nodes, *node)
	}
	sort.Slice(overview.Nodes, func(i, j int) bool { return overview.Nodes[i].HostID < overview.Nodes[j].HostID })

	events, err := s.repo.PlacementEvents(ctx, jobID, domainloadjob.PlacementEventLimit)
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return overview, err
	}
	overview.Events = events
	return overview, nil
}

func (s *Service) PlacementAlerts(ctx context.Context) domainloadjob.PlacementAlerts {
	views := s.nodeViews(ctx, s.now())
	nodes := make([]domainloadjob.PlacementNode, 0, len(views))
	for _, node := range views {
		nodes = append(nodes, *node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].HostID < nodes[j].HostID })
	return domainloadjob.SummarizeNodes(nodes)
}

func (s *Service) nodeViews(ctx context.Context, now time.Time) map[int64]*domainloadjob.PlacementNode {
	drained := s.drainedNodes(ctx)
	nodes := map[int64]*domainloadjob.PlacementNode{}
	for _, health := range s.runtime.Nodes() {
		quarantined, healthySince, unhealthySince := s.placement.nodeState(health.HostID)
		nodes[health.HostID] = &domainloadjob.PlacementNode{
			HostID:           health.HostID,
			Name:             s.executorLabel(health.HostID),
			Healthy:          health.Healthy,
			Fenceable:        health.Fenceable,
			Resizable:        health.Resizable,
			Quarantined:      quarantined.After(now),
			QuarantinedUntil: quarantined,
			Draining:         !drained[health.HostID].IsZero(),
			DrainedAt:        drained[health.HostID],
			HealthySince:     healthySince,
			UnhealthySince:   unhealthySince,
			FencedAt:         s.runtime.FencedAt(health.HostID),
			Lease:            health.Lease,
		}
	}
	return nodes
}

func (s *Service) ExecutorLabel(hostID int64) string {
	return s.executorLabel(hostID)
}
