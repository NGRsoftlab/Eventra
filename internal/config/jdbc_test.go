package config

import "testing"

func TestNormalizeJDBCDriver(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: JDBCDriverPostgres},
		{in: "postgres", want: JDBCDriverPostgres},
		{in: "postgresql", want: JDBCDriverPostgres},
		{in: "oracle", want: JDBCDriverOracle},
		{in: "mssql", want: JDBCDriverMSSQL},
		{in: "sqlserver", want: JDBCDriverMSSQL},
		{in: "ms sql", want: JDBCDriverMSSQL},
		{in: "mysql", want: JDBCDriverMySQL},
		{in: "clickhouse", want: JDBCDriverClickHS},
		{in: "ch", want: JDBCDriverClickHS},
		{in: "sqlite", wantErr: true},
	}
	for _, tt := range tests {
		got, err := NormalizeJDBCDriver(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Fatalf("NormalizeJDBCDriver(%q) error = nil, want error", tt.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizeJDBCDriver(%q) error = %v", tt.in, err)
		}
		if got != tt.want {
			t.Fatalf("NormalizeJDBCDriver(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDefaultJDBCPort(t *testing.T) {
	tests := []struct {
		driver string
		want   int
	}{
		{driver: JDBCDriverPostgres, want: 5432},
		{driver: JDBCDriverOracle, want: 1521},
		{driver: JDBCDriverMSSQL, want: 1433},
		{driver: JDBCDriverMySQL, want: 3306},
		{driver: JDBCDriverClickHS, want: 9000},
	}
	for _, tt := range tests {
		if got := DefaultJDBCPort(tt.driver); got != tt.want {
			t.Fatalf("DefaultJDBCPort(%q) = %d, want %d", tt.driver, got, tt.want)
		}
	}
}
