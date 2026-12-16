package loadjob

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

type State struct {
	UpdatedAt          time.Time
	Jobs               []domainloadjob.Summary
	Orchestration      orchestrator.Status
	GeneratorAvailable bool
}

type Totals struct {
	Generated   uint64
	Sent        uint64
	Dropped     uint64
	Errors      uint64
	TotalJobs   int
	RunningJobs int
	Sources     int
}

type ErrorRow struct {
	JobID         int64
	JobName       string
	State         string
	Target        string
	TargetDetails []string
	TotalErrors   uint64
	LastError     string
	UpdatedAt     string
	ErrorSummary  []executor.ErrorSummary
}

type Overview struct {
	UpdatedAt          time.Time
	PlannedRate        float64
	ActualEPS          int
	Workers            int
	Totals             Totals
	Errors             []ErrorRow
	GeneratorAvailable bool
}

func (s *Service) State(ctx context.Context) (State, error) {
	summaries, err := s.Summaries(ctx)
	if err != nil {
		return State{}, err
	}
	now := time.Now().UTC()
	status := s.orchestrationStatus(now)
	return State{
		UpdatedAt:          now,
		Jobs:               summaries,
		Orchestration:      status,
		GeneratorAvailable: s.runtime.Available(),
	}, nil
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	summaries, err := s.Summaries(ctx)
	if err != nil {
		return Overview{}, err
	}
	now := time.Now().UTC()
	status := s.orchestrationStatus(now)

	totals := Totals{TotalJobs: len(summaries)}
	rows := make([]ErrorRow, 0)
	for _, job := range summaries {
		totals.Generated += job.Generated
		totals.Sent += job.Sent
		totals.Dropped += job.Dropped
		totals.Errors += job.Errors
		totals.Sources += job.Sources
		if job.Running {
			totals.RunningJobs++
		}
		if len(job.ErrorSummary) > 0 || job.Errors > 0 || job.LastError != "" {
			rows = append(rows, ErrorRow{
				JobID:         job.ID,
				JobName:       job.Name,
				State:         job.State,
				Target:        job.Target,
				TargetDetails: job.TargetDetails,
				TotalErrors:   job.Errors,
				LastError:     job.LastError,
				UpdatedAt:     job.UpdatedAt,
				ErrorSummary:  job.ErrorSummary,
			})
		}
	}
	return Overview{
		UpdatedAt:          now,
		PlannedRate:        status.Usage.TotalRate,
		ActualEPS:          status.Usage.ActualEPS,
		Workers:            status.Usage.Workers,
		Totals:             totals,
		Errors:             rows,
		GeneratorAvailable: s.runtime.Available(),
	}, nil
}

func (s *Service) RuntimeStatuses() []executor.Status {
	return s.runtime.Statuses()
}

func (s *Service) Executors() []domainloadjob.ExecutorOption {
	options := s.runtime.Executors()
	if options == nil {
		return []domainloadjob.ExecutorOption{}
	}
	return options
}

func (s *Service) OrchestrationStatus() orchestrator.Status {
	return s.orchestrationStatus(time.Now().UTC())
}

func (s *Service) orchestrationStatus(now time.Time) orchestrator.Status {
	status := s.planner.Status(s.runtime.Statuses())
	s.rates.Apply(&status, now)
	return status
}

func (s *Service) persistRun(ctx context.Context, job domainloadjob.Job, status executor.Status) {
	if job.ID == 0 || strings.TrimSpace(status.ID) == "" {
		return
	}
	totals, err := s.repo.SegmentTotals(ctx, []string{status.ID})
	if err != nil {
		totals = nil
	}
	closed := totals[status.ID]
	status = closed.AddTo(status)
	hosts := domainloadjob.MergeHostNames(closed.Hosts, s.sliceHostNames(ctx, job, status))
	startedAt := status.StartedAt
	if startedAt.IsZero() && job.StartedAt != nil {
		startedAt = *job.StartedAt
	}
	stoppedAt := status.StoppedAt
	if stoppedAt.IsZero() {
		stoppedAt = time.Now().UTC()
	}
	run := domainloadjob.Run{
		LoadJobID:      job.ID,
		RuntimeJobID:   status.ID,
		PlannedRate:    status.PlannedRate,
		Generated:      status.Generated,
		Sent:           status.Sent,
		Dropped:        status.Dropped,
		Errors:         status.Errors,
		LastError:      status.LastError,
		Hosts:          hosts,
		StartedAt:      startedAt,
		StoppedAt:      stoppedAt,
		ErrorBreakdown: domainloadjob.RunErrors(status.ErrorSummary),
	}
	if cfg, err := job.Configuration(); err == nil && cfg.Thresholds != nil {
		verdict := executor.EvaluateSLA(executor.Status{
			PlannedRate: run.PlannedRate,
			Generated:   run.Generated,
			Sent:        run.Sent,
			Dropped:     run.Dropped,
			Errors:      run.Errors,
			StartedAt:   run.StartedAt,
			StoppedAt:   run.StoppedAt,
		}, *cfg.Thresholds)
		if raw, err := json.Marshal(verdict); err == nil {
			run.Verdict = raw
		}
	}
	if _, err := s.repo.InsertRun(ctx, run); err != nil {
		if !errors.Is(err, domain.ErrAlreadyExists) && !errors.Is(err, domain.ErrUnavailable) {
			log.Printf("persist load job run: %v", err)
		}
	}
}
