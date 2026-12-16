package config

import (
	"fmt"
	"strings"
)

const (
	JDBCDriverPostgres = "postgres"
	JDBCDriverOracle   = "oracle"
	JDBCDriverMSSQL    = "mssql"
	JDBCDriverMySQL    = "mysql"
	JDBCDriverClickHS  = "clickhouse"
)

func NormalizeJDBCDriver(driver string) (string, error) {
	switch strings.TrimSpace(strings.ToLower(driver)) {
	case "", JDBCDriverPostgres, "postgresql":
		return JDBCDriverPostgres, nil
	case JDBCDriverOracle:
		return JDBCDriverOracle, nil
	case JDBCDriverMSSQL, "sqlserver", "ms sql", "ms-sql":
		return JDBCDriverMSSQL, nil
	case JDBCDriverMySQL:
		return JDBCDriverMySQL, nil
	case JDBCDriverClickHS, "clickhouse-http", "clickhouse-native", "ch":
		return JDBCDriverClickHS, nil
	default:
		return "", fmt.Errorf("unsupported JDBC driver %q, allowed: postgres/oracle/mssql/mysql/clickhouse", driver)
	}
}

func DefaultJDBCPort(driver string) int {
	switch driver {
	case JDBCDriverOracle:
		return 1521
	case JDBCDriverMSSQL:
		return 1433
	case JDBCDriverMySQL:
		return 3306
	case JDBCDriverClickHS:
		return 9000
	default:
		return 5432
	}
}

func SQLDriverNameForJDBC(driver string) string {
	switch driver {
	case JDBCDriverOracle:
		return "oracle"
	case JDBCDriverMSSQL:
		return "sqlserver"
	case JDBCDriverMySQL:
		return "mysql"
	case JDBCDriverClickHS:
		return "clickhouse"
	default:
		return "postgres"
	}
}

func PostgresSSLMode(tls TLSConfig) string {
	if !tls.Enabled {
		return "disable"
	}
	if tls.InsecureSkipVerify {
		return "require"
	}
	return "verify-full"
}
