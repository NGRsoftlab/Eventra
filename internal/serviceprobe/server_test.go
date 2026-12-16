package serviceprobe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealth(t *testing.T) {
	recorder := httptest.NewRecorder()
	Handler(false).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"status":"ok"}` {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestProfilesAreOptIn(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutine?debug=1", nil)
	disabled := httptest.NewRecorder()
	Handler(false).ServeHTTP(disabled, request)
	if disabled.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d", disabled.Code)
	}

	enabled := httptest.NewRecorder()
	Handler(true).ServeHTTP(enabled, request)
	if enabled.Code != http.StatusOK || !strings.Contains(enabled.Body.String(), "goroutine profile") {
		t.Fatalf("enabled response = %d %q", enabled.Code, enabled.Body.String())
	}
}

func TestListenRequiresLoopback(t *testing.T) {
	listener, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = listener.Close()

	listener, err = Listen("0.0.0.0:0")
	if err == nil {
		_ = listener.Close()
		t.Fatal("non-loopback address accepted")
	}
}

func TestIndex(t *testing.T) {
	server := httptest.NewServer(Handler(true))
	defer server.Close()
	response, err := http.Get(server.URL + "/debug/pprof/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "goroutine") {
		t.Fatalf("index = %q", body)
	}
}
