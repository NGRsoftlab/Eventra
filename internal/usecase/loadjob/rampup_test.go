package loadjob

import (
	"context"
	"testing"
	"time"

	domainsettings "epsgen/internal/domain/settings"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

func TestSmoothStartOffMeansNoRampUp(t *testing.T) {
	settings := domainsettings.Defaults()
	settings.Generation.SmoothStart = false

	if got := settings.EffectiveRampUp(); got != 0 {
		t.Fatalf("EffectiveRampUp() = %s, want 0 so the job hits its target rate immediately", got)
	}
}

func TestSmoothStartOnUsesConfiguredDuration(t *testing.T) {
	settings := domainsettings.Defaults()
	settings.Generation.SmoothStart = true
	settings.Generation.RampUp = 45 * time.Second

	if got := settings.EffectiveRampUp(); got != 45*time.Second {
		t.Fatalf("EffectiveRampUp() = %s, want 45s", got)
	}
}

func TestRampUpReachesRuntimeOnStart(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	service.planner = rampPlanner{rampUp: 30 * time.Second}
	saved := saveJob(t, service, "ramped")

	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if runtime.startOpts.RampUp != 30*time.Second {
		t.Fatalf("runtime got RampUp = %s, want the planned 30s to reach the generator",
			runtime.startOpts.RampUp)
	}
}

func TestZeroRampUpReachesRuntimeOnStart(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	service.planner = rampPlanner{rampUp: 0}
	saved := saveJob(t, service, "instant")

	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if runtime.startOpts.RampUp != 0 {
		t.Fatalf("runtime got RampUp = %s, want 0 when smooth start is off", runtime.startOpts.RampUp)
	}
	if runtime.startOpts.RuntimeID == "" {
		t.Fatal("runtime id was lost while moving to StartOptions")
	}
}

func TestAdaptivePacingReachesRuntimeOnStart(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	service.planner = rampPlanner{adaptivePacing: false}
	saved := saveJob(t, service, "unpaced")

	if _, err := service.Start(context.Background(), saved.ID); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if runtime.startOpts.AdaptivePacing {
		t.Fatal("runtime got AdaptivePacing = true, want the planner setting false to reach the generator")
	}
}

type rampPlanner struct {
	rampUp         time.Duration
	adaptivePacing bool
}

func (p rampPlanner) WithAdmissionPlan(_ []executor.Status, request orchestrator.Request,
	run func(orchestrator.Request) error) error {
	request.RampUp = p.rampUp
	request.AdaptivePacing = p.adaptivePacing
	return run(request)
}

func (p rampPlanner) Status([]executor.Status) orchestrator.Status {
	return orchestrator.Status{Settings: orchestrator.Settings{RampUp: p.rampUp, AdaptivePacing: p.adaptivePacing}}
}

func (p rampPlanner) Settings() orchestrator.Settings {
	return orchestrator.Settings{RampUp: p.rampUp, AdaptivePacing: p.adaptivePacing}
}

func (p rampPlanner) UpdateSettings(settings orchestrator.Settings) (orchestrator.Settings, error) {
	return settings, nil
}
