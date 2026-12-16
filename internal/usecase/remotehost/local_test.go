package remotehost

import (
	"errors"
	"testing"
	"time"

	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/hostmetrics"
)

type fakeMetrics struct {
	snapshots map[int64]hostmetrics.Snapshot
}

func (f fakeMetrics) HostMetrics(hostID int64) (hostmetrics.Snapshot, bool) {
	snapshot, ok := f.snapshots[hostID]
	return snapshot, ok
}

func newMetricsService(repo *fakeRepo, deployer *fakeDeployer, metrics domainremotehost.MetricsSource) *Service {
	return New(repo, deployer, fakeBinaries{available: true}, fakePresence{connected: true}, metrics, nil, testOptions())
}

func TestListStartsWithTheBuiltInHost(t *testing.T) {
	repo := newFakeRepo()
	source := fakeMetrics{snapshots: map[int64]hostmetrics.Snapshot{
		domainremotehost.LocalID: {CollectedAt: time.Now().UTC(), Hostname: "epsgen-01", CPUCores: 8, CPUPercent: 12},
	}}
	service := newMetricsService(repo, newFakeDeployer(), source)
	seedHost(t, service, repo)

	hosts, err := service.List(adminContext())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(hosts) != 2 {
		t.Fatalf("expected the built-in host plus one registered host, got %d", len(hosts))
	}
	if !hosts[0].Local || hosts[0].ID != domainremotehost.LocalID {
		t.Fatalf("expected the built-in host first, got %+v", hosts[0])
	}
	if hosts[0].Host != "epsgen-01" {
		t.Fatalf("expected the hostname from metrics, got %q", hosts[0].Host)
	}
	if hosts[1].Local {
		t.Fatalf("registered host must not be marked as built-in")
	}
}

func TestBuiltInHostRejectsChanges(t *testing.T) {
	service := newMetricsService(newFakeRepo(), newFakeDeployer(), fakeMetrics{})
	ctx := adminContext()

	if _, err := service.Update(ctx, domainremotehost.LocalID, domainremotehost.Host{Name: "x"}); !errors.Is(err, domainremotehost.ErrLocalImmutable) {
		t.Fatalf("update: expected ErrLocalImmutable, got %v", err)
	}
	if err := service.Delete(ctx, domainremotehost.LocalID, true); !errors.Is(err, domainremotehost.ErrLocalImmutable) {
		t.Fatalf("delete: expected ErrLocalImmutable, got %v", err)
	}
	if _, err := service.Launch(ctx, domainremotehost.LocalID, domainremotehost.ActionInstall); !errors.Is(err, domainremotehost.ErrLocalImmutable) {
		t.Fatalf("launch: expected ErrLocalImmutable, got %v", err)
	}
	if _, err := service.Check(ctx, domainremotehost.LocalID); !errors.Is(err, domainremotehost.ErrLocalImmutable) {
		t.Fatalf("check: expected ErrLocalImmutable, got %v", err)
	}
}

func TestMetricsCoverBuiltInAndInstalledHosts(t *testing.T) {
	repo := newFakeRepo()
	source := fakeMetrics{snapshots: map[int64]hostmetrics.Snapshot{
		domainremotehost.LocalID: {CollectedAt: time.Now().UTC(), CPUCores: 4, CPUPercent: 33},
	}}
	service := newMetricsService(repo, newFakeDeployer(), source)
	host := seedHost(t, service, repo)

	items, err := service.Metrics(adminContext())
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected metrics for two hosts, got %d", len(items))
	}
	if !items[0].Local || !items[0].Available || items[0].Snapshot.CPUPercent != 33 {
		t.Fatalf("expected the built-in snapshot, got %+v", items[0])
	}
	if items[1].HostID != host.ID || items[1].Available {
		t.Fatalf("a host without an installed executor must report no metrics, got %+v", items[1])
	}
}

func TestHealthAllReportsTheBuiltInHost(t *testing.T) {
	source := fakeMetrics{snapshots: map[int64]hostmetrics.Snapshot{
		domainremotehost.LocalID: {CollectedAt: time.Now().UTC()},
	}}
	service := newMetricsService(newFakeRepo(), newFakeDeployer(), source)

	results, err := service.HealthAll(adminContext())
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one health row, got %d", len(results))
	}
	if results[0].HostID != domainremotehost.LocalID || !results[0].Reachable {
		t.Fatalf("expected the built-in host to be reachable, got %+v", results[0])
	}
}
