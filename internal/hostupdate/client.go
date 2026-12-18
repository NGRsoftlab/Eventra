package hostupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	socket string
	http   *http.Client
}

func NewClient(socket string) *Client {
	if strings.TrimSpace(socket) == "" {
		socket = DefaultSocket
	}
	transport := &http.Transport{}
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", socket)
	}
	return &Client{
		socket: socket,
		http: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second,
		},
	}
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.request(ctx, http.MethodGet, "/v1/status", nil, &status)
	return status, err
}

func (c *Client) Snapshots(ctx context.Context) ([]Snapshot, error) {
	var response struct {
		Items []Snapshot `json:"items"`
	}
	err := c.request(ctx, http.MethodGet, "/v1/snapshots", nil, &response)
	return response.Items, err
}

func (c *Client) Apply(ctx context.Context, release Release) (Status, error) {
	var status Status
	err := c.request(ctx, http.MethodPost, "/v1/apply", release, &status)
	return status, err
}

func (c *Client) Restore(ctx context.Context, snapshotID string) (Status, error) {
	var status Status
	err := c.request(ctx, http.MethodPost, "/v1/restore", RestoreRequest{SnapshotID: snapshotID}, &status)
	return status, err
}

func (c *Client) Check(ctx context.Context, feedURL, version string) (Release, error) {
	var release Release
	body := map[string]string{"feed_url": feedURL, "version": version}
	err := c.request(ctx, http.MethodPost, "/v1/check", body, &release)
	return release, err
}

func (c *Client) request(ctx context.Context, method, path string, payload, result any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://updater"+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("host updater unavailable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
		if failure.Error == "" {
			failure.Error = resp.Status
		}
		return fmt.Errorf("host updater: %s", failure.Error)
	}
	if result == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxReleaseMetadataBytes)).Decode(result)
}
