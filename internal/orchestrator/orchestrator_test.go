package orchestrator

import (
	"testing"
	"time"

	"epsgen/internal/executor"
)

func TestAdmissionRunsTheStartCallback(t *testing.T) {
	service := New()
	called := false
	err := service.WithAdmissionPlan(nil, Request{Kind: "load_job", Name: "a", Rate: 10}, func(Request) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("start callback was not called")
	}
}

func TestAdmissionCarriesRampUpIntoThePlan(t *testing.T) {
	service := New()
	rampUp := 45 * time.Second
	if _, err := service.UpdateSettings(Settings{RampUp: rampUp}); err != nil {
		t.Fatal(err)
	}
	called := false
	err := service.WithAdmissionPlan(nil, Request{Kind: "load_job", Name: "a", Rate: 10}, func(plan Request) error {
		if plan.RampUp != rampUp {
			t.Fatalf("plan ramp up = %s, want %s", plan.RampUp, rampUp)
		}
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("start callback was not called")
	}
}

func TestAdmissionCarriesAdaptivePacingIntoThePlan(t *testing.T) {
	service := New()
	if _, err := service.UpdateSettings(Settings{RampUp: time.Second, AdaptivePacing: false}); err != nil {
		t.Fatal(err)
	}
	err := service.WithAdmissionPlan(nil, Request{Kind: "load_job", Name: "a", Rate: 10}, func(plan Request) error {
		if plan.AdaptivePacing {
			t.Fatal("plan adaptive pacing = true, want the setting false")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionAllowsMultipleGeneratorJobs(t *testing.T) {
	service := New()
	err := service.WithAdmission(
		[]executor.Status{{ID: "g1", Running: true, PlannedRate: 1}},
		Request{Kind: "generator", Name: "g2", Rate: 1, Burst: 1, Sources: 1},
		func() error { return nil },
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatusReportsRuntimeUsageAndReservations(t *testing.T) {
	service := New()
	status := service.Status(
		[]executor.Status{{ID: "g1", Name: "gen", Running: true, PlannedRate: 10, Workers: 3, Sent: 50}},
	)
	if status.Usage.TotalRate != 10 {
		t.Fatalf("total rate = %g", status.Usage.TotalRate)
	}
	if status.Usage.Workers != 3 {
		t.Fatalf("workers = %d", status.Usage.Workers)
	}
	if len(status.Reservations) != 1 {
		t.Fatalf("reservations = %d", len(status.Reservations))
	}
	if status.Reservations[0].Sent != 50 {
		t.Fatalf("reservation counters = %+v", status.Reservations)
	}
	if status.Reservations[0].RatePerWorker != float64(10)/3 {
		t.Fatalf("rate per worker = %g, want the shard share", status.Reservations[0].RatePerWorker)
	}
}

func TestStatusReportsGeneratorReservation(t *testing.T) {
	service := New()
	status := service.Status(
		[]executor.Status{{ID: "g1", Name: "gen", Running: true, PlannedRate: 10, Workers: 1, Sent: 50}},
	)
	if status.Usage.TotalRate != 10 || status.Usage.Workers != 1 || status.Usage.LoadJobs != 1 {
		t.Fatalf("usage = %+v", status.Usage)
	}
	if len(status.Reservations) != 1 || status.Reservations[0].Kind != "load_job" {
		t.Fatalf("reservations = %+v, want single load_job reservation", status.Reservations)
	}
	if status.Reservations[0].Sent != 50 {
		t.Fatalf("reservation counters = %+v", status.Reservations)
	}
}

func TestStatusIgnoresStoppedJobs(t *testing.T) {
	service := New()
	status := service.Status([]executor.Status{{ID: "g1", Name: "gen", Running: false, PlannedRate: 10, Workers: 1}})
	if status.Usage.LoadJobs != 0 || len(status.Reservations) != 0 {
		t.Fatalf("stopped job leaked into status: %+v", status)
	}
}
