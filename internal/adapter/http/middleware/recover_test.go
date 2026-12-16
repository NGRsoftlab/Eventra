package middleware

import (
	"bufio"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func muteLog(t *testing.T) {
	t.Helper()
	previous := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(previous) })
}

func TestRecoverAnswersInternalError(t *testing.T) {
	muteLog(t)

	handler := Recover()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panics", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if !strings.Contains(recorder.Body.String(), "internal_error") {
		t.Fatalf("body = %q, want an internal_error payload", recorder.Body.String())
	}
}

func TestRecoverKeepsAlreadyWrittenResponse(t *testing.T) {
	muteLog(t)

	handler := Recover()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("partial"))
		panic("boom")
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/partial", nil))

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want the status the handler already sent (%d)", recorder.Code, http.StatusAccepted)
	}
	if recorder.Body.String() != "partial" {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), "partial")
	}
}

func TestRecoverPassesAbortHandlerThrough(t *testing.T) {
	muteLog(t)

	handler := Recover()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	defer func() {
		recovered := recover()
		if recovered != http.ErrAbortHandler {
			t.Fatalf("recovered = %v, want ErrAbortHandler to reach net/http", recovered)
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
}

func TestRecoverLetsNormalResponsesThrough(t *testing.T) {
	muteLog(t)

	handler := Recover()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("fine"))
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ok", nil))

	if recorder.Code != http.StatusTeapot || recorder.Body.String() != "fine" {
		t.Fatalf("status = %d body = %q, want 418/fine", recorder.Code, recorder.Body.String())
	}
}

type hijackableRecorder struct {
	*httptest.ResponseRecorder
	hijacked bool
}

func (h *hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h.hijacked = true
	return nil, nil, nil
}

func TestRecoverKeepsStreamingCapabilities(t *testing.T) {
	muteLog(t)

	var (
		sawFlusher  bool
		sawHijacker bool
	)
	handler := Recover()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, sawFlusher = w.(http.Flusher)
		hijacker, ok := w.(http.Hijacker)
		sawHijacker = ok
		if ok {
			_, _, _ = hijacker.Hijack()
		}
	}))

	recorder := &hijackableRecorder{ResponseRecorder: httptest.NewRecorder()}
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/stream", nil))

	if !sawFlusher {
		t.Fatal("handler lost http.Flusher, SSE endpoints would break")
	}
	if !sawHijacker {
		t.Fatal("handler lost http.Hijacker, websocket endpoints would break")
	}
	if !recorder.hijacked {
		t.Fatal("Hijack did not reach the underlying writer")
	}
}

func TestRecoverSkipsBodyAfterHijack(t *testing.T) {
	muteLog(t)

	handler := Recover()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _, _ = w.(http.Hijacker).Hijack()
		panic("boom")
	}))

	recorder := &hijackableRecorder{ResponseRecorder: httptest.NewRecorder()}
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ws", nil))

	if recorder.Body.Len() != 0 {
		t.Fatalf("body = %q, want nothing written onto a hijacked connection", recorder.Body.String())
	}
}
