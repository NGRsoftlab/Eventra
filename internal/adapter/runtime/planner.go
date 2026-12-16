package runtime

import (
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

type Planner struct {
	service *orchestrator.Service
}

func NewPlanner(service *orchestrator.Service) *Planner {
	return &Planner{service: service}
}

func (p *Planner) WithAdmissionPlan(current []executor.Status, request orchestrator.Request,
	run func(orchestrator.Request) error) error {
	return p.service.WithAdmissionPlan(current, request, run)
}

func (p *Planner) Status(current []executor.Status) orchestrator.Status {
	return p.service.Status(current)
}

func (p *Planner) Settings() orchestrator.Settings {
	return p.service.Status(nil).Settings
}

func (p *Planner) UpdateSettings(settings orchestrator.Settings) (orchestrator.Settings, error) {
	return p.service.UpdateSettings(settings)
}
