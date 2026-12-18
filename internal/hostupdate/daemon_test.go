package hostupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDaemonApplyRunsSnapshotInstallAndHealth(t *testing.T) {
	fixture := newDaemonFixture(t)
	daemon := fixture.newDaemon(t, nil)
	if !daemon.begin("update", "1.0.2") {
		t.Fatal("operation did not start")
	}
	daemon.apply(fixture.release)
	status := daemon.currentStatus()
	if status.State != "succeeded" {
		t.Fatalf("state = %s, error = %s", status.State, status.Error)
	}
	if status.SnapshotID != "snapshot-1" {
		t.Fatalf("snapshot id = %q", status.SnapshotID)
	}
	if got := strings.Join(fixture.steps(), ","); got != "snapshot,dpkg,install,health,expose" {
		t.Fatalf("steps = %s", got)
	}
}

func TestDaemonApplyRollsBackFailedHealthCheck(t *testing.T) {
	fixture := newDaemonFixture(t)
	var healthCalls int
	daemon := fixture.newDaemon(t, func(step string) error {
		if step == "health" {
			healthCalls++
			if healthCalls == 1 {
				return fmt.Errorf("new version is unhealthy")
			}
		}
		return nil
	})
	daemon.begin("update", "1.0.2")
	daemon.apply(fixture.release)
	status := daemon.currentStatus()
	if status.State != "failed" || !status.RolledBack {
		t.Fatalf("state = %+v", status)
	}
	if got := strings.Join(fixture.steps(), ","); got != "snapshot,dpkg,install,health,rollback,health,expose" {
		t.Fatalf("steps = %s", got)
	}
}

type daemonFixture struct {
	dir       string
	release   Release
	publicKey string
	server    *httptest.Server
	mu        sync.Mutex
	calls     []string
}

func newDaemonFixture(t *testing.T) *daemonFixture {
	t.Helper()
	fixture := &daemonFixture{dir: t.TempDir()}
	packageBytes := []byte("debian package")
	hash := sha256.Sum256(packageBytes)
	manifestBytes, _ := json.Marshal(Manifest{
		Version: "1.0.2", Package: "epsgen_1.0.2_amd64.deb",
		SHA256: hex.EncodeToString(hash[:]), Size: int64(len(packageBytes)),
	})
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fixture.publicKey = hex.EncodeToString(publicKey)
	signature := hex.EncodeToString(ed25519.Sign(privateKey, manifestBytes))
	fixture.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			_, _ = w.Write(manifestBytes)
		case "/signature":
			_, _ = fmt.Fprintln(w, signature)
		case "/package":
			_, _ = w.Write(packageBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.server.Close)
	fixture.release = Release{
		Version: "1.0.2", PackageURL: fixture.server.URL + "/package",
		ManifestURL: fixture.server.URL + "/manifest", SignatureURL: fixture.server.URL + "/signature",
	}
	if err := os.WriteFile(filepath.Join(fixture.dir, "VERSION"), []byte("1.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *daemonFixture) newDaemon(t *testing.T, fail func(step string) error) *Daemon {
	t.Helper()
	daemon, err := NewDaemon(DaemonOptions{
		StateDir: filepath.Join(f.dir, "state"), CacheDir: filepath.Join(f.dir, "cache"),
		CLIPath: "/fake/epsgen", VersionFile: filepath.Join(f.dir, "VERSION"),
		PublicKey: f.publicKey, HTTPClient: f.server.Client(),
		RunCommand: func(_ context.Context, step, _ string, _ []string, _ []string) error {
			f.mu.Lock()
			f.calls = append(f.calls, step)
			f.mu.Unlock()
			if step == "snapshot" {
				if err := os.WriteFile(filepath.Join(f.dir, "state", "snapshot.id"), []byte("snapshot-1\n"), 0600); err != nil {
					return err
				}
			}
			if step == "dpkg" {
				if err := os.WriteFile(filepath.Join(f.dir, "VERSION"), []byte("1.0.2\n"), 0600); err != nil {
					return err
				}
			}
			if fail != nil {
				return fail(step)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return daemon
}

func (f *daemonFixture) steps() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}
