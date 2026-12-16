package executor

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestResizeChangesTheRateOfALiveAssignment(t *testing.T) {
	service, _, target := leasedService(t)
	startLeased(t, service, target, "slice", leaseWith(service, "session-a", 1, 30*time.Second), 4)

	status, err := service.Resize("slice", ResizeRequest{PlannedTotalEPS: 125, Epoch: 4})
	if err != nil {
		t.Fatalf("Resize() error = %v", err)
	}
	if status.Rate != 125 || !status.Running {
		t.Fatalf("status = %+v, want the slice running at 125 EPS", status)
	}
	service.mu.Lock()
	scale := service.assignments["slice"].scale()
	service.mu.Unlock()
	if scale != 2.5 {
		t.Fatalf("scale = %g, want 125 / 50", scale)
	}

	if _, err := service.Resize("slice", ResizeRequest{PlannedTotalEPS: 10, Epoch: 3}); !errors.Is(err, ErrEpochMismatch) {
		t.Fatalf("Resize() of another epoch = %v, want ErrEpochMismatch", err)
	}
	if _, err := service.Resize("slice", ResizeRequest{PlannedTotalEPS: 0}); err == nil {
		t.Fatal("Resize() to zero must be refused, stopping is a different call")
	}
	if _, err := service.Stop(context.Background(), "slice"); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if _, err := service.Resize("slice", ResizeRequest{PlannedTotalEPS: 10}); !errors.Is(err, ErrAssignmentNotFound) {
		t.Fatalf("Resize() of a stopped slice = %v, want ErrAssignmentNotFound", err)
	}
}
