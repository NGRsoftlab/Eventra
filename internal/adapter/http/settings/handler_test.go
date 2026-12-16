package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainsettings "epsgen/internal/domain/settings"
)

type stubService struct {
	current domainsettings.Settings
	saved   domainsettings.Settings
	err     error
}

func (s *stubService) Get(context.Context) (domainsettings.Settings, error) {
	return s.current, nil
}

func (s *stubService) Update(_ context.Context,
	settings domainsettings.Settings) (domainsettings.Settings, error) {
	if s.err != nil {
		return domainsettings.Settings{}, s.err
	}
	s.saved = settings
	s.current = settings
	return settings, nil
}

func (s *stubService) Defaults() domainsettings.Settings {
	return domainsettings.Defaults()
}

func newHandler(service Service) http.Handler {
	mux := http.NewServeMux()
	NewHandler(service).Register(mux)
	return mux
}

func TestSettingsAreServedWithDefaults(t *testing.T) {
	current := domainsettings.Defaults()
	current.Generation.RampUp = 42 * time.Second
	handler := newHandler(&stubService{current: current})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response SettingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.Settings.Generation.RampUpSeconds != 42 {
		t.Fatalf("settings = %+v", response.Settings)
	}
	if response.Defaults.Generation.RampUpSeconds !=
		int64(domainsettings.Defaults().Generation.RampUp.Seconds()) {
		t.Fatalf("defaults = %+v", response.Defaults)
	}
	if response.Settings.Retention.Audit.TTLSeconds != int64(domainsettings.Defaults().Retention.Audit.TTL.Seconds()) {
		t.Fatalf("audit retention = %+v", response.Settings.Retention.Audit)
	}
}

func TestUpdateAppliesOnlyThePostedFields(t *testing.T) {
	current := domainsettings.Defaults()
	service := &stubService{current: current}
	handler := newHandler(service)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/settings",
		strings.NewReader(`{"retention":{"audit":{"ttl_seconds":172800}}}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if service.saved.Retention.Audit.TTL.Hours() != 48 {
		t.Fatalf("audit ttl = %s", service.saved.Retention.Audit.TTL)
	}
	if service.saved.Retention.Audit.Interval != current.Retention.Audit.Interval {
		t.Fatalf("audit interval was reset: %s", service.saved.Retention.Audit.Interval)
	}
	if service.saved.SSH.IdleTimeout != current.SSH.IdleTimeout {
		t.Fatalf("ssh idle timeout was reset: %s", service.saved.SSH.IdleTimeout)
	}
}

func TestUpdateReportsDomainErrors(t *testing.T) {
	handler := newHandler(&stubService{
		current: domainsettings.Defaults(),
		err:     domain.Invalid("generation.ramp_up is out of range"),
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/settings",
		strings.NewReader(`{"generation":{"ramp_up_seconds":0}}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestUpdateRejectsBrokenPayload(t *testing.T) {
	handler := newHandler(&stubService{current: domainsettings.Defaults()})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/settings",
		strings.NewReader(`{"orchestration":`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}
