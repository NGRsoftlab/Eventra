package executor

import (
	"strings"
	"testing"

	"epsgen/internal/config"
)

func tlsSyslogSource(transport string, framing string) SourceConfig {
	source := testSource("syslog", 6514, 100)
	source.Receiver.Transport = transport
	source.Syslog = config.SyslogConfig{Framing: framing}
	return source
}

func TestValidateTransportAllowsTLSForStreamProtocols(t *testing.T) {
	for _, protocol := range []string{"syslog", "raw"} {
		if err := ValidateTransport(protocol, config.TransportTLS); err != nil {
			t.Fatalf("ValidateTransport(%q, tls) error = %v", protocol, err)
		}
	}
	if err := ValidateTransport("beats", config.TransportTLS); err == nil {
		t.Fatal("ValidateTransport(beats, tls) error = nil, want error")
	}
	if err := ValidateTransport("netflow", config.TransportTLS); err == nil {
		t.Fatal("ValidateTransport(netflow, tls) error = nil, want error")
	}
}

func TestNormalizeSyslogFraming(t *testing.T) {
	cases := map[string]string{
		"":                "lf",
		"lf":              "lf",
		" LF ":            "lf",
		"octet":           "octet",
		"octet-counting":  "octet",
		" OCTET-COUNTING": "octet",
	}
	for input, want := range cases {
		syslog := config.SyslogConfig{Framing: input}
		if err := NormalizeSyslog(&syslog, config.TransportTCP); err != nil {
			t.Fatalf("NormalizeSyslog(%q) error = %v", input, err)
		}
		if syslog.Framing != want {
			t.Fatalf("NormalizeSyslog(%q) = %q, want %q", input, syslog.Framing, want)
		}
	}
	syslog := config.SyslogConfig{Framing: "rfc3164"}
	if err := NormalizeSyslog(&syslog, config.TransportTCP); err == nil {
		t.Fatal("NormalizeSyslog(unknown framing) error = nil, want error")
	}
	syslog = config.SyslogConfig{Framing: config.SyslogFramingOctet}
	err := NormalizeSyslog(&syslog, config.TransportUDP)
	if err == nil {
		t.Fatal("NormalizeSyslog(octet over udp) error = nil, want error")
	}
	if !strings.Contains(err.Error(), "tcp or tls") {
		t.Fatalf("NormalizeSyslog(octet over udp) error = %v, want transport hint", err)
	}
}

func TestEffectiveTargetEnablesTLSForTLSTransport(t *testing.T) {
	base := config.TargetConfig{Protocol: "syslog", Transport: config.TransportTLS}
	source := tlsSyslogSource(config.TransportTLS, config.SyslogFramingOctet)
	source.TLS = config.TLSConfig{ServerName: "collector.local", InsecureSkipVerify: true}

	target, err := EffectiveTarget(base, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Transport != config.TransportTLS {
		t.Fatalf("target.Transport = %q, want tls", target.Transport)
	}
	if !target.TLS.Enabled {
		t.Fatal("target.TLS.Enabled = false, want true")
	}
	if target.TLS.ServerName != "collector.local" || !target.TLS.InsecureSkipVerify {
		t.Fatalf("target.TLS = %+v, want source settings", target.TLS)
	}
	if target.Syslog.Framing != config.SyslogFramingOctet {
		t.Fatalf("target.Syslog.Framing = %q, want octet", target.Syslog.Framing)
	}
}

func TestEffectiveTargetInheritsJobTLSSettings(t *testing.T) {
	base := config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTLS,
		TLS:       config.TLSConfig{ServerName: "job.local"},
	}
	target, err := EffectiveTarget(base, tlsSyslogSource(config.TransportTLS, ""))
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.TLS.ServerName != "job.local" {
		t.Fatalf("target.TLS.ServerName = %q, want job.local", target.TLS.ServerName)
	}
	if target.Syslog.Framing != config.SyslogFramingLF {
		t.Fatalf("target.Syslog.Framing = %q, want lf", target.Syslog.Framing)
	}
}

func TestEffectiveTargetKeepsTLSDisabledForPlainTCP(t *testing.T) {
	base := config.TargetConfig{Protocol: "syslog", Transport: config.TransportTCP}
	target, err := EffectiveTarget(base, tlsSyslogSource(config.TransportTCP, ""))
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.TLS.Enabled {
		t.Fatal("target.TLS.Enabled = true for tcp transport, want false")
	}
}

func TestEffectiveTargetRejectsOctetFramingOverUDP(t *testing.T) {
	base := config.TargetConfig{Protocol: "syslog", Transport: config.TransportUDP}
	_, err := EffectiveTarget(base, tlsSyslogSource(config.TransportUDP, config.SyslogFramingOctet))
	if err == nil {
		t.Fatal("EffectiveTarget(octet over udp) error = nil, want error")
	}
}

func TestSenderKeySeparatesFramingAndTransport(t *testing.T) {
	base := config.TargetConfig{Protocol: "syslog", Target: "127.0.0.1:6514"}
	lf := base
	lf.Transport = config.TransportTLS
	lf.Syslog = config.SyslogConfig{Framing: config.SyslogFramingLF}
	octet := lf
	octet.Syslog = config.SyslogConfig{Framing: config.SyslogFramingOctet}
	plain := lf
	plain.Transport = config.TransportTCP

	if lf.SenderKey() == octet.SenderKey() {
		t.Fatal("SenderKey() must differ for lf and octet framing")
	}
	if lf.SenderKey() == plain.SenderKey() {
		t.Fatal("SenderKey() must differ for tcp and tls transport")
	}
}

func TestEffectiveTargetCarriesTLSToKafkaJDBCAndHTTP(t *testing.T) {
	base := config.TargetConfig{}
	sourceTLS := config.TLSConfig{Enabled: true, ServerName: "broker.local", CACertPEM: "ca"}

	kafka := SourceConfig{
		Name:       "kafka",
		Type:       "kafka",
		TLS:        sourceTLS,
		Kafka:      config.KafkaConfig{Broker: "127.0.0.1:9093", Topic: "events"},
		Generation: GenerationConfig{EPS: 10},
	}
	target, err := EffectiveTarget(base, kafka)
	if err != nil {
		t.Fatalf("EffectiveTarget(kafka) error = %v", err)
	}
	if !target.TLS.Enabled || target.TLS.CACertPEM != "ca" {
		t.Fatalf("kafka target.TLS = %+v, want source settings", target.TLS)
	}

	jdbc := SourceConfig{
		Name: "jdbc",
		Type: "jdbc",
		TLS:  sourceTLS,
		JDBC: config.JDBCConfig{
			Driver: config.JDBCDriverPostgres, Host: "127.0.0.1",
			Database: "events", Username: "epsgen",
		},
		Generation: GenerationConfig{EPS: 10},
	}
	target, err = EffectiveTarget(base, jdbc)
	if err != nil {
		t.Fatalf("EffectiveTarget(jdbc) error = %v", err)
	}
	if !target.TLS.Enabled {
		t.Fatal("jdbc target.TLS.Enabled = false, want true")
	}
	if target.JDBC.SSLMode != "verify-full" {
		t.Fatalf("jdbc target.JDBC.SSLMode = %q, want verify-full", target.JDBC.SSLMode)
	}

	httpSource := SourceConfig{
		Name:       "http",
		Type:       "http",
		TLS:        config.TLSConfig{CACertPEM: "ca"},
		Receiver:   ReceiverConfig{Host: "127.0.0.1", Port: 8443, Transport: "https"},
		Generation: GenerationConfig{EPS: 10},
	}
	target, err = EffectiveTarget(base, httpSource)
	if err != nil {
		t.Fatalf("EffectiveTarget(http) error = %v", err)
	}
	if !target.TLS.Enabled {
		t.Fatal("http target.TLS.Enabled = false for https scheme, want true")
	}
}

func TestValidateSourcesRejectsBrokenCertificate(t *testing.T) {
	base := config.TargetConfig{Protocol: "syslog", Transport: config.TransportTLS}
	source := tlsSyslogSource(config.TransportTLS, "")
	source.TLS = config.TLSConfig{Enabled: true, CACertPEM: "-----BEGIN CERTIFICATE-----\nnope\n-----END CERTIFICATE-----"}

	err := ValidateSources(base, []SourceConfig{source})
	if err == nil {
		t.Fatal("ValidateSources() error = nil, want certificate error")
	}
	if !strings.Contains(err.Error(), "ca_cert_pem") {
		t.Fatalf("ValidateSources() error = %v, want ca_cert_pem hint", err)
	}
}

func testWireSource() SourceConfig {
	source := testSource("wire", 0, 100)
	source.Receiver.Host = "198.51.100.10"
	source.Receiver.Transport = ""
	source.Wire = config.WireConfig{Interface: " ens224 ", GatewayMAC: "02-AA-BB-CC-DD-EE", ClientSubnets: []string{" 172.16.5.0/24 ", ""}}
	return source
}

func TestEffectiveTargetNormalizesWire(t *testing.T) {
	target, err := EffectiveTarget(config.TargetConfig{TLS: config.TLSConfig{Enabled: true}}, testWireSource())
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	if target.Target != "198.51.100.10:80" || target.Transport != "tcp" || target.TLS.Enabled {
		t.Fatalf("target = %q %q tls=%v", target.Target, target.Transport, target.TLS.Enabled)
	}
	wire := target.Wire
	if wire.Interface != "ens224" || wire.Dialect != config.WireDialectHTTP || wire.GatewayMAC != "02:aa:bb:cc:dd:ee" || len(wire.ClientSubnets) != 1 || wire.ClientSubnets[0] != "172.16.5.0/24" {
		t.Fatalf("target.Wire = %+v", wire)
	}

	other := target
	other.Wire.Interface = "ens256"
	if target.SenderKey() == other.SenderKey() {
		t.Fatal("SenderKey() must differ for wire interfaces")
	}

	syslog, err := EffectiveTarget(target, testSource("syslog", 514, 10))
	if err != nil {
		t.Fatalf("EffectiveTarget(syslog) error = %v", err)
	}
	if !syslog.Wire.IsZero() {
		t.Fatalf("syslog target kept wire config: %+v", syslog.Wire)
	}
}

func TestEffectiveTargetRejectsBadWire(t *testing.T) {
	cases := map[string]func(*SourceConfig){
		"hostname": func(s *SourceConfig) { s.Receiver.Host = "mail.example.ru" },
		"udp":      func(s *SourceConfig) { s.Receiver.Transport = "udp" },
		"dialect":  func(s *SourceConfig) { s.Wire.Dialect = "nntp" },
		"subnet":   func(s *SourceConfig) { s.Wire.ClientSubnets = []string{"fd00::/8"} },
		"mac":      func(s *SourceConfig) { s.Wire.GatewayMAC = "02:aa" },
		"vlan":     func(s *SourceConfig) { s.Wire.VLAN = 5000 },
		"mss":      func(s *SourceConfig) { s.Wire.MSS = 20 },
	}
	for name, mutate := range cases {
		source := testWireSource()
		mutate(&source)
		if _, err := EffectiveTarget(config.TargetConfig{}, source); err == nil {
			t.Errorf("%s: EffectiveTarget() error = nil", name)
		}
	}
}

func TestTargetFromLoadJobAcceptsWire(t *testing.T) {
	job := LoadJobConfig{Duration: "1m", Sources: []SourceConfig{testWireSource()}}
	job.Sources[0].Receiver.Port = 8080
	target, _, _, err := TargetFromLoadJob(job)
	if err != nil {
		t.Fatalf("TargetFromLoadJob() error = %v", err)
	}
	if target.Protocol != "wire" || target.Target != "198.51.100.10:8080" || target.Wire.Interface != "ens224" {
		t.Fatalf("target = %+v", target)
	}
}
