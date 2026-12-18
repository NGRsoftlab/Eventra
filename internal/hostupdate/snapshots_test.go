package hostupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDaemonListsSnapshotsNewestFirst(t *testing.T) {
	root := t.TempDir()
	for _, item := range []Snapshot{
		{ID: "20261218-120000-1.0.1-1", Version: "1.0.1", Reason: "manual", CreatedAt: "2026-12-18T12:00:00Z"},
		{ID: "20261218-120100-1.0.1-2", Version: "1.0.1", Reason: "daily", CreatedAt: "2026-12-18T12:01:00Z"},
	} {
		dir := filepath.Join(root, item.ID)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(item)
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "database.dump"), []byte("dump"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	daemon, err := NewDaemon(DaemonOptions{StateDir: filepath.Join(root, "state"), SnapshotDir: root})
	if err != nil {
		t.Fatal(err)
	}
	items, err := daemon.listSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "20261218-120100-1.0.1-2" {
		t.Fatalf("items = %+v", items)
	}
	for _, item := range items {
		if item.Size <= 0 {
			t.Fatalf("snapshot size was not calculated: %+v", item)
		}
	}
}

func TestDaemonListsMissingSnapshotDirectoryAsEmpty(t *testing.T) {
	root := t.TempDir()
	daemon, err := NewDaemon(DaemonOptions{StateDir: filepath.Join(root, "state"), SnapshotDir: filepath.Join(root, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	items, err := daemon.listSnapshots()
	if err != nil || len(items) != 0 {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
}
