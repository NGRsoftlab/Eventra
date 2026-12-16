package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDurationForeverAliases(t *testing.T) {
	tests := []string{`"forever"`, `"infinite"`, `"never"`, `"none"`, `"0"`, `"0s"`}
	for _, raw := range tests {
		var duration Duration
		if err := json.Unmarshal([]byte(raw), &duration); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if duration.Duration != 0 {
			t.Fatalf("unmarshal %s = %s, want forever", raw, duration.Duration)
		}
	}
}

func TestUplinkPublicURLMustBeHTTPS(t *testing.T) {
	cfg := Config{Uplink: UplinkConfig{BindAddr: "0.0.0.0:8443", PublicURL: "http://10.0.0.5:8443"}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "EPSGEN_AGENT_PUBLIC_URL") {
		t.Fatalf("Validate() = %v, want the public url rejected", err)
	}
	cfg.Uplink.PublicURL = "https://10.0.0.5:8443"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want an https public url accepted", err)
	}
}

func TestNodeFileNeedsConsoleAndCertificate(t *testing.T) {
	tlsConfig := ServiceTLSConfig{CAFile: "ca.crt", CertFile: "client.crt", KeyFile: "client.key"}
	tests := []struct {
		name string
		file NodeFile
		want string
	}{
		{"http console", NodeFile{ConsoleURL: "http://console:8443", TLS: tlsConfig}, "console_url"},
		{"no console", NodeFile{TLS: tlsConfig}, "console_url"},
		{"no mtls", NodeFile{ConsoleURL: "https://console:8443"}, "mTLS certificate is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := RenderNodeFile(tt.file); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RenderNodeFile() = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := RenderNodeFile(NodeFile{ConsoleURL: "https://console:8443", TLS: tlsConfig}); err != nil {
		t.Fatalf("RenderNodeFile() = %v, want a valid file", err)
	}
}

func TestDurationRejectsNumericJSON(t *testing.T) {
	var duration Duration
	if err := json.Unmarshal([]byte(`10`), &duration); err == nil {
		t.Fatal("numeric duration was accepted")
	}
}

func TestDurationMarshalForever(t *testing.T) {
	raw, err := json.Marshal(Duration{})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `"forever"` {
		t.Fatalf("marshal zero duration = %s", raw)
	}
}

func TestValidateAppliesOrchestrationDefaults(t *testing.T) {
	cfg := Config{}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.API.Auth.SystemAdminUsername == "" {
		t.Fatal("validate must apply the auth defaults")
	}
}

func TestGeneratorGoGCAppliesDefaultAndEnvOverride(t *testing.T) {
	cfg := Default()
	if cfg.Generator.GOGC != DefaultGeneratorGOGC {
		t.Fatalf("gogc = %d, want %d", cfg.Generator.GOGC, DefaultGeneratorGOGC)
	}

	t.Setenv("EPSGEN_GENERATOR_GOGC", "150")
	overridden := Default()
	ApplyEnv(overridden)
	if overridden.Generator.GOGC != 150 {
		t.Fatalf("gogc after env = %d, want 150", overridden.Generator.GOGC)
	}

	t.Setenv("EPSGEN_GENERATOR_GOGC", "-1")
	disabled := Default()
	ApplyEnv(disabled)
	if disabled.Generator.GOGC != -1 {
		t.Fatalf("gogc after env = %d, want -1", disabled.Generator.GOGC)
	}

	t.Setenv("EPSGEN_GENERATOR_GOGC", "not-a-number")
	broken := Default()
	ApplyEnv(broken)
	if broken.Generator.GOGC != DefaultGeneratorGOGC {
		t.Fatalf("gogc after broken env = %d, want the default", broken.Generator.GOGC)
	}
}

func TestPlanGeneratorMemory(t *testing.T) {
	cases := []struct {
		name           string
		gcPercent      int
		gcExplicit     bool
		envLimit       string
		containerLimit int64
		wantGC         int
		wantLimit      int64
	}{
		{
			name:           "container limit lets the default gc target through",
			gcPercent:      DefaultGeneratorGOGC,
			containerLimit: 1 << 30,
			wantGC:         DefaultGeneratorGOGC,
			wantLimit:      1 << 30 * 80 / 100,
		},
		{
			name:      "no ceiling keeps the Go default",
			gcPercent: DefaultGeneratorGOGC,
			wantGC:    0,
		},
		{
			name:       "explicit gc without a ceiling is honoured",
			gcPercent:  400,
			gcExplicit: true,
			wantGC:     400,
		},
		{
			name:      "native GOMEMLIMIT wins over the cgroup",
			gcPercent: DefaultGeneratorGOGC,
			envLimit:  "512MiB",
			wantGC:    DefaultGeneratorGOGC,
			wantLimit: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanGeneratorMemory(tc.gcPercent, tc.gcExplicit, tc.envLimit, tc.containerLimit)
			if plan.GCPercent != tc.wantGC {
				t.Fatalf("gc percent = %d, want %d (%s)", plan.GCPercent, tc.wantGC, plan.Reason)
			}
			if plan.MemoryLimit != tc.wantLimit {
				t.Fatalf("memory limit = %d, want %d", plan.MemoryLimit, tc.wantLimit)
			}
			if plan.ContainerLimit != tc.containerLimit {
				t.Fatalf("container limit = %d, want %d", plan.ContainerLimit, tc.containerLimit)
			}
		})
	}
}

func TestParseCgroupMemoryLimit(t *testing.T) {
	cases := []struct {
		raw      string
		cgroupV2 bool
		want     int64
	}{
		{"1073741824", true, 1 << 30},
		{"max", true, 0},
		{"", true, 0},
		{"not-a-number", true, 0},
		{"0", true, 0},
		{"9223372036854771712", false, 0},
		{"536870912", false, 512 << 20},
	}
	for _, tc := range cases {
		if got := parseCgroupMemoryLimit(tc.raw, tc.cgroupV2); got != tc.want {
			t.Fatalf("parseCgroupMemoryLimit(%q, v2=%t) = %d, want %d", tc.raw, tc.cgroupV2, got, tc.want)
		}
	}
}

func TestApplyEnvEnablesTLSWhenCertificateFilesAreConfigured(t *testing.T) {
	t.Setenv("EPSGEN_TLS_CERT_FILE", "/etc/epsgen/certs/epsgen.crt")
	t.Setenv("EPSGEN_TLS_KEY_FILE", "/etc/epsgen/certs/epsgen.key")

	cfg := Default()
	ApplyEnv(cfg)

	if !cfg.API.TLS.Enabled {
		t.Fatal("tls was not enabled when certificate files were configured")
	}
}
