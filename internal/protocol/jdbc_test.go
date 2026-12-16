package protocol

import (
	"os"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func TestJDBCDSNByDriver(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		port   int
		parts  []string
	}{
		{
			name:   "postgres",
			driver: config.JDBCDriverPostgres,
			port:   0,
			parts:  []string{"postgres://", "sslmode=disable"},
		},
		{
			name:   "oracle",
			driver: config.JDBCDriverOracle,
			port:   0,
			parts:  []string{"oracle://", ":1521/"},
		},
		{
			name:   "mssql",
			driver: config.JDBCDriverMSSQL,
			port:   0,
			parts:  []string{"sqlserver://", ":1433", "database=events"},
		},
		{
			name:   "mysql",
			driver: config.JDBCDriverMySQL,
			port:   0,
			parts:  []string{"@tcp(", ":3306", ")/events"},
		},
		{
			name:   "clickhouse",
			driver: config.JDBCDriverClickHS,
			port:   0,
			parts:  []string{"clickhouse://", ":9000/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn, err := jdbcDSN(config.JDBCConfig{
				Driver:   tt.driver,
				Host:     "127.0.0.1",
				Port:     tt.port,
				Database: "events",
				Username: "epsgen",
				Password: "secret",
			}, config.TLSConfig{}, nil)
			if err != nil {
				t.Fatalf("jdbcDSN() error = %v", err)
			}
			for _, part := range tt.parts {
				if !strings.Contains(dsn, part) {
					t.Fatalf("jdbcDSN() = %q, want to contain %q", dsn, part)
				}
			}
		})
	}
}

func TestJDBCDSNWithTLS(t *testing.T) {
	base := config.JDBCConfig{
		Host:     "127.0.0.1",
		Database: "events",
		Username: "epsgen",
		Password: "secret",
	}
	tests := []struct {
		name   string
		driver string
		tls    config.TLSConfig
		parts  []string
	}{
		{
			name:   "postgres verify",
			driver: config.JDBCDriverPostgres,
			tls:    config.TLSConfig{Enabled: true},
			parts:  []string{"sslmode=verify-full"},
		},
		{
			name:   "postgres insecure",
			driver: config.JDBCDriverPostgres,
			tls:    config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
			parts:  []string{"sslmode=require"},
		},
		{
			name:   "mysql skip verify",
			driver: config.JDBCDriverMySQL,
			tls:    config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
			parts:  []string{"tls=skip-verify"},
		},
		{
			name:   "mysql verify",
			driver: config.JDBCDriverMySQL,
			tls:    config.TLSConfig{Enabled: true},
			parts:  []string{"tls=true"},
		},
		{
			name:   "mssql encrypt",
			driver: config.JDBCDriverMSSQL,
			tls:    config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
			parts:  []string{"encrypt=true", "trustservercertificate=true"},
		},
		{
			name:   "clickhouse secure",
			driver: config.JDBCDriverClickHS,
			tls:    config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
			parts:  []string{"secure=true", "skip_verify=true"},
		},
		{
			name:   "oracle ssl",
			driver: config.JDBCDriverOracle,
			tls:    config.TLSConfig{Enabled: true},
			parts:  []string{"SSL=true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			jdbc := base
			jdbc.Driver = tt.driver
			dsn, err := jdbcDSN(jdbc, tt.tls, nil)
			if err != nil {
				t.Fatalf("jdbcDSN() error = %v", err)
			}
			for _, part := range tt.parts {
				if !strings.Contains(dsn, part) {
					t.Fatalf("jdbcDSN() = %q, want to contain %q", dsn, part)
				}
			}
		})
	}
}

func TestJDBCTLSMaterialWritesFiles(t *testing.T) {
	cert, key := selfSignedPEM(t)
	tlsCfg := config.TLSConfig{Enabled: true, CACertPEM: cert, ClientCertPEM: cert, ClientKeyPEM: key}
	material, err := newJDBCTLSMaterial(config.JDBCDriverPostgres, tlsCfg, "127.0.0.1:5432")
	if err != nil {
		t.Fatalf("newJDBCTLSMaterial() error = %v", err)
	}
	for _, path := range []string{material.caPath, material.certPath, material.keyPath} {
		if path == "" {
			t.Fatal("certificate path is empty")
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
	}
	dir := material.dir
	material.close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s survived close", dir)
	}
}

func TestJDBCTLSMaterialRejectsUnsupportedDrivers(t *testing.T) {
	cert, key := selfSignedPEM(t)
	if _, err := newJDBCTLSMaterial(config.JDBCDriverMSSQL, config.TLSConfig{
		Enabled: true, ClientCertPEM: cert, ClientKeyPEM: key,
	}, "127.0.0.1:1433"); err == nil {
		t.Fatal("mssql accepted a client certificate")
	}
	if _, err := newJDBCTLSMaterial(config.JDBCDriverOracle, config.TLSConfig{
		Enabled: true, CACertPEM: cert,
	}, "127.0.0.1:1521"); err == nil {
		t.Fatal("oracle accepted a CA certificate")
	}
}
