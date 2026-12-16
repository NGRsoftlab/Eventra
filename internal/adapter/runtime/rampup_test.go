package runtime

import (
	"context"
	"testing"
	"time"

	"epsgen/internal/executor"
)

func generatedAfter(t *testing.T, client *NodeMember, runtimeID string, rampUp time.Duration, window time.Duration) uint64 {
	t.Helper()
	host, port := udpListener(t)
	if _, err := client.Start(context.Background(), testConfig(host, port, 2000), executor.StartOptions{
		RuntimeID: runtimeID,
		Workers:   1,
		RampUp:    rampUp,
	}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _, _ = client.Stop(context.Background(), runtimeID) })

	time.Sleep(window)
	for _, status := range client.Statuses() {
		if status.ID == runtimeID {
			return status.Generated
		}
	}
	t.Fatalf("assignment %s disappeared", runtimeID)
	return 0
}

func TestRampUpCrossesTheWireAndSlowsTheStart(t *testing.T) {
	client, _ := newGeneratorPair(t)

	ramped := generatedAfter(t, client, "run-ramped", 30*time.Second, 500*time.Millisecond)
	instant := generatedAfter(t, client, "run-instant", 0, 500*time.Millisecond)

	if instant == 0 {
		t.Fatal("assignment without ramp up generated nothing")
	}
	if ramped >= instant/4 {
		t.Fatalf("ramped=%d instant=%d, want the ramped assignment far behind: ramp up did not survive the wire",
			ramped, instant)
	}
}

func TestStartRequestCarriesRampUpMilliseconds(t *testing.T) {
	request, err := startRequest(testConfig("127.0.0.1", 514, 10), executor.StartOptions{
		RuntimeID: "run-x",
		Workers:   2,
		RampUp:    90 * time.Second,
	})
	if err != nil {
		t.Fatalf("startRequest() error = %v", err)
	}
	if request.RampUpMS != 90_000 {
		t.Fatalf("RampUpMS = %d, want 90000", request.RampUpMS)
	}
	if request.Workers != 2 || request.ID != "run-x" {
		t.Fatalf("request = %+v, want workers and id preserved", request)
	}
}

func TestStartRequestOmitsRampUpWhenSmoothStartIsOff(t *testing.T) {
	request, err := startRequest(testConfig("127.0.0.1", 514, 10), executor.StartOptions{
		RuntimeID: "run-y",
		Workers:   1,
	})
	if err != nil {
		t.Fatalf("startRequest() error = %v", err)
	}
	if request.RampUpMS != 0 {
		t.Fatalf("RampUpMS = %d, want 0", request.RampUpMS)
	}
}
