package protocol

import (
	"bytes"
	"fmt"
	"net"
	"net/mail"
	"regexp"
	"strconv"
	"strings"

	"epsgen/internal/config"
)

const (
	WireProtoTCP  = "tcp"
	WireProtoUDP  = "udp"
	WireProtoICMP = "icmp"

	MaxWireDSCP     = 63
	MaxWireTLSBytes = 16 << 20
)

var wireEnvelopeLine = regexp.MustCompile(`^@([A-Za-z][A-Za-z0-9.-]*):(.*)$`)

type wireAddress struct {
	ip   [4]byte
	port uint16
}

type wireEnvelope struct {
	proto     string
	app       string
	client    *wireAddress
	server    *wireAddress
	clientMAC *[6]byte
	serverMAC *[6]byte
	vlan      *uint16
	dscp      *uint8
	ttl       [2]uint8
	window    [2]uint16
	mss       int
	mailFrom  string
	rcptTo    []string
	dns       wireDNSKeys
	tls       wireTLSKeys
	ssh       wireSSHKeys
	snmp      wireSNMPKeys
	radius    wireRADIUSKeys
	dhcp      wireDHCPKeys
	quic      wireQUICKeys
	mqtt      wireMQTTKeys
	tftp      wireTFTPKeys
	ftp       wireFTPKeys
	sip       wireSIPKeys
	imap      wireIMAPKeys
	pop3      wirePOP3Keys
	http2     wireHTTP2Keys
	ldap      wireLDAPKeys
	krb5      wireKRB5Keys
	smb2      wireSMB2Keys
	rdp       wireRDPKeys
	dcerpc    wireDCERPCKeys
	nfs       wireNFSKeys
	ikev2     wireIKEv2Keys
}

func parseWireEnvelope(payload []byte) (wireEnvelope, []byte, error) {
	var envelope wireEnvelope
	seen := map[string]bool{}
	rest := payload
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		match := wireEnvelopeLine.FindSubmatch(bytes.TrimRight(line, "\r"))
		if match == nil {
			break
		}
		key, value := strings.ToLower(string(match[1])), strings.TrimSpace(string(match[2]))
		target := &envelope
		if seen[key] && key != "rcpt-to" {
			target = &wireEnvelope{}
		}
		if err := target.set(key, value); err != nil {
			return wireEnvelope{}, nil, err
		}
		seen[key] = true
		rest = next
	}
	return envelope, rest, nil
}

func (e *wireEnvelope) set(key, value string) error {
	switch key {
	case "proto":
		proto := strings.ToLower(value)
		if proto != WireProtoTCP && proto != WireProtoUDP && proto != WireProtoICMP {
			return fmt.Errorf("wire: @proto must be tcp, udp or icmp, got %q", value)
		}
		e.proto = proto
	case "app":
		app := strings.ToLower(value)
		if !config.IsWireDialect(app) {
			return fmt.Errorf("wire: unsupported @app %q", value)
		}
		e.app = app
	case "client", "server":
		address, err := parseWireAddress(value)
		if err != nil {
			return fmt.Errorf("wire: @%s: %w", key, err)
		}
		if key == "client" {
			e.client = &address
		} else {
			e.server = &address
		}
	case "client-mac", "server-mac":
		mac, err := net.ParseMAC(value)
		if err != nil || len(mac) != 6 {
			return fmt.Errorf("wire: @%s: invalid mac %q", key, value)
		}
		var address [6]byte
		copy(address[:], mac)
		if key == "client-mac" {
			e.clientMAC = &address
		} else {
			e.serverMAC = &address
		}
	case "vlan":
		vlan, err := strconv.ParseUint(value, 10, 16)
		if err != nil || vlan > MaxWireVLAN {
			return fmt.Errorf("wire: @vlan must be 0..%d, got %q", MaxWireVLAN, value)
		}
		tag := uint16(vlan)
		e.vlan = &tag
	case "dscp":
		dscp, err := strconv.ParseUint(value, 10, 8)
		if err != nil || dscp > MaxWireDSCP {
			return fmt.Errorf("wire: @dscp must be 0..%d, got %q", MaxWireDSCP, value)
		}
		code := uint8(dscp)
		e.dscp = &code
	case "ttl":
		values, err := parseWirePair(value, 255)
		if err != nil {
			return fmt.Errorf("wire: @ttl: %w", err)
		}
		e.ttl = [2]uint8{uint8(values[0]), uint8(values[1])}
	case "window":
		values, err := parseWirePair(value, 65535)
		if err != nil {
			return fmt.Errorf("wire: @window: %w", err)
		}
		e.window = [2]uint16{uint16(values[0]), uint16(values[1])}
	case "mss":
		mss, err := strconv.Atoi(value)
		if err != nil || mss < MinWireMSS || mss > MaxWireMSS {
			return fmt.Errorf("wire: @mss must be %d..%d, got %q", MinWireMSS, MaxWireMSS, value)
		}
		e.mss = mss
	case "mail-from":
		address, err := mail.ParseAddress(value)
		if err != nil {
			return fmt.Errorf("wire: @mail-from: invalid address %q", value)
		}
		e.mailFrom = address.Address
	case "rcpt-to":
		addresses, err := mail.ParseAddressList(value)
		if err != nil || len(addresses) == 0 {
			return fmt.Errorf("wire: @rcpt-to: invalid address list %q", value)
		}
		for _, address := range addresses {
			e.rcptTo = append(e.rcptTo, address.Address)
		}
	default:
		return e.setDialectKey(key, value)
	}
	return nil
}

func (e *wireEnvelope) setDialectKey(key, value string) error {
	dialects := []struct {
		prefix string
		set    func(key, value string) error
	}{
		{"dns.", e.dns.set},
		{"tls.", e.tls.set},
		{"ssh.", e.ssh.set},
		{"snmp.", e.snmp.set},
		{"radius.", e.radius.set},
		{"dhcp.", e.dhcp.set},
		{"quic.", e.quic.set},
		{"mqtt.", e.mqtt.set},
		{"tftp.", e.tftp.set},
		{"ftp.", e.ftp.set},
		{"sip.", e.sip.set},
		{"imap.", e.imap.set},
		{"pop3.", e.pop3.set},
		{"http2.", e.http2.set},
		{"ldap.", e.ldap.set},
		{"krb5.", e.krb5.set},
		{"smb2.", e.smb2.set},
		{"rdp.", e.rdp.set},
		{"dcerpc.", e.dcerpc.set},
		{"nfs.", e.nfs.set},
		{"ikev2.", e.ikev2.set},
	}
	for _, dialect := range dialects {
		if strings.HasPrefix(key, dialect.prefix) {
			return dialect.set(key, value)
		}
	}
	return fmt.Errorf("wire: unknown envelope key @%s", key)
}

func (e wireEnvelope) apply(flow *wireFlow) {
	if e.clientMAC != nil {
		flow.client.mac = *e.clientMAC
	}
	if e.serverMAC != nil {
		flow.server.mac = *e.serverMAC
	}
	if e.vlan != nil {
		flow.vlan = *e.vlan
	}
	if e.dscp != nil {
		flow.tos = *e.dscp << 2
	}
	flow.ttl = e.ttl
	flow.window = e.window
}

func (e wireEnvelope) checkApp(app string) error {
	rules := []struct {
		dialect string
		keys    string
		used    bool
	}{
		{config.WireDialectSMTP, "@mail-from and @rcpt-to", e.mailFrom != "" || len(e.rcptTo) > 0},
		{config.WireDialectDNS, "@dns.*", e.dns.used()},
		{config.WireDialectTLS, "@tls.*", e.tls.used()},
		{config.WireDialectSSH, "@ssh.*", e.ssh.used()},
		{config.WireDialectSNMP, "@snmp.*", e.snmp.used()},
		{config.WireDialectRADIUS, "@radius.*", e.radius.used()},
		{config.WireDialectDHCP, "@dhcp.*", e.dhcp.used()},
		{config.WireDialectQUIC, "@quic.*", e.quic.used()},
		{config.WireDialectMQTT, "@mqtt.*", e.mqtt.used()},
		{config.WireDialectTFTP, "@tftp.*", e.tftp.used()},
		{config.WireDialectFTP, "@ftp.*", e.ftp.used()},
		{config.WireDialectSIP, "@sip.*", e.sip.used()},
		{config.WireDialectIMAP, "@imap.*", e.imap.used()},
		{config.WireDialectPOP3, "@pop3.*", e.pop3.used()},
		{config.WireDialectHTTP2, "@http2.*", e.http2.used()},
		{config.WireDialectLDAP, "@ldap.*", e.ldap.used()},
		{config.WireDialectKRB5, "@krb5.*", e.krb5.used()},
		{config.WireDialectSMB2, "@smb2.*", e.smb2.used()},
		{config.WireDialectRDP, "@rdp.*", e.rdp.used()},
		{config.WireDialectDCERPC, "@dcerpc.*", e.dcerpc.used()},
		{config.WireDialectNFS, "@nfs.*", e.nfs.used()},
		{config.WireDialectIKEv2, "@ikev2.*", e.ikev2.used()},
	}
	for _, rule := range rules {
		if rule.used && app != rule.dialect {
			return fmt.Errorf("wire: %s keys apply to @app: %s only", rule.keys, rule.dialect)
		}
	}
	return nil
}

func parseWireSizes(value string, limit int) ([2]int, error) {
	first, second, pair := strings.Cut(value, "/")
	if !pair {
		second = first
	}
	var result [2]int
	for i, text := range []string{first, second} {
		number, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || number < 0 || number > limit {
			return result, fmt.Errorf("want 0..%d or client/server, got %q", limit, value)
		}
		result[i] = number
	}
	return result, nil
}

func parseWireOnOff(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "yes", "true", "1":
		return true, nil
	case "off", "no", "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("want on or off, got %q", value)
}

func parseWirePair(value string, limit uint64) ([2]uint64, error) {
	first, second, pair := strings.Cut(value, "/")
	if !pair {
		second = first
	}
	var result [2]uint64
	for i, text := range []string{first, second} {
		number, err := strconv.ParseUint(strings.TrimSpace(text), 10, 32)
		if err != nil || number == 0 || number > limit {
			return result, fmt.Errorf("want 1..%d or client/server, got %q", limit, value)
		}
		result[i] = number
	}
	return result, nil
}

func parseWireAddress(value string) (wireAddress, error) {
	host, portText := value, ""
	if strings.Count(value, ":") == 1 {
		var err error
		if host, portText, err = net.SplitHostPort(value); err != nil {
			return wireAddress{}, fmt.Errorf("invalid address %q", value)
		}
	}
	ip := net.ParseIP(strings.TrimSpace(host)).To4()
	if ip == nil {
		return wireAddress{}, fmt.Errorf("want an IPv4 address, got %q", value)
	}
	address := wireAddress{}
	copy(address.ip[:], ip)
	if portText != "" {
		port, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || port == 0 {
			return wireAddress{}, fmt.Errorf("invalid port in %q", value)
		}
		address.port = uint16(port)
	}
	return address, nil
}
