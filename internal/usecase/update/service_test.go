package update

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainnotification "epsgen/internal/domain/notification"
	"epsgen/internal/hostupdate"
)

type fakeHost struct {
	applyCalls int
	release    hostupdate.Release
}

func (h *fakeHost) Status(context.Context) (hostupdate.Status, error) {
	return hostupdate.Status{State: "idle"}, nil
}
func (h *fakeHost) Snapshots(context.Context) ([]hostupdate.Snapshot, error) {
	return []hostupdate.Snapshot{}, nil
}
func (h *fakeHost) Apply(_ context.Context, release hostupdate.Release) (hostupdate.Status, error) {
	h.applyCalls++
	h.release = release
	return hostupdate.Status{State: "pending", Version: release.Version}, nil
}
func (h *fakeHost) Restore(context.Context, string) (hostupdate.Status, error) {
	return hostupdate.Status{State: "pending", Operation: "restore"}, nil
}

type fakeNotifier struct {
	items []domainnotification.Notification
}

func (n *fakeNotifier) NotifyAdmins(_ context.Context, item domainnotification.Notification) error {
	n.items = append(n.items, item)
	return nil
}

type fakeConfirmer struct{ err error }

func (c fakeConfirmer) ConfirmPassword(context.Context, string) error { return c.err }

func TestDefaultCheckInterval(t *testing.T) {
	service := New(nil, nil, nil, audit.NoopRecorder{}, Options{CurrentVersion: "1.1.2"})
	if service.options.CheckInterval != time.Hour {
		t.Fatalf("check interval = %s", service.options.CheckInterval)
	}
	state := service.currentState()
	if state.CurrentVersion != "1.1.2" || state.Available != nil {
		t.Fatalf("initial state = %+v", state)
	}
}

func TestCheckKeepsAndNotifiesAboutNewerRelease(t *testing.T) {
	releaseServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.0.2", "name": "Eventra 1.0.2", "body": "notes",
			"assets": []map[string]string{
				{"name": "epsgen_1.0.2_amd64.deb", "browser_download_url": "https://example.test/package"},
				{"name": "epsgen_1.0.2.manifest.json", "browser_download_url": "https://example.test/manifest"},
				{"name": "epsgen_1.0.2.manifest.json.sig", "browser_download_url": "https://example.test/signature"},
			},
		})
	}))
	defer releaseServer.Close()
	notifier := &fakeNotifier{}
	service := New(&fakeHost{}, notifier, fakeConfirmer{}, audit.NoopRecorder{}, Options{
		CurrentVersion: "1.0.1", FeedURL: releaseServer.URL, HTTPClient: releaseServer.Client(),
	})
	state, err := service.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Available == nil || state.Available.Version != "1.0.2" {
		t.Fatalf("available = %+v", state.Available)
	}
	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Available == nil || status.Available.Version != "1.0.2" {
		t.Fatalf("stored status = %+v", status.CheckState)
	}
	if len(notifier.items) != 1 || notifier.items[0].Data["version"] != "1.0.2" {
		t.Fatalf("notifications = %+v", notifier.items)
	}
}

func TestApplyRequiresPasswordAndUsesDiscoveredRelease(t *testing.T) {
	host := &fakeHost{}
	service := New(host, nil, fakeConfirmer{err: domain.ErrForbidden}, audit.NoopRecorder{}, Options{CurrentVersion: "1.0.1"})
	service.state.Available = &hostupdate.Release{Version: "1.0.2"}
	if _, err := service.Apply(context.Background(), "wrong"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("wrong password error = %v", err)
	}
	if host.applyCalls != 0 {
		t.Fatal("host update started with rejected password")
	}
	service = New(host, nil, fakeConfirmer{}, audit.NoopRecorder{}, Options{CurrentVersion: "1.0.1"})
	service.state.Available = &hostupdate.Release{Version: "1.0.2"}
	status, err := service.Apply(context.Background(), "correct")
	if err != nil {
		t.Fatal(err)
	}
	if status.Version != "1.0.2" || host.applyCalls != 1 {
		t.Fatalf("status = %+v, calls = %d", status, host.applyCalls)
	}
}

func TestCheckIgnoresUnsignedReleaseThatIsAlreadyInstalled(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.0.1", "assets": []map[string]string{}})
	}))
	defer server.Close()
	service := New(&fakeHost{}, nil, fakeConfirmer{}, audit.NoopRecorder{}, Options{
		CurrentVersion: "1.0.1", FeedURL: server.URL, HTTPClient: server.Client(),
	})
	state, err := service.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Available != nil || state.LastError != "" {
		t.Fatalf("state = %+v", state)
	}
}

func TestCheckRejectsUnsignedNewerRelease(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.0.2", "assets": []map[string]string{}})
	}))
	defer server.Close()
	service := New(&fakeHost{}, nil, fakeConfirmer{}, audit.NoopRecorder{}, Options{
		CurrentVersion: "1.0.1", FeedURL: server.URL, HTTPClient: server.Client(),
	})
	_, err := service.Check(context.Background())
	if domain.KindOf(err) != domain.KindUpstream {
		t.Fatalf("error = %v", err)
	}
}
