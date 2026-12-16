package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const MaxWireInterfaces = 16

var wireInterfaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,14}$`)

func ValidWireInterface(name string) bool {
	return wireInterfaceName.MatchString(name)
}

type NodeFile struct {
	ConsoleURL     string           `json:"console_url"`
	TLS            ServiceTLSConfig `json:"tls"`
	WireInterfaces []string         `json:"wire_interfaces,omitempty"`
}

func (f NodeFile) Validate() error {
	if err := ValidateConsoleURL(f.ConsoleURL); err != nil {
		return fmt.Errorf("console_url: %w", err)
	}
	if !f.TLS.Enabled() {
		return fmt.Errorf("mTLS certificate is required")
	}
	if len(f.WireInterfaces) > MaxWireInterfaces {
		return fmt.Errorf("wire_interfaces: at most %d interfaces allowed", MaxWireInterfaces)
	}
	for _, name := range f.WireInterfaces {
		if !ValidWireInterface(name) {
			return fmt.Errorf("wire_interfaces: invalid interface name %q", name)
		}
	}
	return f.TLS.Validate()
}

func RenderNodeFile(file NodeFile) ([]byte, error) {
	if err := file.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(payload, '\n'), nil
}

func ReadNodeFile(path string) (NodeFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return NodeFile{}, fmt.Errorf("read node config %s: %w", path, err)
	}
	var file NodeFile
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return NodeFile{}, fmt.Errorf("parse node config %s: %w", path, err)
	}
	if err := file.Validate(); err != nil {
		return NodeFile{}, fmt.Errorf("node config %s: %w", path, err)
	}
	file.ConsoleURL = strings.TrimRight(strings.TrimSpace(file.ConsoleURL), "/")
	return file, nil
}

func ApplyGeneratorFile(cfg *Config, path string) error {
	file, err := ReadNodeFile(path)
	if err != nil {
		return err
	}
	cfg.Generator.ConsoleURL = file.ConsoleURL
	cfg.Generator.TLS = file.TLS
	cfg.Generator.WireInterfaces = file.WireInterfaces
	return nil
}

func ApplyScriptRunnerFile(cfg *Config, path string) error {
	file, err := ReadNodeFile(path)
	if err != nil {
		return err
	}
	cfg.ScriptRunner.ConsoleURL = file.ConsoleURL
	cfg.ScriptRunner.TLS = file.TLS
	return nil
}
