package orchestrator

import (
	"sync"
	"time"

	"epsgen/internal/executor"
)

type Usage struct {
	RunningLoadJobs int     `json:"running_load_jobs"`
	LoadJobs        int     `json:"load_jobs"`
	TotalRate       float64 `json:"total_rate"`
	ActualEPS       int     `json:"actual_eps"`
	Workers         int     `json:"workers"`
}

type Settings struct {
	RampUp         time.Duration `json:"ramp_up" swaggertype:"integer"`
	AdaptivePacing bool          `json:"adaptive_pacing"`
}

type Reservation struct {
	Kind             string    `json:"kind"`
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	State            string    `json:"state"`
	ExecutorHostID   int64     `json:"executor_host_id,omitempty"`
	ExecutorHostName string    `json:"executor_host_name,omitempty"`
	Rate             float64   `json:"rate"`
	ActualEPS        int       `json:"actual_eps"`
	RatePerWorker    float64   `json:"rate_per_worker"`
	Workers          int       `json:"workers"`
	Sources          int       `json:"sources"`
	Generated        uint64    `json:"generated"`
	Sent             uint64    `json:"sent"`
	Dropped          uint64    `json:"dropped,omitempty"`
	Errors           uint64    `json:"errors"`
	LastError        string    `json:"last_error,omitempty"`
	StartedAt        time.Time `json:"started_at,omitempty"`
	ObservedAt       time.Time `json:"-"`
}

type Status struct {
	Settings     Settings      `json:"settings"`
	Usage        Usage         `json:"usage"`
	Reservations []Reservation `json:"reservations"`
}

type Request struct {
	Kind    string
	ID      string
	Name    string
	Rate    float64
	Burst   int
	Sources int
	RampUp  time.Duration

	AdaptivePacing bool
}

type Service struct {
	mu       sync.Mutex
	settings Settings
}

func New() *Service {
	return &Service{}
}

func (s *Service) UpdateSettings(settings Settings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.RampUp = settings.RampUp
	s.settings.AdaptivePacing = settings.AdaptivePacing
	return s.settings, nil
}

func (s *Service) WithAdmission(generators []executor.Status, req Request, start func() error) error {
	return s.WithAdmissionPlan(generators, req, func(Request) error {
		return start()
	})
}

func (s *Service) WithAdmissionPlan(generators []executor.Status, req Request, start func(Request) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req = s.resolveRequest(req)
	return start(req)
}

func (s *Service) Status(generators []executor.Status) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	usage, reservations := s.snapshotLocked(generators)
	return Status{
		Settings:     s.settings,
		Usage:        usage,
		Reservations: reservations,
	}
}

func (s *Service) resolveRequest(req Request) Request {
	req.RampUp = s.settings.RampUp
	req.AdaptivePacing = s.settings.AdaptivePacing
	return req
}

func (s *Service) snapshotLocked(generators []executor.Status) (Usage, []Reservation) {
	usage := Usage{}
	reservations := make([]Reservation, 0)
	for _, job := range generators {
		if !job.Running {
			continue
		}
		rate := job.PlannedRate
		usage.LoadJobs++
		usage.TotalRate += rate
		usage.Workers += job.Workers
		reservations = append(reservations, Reservation{
			Kind:             "load_job",
			ID:               job.ID,
			Name:             job.Name,
			State:            "running",
			ExecutorHostID:   job.ExecutorHostID,
			ExecutorHostName: job.ExecutorHostName,
			Rate:             rate,
			RatePerWorker:    ratePerWorker(rate, job.Workers),
			Workers:          job.Workers,
			Sources:          job.Sources,
			Generated:        job.Generated,
			Sent:             job.Sent,
			Dropped:          job.Dropped,
			Errors:           job.Errors,
			LastError:        job.LastError,
			StartedAt:        job.StartedAt,
			ObservedAt:       job.ObservedAt,
		})
	}
	return usage, reservations
}

func ratePerWorker(rate float64, workers int) float64 {
	if workers <= 0 {
		return 0
	}
	return rate / float64(workers)
}
