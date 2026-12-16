package httpclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeDefaults(t *testing.T) {
	req, err := Normalize(Request{URL: "example.com/path"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if req.Method != http.MethodGet {
		t.Fatalf("expected GET, got %q", req.Method)
	}
	if req.URL != "http://example.com/path" {
		t.Fatalf("expected scheme to be added, got %q", req.URL)
	}
	if req.Timeout != DefaultTimeout {
		t.Fatalf("expected default timeout, got %s", req.Timeout)
	}
}

func TestNormalizeRejectsBadInput(t *testing.T) {
	cases := map[string]Request{
		"empty url":       {Method: "GET"},
		"bad scheme":      {Method: "GET", URL: "ftp://example.com"},
		"bad method":      {Method: "TRACE", URL: "http://example.com"},
		"bad header name": {Method: "GET", URL: "http://example.com", Headers: []Header{{Name: "Bad Header", Value: "x"}}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Normalize(req); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("expected ErrInvalidRequest, got %v", err)
			}
		})
	}
}

func TestNormalizeDropsBodyForBodylessMethods(t *testing.T) {
	req, err := Normalize(Request{Method: "get", URL: "http://example.com", Body: []byte("payload")})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if req.Body != nil {
		t.Fatalf("expected body to be dropped for GET, got %q", req.Body)
	}
}

func TestNormalizeClampsTimeout(t *testing.T) {
	req, err := Normalize(Request{URL: "http://example.com", Timeout: MaxTimeout + time.Hour})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if req.Timeout != MaxTimeout {
		t.Fatalf("expected timeout clamped to %s, got %s", MaxTimeout, req.Timeout)
	}
}

func TestDoCapturesResponse(t *testing.T) {
	var gotMethod, gotBody, gotHeader, gotUserAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotHeader = r.Header.Get("X-Token")
		gotUserAgent = r.Header.Get("User-Agent")
		payload, _ := io.ReadAll(r.Body)
		gotBody = string(payload)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("X-Multi", "one")
		w.Header().Add("X-Multi", "two")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	resp, err := Do(context.Background(), Request{
		Method:  "post",
		URL:     server.URL + "/things",
		Headers: []Header{{Name: "X-Token", Value: "secret"}},
		Body:    []byte(`{"name":"value"}`),
	})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if gotMethod != http.MethodPost || gotBody != `{"name":"value"}` || gotHeader != "secret" {
		t.Fatalf("unexpected upstream request: method=%q body=%q header=%q", gotMethod, gotBody, gotHeader)
	}
	if gotUserAgent != defaultUserAgent {
		t.Fatalf("expected default user agent, got %q", gotUserAgent)
	}
	if resp.Status != http.StatusCreated || resp.StatusText != "Created" {
		t.Fatalf("unexpected status: %d %q", resp.Status, resp.StatusText)
	}
	if string(resp.Body) != `{"ok":true}` || resp.BodyTruncated {
		t.Fatalf("unexpected body: %q truncated=%v", resp.Body, resp.BodyTruncated)
	}
	if resp.ContentType != "application/json" {
		t.Fatalf("unexpected content type %q", resp.ContentType)
	}
	if countHeader(resp.Headers, "X-Multi") != 2 {
		t.Fatalf("expected both X-Multi values, got %v", resp.Headers)
	}
	if resp.Timings.TotalMS <= 0 || resp.RemoteAddr == "" {
		t.Fatalf("expected timings and remote addr, got %+v / %q", resp.Timings, resp.RemoteAddr)
	}
}

func TestDoOverridesUserAgentAndHost(t *testing.T) {
	var gotUserAgent, gotHost string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.Header.Get("User-Agent")
		gotHost = r.Host
	}))
	defer server.Close()

	_, err := Do(context.Background(), Request{
		URL: server.URL,
		Headers: []Header{
			{Name: "User-Agent", Value: "custom-agent"},
			{Name: "Host", Value: "virtual.example.com"},
		},
	})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if gotUserAgent != "custom-agent" {
		t.Fatalf("expected custom user agent, got %q", gotUserAgent)
	}
	if gotHost != "virtual.example.com" {
		t.Fatalf("expected Host override, got %q", gotHost)
	}
}

func TestDoFollowsRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			_, _ = w.Write([]byte("done"))
			return
		}
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer server.Close()

	resp, err := Do(context.Background(), Request{URL: server.URL + "/start", FollowRedirects: true})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != "done" {
		t.Fatalf("expected redirect to be followed, got %d %q", resp.Status, resp.Body)
	}
	if len(resp.Redirects) != 1 {
		t.Fatalf("expected one recorded hop, got %+v", resp.Redirects)
	}
	if resp.Redirects[0].Status != http.StatusFound || !strings.HasSuffix(resp.Redirects[0].Location, "/final") {
		t.Fatalf("unexpected hop %+v", resp.Redirects[0])
	}
}

func TestDoStopsAtRedirectWhenNotFollowing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer server.Close()

	resp, err := Do(context.Background(), Request{URL: server.URL + "/start"})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if resp.Status != http.StatusFound {
		t.Fatalf("expected 302 to be returned as-is, got %d", resp.Status)
	}
	if len(resp.Redirects) != 0 {
		t.Fatalf("expected no followed hops, got %+v", resp.Redirects)
	}
}

func TestDoTruncatesLargeBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := strings.Repeat("a", 64*1024)
		for written := 0; written < MaxResponseBodyBytes+128*1024; written += len(chunk) {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	resp, err := Do(context.Background(), Request{URL: server.URL})
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if !resp.BodyTruncated {
		t.Fatal("expected body to be marked truncated")
	}
	if len(resp.Body) != MaxResponseBodyBytes {
		t.Fatalf("expected body capped at %d, got %d", MaxResponseBodyBytes, len(resp.Body))
	}
}

func TestDoSkipsTLSVerificationOnDemand(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secure"))
	}))
	defer server.Close()

	_, err := Do(context.Background(), Request{URL: server.URL})
	if err == nil {
		t.Fatal("expected self-signed certificate to be rejected by default")
	}
	if !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("expected certificate error, got %v", err)
	}

	resp, err := Do(context.Background(), Request{URL: server.URL, InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("expected self-signed certificate to be accepted when skipping: %v", err)
	}
	if string(resp.Body) != "secure" || resp.TLS == nil {
		t.Fatalf("unexpected response %+v", resp)
	}
}

func TestDoReportsTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	_, err := Do(context.Background(), Request{URL: server.URL, Timeout: 100 * time.Millisecond})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("expected timeout in error, got %v", err)
	}
}

func TestDoReportsUnreachableTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	target := server.URL
	server.Close()

	if _, err := Do(context.Background(), Request{URL: target}); err == nil {
		t.Fatal("expected connection error")
	}
}

func countHeader(headers []Header, name string) int {
	count := 0
	for _, header := range headers {
		if strings.EqualFold(header.Name, name) {
			count++
		}
	}
	return count
}
