package loadjob

import (
	"testing"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

const (
	steadyRate      = 2000
	telemetryPeriod = 500 * time.Millisecond
)

type realPlanner struct {
	service *orchestrator.Service
}

func (p realPlanner) WithAdmissionPlan(current []executor.Status, request orchestrator.Request,
	run func(orchestrator.Request) error) error {
	return p.service.WithAdmissionPlan(current, request, run)
}

func (p realPlanner) Status(current []executor.Status) orchestrator.Status {
	return p.service.Status(current)
}

func (p realPlanner) Settings() orchestrator.Settings {
	return p.service.Status(nil).Settings
}

func (p realPlanner) UpdateSettings(settings orchestrator.Settings) (orchestrator.Settings, error) {
	return p.service.UpdateSettings(settings)
}

type steadyRuntime struct {
	*fakeRuntime
	sent       uint64
	observedAt time.Time
}

func (r *steadyRuntime) Statuses() []executor.Status {
	if r.observedAt.IsZero() {
		return nil
	}
	return []executor.Status{{
		ID:          "job-1",
		Name:        "job-1",
		Running:     true,
		PlannedRate: steadyRate,
		Workers:     1,
		Sources:     16,
		Generated:   r.sent,
		Sent:        r.sent,
		ObservedAt:  r.observedAt,
	}}
}

func (r *steadyRuntime) pushedBy(base time.Time, elapsed time.Duration) {
	pushes := elapsed / telemetryPeriod
	if pushes < 0 {
		pushes = 0
	}
	sinceStart := time.Duration(pushes) * telemetryPeriod
	r.observedAt = base.Add(sinceStart)
	r.sent = uint64(float64(steadyRate) * sinceStart.Seconds())
}

func TestActualEPSStaysSteadyUnderQuantizedTelemetry(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	steady := &steadyRuntime{fakeRuntime: runtime}
	service.runtime = steady
	service.planner = realPlanner{service: orchestrator.New()}

	base := time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC)
	sampleJitter := []time.Duration{0, 70, -40, 130, 15, -90, 45, 110, -25, 60}
	readOffsets := []time.Duration{10, 180, 330, 470, 610, 760, 905}

	lowest, highest := 0, 0
	for tick := 1; tick <= 40; tick++ {
		at := base.Add(time.Duration(tick)*time.Second + sampleJitter[tick%len(sampleJitter)]*time.Millisecond)
		steady.pushedBy(base, at.Sub(base))
		service.sampleRates(at)

		if tick < 8 {
			continue
		}
		for _, offset := range readOffsets {
			readAt := at.Add(offset * time.Millisecond)
			steady.pushedBy(base, readAt.Sub(base))
			status := service.orchestrationStatus(readAt)
			if len(status.Reservations) != 1 {
				t.Fatalf("tick %d: reservations = %d, want 1", tick, len(status.Reservations))
			}
			got := status.Usage.ActualEPS
			if lowest == 0 || got < lowest {
				lowest = got
			}
			if got > highest {
				highest = got
			}
		}
	}

	if lowest < 1960 || highest > 2040 {
		t.Fatalf("actual eps swung %d..%d, want within 2%% of %d", lowest, highest, steadyRate)
	}
}
