package protocol

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/config"

	"github.com/gosnmp/gosnmp"
)

type SNMPTrapSender struct {
	client     *gosnmp.GoSNMP
	mu         sync.Mutex
	trapOID    string
	messageOID string
	enterprise string
	agentIP    string
	version    string
}

func NewSNMPTrapSender(target config.TargetConfig) (Sender, error) {
	host, port, err := splitTargetHostPort(target.Target)
	if err != nil {
		return nil, fmt.Errorf("snmp sender: %w", err)
	}

	cfg := target.SNMP
	version, err := snmpVersion(cfg.Version)
	if err != nil {
		return nil, fmt.Errorf("snmp sender: %w", err)
	}
	agentIP := strings.TrimSpace(cfg.AgentAddress)
	if agentIP != "" {
		parsed := net.ParseIP(agentIP)
		if parsed == nil || parsed.To4() == nil {
			return nil, fmt.Errorf("snmp sender: agent_address must be a valid IPv4 address, got %q", cfg.AgentAddress)
		}
		agentIP = parsed.To4().String()
	}
	community := cfg.Community
	if strings.TrimSpace(community) == "" {
		community = "public"
	}

	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 2 * time.Second
	}

	client := &gosnmp.GoSNMP{
		Target:    host,
		Port:      uint16(port),
		Version:   version,
		Community: community,
		Timeout:   timeout,
		Retries:   1,
		Transport: "udp",
	}
	if err := client.Connect(); err != nil {
		return nil, fmt.Errorf("snmp sender: connect to %s:%d: %w", host, port, err)
	}

	return &SNMPTrapSender{
		client:     client,
		trapOID:    strings.TrimSpace(cfg.TrapOID),
		messageOID: strings.TrimSpace(cfg.MessageOID),
		enterprise: strings.TrimSpace(cfg.EnterpriseOID),
		agentIP:    agentIP,
		version:    cfg.Version,
	}, nil
}

func (s *SNMPTrapSender) Send(ctx context.Context, payload []byte) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("snmp sender is not initialized")
	}
	_ = ctx

	pdus := s.buildTrapPDUs(payload)
	trap := gosnmp.SnmpTrap{Variables: pdus}
	if strings.EqualFold(s.version, "v1") {
		trap.Enterprise = s.enterprise

		trap.AgentAddress = s.agentAddressForTrap()
		trap.GenericTrap = 6
		trap.SpecificTrap = 1
		trap.Timestamp = uint(time.Now().Unix())
	}

	s.mu.Lock()
	_, err := s.client.SendTrap(trap)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("snmp send trap: %w", err)
	}
	return nil
}

func (s *SNMPTrapSender) NeedsPerSendTimeout() bool { return false }

func (s *SNMPTrapSender) AllowsPayloadReuse() bool { return true }

func (s *SNMPTrapSender) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	if err := s.client.Conn.Close(); err != nil {
		return err
	}
	return nil
}

func (s *SNMPTrapSender) buildTrapPDUs(payload []byte) []gosnmp.SnmpPDU {
	if pdus, ok := parseMultiVarbindHint(payload); ok {
		return pdus
	}
	pdus := make([]gosnmp.SnmpPDU, 0, 3)
	if strings.EqualFold(s.version, "v2c") {
		pdus = append(pdus,
			gosnmp.SnmpPDU{
				Name:  "1.3.6.1.2.1.1.3.0",
				Type:  gosnmp.TimeTicks,
				Value: uint32(time.Now().Unix() & 0xFFFFFFFF),
			},
			gosnmp.SnmpPDU{
				Name:  "1.3.6.1.6.3.1.1.4.1.0",
				Type:  gosnmp.ObjectIdentifier,
				Value: s.trapOID,
			},
		)
	}
	pdus = append(pdus, gosnmp.SnmpPDU{
		Name:  s.messageOID,
		Type:  gosnmp.OctetString,
		Value: string(payload),
	})
	return pdus
}

func parseMultiVarbindHint(payload []byte) ([]gosnmp.SnmpPDU, bool) {
	text := strings.TrimLeft(string(payload), " \t\r\n")
	if !strings.HasPrefix(text, "oid=") && !strings.HasPrefix(text, "#") {
		return nil, false
	}
	pdus := make([]gosnmp.SnmpPDU, 0, 8)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pdu, ok := parseVarbindLine(line)
		if !ok {

			continue
		}
		pdus = append(pdus, pdu)
	}
	if len(pdus) == 0 {
		return nil, false
	}
	return pdus, true
}

func parseVarbindLine(line string) (gosnmp.SnmpPDU, bool) {
	oid, rest, ok := consumeKey(line, "oid=")
	if !ok {
		return gosnmp.SnmpPDU{}, false
	}
	typ, rest, ok := consumeKey(rest, "type=")
	if !ok {
		return gosnmp.SnmpPDU{}, false
	}
	value, ok := consumeRest(rest, "value=")
	if !ok {
		return gosnmp.SnmpPDU{}, false
	}
	return buildVarbindPDU(oid, typ, value)
}

func consumeKey(s, key string) (string, string, bool) {
	s = strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(s, key) {
		return "", s, false
	}
	s = s[len(key):]
	end := strings.IndexAny(s, " \t")
	if end < 0 {
		return s, "", true
	}
	return s[:end], strings.TrimLeft(s[end:], " \t"), true
}

func consumeRest(s, key string) (string, bool) {
	s = strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(s, key) {
		return "", false
	}
	return s[len(key):], true
}

func buildVarbindPDU(oid, typ, value string) (gosnmp.SnmpPDU, bool) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "string", "octetstring", "octet-string":
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString, Value: []byte(value)}, true
	case "hex":
		bytes, err := hex.DecodeString(stripHexSeparators(value))
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString, Value: bytes}, true
	case "oid", "objectidentifier":
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.ObjectIdentifier, Value: strings.TrimSpace(value)}, true
	case "int", "integer", "integer32":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.Integer, Value: v}, true
	case "counter32":
		v, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.Counter32, Value: uint32(v)}, true
	case "gauge32":
		v, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.Gauge32, Value: uint32(v)}, true
	case "timeticks":
		v, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.TimeTicks, Value: uint32(v)}, true
	case "ipaddress", "ipv4":
		ip := net.ParseIP(strings.TrimSpace(value))
		if ip == nil || ip.To4() == nil {
			return gosnmp.SnmpPDU{}, false
		}
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.IPAddress, Value: ip.To4().String()}, true
	case "null":
		return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.Null, Value: nil}, true
	}
	return gosnmp.SnmpPDU{}, false
}

func stripHexSeparators(value string) string {
	value = strings.TrimSpace(value)
	if !strings.ContainsAny(value, " \t:-") {
		return value
	}
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		switch r {
		case ' ', '\t', ':', '-':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *SNMPTrapSender) agentAddressForTrap() string {
	if strings.TrimSpace(s.agentIP) != "" {
		return s.agentIP
	}
	return s.localAgentAddress()
}

func (s *SNMPTrapSender) localAgentAddress() string {
	if s.client == nil || s.client.Conn == nil {
		return "0.0.0.0"
	}
	udp, ok := s.client.Conn.LocalAddr().(*net.UDPAddr)
	if !ok || udp == nil || udp.IP == nil {
		return "0.0.0.0"
	}
	if v4 := udp.IP.To4(); v4 != nil {
		return v4.String()
	}
	return "0.0.0.0"
}

func snmpVersion(value string) (gosnmp.SnmpVersion, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "v2c", "2c", "2":
		return gosnmp.Version2c, nil
	case "v1", "1":
		return gosnmp.Version1, nil
	default:
		return 0, fmt.Errorf("unsupported snmp version %q (only v1 and v2c are supported)", value)
	}
}

func splitTargetHostPort(target string) (string, int, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(target))
	if err != nil {
		return "", 0, fmt.Errorf("invalid target %q: %w", target, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return "", 0, fmt.Errorf("invalid target port %q: %w", portStr, err)
	}
	if port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("invalid target port %d", port)
	}
	return host, port, nil
}
