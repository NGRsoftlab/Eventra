package protocol

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"epsgen/internal/config"

	mysqldriver "github.com/go-sql-driver/mysql"
)

var jdbcTLSCounter atomic.Uint64

type jdbcTLSMaterial struct {
	dir      string
	caPath   string
	certPath string
	keyPath  string
	mysqlTLS string
}

func newJDBCTLSMaterial(driver string, tlsCfg config.TLSConfig, address string) (*jdbcTLSMaterial, error) {
	material := &jdbcTLSMaterial{}
	if !tlsCfg.Enabled {
		return material, nil
	}
	if err := material.checkDriverSupport(driver, tlsCfg); err != nil {
		return nil, err
	}
	if driver == config.JDBCDriverMySQL {
		if err := material.registerMySQL(tlsCfg, address); err != nil {
			return nil, err
		}
		return material, nil
	}
	if driver == config.JDBCDriverClickHS {
		return material, nil
	}
	if !tlsCfg.HasMaterial() {
		return material, nil
	}
	if err := material.writeFiles(tlsCfg); err != nil {
		material.close()
		return nil, err
	}
	return material, nil
}

func (m *jdbcTLSMaterial) checkDriverSupport(driver string, tlsCfg config.TLSConfig) error {
	switch driver {
	case config.JDBCDriverMSSQL:
		if tlsCfg.HasClientCertificate() {
			return fmt.Errorf("jdbc: driver mssql does not support client certificates")
		}
	case config.JDBCDriverOracle:
		if tlsCfg.HasMaterial() {
			return fmt.Errorf("jdbc: driver oracle does not support inline certificates, only SSL without a custom trust store")
		}
	}
	return nil
}

func (m *jdbcTLSMaterial) registerMySQL(tlsCfg config.TLSConfig, address string) error {
	if !tlsCfg.HasMaterial() {
		return nil
	}
	built, err := BuildTLSConfig(tlsCfg, address)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("epsgen-%d", jdbcTLSCounter.Add(1))
	if err := mysqldriver.RegisterTLSConfig(name, built); err != nil {
		return fmt.Errorf("jdbc: register mysql tls config: %w", err)
	}
	m.mysqlTLS = name
	return nil
}

func (m *jdbcTLSMaterial) writeFiles(tlsCfg config.TLSConfig) error {
	dir, err := os.MkdirTemp("", "epsgen-jdbc-tls-")
	if err != nil {
		return fmt.Errorf("jdbc: temp dir for certificates: %w", err)
	}
	m.dir = dir
	write := func(name, content string) (string, error) {
		content = strings.TrimSpace(content)
		if content == "" {
			return "", nil
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
			return "", fmt.Errorf("jdbc: write %s: %w", name, err)
		}
		return path, nil
	}
	if m.caPath, err = write("ca.pem", tlsCfg.CACertPEM); err != nil {
		return err
	}
	if m.certPath, err = write("client.pem", tlsCfg.ClientCertPEM); err != nil {
		return err
	}
	if m.keyPath, err = write("client.key", tlsCfg.ClientKeyPEM); err != nil {
		return err
	}
	return nil
}

func (m *jdbcTLSMaterial) close() {
	if m == nil {
		return
	}
	if m.mysqlTLS != "" {
		mysqldriver.DeregisterTLSConfig(m.mysqlTLS)
		m.mysqlTLS = ""
	}
	if m.dir != "" {
		os.RemoveAll(m.dir)
		m.dir = ""
	}
}

func mysqlTLSParam(material *jdbcTLSMaterial, tlsCfg config.TLSConfig) string {
	if !tlsCfg.Enabled {
		return ""
	}
	if material != nil && material.mysqlTLS != "" {
		return material.mysqlTLS
	}
	if tlsCfg.InsecureSkipVerify {
		return "skip-verify"
	}
	return "true"
}
