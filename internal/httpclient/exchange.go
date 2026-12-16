package httpclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxResponseBodyBytes = 10 << 20

	DefaultTimeout = 30 * time.Second
	MaxTimeout     = 5 * time.Minute
	MaxRedirects   = 10

	defaultUserAgent = "epsgen-http-client"
)

var ErrInvalidRequest = errors.New("invalid request")

var supportedMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodHead:    {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodOptions: {},
}

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Request struct {
	Method             string
	URL                string
	Headers            []Header
	Body               []byte
	Timeout            time.Duration
	FollowRedirects    bool
	InsecureSkipVerify bool
}

type Timings struct {
	DNSMS       float64 `json:"dns_ms"`
	ConnectMS   float64 `json:"connect_ms"`
	TLSMS       float64 `json:"tls_ms"`
	FirstByteMS float64 `json:"first_byte_ms"`
	TotalMS     float64 `json:"total_ms"`
}

type Redirect struct {
	Status   int    `json:"status"`
	From     string `json:"from"`
	Location string `json:"location"`
}

type TLSInfo struct {
	Version     string `json:"version"`
	CipherSuite string `json:"cipher_suite"`
	ServerName  string `json:"server_name,omitempty"`
}

type Response struct {
	Status           int
	StatusText       string
	Proto            string
	Headers          []Header
	Body             []byte
	BodyTruncated    bool
	BodyBytes        int
	ContentLength    int64
	ContentType      string
	RemoteAddr       string
	ConnectionReused bool
	TLS              *TLSInfo
	Redirects        []Redirect
	Timings          Timings
}

func Normalize(req Request) (Request, error) {
	req.Method = strings.ToUpper(strings.TrimSpace(req.Method))
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	if _, ok := supportedMethods[req.Method]; !ok {
		return Request{}, fmt.Errorf("%w: unsupported method %q", ErrInvalidRequest, req.Method)
	}

	raw := strings.TrimSpace(req.URL)
	if raw == "" {
		return Request{}, fmt.Errorf("%w: url is required", ErrInvalidRequest)
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return Request{}, fmt.Errorf("%w: %s", ErrInvalidRequest, err)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return Request{}, fmt.Errorf("%w: url scheme must be http or https, got %q", ErrInvalidRequest, parsed.Scheme)
	}
	if parsed.Host == "" {
		return Request{}, fmt.Errorf("%w: url has no host", ErrInvalidRequest)
	}
	req.URL = parsed.String()

	headers := make([]Header, 0, len(req.Headers))
	for _, header := range req.Headers {
		name := strings.TrimSpace(header.Name)
		if name == "" {
			continue
		}
		if !validHeaderName(name) {
			return Request{}, fmt.Errorf("%w: invalid header name %q", ErrInvalidRequest, name)
		}
		headers = append(headers, Header{Name: name, Value: header.Value})
	}
	req.Headers = headers

	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		req.Body = nil
	}

	if req.Timeout <= 0 {
		req.Timeout = DefaultTimeout
	}
	if req.Timeout > MaxTimeout {
		req.Timeout = MaxTimeout
	}
	return req, nil
}

func Do(ctx context.Context, req Request) (*Response, error) {
	req, err := Normalize(req)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	var body io.Reader
	if len(req.Body) > 0 {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, body)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidRequest, err)
	}
	applyHeaders(httpReq, req.Headers)

	trace := newTraceRecorder()
	httpReq = httpReq.WithContext(httptrace.WithClientTrace(httpReq.Context(), trace.clientTrace()))

	redirects := make([]Redirect, 0, 4)
	client := &http.Client{
		Transport: transportFor(req.InsecureSkipVerify),
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !req.FollowRedirects {
				return http.ErrUseLastResponse
			}
			if len(via) >= MaxRedirects {
				return fmt.Errorf("stopped after %d redirects", MaxRedirects)
			}
			hop := Redirect{Location: r.URL.String()}
			if r.Response != nil {
				hop.Status = r.Response.StatusCode
				if r.Response.Request != nil {
					hop.From = r.Response.Request.URL.String()
				}
			}
			redirects = append(redirects, hop)
			return nil
		},
	}

	started := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, unwrapRequestError(err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()

	payload, truncated, err := readBody(resp.Body)
	if err != nil {
		return nil, err
	}
	total := time.Since(started)

	out := &Response{
		Status:           resp.StatusCode,
		StatusText:       statusText(resp),
		Proto:            resp.Proto,
		Headers:          collectHeaders(resp.Header),
		Body:             payload,
		BodyTruncated:    truncated,
		BodyBytes:        len(payload),
		ContentLength:    resp.ContentLength,
		ContentType:      resp.Header.Get("Content-Type"),
		Redirects:        redirects,
		RemoteAddr:       trace.remoteAddr(),
		ConnectionReused: trace.reused(),
		Timings:          trace.timings(total),
	}
	if resp.TLS != nil {
		out.TLS = &TLSInfo{
			Version:     tls.VersionName(resp.TLS.Version),
			CipherSuite: tls.CipherSuiteName(resp.TLS.CipherSuite),
			ServerName:  resp.TLS.ServerName,
		}
	}
	return out, nil
}

func applyHeaders(req *http.Request, headers []Header) {
	hasUserAgent := false
	for _, header := range headers {
		if strings.EqualFold(header.Name, "Host") {
			req.Host = header.Value
			continue
		}
		if strings.EqualFold(header.Name, "User-Agent") {
			hasUserAgent = true
		}
		req.Header.Add(header.Name, header.Value)
	}
	if !hasUserAgent {
		req.Header.Set("User-Agent", defaultUserAgent)
	}
}

func readBody(body io.Reader) ([]byte, bool, error) {
	payload, err := io.ReadAll(io.LimitReader(body, MaxResponseBodyBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(payload) > MaxResponseBodyBytes {
		return payload[:MaxResponseBodyBytes], true, nil
	}
	return payload, false, nil
}

func collectHeaders(header http.Header) []Header {
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]Header, 0, len(header))
	for _, name := range names {
		for _, value := range header[name] {
			out = append(out, Header{Name: name, Value: value})
		}
	}
	return out
}

func statusText(resp *http.Response) string {
	if _, text, ok := strings.Cut(resp.Status, " "); ok {
		return text
	}
	return http.StatusText(resp.StatusCode)
}

func unwrapRequestError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		if urlErr.Timeout() {
			return fmt.Errorf("timeout: %w", urlErr.Err)
		}
		return urlErr.Err
	}
	return err
}

func validHeaderName(name string) bool {
	for i := 0; i < len(name); i++ {
		char := name[i]
		if char <= ' ' || char >= 0x7f || char == ':' {
			return false
		}
	}
	return true
}

var (
	secureTransport   = sync.OnceValue(func() *http.Transport { return newTransport(false) })
	insecureTransport = sync.OnceValue(func() *http.Transport { return newTransport(true) })
)

func transportFor(insecureSkipVerify bool) *http.Transport {
	if insecureSkipVerify {
		return insecureTransport()
	}
	return secureTransport()
}

func newTransport(insecureSkipVerify bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if insecureSkipVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return transport
}

type traceRecorder struct {
	mu sync.Mutex

	dnsStart     time.Time
	connectStart time.Time
	tlsStart     time.Time
	start        time.Time

	dns       time.Duration
	connect   time.Duration
	handshake time.Duration
	firstByte time.Duration

	addr     string
	reusedIt bool
}

func newTraceRecorder() *traceRecorder {
	return &traceRecorder{start: time.Now()}
}

func (t *traceRecorder) clientTrace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.dnsStart = time.Now()
		},
		DNSDone: func(httptrace.DNSDoneInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.dnsStart.IsZero() {
				t.dns += time.Since(t.dnsStart)
			}
		},
		ConnectStart: func(string, string) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.connectStart = time.Now()
		},
		ConnectDone: func(string, string, error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.connectStart.IsZero() {
				t.connect += time.Since(t.connectStart)
			}
		},
		TLSHandshakeStart: func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.tlsStart = time.Now()
		},
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.tlsStart.IsZero() {
				t.handshake += time.Since(t.tlsStart)
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.reusedIt = info.Reused
			if info.Conn != nil && info.Conn.RemoteAddr() != nil {
				t.addr = info.Conn.RemoteAddr().String()
			}
		},
		GotFirstResponseByte: func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.firstByte = time.Since(t.start)
		},
	}
}

func (t *traceRecorder) remoteAddr() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.addr
}

func (t *traceRecorder) reused() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reusedIt
}

func (t *traceRecorder) timings(total time.Duration) Timings {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Timings{
		DNSMS:       millis(t.dns),
		ConnectMS:   millis(t.connect),
		TLSMS:       millis(t.handshake),
		FirstByteMS: millis(t.firstByte),
		TotalMS:     millis(total),
	}
}

func millis(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}
