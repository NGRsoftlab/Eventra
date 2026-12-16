package protocol

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func TestHTTPSenderSendsRequest(t *testing.T) {
	var gotMethod, gotPath, gotHeader, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.RequestURI()
		gotHeader = r.Header.Get("X-Test")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "http://")
	sender, err := NewHTTPSender(config.TargetConfig{
		Protocol: "http",
		Target:   host,
		HTTP: config.HTTPConfig{
			Scheme:  "http",
			Method:  "PUT",
			Path:    "/api/events",
			Query:   map[string]string{"source": "epsgen"},
			Headers: map[string]string{"X-Test": "ok"},
		},
	})
	if err != nil {
		t.Fatalf("NewHTTPSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/events?source=epsgen" || gotHeader != "ok" || gotBody != `{"ok":true}` {
		t.Fatalf("request = method:%s path:%s header:%s body:%s", gotMethod, gotPath, gotHeader, gotBody)
	}
}

func TestHTTPSenderIgnoresHTTPErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "http://")
	sender, err := NewHTTPSender(config.TargetConfig{
		Protocol: "http",
		Target:   host,
		HTTP: config.HTTPConfig{
			Scheme: "http",
			Method: "GET",
			Path:   "/health",
		},
	})
	if err != nil {
		t.Fatalf("NewHTTPSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), nil); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
}

func TestHTTPSenderRequiresNetworkReachability(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	sender, err := NewHTTPSender(config.TargetConfig{
		Protocol: "http",
		Target:   addr,
		HTTP: config.HTTPConfig{
			Scheme: "http",
			Method: "POST",
			Path:   "/",
		},
	})
	if err != nil {
		t.Fatalf("NewHTTPSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("payload")); err == nil {
		t.Fatalf("Send() error = nil, want connection error")
	}
}

func TestHTTPSenderInsecureSkipVerify(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "https://")
	newSender := func(insecure bool) *HTTPSender {
		t.Helper()
		sender, err := NewHTTPSender(config.TargetConfig{
			Protocol: "http",
			Target:   host,
			HTTP: config.HTTPConfig{
				Scheme:             "https",
				Method:             "POST",
				Path:               "/",
				InsecureSkipVerify: insecure,
			},
		})
		if err != nil {
			t.Fatalf("NewHTTPSender() error = %v", err)
		}
		return sender
	}

	strict := newSender(false)
	defer strict.Close()
	if err := strict.Send(context.Background(), []byte("payload")); err == nil {
		t.Fatal("Send() error = nil, want certificate verification failure")
	}

	insecure := newSender(true)
	defer insecure.Close()
	if err := insecure.Send(context.Background(), []byte("payload")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
}

func TestHTTPSenderInsecureSkipVerifyFromTLSBlock(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	sender, err := NewHTTPSender(config.TargetConfig{
		Protocol: "http",
		Target:   strings.TrimPrefix(server.URL, "https://"),
		HTTP: config.HTTPConfig{
			Scheme: "https",
			Method: "POST",
			Path:   "/",
		},
		TLS: config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
	})
	if err != nil {
		t.Fatalf("NewHTTPSender() error = %v", err)
	}
	defer func() { _ = sender.Close() }()

	if err := sender.Send(context.Background(), []byte("payload")); err != nil {
		t.Fatalf("Send() error = %v, want the TLS block to skip verification", err)
	}
}
