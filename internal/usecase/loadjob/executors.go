package loadjob

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"

	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
)

type runtimeSnapshot struct {
	statuses []executor.Status
	slices   map[int64][]domainloadjob.Slice
	segments map[string]domainloadjob.SegmentTotals
}

func (s *Service) snapshot() runtimeSnapshot {
	return runtimeSnapshot{statuses: s.runtime.Statuses()}
}

func (s *Service) jobSnapshot(ctx context.Context, job domainloadjob.Job) runtimeSnapshot {
	snap := s.snapshot()
	snap.slices = map[int64][]domainloadjob.Slice{job.ID: s.slicesOf(ctx, job.ID)}
	snap.segments = s.segmentTotals(ctx, []domainloadjob.Job{job})
	return snap
}

func (s *Service) segmentTotals(ctx context.Context, jobs []domainloadjob.Job) map[string]domainloadjob.SegmentTotals {
	ids := make([]string, 0, len(jobs))
	for _, job := range jobs {
		if job.State == domainloadjob.StateRunning && job.RuntimeJobID != "" {
			ids = append(ids, job.RuntimeJobID)
		}
	}
	totals, err := s.repo.SegmentTotals(ctx, ids)
	if err != nil {
		return nil
	}
	return totals
}

func (s *Service) sliceHostNames(ctx context.Context, job domainloadjob.Job, status executor.Status) []string {
	slices := s.slicesOf(ctx, job.ID)
	names := make([]string, 0, len(slices)+1)
	for _, slice := range slices {
		names = append(names, s.executorLabel(slice.HostID))
	}
	if len(slices) == 0 && strings.TrimSpace(status.ExecutorHostName) != "" {
		names = append(names, status.ExecutorHostName)
	}
	return names
}

func (r runtimeSnapshot) jobStatuses(job domainloadjob.Job) []executor.Status {
	desired := r.slices[job.ID]
	if len(desired) == 0 {
		return r.owned(job.RuntimeJobID)
	}
	result := make([]executor.Status, 0, len(desired))
	for _, slice := range desired {
		if slice.State == domainloadjob.SliceDone {
			continue
		}
		if status, ok := findStatus(r.statuses, slice.RuntimeID, slice.HostID); ok {
			result = append(result, status)
		}
	}
	sortSlices(result)
	return result
}

func (r runtimeSnapshot) owned(base string) []executor.Status {
	result := make([]executor.Status, 0, len(r.statuses))
	for _, item := range r.statuses {
		if domainloadjob.OwnsRuntimeID(base, item.ID) {
			result = append(result, item)
		}
	}
	sortSlices(result)
	return result
}

func sortSlices(items []executor.Status) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].ExecutorHostID != items[j].ExecutorHostID {
			return items[i].ExecutorHostID < items[j].ExecutorHostID
		}
		return items[i].ID < items[j].ID
	})
}

func (s *Service) runtimeStatus(job domainloadjob.Job, snap runtimeSnapshot) (executor.Status, []executor.Status, bool) {
	slices := snap.jobStatuses(job)
	if len(slices) == 0 {
		return executor.Status{}, nil, false
	}
	merged := domainloadjob.MergeStatuses(slices)
	merged.ID = job.RuntimeJobID
	return merged, slices, true
}

func (s *Service) executorReachable(job domainloadjob.Job) bool {
	_, err := job.Policy().Targets(s.runtime.Nodes())
	return err == nil
}

func (s *Service) executorLabel(hostID int64) string {
	if hostID <= 0 {
		return domainloadjob.BuiltinExecutorName
	}
	if name := strings.TrimSpace(s.runtime.ExecutorName(hostID)); name != "" {
		return name
	}
	return "executor #" + strconv.FormatInt(hostID, 10)
}

func (s *Service) executorHosts(job domainloadjob.Job, slices []executor.Status) []string {
	if !job.Policy().Spread {
		return nil
	}
	if len(slices) > 0 {
		return domainloadjob.ExecutorHostNames(slices)
	}
	targets, err := job.Policy().Targets(s.runtime.Nodes())
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(targets))
	for _, host := range targets {
		names = append(names, s.executorLabel(host))
	}
	sort.Strings(names)
	return names
}

func (s *Service) stopJobRuntime(ctx context.Context, job domainloadjob.Job) (executor.Status, []string, error) {
	statuses := s.runtime.Statuses()
	ids := []string{job.RuntimeJobID}
	if slices := s.slicesOf(ctx, job.ID); len(slices) > 0 {
		for _, slice := range slices {
			ids = append(ids, slice.RuntimeID)
		}
		merged, err := s.stopSlices(ctx, job, slices, statuses)
		return merged, ids, err
	}
	legacy := runtimeSnapshot{statuses: statuses}.owned(job.RuntimeJobID)
	collected := make([]executor.Status, 0, len(legacy))
	var firstErr error
	for _, slice := range legacy {
		ids = append(ids, slice.ID)
		status, err := s.stopWithin(ctx, stopTimeout, slice.ExecutorHostID, slice.ID)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", s.executorLabel(slice.ExecutorHostID), err)
			}
			collected = append(collected, slice)
			continue
		}
		collected = append(collected, status)
	}
	merged := domainloadjob.MergeStatuses(collected)
	merged.ID = job.RuntimeJobID
	merged.Running = false
	return merged, ids, firstErr
}

func (s *Service) releaseSlices(ctx context.Context, job domainloadjob.Job, kind string, reason string) {
	if len(s.slicesOf(ctx, job.ID)) == 0 {
		return
	}
	if err := s.repo.SaveSlices(ctx, job.ID, nil, []domainloadjob.PlacementEvent{jobEvent(job, kind, s.now(), reason)}, nil); err != nil {
		log.Printf("loadjob: %q release slices: %v", job.Name, err)
	}
}
