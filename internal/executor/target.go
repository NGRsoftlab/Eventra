package executor

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
	"epsgen/internal/render"
)

func TargetFromLoadJob(job LoadJobConfig) (config.TargetConfig, time.Duration, time.Duration, error) {
	if len(job.Sources) == 0 {
		return config.TargetConfig{}, 0, 0, fmt.Errorf("at least one source is required")
	}
	firstSource := job.Sources[0]
	receiverType := strings.TrimSpace(strings.ToLower(firstSource.Type))
	if receiverType == "" {
		return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].type is required")
	}
	duration, err := parseDuration(job.Duration)
	if err != nil {
		return config.TargetConfig{}, 0, 0, err
	}
	rate := SourcesRate(job.Sources)
	if rate <= 0 {
		return config.TargetConfig{}, 0, 0, fmt.Errorf("sources must define positive generation.eps")
	}
	target := config.TargetConfig{
		Name:       "load-job",
		Protocol:   receiverType,
		RatePerSec: SourcesRateCeil(job.Sources),
		Duration:   config.Duration{Duration: duration},
		TLS:        job.TLS,
	}
	if isJDBCProtocol(receiverType) {
		jdbc, err := NormalizeJDBC(firstSource.JDBC)
		if err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].jdbc: %w", err)
		}
		target.Target = JDBCTargetLabel(jdbc)
		target.Transport = "jdbc"
		target.JDBC = jdbc
	} else if isKafkaProtocol(receiverType) {
		kafka := firstSource.Kafka
		if err := NormalizeKafka(&kafka); err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].kafka: %w", err)
		}
		target.Target = KafkaTargetLabel(kafka)
		target.Transport = "kafka"
		target.Kafka = kafka
	} else if isSNMPTrapProtocol(receiverType) {
		snmp := firstSource.SNMP
		if err := NormalizeSNMP(&snmp); err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].snmp: %w", err)
		}
		receiverHost := strings.TrimSpace(firstSource.Receiver.Host)
		if receiverHost == "" {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.host is required")
		}
		port := firstSource.Receiver.Port
		if port <= 0 {
			port = 162
		}
		if port > 65535 {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.port must be between 1 and 65535")
		}
		target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(port))
		target.Transport = "udp"
		target.SNMP = snmp
	} else if isWireProtocol(receiverType) {
		wire := firstSource.Wire
		if err := NormalizeWire(&wire); err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].wire: %w", err)
		}
		server, err := WireServer(firstSource.Receiver.Host, firstSource.Receiver.Port, wire.Dialect)
		if err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].%w", err)
		}
		target.Target = server
		target.Transport = config.TransportTCP
		target.Wire = wire
	} else if isWireLoadProtocol(receiverType) {
		wireLoad := firstSource.WireLoad
		if err := NormalizeWireLoad(&wireLoad); err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].wire_load: %w", err)
		}
		target.Target = WireLoadTargetLabel(wireLoad)
		target.Transport = "wire"
		target.WireLoad = wireLoad
	} else if isHTTPProtocol(receiverType) {
		httpCfg, err := NormalizeHTTP(firstSource.HTTP, firstSource.Receiver.Transport)
		if err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].http: %w", err)
		}
		receiverHost := strings.TrimSpace(firstSource.Receiver.Host)
		if receiverHost == "" {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.host is required")
		}
		if firstSource.Receiver.Port <= 0 || firstSource.Receiver.Port > 65535 {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.port must be between 1 and 65535")
		}
		target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(firstSource.Receiver.Port))
		target.Transport = httpCfg.Scheme
		target.HTTP = httpCfg
	} else {
		transport := strings.TrimSpace(strings.ToLower(firstSource.Receiver.Transport))
		if transport == "" {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.transport is required")
		}
		receiverHost := strings.TrimSpace(firstSource.Receiver.Host)
		if receiverHost == "" {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.host is required")
		}
		if firstSource.Receiver.Port <= 0 || firstSource.Receiver.Port > 65535 {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.port must be between 1 and 65535")
		}
		target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(firstSource.Receiver.Port))
		target.Transport = transport
		target.SourcePort = firstSource.Sender.SourcePort
		udp := config.UDPConfig{}
		if firstSource.Receiver.UDP != nil {
			udp = *firstSource.Receiver.UDP
		}
		if err := NormalizeUDP(&udp, receiverType, transport); err != nil {
			return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].receiver.udp: %w", err)
		}
		target.UDP = udp
		target.NetFlow = firstSource.NetFlow
		NormalizeNetFlow(&target.NetFlow)
		if isBeatsProtocol(receiverType) {
			beats := firstSource.Beats
			if err := NormalizeBeats(&beats); err != nil {
				return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].beats: %w", err)
			}
			target.Beats = beats
		}
		if isSyslogProtocol(receiverType) {
			syslog := firstSource.Syslog
			if err := NormalizeSyslog(&syslog, transport); err != nil {
				return config.TargetConfig{}, 0, 0, fmt.Errorf("sources[0].syslog: %w", err)
			}
			target.Syslog = syslog
		}
		target.TLS = effectiveTLS(job.TLS, firstSource.TLS, transport)
	}
	if err := ValidateSources(target, job.Sources); err != nil {
		return config.TargetConfig{}, 0, 0, err
	}
	return target, time.Second, duration, nil
}

func EffectiveTarget(base config.TargetConfig, source SourceConfig) (config.TargetConfig, error) {
	target := base
	target.UDP = config.UDPConfig{}
	target.WireLoad = config.WireLoadConfig{}
	protocolName := strings.TrimSpace(strings.ToLower(source.Type))
	if protocolName == "" {
		return config.TargetConfig{}, fmt.Errorf("source.type is required")
	}
	if isJDBCProtocol(protocolName) {
		jdbc, err := NormalizeJDBC(source.JDBC)
		if err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.jdbc: %w", err)
		}
		target.Protocol = protocolName
		target.Transport = "jdbc"
		target.Target = JDBCTargetLabel(jdbc)
		target.SourcePort = 0
		target.TLS = effectiveTLS(base.TLS, source.TLS, "")
		jdbc.SSLMode = config.PostgresSSLMode(target.TLS)
		target.JDBC = jdbc
		target.HTTP = config.HTTPConfig{}
		return target, nil
	}
	if isKafkaProtocol(protocolName) {
		kafka := source.Kafka
		if err := NormalizeKafka(&kafka); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.kafka: %w", err)
		}
		if source.Generation.EPS <= 0 {
			return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
		}
		target.Protocol = protocolName
		target.Transport = "kafka"
		target.Target = KafkaTargetLabel(kafka)
		target.SourcePort = 0
		target.TLS = effectiveTLS(base.TLS, source.TLS, "")
		target.Kafka = kafka
		target.JDBC = config.JDBCConfig{}
		target.HTTP = config.HTTPConfig{}
		return target, nil
	}
	if isSNMPTrapProtocol(protocolName) {
		snmp := source.SNMP
		if err := NormalizeSNMP(&snmp); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.snmp: %w", err)
		}
		receiverHost := strings.TrimSpace(source.Receiver.Host)
		if receiverHost == "" {
			return config.TargetConfig{}, fmt.Errorf("source.receiver.host is required")
		}
		port := source.Receiver.Port
		if port <= 0 {
			port = 162
		}
		if port > 65535 {
			return config.TargetConfig{}, fmt.Errorf("source.receiver.port must be between 1 and 65535")
		}
		if source.Generation.EPS <= 0 {
			return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
		}
		target.Protocol = protocolName
		target.Transport = "udp"
		target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(port))
		target.SourcePort = source.Sender.SourcePort
		target.SNMP = snmp
		target.JDBC = config.JDBCConfig{}
		target.HTTP = config.HTTPConfig{}
		target.Kafka = config.KafkaConfig{}
		return target, nil
	}
	if isWireProtocol(protocolName) {
		wire := source.Wire
		if err := NormalizeWire(&wire); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.wire: %w", err)
		}
		server, err := WireServer(source.Receiver.Host, source.Receiver.Port, wire.Dialect)
		if err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.%w", err)
		}
		if err := ValidateTransport(protocolName, source.Receiver.Transport); err != nil {
			return config.TargetConfig{}, err
		}
		if source.Generation.EPS <= 0 {
			return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
		}
		target.Protocol = protocolName
		target.Transport = config.TransportTCP
		target.Target = server
		target.SourcePort = 0
		target.TLS = config.TLSConfig{}
		target.JDBC = config.JDBCConfig{}
		target.HTTP = config.HTTPConfig{}
		target.Kafka = config.KafkaConfig{}
		target.Wire = wire
		return target, nil
	}
	if isWireLoadProtocol(protocolName) {
		wireLoad := source.WireLoad
		if err := NormalizeWireLoad(&wireLoad); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.wire_load: %w", err)
		}
		if source.Generation.EPS <= 0 {
			return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
		}
		target.Protocol = protocolName
		target.Transport = "wire"
		target.Target = WireLoadTargetLabel(wireLoad)
		target.SourcePort = 0
		target.TLS = config.TLSConfig{}
		target.JDBC = config.JDBCConfig{}
		target.HTTP = config.HTTPConfig{}
		target.Kafka = config.KafkaConfig{}
		target.WireLoad = wireLoad
		return target, nil
	}
	if isHTTPProtocol(protocolName) {
		httpCfg, err := NormalizeHTTP(source.HTTP, source.Receiver.Transport)
		if err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.http: %w", err)
		}
		receiverHost := strings.TrimSpace(source.Receiver.Host)
		if receiverHost == "" {
			return config.TargetConfig{}, fmt.Errorf("source.receiver.host is required")
		}
		if source.Receiver.Port <= 0 || source.Receiver.Port > 65535 {
			return config.TargetConfig{}, fmt.Errorf("source.receiver.port must be between 1 and 65535")
		}
		if source.Generation.EPS <= 0 {
			return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
		}
		target.Protocol = protocolName
		target.Transport = httpCfg.Scheme
		target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(source.Receiver.Port))
		target.SourcePort = 0
		target.TLS = effectiveTLS(base.TLS, source.TLS, httpCfg.Scheme)
		target.JDBC = config.JDBCConfig{}
		target.HTTP = httpCfg
		return target, nil
	}
	transport := strings.TrimSpace(strings.ToLower(source.Receiver.Transport))
	if transport == "" {
		return config.TargetConfig{}, fmt.Errorf("source.receiver.transport is required")
	}
	receiverHost := strings.TrimSpace(source.Receiver.Host)
	if receiverHost == "" {
		return config.TargetConfig{}, fmt.Errorf("source.receiver.host is required")
	}
	if source.Receiver.Port <= 0 || source.Receiver.Port > 65535 {
		return config.TargetConfig{}, fmt.Errorf("source.receiver.port must be between 1 and 65535")
	}
	if source.Generation.EPS <= 0 {
		return config.TargetConfig{}, fmt.Errorf("source.generation.eps must be positive")
	}
	if err := ValidateTransport(protocolName, transport); err != nil {
		return config.TargetConfig{}, err
	}
	if source.Sender.SourcePort < 0 || source.Sender.SourcePort > 65535 {
		return config.TargetConfig{}, fmt.Errorf("source.sender.source_port must be between 0 and 65535")
	}
	target.Protocol = protocolName
	target.Target = net.JoinHostPort(receiverHost, strconv.Itoa(source.Receiver.Port))
	target.Transport = transport
	target.SourcePort = 0
	udp := config.UDPConfig{}
	if source.Receiver.UDP != nil {
		udp = *source.Receiver.UDP
	}
	if err := NormalizeUDP(&udp, protocolName, transport); err != nil {
		return config.TargetConfig{}, fmt.Errorf("source.receiver.udp: %w", err)
	}
	target.UDP = udp
	target.JDBC = config.JDBCConfig{}
	target.HTTP = config.HTTPConfig{}
	target.Wire = config.WireConfig{}
	if source.Sender.SourcePort > 0 {
		target.SourcePort = source.Sender.SourcePort
	}
	if source.NetFlow.Version != 0 || source.NetFlow.TemplateInterval != 0 || source.NetFlow.HasFlowFilters() {
		target.NetFlow = source.NetFlow
	}
	NormalizeNetFlow(&target.NetFlow)
	target.Raw = config.RawConfig{}
	if protocolName == "raw" {
		target.Raw = source.Raw
		if err := NormalizeRaw(&target.Raw); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.raw: %w", err)
		}
	}
	target.Beats = config.BeatsConfig{}
	if isBeatsProtocol(protocolName) {
		beats := source.Beats
		if err := NormalizeBeats(&beats); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.beats: %w", err)
		}
		target.Beats = beats
	}
	target.Syslog = config.SyslogConfig{}
	if isSyslogProtocol(protocolName) {
		syslog := source.Syslog
		if err := NormalizeSyslog(&syslog, transport); err != nil {
			return config.TargetConfig{}, fmt.Errorf("source.syslog: %w", err)
		}
		target.Syslog = syslog
	}
	target.TLS = effectiveTLS(base.TLS, source.TLS, transport)
	return target, nil
}

func effectiveTLS(base config.TLSConfig, source config.TLSConfig, transport string) config.TLSConfig {
	tlsCfg := base
	if !source.IsZero() {
		tlsCfg = source
	}
	if config.IsTLSTransport(transport) || strings.EqualFold(transport, "https") {
		tlsCfg.Enabled = true
	}
	return tlsCfg
}

func ValidateSources(base config.TargetConfig, sources []SourceConfig) error {
	if len(sources) == 0 {
		return fmt.Errorf("at least one source is required")
	}
	for index, source := range sources {
		if err := render.ValidateOverrideRules(source.Generation.FieldOverrides); err != nil {
			return fmt.Errorf("sources[%d].generation.field_overrides: %w", index, err)
		}
		effective, err := EffectiveTarget(base, source)
		if err != nil {
			return fmt.Errorf("sources[%d]: %w", index, err)
		}
		if err := protocol.ValidateTLSConfig(effective.TLS); err != nil {
			return fmt.Errorf("sources[%d]: %w", index, err)
		}
		if strings.EqualFold(effective.Protocol, "netflow") {
			if err := protocol.ValidateNetFlowConfig(effective.NetFlow); err != nil {
				return fmt.Errorf("sources[%d].netflow: %w", index, err)
			}
		}
	}
	return nil
}

func ValidateTransport(protocolName string, transport string) error {
	protocolName = strings.TrimSpace(strings.ToLower(protocolName))
	transport = strings.TrimSpace(strings.ToLower(transport))
	switch protocolName {
	case "beats":
		if transport != "tcp" {
			return fmt.Errorf("beats sources must use tcp transport")
		}
	case "netflow":
		if transport != "udp" {
			return fmt.Errorf("netflow sources must use udp transport")
		}
	case "jdbc":
		if transport != "" && transport != "jdbc" {
			return fmt.Errorf("jdbc sources use jdbc transport, got %q", transport)
		}
	case "http":
		if transport != "" && transport != "http" && transport != "https" {
			return fmt.Errorf("http sources support http or https scheme, got %q", transport)
		}
	case "kafka":
		if transport != "" && transport != "kafka" {
			return fmt.Errorf("kafka sources use kafka transport, got %q", transport)
		}
	case "snmptrap":
		if transport != "" && transport != "udp" {
			return fmt.Errorf("snmptrap sources must use udp transport, got %q", transport)
		}
	case "wire":
		if transport != "" && transport != "tcp" {
			return fmt.Errorf("wire sources build tcp sessions, got %q transport", transport)
		}
	case "wireload":
		if transport != "" && transport != "wire" {
			return fmt.Errorf("wireload sources write raw frames, got %q transport", transport)
		}
	case "syslog", "raw":
		if transport != "tcp" && transport != "udp" && transport != config.TransportTLS {
			return fmt.Errorf("%s sources support tcp, tls or udp transport, got %q", protocolName, transport)
		}
	default:
		if transport != "tcp" && transport != "udp" {
			return fmt.Errorf("transport must be tcp or udp, got %q", transport)
		}
	}
	return nil
}

func DefaultTransport(protocolName string) string {
	switch strings.ToLower(protocolName) {
	case "http":
		return "http"
	case "jdbc":
		return "jdbc"
	case "kafka":
		return "kafka"
	case "syslog", "netflow", "snmptrap", "raw":
		return "udp"
	case "wire":
		return "tcp"
	case "wireload":
		return "wire"
	default:
		return "tcp"
	}
}

func FixedSourcePort(source SourceConfig, base config.TargetConfig) bool {
	if source.Sender.SourcePort <= 0 {
		return false
	}
	target, err := EffectiveTarget(base, source)
	if err != nil {
		return false
	}
	return target.SourcePort > 0
}
