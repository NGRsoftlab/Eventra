package executor

import (
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
)

func testSource(protocol string, port int, eps int) SourceConfig {
	return SourceConfig{
		Name: protocol,
		Type: protocol,
		Receiver: ReceiverConfig{
			Host:      "127.0.0.1",
			Port:      port,
			Transport: DefaultTransport(protocol),
		},
		Sender: SenderConfig{
			Hostname: "host-1",
		},
		Generation: GenerationConfig{
			EPS: float64(eps),
		},
	}
}

func testJDBCSource(eps int) SourceConfig {
	return SourceConfig{
		Name: "jdbc",
		Type: "jdbc",
		JDBC: config.JDBCConfig{
			Driver:   "postgres",
			Host:     "127.0.0.1",
			Port:     5432,
			Database: "events",
			Table:    "raw_events",
			Username: "epsgen",
			Password: "secret",
			SSLMode:  "disable",
		},
		Generation: GenerationConfig{
			EPS: float64(eps),
		},
	}
}

func testJDBCSourceWithDriver(eps int, driver string) SourceConfig {
	source := testJDBCSource(eps)
	source.JDBC.Driver = driver
	source.JDBC.Port = 0
	return source
}

func TestEffectiveTargetOverridesTransportAndPort(t *testing.T) {
	base := config.TargetConfig{
		Protocol:   "syslog",
		Target:     "127.0.0.1:514",
		Transport:  "udp",
		SourcePort: 1514,
	}

	source := testSource("syslog", 514, 100)
	source.Receiver.Transport = "tcp"
	source.Sender.SourcePort = 2514
	target, err := EffectiveTarget(base, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Transport != "tcp" {
		t.Fatalf("transport = %q, want tcp", target.Transport)
	}
	if target.SourcePort != 2514 {
		t.Fatalf("source port = %d, want 2514", target.SourcePort)
	}
}

func TestEffectiveTargetAutoPortDoesNotUseBaseSourcePort(t *testing.T) {
	base := config.TargetConfig{
		Protocol:   "syslog",
		Target:     "127.0.0.1:514",
		Transport:  "udp",
		SourcePort: 1514,
	}

	target, err := EffectiveTarget(base, testSource("syslog", 514, 100))
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.SourcePort != 0 {
		t.Fatalf("source port = %d, want auto port 0", target.SourcePort)
	}
}

func TestEffectiveTargetRejectsProtocolTransportMismatch(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "netflow",
		Target:    "127.0.0.1:2055",
		Transport: "udp",
	}

	source := testSource("netflow", 2055, 100)
	source.Receiver.Transport = "tcp"
	_, err := EffectiveTarget(base, source)
	if err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want mismatch error")
	}
	if !strings.Contains(err.Error(), "netflow sources must use udp") {
		t.Fatalf("error = %q, want netflow transport detail", err.Error())
	}
}

func TestEffectiveTargetAllowsNetFlowSourceProtocol(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "syslog",
		Target:    "127.0.0.1:2055",
		Transport: "tcp",
	}

	source := testSource("netflow", 2055, 100)
	source.NetFlow = config.NetFlowConfig{
		Version: 9,
	}
	target, err := EffectiveTarget(base, SourceConfig{
		Name:       source.Name,
		Type:       source.Type,
		Receiver:   source.Receiver,
		Sender:     source.Sender,
		Generation: source.Generation,
		NetFlow:    source.NetFlow,
	})
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Protocol != "netflow" {
		t.Fatalf("protocol = %q, want netflow", target.Protocol)
	}
	if target.Transport != "udp" {
		t.Fatalf("transport = %q, want netflow default udp", target.Transport)
	}
	if target.NetFlow.Version != 9 {
		t.Fatalf("netflow version = %d, want 9", target.NetFlow.Version)
	}
	if target.NetFlow.TemplateInterval != 20 {
		t.Fatalf("template interval = %d, want normalized 20", target.NetFlow.TemplateInterval)
	}
}

func TestSenderKeyIncludesProtocolOptions(t *testing.T) {
	base := config.TargetConfig{
		Protocol:   "netflow",
		Target:     "127.0.0.1:2055",
		Transport:  "udp",
		SourcePort: 0,
		NetFlow:    config.NetFlowConfig{Version: 5, TemplateInterval: 20},
	}
	other := base
	other.NetFlow.Version = 9

	if base.SenderKey() == other.SenderKey() {
		t.Fatalf("sender keys should differ when netflow options differ")
	}
}

func TestEffectiveTargetCarriesUDPProtection(t *testing.T) {
	source := testSource("raw", 5055, 100)
	source.Receiver.UDP = &config.UDPConfig{
		MaxPayloadBytes: 1400,
		OversizePolicy:  config.UDPOversizeTruncate,
	}

	target, err := EffectiveTarget(config.TargetConfig{}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.UDP.MaxPayloadBytes != 1400 || target.UDP.OversizePolicy != config.UDPOversizeTruncate {
		t.Fatalf("udp config = %+v, want 1400/truncate", target.UDP)
	}
}

func TestEffectiveTargetRejectsInvalidUDPProtection(t *testing.T) {
	source := testSource("syslog", 514, 100)
	source.Receiver.UDP = &config.UDPConfig{
		MaxPayloadBytes: 1400,
		OversizePolicy:  "split",
	}

	_, err := EffectiveTarget(config.TargetConfig{}, source)
	if err == nil || !strings.Contains(err.Error(), "oversize policy") {
		t.Fatalf("EffectiveTarget() error = %v, want invalid policy error", err)
	}
}

func TestSenderKeyIncludesUDPProtection(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "syslog",
		Target:    "127.0.0.1:514",
		Transport: "udp",
		UDP: config.UDPConfig{
			MaxPayloadBytes: 1400,
			OversizePolicy:  config.UDPOversizeTruncate,
		},
	}
	other := base
	other.UDP.MaxPayloadBytes = 1180

	if base.SenderKey() == other.SenderKey() {
		t.Fatal("sender keys should differ when udp payload limits differ")
	}
}

func TestSenderKeyIncludesJDBCOptions(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "jdbc",
		Transport: "jdbc",
		Target:    "postgres://127.0.0.1:5432/events/raw_events",
		JDBC: config.JDBCConfig{
			Driver:   "postgres",
			Host:     "127.0.0.1",
			Port:     5432,
			Database: "events",
			Table:    "raw_events",
			Username: "epsgen",
			Password: "secret-a",
			SSLMode:  "disable",
		},
	}
	other := base
	other.JDBC.Password = "secret-b"

	if base.SenderKey() == other.SenderKey() {
		t.Fatalf("sender keys should differ when jdbc credentials differ")
	}
}

func TestSenderKeyIncludesBeatsMetadata(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "beats",
		Transport: "tcp",
		Target:    "127.0.0.1:5044",
		Beats:     config.BeatsConfig{Namespace: "ms-exchange"},
	}
	other := base
	other.Beats.Namespace = "ad-security"

	if base.SenderKey() == other.SenderKey() {
		t.Fatalf("sender keys should differ when beats namespace differs")
	}
}

func TestEffectiveTargetCarriesBeatsMetadata(t *testing.T) {
	source := testSource("beats", 5044, 10)
	source.Beats = config.BeatsConfig{
		Beat:      " Filebeat ",
		Version:   "7",
		Namespace: " ms-exchange ",
	}

	target, err := EffectiveTarget(config.TargetConfig{}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Beats.Beat != "Filebeat" || target.Beats.Namespace != "ms-exchange" {
		t.Fatalf("beats config = %+v, want trimmed values", target.Beats)
	}
}

func TestEffectiveTargetDropsBeatsMetadataForOtherProtocols(t *testing.T) {
	source := testSource("syslog", 514, 10)
	source.Beats = config.BeatsConfig{Namespace: "ms-exchange"}

	target, err := EffectiveTarget(config.TargetConfig{Beats: config.BeatsConfig{Namespace: "stale"}}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Beats != (config.BeatsConfig{}) {
		t.Fatalf("beats config = %+v, want empty for syslog", target.Beats)
	}
}

func TestEffectiveTargetRejectsInvalidBeatsNamespace(t *testing.T) {
	source := testSource("beats", 5044, 10)
	source.Beats = config.BeatsConfig{Namespace: "ms exchange"}

	if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want rejection of whitespace in namespace")
	}
}

func TestEffectiveTargetNormalizesBeatsCodec(t *testing.T) {
	source := testSource("beats", 5044, 10)
	source.Beats = config.BeatsConfig{Codec: " Plain "}

	target, err := EffectiveTarget(config.TargetConfig{}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Beats.Codec != config.BeatsCodecPlain {
		t.Fatalf("beats codec = %q, want plain", target.Beats.Codec)
	}

	source.Beats = config.BeatsConfig{Codec: "json_lines"}
	if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want rejection of unknown codec")
	}
}

func TestEffectiveTargetNormalizesRawCodec(t *testing.T) {
	source := testSource("raw", 5000, 10)
	source.Raw = config.RawConfig{Codec: " JSON_LINES "}

	target, err := EffectiveTarget(config.TargetConfig{}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Raw.Codec != config.RawCodecJSONLines || target.Raw.Encoding != "text" {
		t.Fatalf("raw config = %+v, want text + json_lines", target.Raw)
	}

	source.Raw = config.RawConfig{Encoding: "hex", Codec: config.RawCodecJSONLines}
	if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want rejection of json_lines with hex")
	}
	source.Raw = config.RawConfig{Codec: "ndjson"}
	if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want rejection of unknown codec")
	}
}

func TestEffectiveTargetAcceptsHTTP(t *testing.T) {
	source := testSource("http", 8080, 25)
	source.Receiver.Transport = "https"
	source.HTTP = config.HTTPConfig{
		Method:  "put",
		Path:    "api/events",
		Headers: map[string]string{"Content-Type": "application/json"},
		Query:   map[string]string{"source": "epsgen"},
	}

	target, err := EffectiveTarget(config.TargetConfig{}, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Protocol != "http" || target.Transport != "https" {
		t.Fatalf("target identity = %+v", target)
	}
	if target.Target != "127.0.0.1:8080" {
		t.Fatalf("target = %q, want 127.0.0.1:8080", target.Target)
	}
	if target.HTTP.Method != "PUT" || target.HTTP.Path != "/api/events" {
		t.Fatalf("http config = %+v", target.HTTP)
	}
}

func TestSenderKeyIncludesHTTPOptions(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "http",
		Transport: "http",
		Target:    "127.0.0.1:8080",
		HTTP: config.HTTPConfig{
			Scheme:  "http",
			Method:  "POST",
			Path:    "/api/events",
			Headers: map[string]string{"Content-Type": "application/json"},
		},
	}
	other := base
	other.HTTP.Path = "/api/other"

	if base.SenderKey() == other.SenderKey() {
		t.Fatalf("sender keys should differ when http options differ")
	}
}

func TestTargetFromLoadJobNormalizesDefaults(t *testing.T) {
	job := LoadJobConfig{
		Sources: []SourceConfig{
			testSource("netflow", 2055, 50),
		},
	}

	target, interval, duration, err := TargetFromLoadJob(job)
	if err != nil {
		t.Fatalf("TargetFromLoadJob() error = %v", err)
	}
	if target.Name != "load-job" || target.Protocol != "netflow" || target.Transport != "udp" {
		t.Fatalf("target identity = %+v", target)
	}
	if target.Target != "127.0.0.1:2055" || target.RatePerSec != 50 || interval != time.Second || duration != 0 {
		t.Fatalf("target timing = %+v interval=%s duration=%s", target, interval, duration)
	}
}

func TestTargetFromLoadJobAcceptsJDBCWithoutReceiver(t *testing.T) {
	job := LoadJobConfig{
		Sources: []SourceConfig{
			testJDBCSource(25),
		},
	}

	target, _, _, err := TargetFromLoadJob(job)
	if err != nil {
		t.Fatalf("TargetFromLoadJob() error = %v", err)
	}
	if target.Protocol != "jdbc" || target.Transport != "jdbc" {
		t.Fatalf("target identity = %+v", target)
	}
	if target.Target != "postgres://127.0.0.1:5432/events/raw_events" {
		t.Fatalf("target label = %q", target.Target)
	}
	if target.RatePerSec != 25 {
		t.Fatalf("rate = %d, want 25", target.RatePerSec)
	}
	if target.JDBC.Password != "secret" {
		t.Fatalf("jdbc password was not preserved")
	}
}

func TestTargetFromLoadJobAcceptsJDBCDrivers(t *testing.T) {
	tests := []struct {
		name         string
		driver       string
		wantPort     int
		wantLabelPre string
	}{
		{name: "postgres default", driver: "postgres", wantPort: 5432, wantLabelPre: "postgres://"},
		{name: "oracle default", driver: "oracle", wantPort: 1521, wantLabelPre: "oracle://"},
		{name: "mssql alias", driver: "sqlserver", wantPort: 1433, wantLabelPre: "mssql://"},
		{name: "mysql default", driver: "mysql", wantPort: 3306, wantLabelPre: "mysql://"},
		{name: "clickhouse default", driver: "clickhouse", wantPort: 9000, wantLabelPre: "clickhouse://"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := LoadJobConfig{
				Sources: []SourceConfig{
					testJDBCSourceWithDriver(25, tt.driver),
				},
			}
			target, _, _, err := TargetFromLoadJob(job)
			if err != nil {
				t.Fatalf("TargetFromLoadJob() error = %v", err)
			}
			if target.JDBC.Port != tt.wantPort {
				t.Fatalf("jdbc port = %d, want %d", target.JDBC.Port, tt.wantPort)
			}
			if !strings.HasPrefix(target.Target, tt.wantLabelPre) {
				t.Fatalf("target label = %q, want prefix %q", target.Target, tt.wantLabelPre)
			}
		})
	}
}

func TestNormalizeSNMPDefaults(t *testing.T) {
	snmp := config.SNMPConfig{}
	if err := NormalizeSNMP(&snmp); err != nil {
		t.Fatalf("NormalizeSNMP() error = %v", err)
	}
	if snmp.Version != defaultSNMPVersion {
		t.Fatalf("version = %q, want %q", snmp.Version, defaultSNMPVersion)
	}
	if snmp.Community != defaultSNMPCommunity {
		t.Fatalf("community = %q, want %q", snmp.Community, defaultSNMPCommunity)
	}
	if snmp.TrapOID != defaultSNMPTrapOID {
		t.Fatalf("trap_oid = %q, want %q", snmp.TrapOID, defaultSNMPTrapOID)
	}
	if snmp.MessageOID != defaultSNMPMessageOID {
		t.Fatalf("message_oid = %q, want %q", snmp.MessageOID, defaultSNMPMessageOID)
	}
}

func TestNormalizeSNMPAgentAddressValidation(t *testing.T) {
	snmp := config.SNMPConfig{
		AgentAddress: " 127.0.0.1 ",
	}
	if err := NormalizeSNMP(&snmp); err != nil {
		t.Fatalf("NormalizeSNMP() error = %v", err)
	}
	if snmp.AgentAddress != "127.0.0.1" {
		t.Fatalf("agent_address = %q, want 127.0.0.1", snmp.AgentAddress)
	}

	bad := config.SNMPConfig{AgentAddress: "not-ip"}
	if err := NormalizeSNMP(&bad); err == nil {
		t.Fatal("NormalizeSNMP() error = nil, want validation error")
	}
}

func TestTargetFromLoadJobSNMPDefaults(t *testing.T) {
	job := LoadJobConfig{
		Sources: []SourceConfig{
			{
				Name: "snmp",
				Type: "snmptrap",
				Receiver: ReceiverConfig{
					Host: "127.0.0.1",
					Port: 0,
				},
				Generation: GenerationConfig{EPS: 10},
			},
		},
	}
	target, _, _, err := TargetFromLoadJob(job)
	if err != nil {
		t.Fatalf("TargetFromLoadJob() error = %v", err)
	}
	if target.Protocol != "snmptrap" || target.Transport != "udp" {
		t.Fatalf("target identity = %+v", target)
	}
	if target.Target != "127.0.0.1:162" {
		t.Fatalf("target = %q, want 127.0.0.1:162", target.Target)
	}
	if target.SNMP.Version != defaultSNMPVersion {
		t.Fatalf("snmp version = %q, want %q", target.SNMP.Version, defaultSNMPVersion)
	}
}

func TestEffectiveTargetRejectsInvalidJDBC(t *testing.T) {
	source := testJDBCSource(25)
	source.JDBC.Username = ""
	_, err := EffectiveTarget(config.TargetConfig{}, source)
	if err == nil {
		t.Fatalf("EffectiveTarget() error = nil, want jdbc validation error")
	}
	if !strings.Contains(err.Error(), "database user is required") {
		t.Fatalf("error = %q, want username detail", err.Error())
	}
}
