package playbook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func TestPlanCoversEveryAction(t *testing.T) {
	cases := map[string][]string{
		ActionInstall:   {"connect", "preflight", "user", "binary", "tls", "config", "unit", "service", "health"},
		ActionUpgrade:   {"connect", "preflight", "user", "binary", "tls", "config", "unit", "service", "health"},
		ActionStart:     {"connect", "preflight", "service", "health"},
		ActionRestart:   {"connect", "preflight", "service", "health"},
		ActionStop:      {"connect", "preflight", "service"},
		ActionUninstall: {"connect", "preflight", "remove"},
	}
	for action, want := range cases {
		t.Run(action, func(t *testing.T) {
			plan := planFor(action)
			if len(plan) != len(want) {
				t.Fatalf("plan has %d steps, want %d", len(plan), len(want))
			}
			for index, step := range plan {
				if step.name != want[index] {
					t.Fatalf("step %d = %q, want %q", index, step.name, want[index])
				}
				if strings.TrimSpace(step.title) == "" {
					t.Fatalf("step %q has no title", step.name)
				}
				if step.run == nil {
					t.Fatalf("step %q has no body", step.name)
				}
			}
		})
	}
	if planFor("reboot") != nil {
		t.Fatal("unknown action must not produce a plan")
	}
}

func TestShellQuoteEscapesSingleQuotes(t *testing.T) {
	if got := shellQuote(`a'b`); got != `'a'\''b'` {
		t.Fatalf("quote = %s", got)
	}
	if got := shellQuoteAll("/a", "/b"); got != "'/a' '/b'" {
		t.Fatalf("quoteAll = %s", got)
	}
}

func TestPrivilegeWrapsOnlyWhenEscalating(t *testing.T) {
	root := privilege{root: true}
	if req := root.request("systemctl daemon-reload", nil); req.Command != "systemctl daemon-reload" || req.Stdin != "" {
		t.Fatalf("root request = %+v", req)
	}
	if !root.available() {
		t.Fatal("root must be available")
	}

	none := privilege{}
	if none.available() {
		t.Fatal("a plain user without sudo must not be available")
	}

	sudo := privilege{prefix: "sudo -S -p ''", password: "pass\n"}
	req := sudo.request("systemctl daemon-reload", nil)
	if !strings.HasPrefix(req.Command, "sudo -S -p '' sh -c ") {
		t.Fatalf("sudo command = %s", req.Command)
	}
	if !strings.Contains(req.Command, "systemctl daemon-reload") {
		t.Fatalf("sudo command lost the payload: %s", req.Command)
	}
	if req.Stdin != "pass\n" {
		t.Fatalf("sudo stdin = %q", req.Stdin)
	}
}

func TestUnitFileMatchesRemoteLayout(t *testing.T) {
	if !strings.Contains(unitFile, BinaryPath+" -config "+ConfigDir+"/%i.json") {
		t.Fatalf("unit does not start the binary with a config file:\n%s", unitFile)
	}
	if !strings.Contains(unitFile, "AmbientCapabilities=CAP_NET_RAW") {
		t.Fatal("unit must grant CAP_NET_RAW, raw sockets are what the generator needs")
	}
	if !strings.Contains(unitFile, "User="+ServiceUser) {
		t.Fatal("unit must run as the service user")
	}
	if got := configPath("generator"); got != "/etc/epsgen-generator/agent.json" {
		t.Fatalf("config path = %s", got)
	}
	if got := unitName("script_runner"); got != "epsgen-script-runner@agent.service" {
		t.Fatalf("unit name = %s", got)
	}
}

func TestLegacyCleanupKeepsTheServiceInstance(t *testing.T) {
	command := legacyCleanupCommand("generator")
	for _, want := range []string{"'/etc/epsgen-generator'/*.json", `[ "$i" = agent ] && continue`, `epsgen-generator@$i.service`} {
		if !strings.Contains(command, want) {
			t.Fatalf("cleanup command lacks %q: %s", want, command)
		}
	}
}

func TestNodeFileRoundTripsThroughTheBinary(t *testing.T) {
	payload, err := config.RenderNodeFile(config.NodeFile{
		ConsoleURL: "https://10.0.0.1:8443",
		TLS: config.ServiceTLSConfig{
			CAFile: tlsCAPath("generator"), CertFile: tlsCertPath("generator"), KeyFile: tlsKeyPath("generator"),
		},
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	path := filepath.Join(t.TempDir(), "agent.json")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if err := config.ApplyGeneratorFile(cfg, path); err != nil {
		t.Fatalf("ApplyGeneratorFile() error = %v", err)
	}
	if cfg.Generator.ConsoleURL != "https://10.0.0.1:8443" || cfg.Generator.TLS.CertFile != "/var/lib/epsgen-generator/agent/tls/client.crt" {
		t.Fatalf("round trip lost data: %+v", cfg.Generator)
	}
}

func TestSupportedArch(t *testing.T) {
	for _, arch := range []string{"x86_64", "amd64", "AMD64"} {
		if !supportedArch(arch) {
			t.Fatalf("%s should be supported", arch)
		}
	}
	if supportedArch("aarch64") {
		t.Fatal("aarch64 is not supported by the shipped binary")
	}
}

func TestInstallCommandKeepsOwnerAndGroupApart(t *testing.T) {
	got := installCommand("0640", "root", ServiceGroup, "/tmp/staged", "/etc/epsgen-generator/8081.json")
	want := "install -D -m 0640 -o root -g epsgen '/tmp/staged' '/etc/epsgen-generator/8081.json'"
	if got != want {
		t.Fatalf("install command =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "-o root:") {
		t.Fatal("install -o takes only the owner, the group belongs to -g")
	}
}

func TestCreateUserCommandMakesTheGroupFirst(t *testing.T) {
	command := createUserCommand()
	groupAt := strings.Index(command, "groupadd")
	userAt := strings.Index(command, "useradd")
	if groupAt < 0 || userAt < 0 {
		t.Fatalf("command = %s", command)
	}
	if groupAt > userAt {
		t.Fatal("the group must be created before the user, config files are chowned to it")
	}
	if !strings.Contains(command, "--gid "+ServiceGroup) {
		t.Fatalf("the user must land in %s: %s", ServiceGroup, command)
	}
	for _, fallback := range []string{"addgroup --system", "adduser --system", "adduser -S"} {
		if !strings.Contains(command, fallback) {
			t.Fatalf("missing fallback %q for hosts without shadow-utils: %s", fallback, command)
		}
	}
}
