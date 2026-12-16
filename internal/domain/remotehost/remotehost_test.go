package remotehost

import (
	"testing"

	"epsgen/internal/domain"
)

func TestNewFillsDefaults(t *testing.T) {
	host, err := New(Host{Name: "gen-1", Host: "10.0.0.7", Username: "deploy"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if host.SSHPort != DefaultSSHPort {
		t.Fatalf("ssh port = %d, want %d", host.SSHPort, DefaultSSHPort)
	}
	if host.State != StateNew {
		t.Fatalf("state = %q, want %q", host.State, StateNew)
	}
}

func TestNewRejectsBadInput(t *testing.T) {
	cases := map[string]Host{
		"no name":     {Host: "10.0.0.7", Username: "deploy"},
		"no host":     {Name: "gen-1", Username: "deploy"},
		"no username": {Name: "gen-1", Host: "10.0.0.7"},
		"spacey host": {Name: "gen-1", Host: "10.0.0.7 8081", Username: "deploy"},
		"ssh port":    {Name: "gen-1", Host: "10.0.0.7", Username: "deploy", SSHPort: 70000},
	}
	for name, host := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(host); err == nil {
				t.Fatal("expected an error")
			} else if domain.KindOf(err) != domain.KindInvalid {
				t.Fatalf("kind = %v, want invalid", domain.KindOf(err))
			}
		})
	}
}

func TestValidAction(t *testing.T) {
	for _, action := range []string{ActionInstall, ActionUpgrade, ActionStart, ActionStop, ActionRestart, ActionUninstall} {
		if !ValidAction(action) {
			t.Fatalf("%q should be valid", action)
		}
	}
	if ValidAction("reboot") {
		t.Fatal("reboot should not be a valid action")
	}
}

func TestAcceptsNodesWhileInstallingOrInstalled(t *testing.T) {
	host := Host{State: StateInstalling, ScriptRunnerState: StateFailed, CertSerial: "a1", ScriptRunnerCertSerial: "b2"}
	if !host.Accepts(ComponentGenerator) || host.Serial(ComponentGenerator) != "a1" {
		t.Fatal("a generator being installed must be able to connect with its certificate")
	}
	if host.Accepts(ComponentScriptRunner) {
		t.Fatal("a failed script runner must not be accepted")
	}
	if host.Serial(ComponentScriptRunner) != "b2" {
		t.Fatal("each component keeps its own certificate serial")
	}
}

func TestConflictsCarryStableCodes(t *testing.T) {
	if code := NameConflict("gen-1").Code; code != "name_conflict" {
		t.Fatalf("name conflict code = %q", code)
	}
	if kind := domain.KindOf(RunInProgress("gen-1", ComponentGenerator, "abc")); kind != domain.KindConflict {
		t.Fatalf("run in progress kind = %v", kind)
	}
}

func TestNormalizeRunsLimit(t *testing.T) {
	if got := NormalizeRunsLimit(0); got != RunsDefaultLimit {
		t.Fatalf("limit(0) = %d", got)
	}
	if got := NormalizeRunsLimit(RunsMaxLimit + 10); got != RunsMaxLimit {
		t.Fatalf("limit(over) = %d", got)
	}
	if got := NormalizeRunsLimit(7); got != 7 {
		t.Fatalf("limit(7) = %d", got)
	}
}

func TestRunActive(t *testing.T) {
	if !(Run{Status: StatusRunning}).Active() {
		t.Fatal("running run must be active")
	}
	if (Run{Status: StatusFailed}).Active() {
		t.Fatal("failed run must not be active")
	}
}

func TestOutdatedNeedsBothDigests(t *testing.T) {
	installed := Host{State: StateInstalled, BinarySHA256: "old"}
	if !installed.Outdated("new") {
		t.Fatal("an installed host on an older binary is outdated")
	}
	if installed.Outdated("old") {
		t.Fatal("the same digest is not outdated")
	}
	if installed.Outdated("") {
		t.Fatal("without a current digest nothing can be compared")
	}
	if (Host{State: StateInstalled}).Outdated("new") {
		t.Fatal("a host installed before digests were recorded must not be flagged")
	}
	if (Host{State: StateNew, BinarySHA256: "old"}).Outdated("new") {
		t.Fatal("a host with nothing installed has nothing to update")
	}
}

func TestNewNormalizesWireInterfaces(t *testing.T) {
	host, err := New(Host{Name: "gen-1", Host: "10.0.0.7", Username: "deploy", WireInterfaces: []string{" ens224 ", "", "ens224", "ens256"}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if len(host.WireInterfaces) != 2 || host.WireInterfaces[0] != "ens224" || host.WireInterfaces[1] != "ens256" {
		t.Fatalf("wire interfaces = %v", host.WireInterfaces)
	}
	for _, name := range []string{"eth0; reboot", "an-interface-name-too-long", "-eth"} {
		_, err := New(Host{Name: "gen-1", Host: "10.0.0.7", Username: "deploy", WireInterfaces: []string{name}})
		if domain.KindOf(err) != domain.KindInvalid {
			t.Fatalf("New(%q) error = %v, want invalid", name, err)
		}
	}
}
