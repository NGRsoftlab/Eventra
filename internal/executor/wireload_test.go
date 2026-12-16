package executor

import (
	"testing"

	"epsgen/internal/config"
)

func testWireLoadSource() SourceConfig {
	source := testSource("wireload", 0, 1000)
	source.WireLoad = config.WireLoadConfig{Interface: " ens224 ", Profile: " IMIX ", Flows: 16}
	return source
}

func TestTargetFromLoadJobAcceptsWireLoad(t *testing.T) {
	job := LoadJobConfig{Duration: "1m", Sources: []SourceConfig{testWireLoadSource()}}
	target, _, _, err := TargetFromLoadJob(job)
	if err != nil {
		t.Fatalf("TargetFromLoadJob() error = %v", err)
	}
	if target.Protocol != "wireload" || target.Transport != "wire" {
		t.Fatalf("target = %+v", target)
	}
	if target.Target != "ens224 -> 198.51.100.1" {
		t.Fatalf("target label = %q", target.Target)
	}
	if target.WireLoad.Profile != config.WireLoadProfileIMIX || target.WireLoad.Flows != 16 {
		t.Fatalf("wire_load = %+v", target.WireLoad)
	}
}

func TestEffectiveTargetNormalizesWireLoad(t *testing.T) {
	target, err := EffectiveTarget(config.TargetConfig{}, testWireLoadSource())
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Protocol != "wireload" || target.Transport != "wire" || target.TLS.Enabled {
		t.Fatalf("target = %+v", target)
	}
	if target.WireLoad.Interface != "ens224" || target.WireLoad.Profile != config.WireLoadProfileIMIX {
		t.Fatalf("wire_load = %+v", target.WireLoad)
	}
	if target.Wire.Interface != "" {
		t.Fatalf("wire block leaked: %+v", target.Wire)
	}
}

func TestEffectiveTargetRejectsBadWireLoad(t *testing.T) {
	cases := map[string]func(*SourceConfig){
		"interface": func(s *SourceConfig) { s.WireLoad.Interface = " " },
		"profile":   func(s *SourceConfig) { s.WireLoad.Profile = "http" },
		"frame":     func(s *SourceConfig) { s.WireLoad.Profile = "syn"; s.WireLoad.FrameSize = 20 },
		"dst ip":    func(s *SourceConfig) { s.WireLoad.DstIP = "300.1.1.1" },
		"dst mac":   func(s *SourceConfig) { s.WireLoad.DstMAC = "oops" },
		"eps":       func(s *SourceConfig) { s.Generation.EPS = 0 },
	}
	for name, mutate := range cases {
		source := testWireLoadSource()
		mutate(&source)
		if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
			t.Errorf("%s: EffectiveTarget() error = nil", name)
		}
	}
}

func TestValidateTemplateInputSkipsWireLoad(t *testing.T) {
	input := EngineInput{Sources: []SourceConfig{testWireLoadSource()}}
	if err := ValidateTemplateInput(input); err != nil {
		t.Fatalf("ValidateTemplateInput() error = %v", err)
	}
}

func TestCapabilitiesEnableWireLoad(t *testing.T) {
	capabilities := normalizeCapabilities(WorkerCapabilities{WireInterfaces: []string{"ens224"}})
	if !containsString(capabilities.Protocols, "wireload") {
		t.Fatalf("protocols = %v, want wireload", capabilities.Protocols)
	}
	if !containsString(capabilities.Transports, "wire") {
		t.Fatalf("transports = %v, want wire", capabilities.Transports)
	}
	service := NewWithCapabilities("worker", WorkerCapabilities{WireInterfaces: []string{"ens224"}})
	if err := service.checkWireInterfaces(config.TargetConfig{}, []SourceConfig{testWireLoadSource()}); err != nil {
		t.Fatalf("checkWireInterfaces() error = %v", err)
	}
	service = NewWithCapabilities("worker", WorkerCapabilities{WireInterfaces: []string{"ens225"}})
	if err := service.checkWireInterfaces(config.TargetConfig{}, []SourceConfig{testWireLoadSource()}); err == nil {
		t.Fatal("checkWireInterfaces() error = nil for a foreign interface")
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
