package protocol

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"

	"github.com/ClickHouse/clickhouse-go/v2"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"
)

type JDBCSender struct {
	db  *sql.DB
	tls *jdbcTLSMaterial
}

func NewJDBCSender(target config.TargetConfig) (*JDBCSender, error) {
	jdbc := target.JDBC
	driver, err := config.NormalizeJDBCDriver(jdbc.Driver)
	if err != nil {
		return nil, err
	}
	jdbc.Driver = driver

	address := net.JoinHostPort(strings.TrimSpace(jdbc.Host), strconv.Itoa(jdbc.Port))
	material, err := newJDBCTLSMaterial(driver, target.TLS, address)
	if err != nil {
		return nil, err
	}

	dsn, err := jdbcDSN(jdbc, target.TLS, material)
	if err != nil {
		material.close()
		return nil, err
	}
	db, err := openJDBC(driver, dsn, target.TLS, address)
	if err != nil {
		material.close()
		return nil, err
	}
	if jdbc.MaxOpenConns > 0 {
		db.SetMaxOpenConns(jdbc.MaxOpenConns)
	}
	if jdbc.MaxIdleConns > 0 {
		db.SetMaxIdleConns(jdbc.MaxIdleConns)
	}
	db.SetConnMaxLifetime(5 * time.Minute)
	return &JDBCSender{db: db, tls: material}, nil
}

func openJDBC(driver, dsn string, tlsCfg config.TLSConfig, address string) (*sql.DB, error) {
	if driver == config.JDBCDriverClickHS && tlsCfg.Enabled && tlsCfg.HasMaterial() {
		options, err := clickhouse.ParseDSN(dsn)
		if err != nil {
			return nil, err
		}
		built, err := BuildTLSConfig(tlsCfg, address)
		if err != nil {
			return nil, err
		}
		options.TLS = built
		return clickhouse.OpenDB(options), nil
	}
	return sql.Open(config.SQLDriverNameForJDBC(driver), dsn)
}

func (s *JDBCSender) Send(ctx context.Context, payload []byte) error {
	query := strings.TrimSpace(string(payload))
	if query == "" {
		return fmt.Errorf("JDBC payload is empty: SQL query was not produced")
	}
	_, err := s.db.ExecContext(ctx, query)
	return err
}

func (s *JDBCSender) NeedsPerSendTimeout() bool {
	return true
}

func (s *JDBCSender) AllowsPayloadReuse() bool {
	return true
}

func (s *JDBCSender) Close() error {
	defer s.tls.close()
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func jdbcDSN(jdbc config.JDBCConfig, tlsCfg config.TLSConfig, material *jdbcTLSMaterial) (string, error) {
	host := strings.TrimSpace(jdbc.Host)
	if host == "" {
		return "", fmt.Errorf("database host is required for JDBC")
	}
	port := jdbc.Port
	if port <= 0 {
		port = config.DefaultJDBCPort(jdbc.Driver)
	}
	if port > 65535 {
		return "", fmt.Errorf("database port for JDBC must be between 1 and 65535")
	}
	database := strings.TrimSpace(jdbc.Database)
	if database == "" {
		return "", fmt.Errorf("database name is required for JDBC")
	}
	username := strings.TrimSpace(jdbc.Username)
	if username == "" {
		return "", fmt.Errorf("database user is required for JDBC")
	}

	switch jdbc.Driver {
	case config.JDBCDriverClickHS:
		u := url.URL{
			Scheme: "clickhouse",
			User:   url.UserPassword(username, jdbc.Password),
			Host:   net.JoinHostPort(host, strconv.Itoa(port)),
			Path:   "/" + database,
		}
		if tlsCfg.Enabled {
			query := u.Query()
			query.Set("secure", "true")
			if tlsCfg.InsecureSkipVerify {
				query.Set("skip_verify", "true")
			}
			u.RawQuery = query.Encode()
		}
		return u.String(), nil
	case config.JDBCDriverMySQL:
		dsn := fmt.Sprintf("%s:%s@tcp(%s)/%s", username, jdbc.Password, net.JoinHostPort(host, strconv.Itoa(port)), database)
		if param := mysqlTLSParam(material, tlsCfg); param != "" {
			dsn += "?tls=" + url.QueryEscape(param)
		}
		return dsn, nil
	case config.JDBCDriverMSSQL:
		u := url.URL{
			Scheme: "sqlserver",
			User:   url.UserPassword(username, jdbc.Password),
			Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		}
		query := u.Query()
		query.Set("database", database)
		if tlsCfg.Enabled {
			query.Set("encrypt", "true")
			if tlsCfg.InsecureSkipVerify {
				query.Set("trustservercertificate", "true")
			}
			if material != nil && material.caPath != "" {
				query.Set("certificate", material.caPath)
			}
			if name := strings.TrimSpace(tlsCfg.ServerName); name != "" {
				query.Set("hostnameincertificate", name)
			}
		} else {
			query.Set("encrypt", "disable")
		}
		u.RawQuery = query.Encode()
		return u.String(), nil
	case config.JDBCDriverOracle:
		u := url.URL{
			Scheme: "oracle",
			User:   url.UserPassword(username, jdbc.Password),
			Host:   net.JoinHostPort(host, strconv.Itoa(port)),
			Path:   "/" + database,
		}
		if tlsCfg.Enabled {
			query := u.Query()
			query.Set("SSL", "true")
			if tlsCfg.InsecureSkipVerify {
				query.Set("SSL Verify", "false")
			}
			u.RawQuery = query.Encode()
		}
		return u.String(), nil
	default:
		u := url.URL{
			Scheme: "postgres",
			User:   url.UserPassword(username, jdbc.Password),
			Host:   net.JoinHostPort(host, strconv.Itoa(port)),
			Path:   "/" + database,
		}
		query := u.Query()
		query.Set("sslmode", config.PostgresSSLMode(tlsCfg))
		if material != nil {
			if material.caPath != "" {
				query.Set("sslrootcert", material.caPath)
			}
			if material.certPath != "" {
				query.Set("sslcert", material.certPath)
			}
			if material.keyPath != "" {
				query.Set("sslkey", material.keyPath)
			}
		}
		u.RawQuery = query.Encode()
		return u.String(), nil
	}
}
