package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAppSurvivesWithoutDatabase(t *testing.T) {
	t.Setenv("EPSGEN_DATABASE_URL", "")

	application, err := New(context.Background())
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	defer application.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application.Restore(ctx)
	application.StartBackgroundTasks(ctx)
	time.Sleep(200 * time.Millisecond)
}

func TestMetricsExposeTheBuiltInExecutorWithoutDatabase(t *testing.T) {
	t.Setenv("EPSGEN_DATABASE_URL", "")

	application, err := New(context.Background())
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	defer application.Close()

	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		"epsgen_executor_info{",
		`epsgen_executor_up{executor_id="0"} 1`,
		`epsgen_executor_cpu_cores{executor_id="0"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in the exposition:\n%s", want, body)
		}
	}
}
