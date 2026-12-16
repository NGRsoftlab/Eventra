package protocol

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"epsgen/internal/config"
)

const (
	httpMaxIdleConnsPerHost = 1024
	httpMaxConnsPerHost     = 2048
	httpMaxIdleConns        = 4096
	httpIdleConnTimeout     = 90 * time.Second
)

type HTTPSender struct {
	client  *http.Client
	method  string
	url     string
	headers map[string]string
}

func NewHTTPSender(target config.TargetConfig) (*HTTPSender, error) {
	httpCfg := target.HTTP
	scheme := strings.TrimSpace(strings.ToLower(httpCfg.Scheme))
	if scheme == "" {
		scheme = "http"
	}
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("http scheme must be http or https, got %q", scheme)
	}
	method := strings.TrimSpace(strings.ToUpper(httpCfg.Method))
	if method == "" {
		method = http.MethodPost
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return nil, fmt.Errorf("http method must be GET, POST, PUT or DELETE, got %q", method)
	}
	targetHost := strings.TrimSpace(target.Target)
	if targetHost == "" {
		return nil, fmt.Errorf("http target is required")
	}
	path := strings.TrimSpace(httpCfg.Path)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: scheme, Host: targetHost, Path: path}
	query := u.Query()
	for key, value := range httpCfg.Query {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		query.Set(key, value)
	}
	u.RawQuery = query.Encode()

	transport, err := newHTTPSenderTransport(target.TLS, httpCfg.InsecureSkipVerify || target.TLS.InsecureSkipVerify,
		targetHost)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: transport}
	if httpCfg.TimeoutMS > 0 {
		client.Timeout = time.Duration(httpCfg.TimeoutMS) * time.Millisecond
	} else if target.SendTimeout > 0 {
		client.Timeout = target.SendTimeout
	}
	if !httpCfg.FollowRedirects {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	headers := map[string]string{}
	for key, value := range httpCfg.Headers {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		headers[key] = value
	}
	return &HTTPSender{client: client, method: method, url: u.String(), headers: headers}, nil
}

func (s *HTTPSender) Send(ctx context.Context, payload []byte) error {
	var body io.Reader
	if len(payload) > 0 {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, s.method, s.url, body)
	if err != nil {
		return err
	}
	for key, value := range s.headers {
		req.Header.Set(key, value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return nil
}

func (s *HTTPSender) NeedsPerSendTimeout() bool {
	return false
}

func (s *HTTPSender) AllowsPayloadReuse() bool {
	return true
}

func (s *HTTPSender) Close() error {
	if s.client != nil {
		s.client.CloseIdleConnections()
	}
	return nil
}

func newHTTPSenderTransport(tlsCfg config.TLSConfig, insecureSkipVerify bool, targetHost string) (*http.Transport, error) {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	var tlsConfig *tls.Config
	if tlsCfg.HasMaterial() || tlsCfg.ServerName != "" {
		if insecureSkipVerify {
			tlsCfg.InsecureSkipVerify = true
		}
		built, err := BuildTLSConfig(tlsCfg, targetHost)
		if err != nil {
			return nil, err
		}
		tlsConfig = built
	} else if insecureSkipVerify {
		tlsConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Transport{
		TLSClientConfig:       tlsConfig,
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          httpMaxIdleConns,
		MaxIdleConnsPerHost:   httpMaxIdleConnsPerHost,
		MaxConnsPerHost:       httpMaxConnsPerHost,
		IdleConnTimeout:       httpIdleConnTimeout,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}, nil
}
