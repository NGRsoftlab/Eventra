package executor

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"epsgen/internal/config"
	"epsgen/internal/protocol"
)

func NormalizeJDBC(jdbc config.JDBCConfig) (config.JDBCConfig, error) {
	driver, err := config.NormalizeJDBCDriver(jdbc.Driver)
	if err != nil {
		return config.JDBCConfig{}, err
	}
	jdbc.Driver = driver
	jdbc.Host = strings.TrimSpace(jdbc.Host)
	if jdbc.Host == "" {
		return config.JDBCConfig{}, fmt.Errorf("database host is required")
	}
	if jdbc.Port <= 0 {
		jdbc.Port = config.DefaultJDBCPort(jdbc.Driver)
	}
	if jdbc.Port > 65535 {
		return config.JDBCConfig{}, fmt.Errorf("database port must be between 1 and 65535")
	}
	jdbc.Database = strings.TrimSpace(jdbc.Database)
	if jdbc.Database == "" {
		return config.JDBCConfig{}, fmt.Errorf("database name is required")
	}
	jdbc.Table = strings.TrimSpace(jdbc.Table)
	jdbc.Username = strings.TrimSpace(jdbc.Username)
	if jdbc.Username == "" {
		return config.JDBCConfig{}, fmt.Errorf("database user is required")
	}
	return jdbc, nil
}

func JDBCTargetLabel(jdbc config.JDBCConfig) string {
	label := jdbc.Driver + "://" + net.JoinHostPort(jdbc.Host, strconv.Itoa(jdbc.Port)) + "/" + jdbc.Database
	if jdbc.Table != "" {
		label += "/" + jdbc.Table
	}
	return label
}

func isJDBCProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "jdbc")
}

func isKafkaProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "kafka")
}

func isSNMPTrapProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "snmptrap")
}

func isHTTPProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "http")
}

func isBeatsProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "beats")
}

func IsWireSource(source SourceConfig) bool {
	return isWireProtocol(source.Type)
}

func isWireProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "wire")
}

func IsWireLoadSource(source SourceConfig) bool {
	return isWireLoadProtocol(source.Type)
}

func isWireLoadProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "wireload")
}

func NormalizeWireLoad(wire *config.WireLoadConfig) error {
	if wire == nil {
		return nil
	}
	wire.Interface = strings.TrimSpace(wire.Interface)
	if wire.Interface == "" {
		return fmt.Errorf("interface is required")
	}
	wire.Profile = strings.ToLower(strings.TrimSpace(wire.Profile))
	if wire.Profile == "" {
		wire.Profile = config.WireLoadProfileIMIX
	}
	if !config.IsWireLoadProfile(wire.Profile) {
		return fmt.Errorf("profile must be imix, fixed, syn or icmp, got %q", wire.Profile)
	}
	if wire.VLAN > protocol.MaxWireVLAN {
		return fmt.Errorf("vlan must be 0..%d", protocol.MaxWireVLAN)
	}
	if wire.SrcIP != "" {
		ip := net.ParseIP(strings.TrimSpace(wire.SrcIP)).To4()
		if ip == nil {
			return fmt.Errorf("src_ip must be an IPv4 address, got %q", wire.SrcIP)
		}
		wire.SrcIP = ip.String()
	}
	if wire.DstIP != "" {
		ip := net.ParseIP(strings.TrimSpace(wire.DstIP)).To4()
		if ip == nil {
			return fmt.Errorf("dst_ip must be an IPv4 address, got %q", wire.DstIP)
		}
		wire.DstIP = ip.String()
	}
	wire.DstMAC = strings.TrimSpace(wire.DstMAC)
	if wire.DstMAC != "" {
		mac, err := net.ParseMAC(wire.DstMAC)
		if err != nil || len(mac) != 6 {
			return fmt.Errorf("dst_mac: invalid mac %q", wire.DstMAC)
		}
		wire.DstMAC = mac.String()
	}
	if err := protocol.ValidateWireLoad(*wire); err != nil {
		return err
	}
	return nil
}

func WireLoadTargetLabel(wire config.WireLoadConfig) string {
	dst := wire.DstIP
	if dst == "" {
		dst = "198.51.100.1"
	}
	return wire.Interface + " -> " + dst
}

func isSyslogProtocol(protocolName string) bool {
	return strings.EqualFold(strings.TrimSpace(protocolName), "syslog")
}

func NormalizeUDP(udp *config.UDPConfig, protocolName string, transport string) error {
	if udp == nil {
		return nil
	}
	protocolName = strings.TrimSpace(strings.ToLower(protocolName))
	transport = strings.TrimSpace(strings.ToLower(transport))
	if transport != config.TransportUDP || (protocolName != "syslog" && protocolName != "raw") {
		*udp = config.UDPConfig{}
		return nil
	}
	return config.NormalizeUDPConfig(udp)
}

func NormalizeSyslog(syslog *config.SyslogConfig, transport string) error {
	if syslog == nil {
		return nil
	}
	switch strings.TrimSpace(strings.ToLower(syslog.Framing)) {
	case "", config.SyslogFramingLF:
		syslog.Framing = config.SyslogFramingLF
	case config.SyslogFramingOctet, "octet-counting":
		if !config.IsStreamTransport(transport) {
			return fmt.Errorf("syslog octet framing requires tcp or tls transport, got %q", transport)
		}
		syslog.Framing = config.SyslogFramingOctet
	default:
		return fmt.Errorf("syslog framing must be lf or octet, got %q", syslog.Framing)
	}
	return nil
}

func NormalizeBeats(beats *config.BeatsConfig) error {
	if beats == nil {
		return nil
	}
	beat, err := normalizeBeatsToken(beats.Beat, "beats beat")
	if err != nil {
		return err
	}
	namespace, err := normalizeBeatsToken(beats.Namespace, "beats namespace")
	if err != nil {
		return err
	}
	version, err := normalizeBeatsToken(beats.Version, "beats version")
	if err != nil {
		return err
	}
	codec, err := normalizeBeatsCodec(beats.Codec)
	if err != nil {
		return err
	}
	beats.Beat = beat
	beats.Namespace = namespace
	beats.Version = version
	beats.Codec = codec
	return nil
}

func normalizeBeatsCodec(value string) (string, error) {
	switch codec := strings.ToLower(strings.TrimSpace(value)); codec {
	case "":
		return "", nil
	case config.BeatsCodecJSON, config.BeatsCodecPlain:
		return codec, nil
	default:
		return "", fmt.Errorf("beats codec must be json or plain, got %q", value)
	}
}

func normalizeBeatsToken(value string, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '-' || char == '_' || char == '.':
		default:
			return "", fmt.Errorf("%s may contain only letters, digits, dot, dash and underscore, got %q", label, value)
		}
	}
	return value, nil
}

func NormalizeHTTP(httpCfg config.HTTPConfig, transport string) (config.HTTPConfig, error) {
	httpCfg.Scheme = strings.TrimSpace(strings.ToLower(httpCfg.Scheme))
	transport = strings.TrimSpace(strings.ToLower(transport))
	if httpCfg.Scheme == "" {
		if transport == "https" {
			httpCfg.Scheme = "https"
		} else {
			httpCfg.Scheme = "http"
		}
	}
	if httpCfg.Scheme != "http" && httpCfg.Scheme != "https" {
		return config.HTTPConfig{}, fmt.Errorf("http scheme must be http or https, got %q", httpCfg.Scheme)
	}
	httpCfg.Method = strings.TrimSpace(strings.ToUpper(httpCfg.Method))
	if httpCfg.Method == "" {
		httpCfg.Method = "POST"
	}
	switch httpCfg.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return config.HTTPConfig{}, fmt.Errorf("http method must be GET, POST, PUT or DELETE, got %q", httpCfg.Method)
	}
	httpCfg.Path = strings.TrimSpace(httpCfg.Path)
	if httpCfg.Path == "" {
		httpCfg.Path = "/"
	}
	if !strings.HasPrefix(httpCfg.Path, "/") {
		httpCfg.Path = "/" + httpCfg.Path
	}
	httpCfg.Headers = normalizeStringMap(httpCfg.Headers)
	httpCfg.Query = normalizeStringMap(httpCfg.Query)
	if httpCfg.TimeoutMS < 0 {
		httpCfg.TimeoutMS = 0
	}
	return httpCfg, nil
}

func HTTPTargetLabel(httpCfg config.HTTPConfig, target string) string {
	path := httpCfg.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	scheme := httpCfg.Scheme
	if scheme == "" {
		scheme = "http"
	}
	return scheme + "://" + target + path
}

func normalizeStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	result := map[string]string{}
	for key, value := range values {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		result[key] = strings.TrimSpace(value)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func NormalizeWire(wire *config.WireConfig) error {
	if wire == nil {
		return nil
	}
	wire.Interface = strings.TrimSpace(wire.Interface)
	wire.Dialect = strings.ToLower(strings.TrimSpace(wire.Dialect))
	if wire.Dialect == "" {
		wire.Dialect = config.WireDialectHTTP
	}
	if !config.IsWireDialect(wire.Dialect) {
		return fmt.Errorf("dialect must be http, raw, smtp, dns, tls, ssh, snmp, radius, dhcp, quic, mqtt, tftp, ftp, sip, imap, pop3, http2, ldap, krb5, smb2, rdp, dcerpc, nfs or ikev2, got %q", wire.Dialect)
	}
	subnets := make([]string, 0, len(wire.ClientSubnets))
	for _, value := range wire.ClientSubnets {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		cidr := value
		if !strings.Contains(cidr, "/") {
			cidr += "/32"
		}
		ip, _, err := net.ParseCIDR(cidr)
		if err != nil || ip.To4() == nil {
			return fmt.Errorf("client_subnets: want an IPv4 subnet, got %q", value)
		}
		subnets = append(subnets, value)
	}
	if len(subnets) > protocol.MaxWireClientSubnets {
		return fmt.Errorf("client_subnets: at most %d subnets allowed", protocol.MaxWireClientSubnets)
	}
	wire.ClientSubnets = subnets
	if len(wire.ClientSubnets) == 0 {
		wire.ClientSubnets = nil
	}
	wire.GatewayMAC = strings.TrimSpace(wire.GatewayMAC)
	if wire.GatewayMAC != "" {
		mac, err := net.ParseMAC(wire.GatewayMAC)
		if err != nil || len(mac) != 6 {
			return fmt.Errorf("gateway_mac: invalid mac %q", wire.GatewayMAC)
		}
		wire.GatewayMAC = mac.String()
	}
	if wire.VLAN > protocol.MaxWireVLAN {
		return fmt.Errorf("vlan must be 0..%d", protocol.MaxWireVLAN)
	}
	if wire.MSS != 0 && (wire.MSS < protocol.MinWireMSS || wire.MSS > protocol.MaxWireMSS) {
		return fmt.Errorf("mss must be 0 or %d..%d", protocol.MinWireMSS, protocol.MaxWireMSS)
	}
	return nil
}

func WireServer(host string, port int, dialect string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(host)).To4()
	if ip == nil {
		return "", fmt.Errorf("receiver.host must be an IPv4 address of the server, got %q", host)
	}
	if port == 0 {
		port = config.WireDialectPort(dialect)
	}
	if port < 0 || port > 65535 {
		return "", fmt.Errorf("receiver.port must be between 1 and 65535")
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

func NormalizeKafka(kafka *config.KafkaConfig) error {
	if kafka == nil {
		return nil
	}
	kafka.Broker = strings.TrimSpace(kafka.Broker)
	if kafka.Broker == "" {
		return fmt.Errorf("kafka broker is required")
	}
	kafka.Topic = strings.TrimSpace(kafka.Topic)
	if kafka.Topic == "" {
		return fmt.Errorf("kafka topic is required")
	}
	kafka.Auth.Mode = strings.TrimSpace(strings.ToLower(kafka.Auth.Mode))
	switch kafka.Auth.Mode {
	case "", "none":
		kafka.Auth.Mode = "none"
	case "plain", "scram-sha-256", "scram-sha-512":
		if kafka.Auth.Username == "" {
			return fmt.Errorf("kafka auth %q requires username", kafka.Auth.Mode)
		}
	default:
		return fmt.Errorf("kafka auth mode must be none, plain, scram-sha-256 or scram-sha-512, got %q", kafka.Auth.Mode)
	}
	kafka.Compression = strings.TrimSpace(strings.ToLower(kafka.Compression))
	switch kafka.Compression {
	case "", "none", "gzip", "snappy", "lz4", "zstd":
	default:
		return fmt.Errorf("kafka compression must be one of none, gzip, snappy, lz4, zstd, got %q", kafka.Compression)
	}
	kafka.Acks = strings.TrimSpace(strings.ToLower(kafka.Acks))
	switch kafka.Acks {
	case "", "all", "leader", "none":
	default:
		return fmt.Errorf("kafka acks must be one of all, leader, none, got %q", kafka.Acks)
	}
	if kafka.BatchBytes < 0 {
		kafka.BatchBytes = 0
	}
	if kafka.BatchTimeMS < 0 {
		kafka.BatchTimeMS = 0
	}
	if kafka.TimeoutMS < 0 {
		kafka.TimeoutMS = 0
	}
	return nil
}

func KafkaTargetLabel(kafka config.KafkaConfig) string {
	if kafka.Topic == "" {
		return kafka.Broker
	}
	if kafka.Broker == "" {
		return "kafka:" + kafka.Topic
	}
	return kafka.Broker + "/" + kafka.Topic
}

const (
	defaultSNMPVersion       = "v2c"
	defaultSNMPCommunity     = "public"
	defaultSNMPTrapOID       = "1.3.6.1.6.3.1.1.5.1"
	defaultSNMPMessageOID    = "1.3.6.1.4.1.99999.1"
	defaultSNMPEnterpriseOID = "1.3.6.1.4.1.99999"
)

func NormalizeSNMP(snmp *config.SNMPConfig) error {
	if snmp == nil {
		return nil
	}
	snmp.Version = strings.TrimSpace(strings.ToLower(snmp.Version))
	switch snmp.Version {
	case "":
		snmp.Version = defaultSNMPVersion
	case "v1", "v2c":
	default:
		return fmt.Errorf("snmp version must be v1 or v2c, got %q", snmp.Version)
	}
	if strings.TrimSpace(snmp.Community) == "" {
		snmp.Community = defaultSNMPCommunity
	}
	if strings.TrimSpace(snmp.TrapOID) == "" {
		snmp.TrapOID = defaultSNMPTrapOID
	}
	if strings.TrimSpace(snmp.MessageOID) == "" {
		snmp.MessageOID = defaultSNMPMessageOID
	}
	if snmp.Version == "v1" && strings.TrimSpace(snmp.EnterpriseOID) == "" {
		snmp.EnterpriseOID = defaultSNMPEnterpriseOID
	}
	if strings.TrimSpace(snmp.AgentAddress) != "" {
		parsed := net.ParseIP(strings.TrimSpace(snmp.AgentAddress))
		if parsed == nil || parsed.To4() == nil {
			return fmt.Errorf("snmp agent_address must be a valid IPv4 address, got %q", snmp.AgentAddress)
		}
		snmp.AgentAddress = parsed.To4().String()
	}
	if snmp.TimeoutMS < 0 {
		snmp.TimeoutMS = 0
	}
	return nil
}

func NormalizeNetFlow(netflow *config.NetFlowConfig) {
	if netflow.Version == 0 {
		netflow.Version = 5
	}
	if netflow.TemplateID == 0 {
		netflow.TemplateID = 256
	}
	if netflow.TemplateInterval <= 0 {
		netflow.TemplateInterval = 20
	}
}

func NormalizeRaw(raw *config.RawConfig) error {
	switch strings.ToLower(strings.TrimSpace(raw.Encoding)) {
	case "hex":
		raw.Encoding = "hex"
	case "base64":
		raw.Encoding = "base64"
	default:
		raw.Encoding = "text"
	}
	switch codec := strings.ToLower(strings.TrimSpace(raw.Codec)); codec {
	case "":
		raw.Codec = ""
	case config.RawCodecJSONLines:
		if raw.Encoding != "text" {
			return fmt.Errorf("raw codec json_lines requires text encoding, got %q", raw.Encoding)
		}
		raw.Codec = codec
	default:
		return fmt.Errorf("raw codec must be empty or json_lines, got %q", raw.Codec)
	}
	return nil
}
