package protocol

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"time"

	"epsgen/internal/config"
)

var wireDialogMarker = regexp.MustCompile(`^(>>>|<<<)(?:[ \t]+(\S+))?[ \t]*$`)

type wireDialogBlock struct {
	fromClient bool
	mode       string
	line       int
	lines      [][]byte
}

func parseWireDialog(message []byte) ([]wireTurn, error) {
	var blocks []*wireDialogBlock
	var current *wireDialogBlock
	lines := bytes.Split(message, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	for index, raw := range lines {
		line := bytes.TrimSuffix(raw, []byte("\r"))
		if match := wireDialogMarker.FindSubmatch(line); match != nil {
			current = &wireDialogBlock{fromClient: string(match[1]) == ">>>", mode: strings.ToLower(string(match[2])), line: index + 1}
			blocks = append(blocks, current)
			continue
		}
		if current == nil {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			if blocks == nil && !hasWireDialogMarker(lines[index:]) {
				return nil, nil
			}
			return nil, fmt.Errorf("wire: line %d: text before the first >>> or <<<", index+1)
		}
		current.lines = append(current.lines, line)
	}
	if blocks == nil {
		return nil, nil
	}
	turns := make([]wireTurn, 0, len(blocks))
	for _, block := range blocks {
		data, err := block.data()
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			continue
		}
		turns = append(turns, wireTurn{fromClient: block.fromClient, data: data})
	}
	if len(turns) == 0 {
		return nil, errors.New("wire: dialog has no data")
	}
	return turns, nil
}

func hasWireDialogMarker(lines [][]byte) bool {
	for _, line := range lines {
		if wireDialogMarker.Match(bytes.TrimSuffix(line, []byte("\r"))) {
			return true
		}
	}
	return false
}

func (b *wireDialogBlock) data() ([]byte, error) {
	switch b.mode {
	case "", "crlf", "lf":
		eol := []byte("\r\n")
		if b.mode == "lf" {
			eol = []byte("\n")
		}
		var data []byte
		for _, line := range b.lines {
			data = append(data, line...)
			data = append(data, eol...)
		}
		return data, nil
	case "hex":
		text := strings.Join(strings.Fields(string(bytes.Join(b.lines, []byte(" ")))), "")
		data, err := hex.DecodeString(text)
		if err != nil {
			return nil, fmt.Errorf("wire: line %d: invalid hex block: %w", b.line, err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("wire: line %d: unknown block mode %q, want hex, lf or crlf", b.line, b.mode)
}

func wireDialectProto(app string) string {
	switch app {
	case config.WireDialectDNS, config.WireDialectSNMP, config.WireDialectRADIUS, config.WireDialectDHCP, config.WireDialectQUIC,
		config.WireDialectTFTP, config.WireDialectSIP, config.WireDialectKRB5, config.WireDialectIKEv2:
		return WireProtoUDP
	}
	return WireProtoTCP
}

func wireAppProto(app, proto string) (string, error) {
	def := wireDialectProto(app)
	if proto == "" {
		return def, nil
	}
	if proto == WireProtoICMP {
		if app != config.WireDialectRaw {
			return "", fmt.Errorf("wire: @proto icmp runs with @app raw only")
		}
		return proto, nil
	}
	if proto != def && app != config.WireDialectDNS && app != config.WireDialectRaw && app != config.WireDialectRADIUS {
		return "", fmt.Errorf("wire: @app %s runs over %s only", app, def)
	}
	return proto, nil
}

func buildWireDialogue(app, proto string, envelope wireEnvelope, message []byte, server, client wireAddress, r *rand.Rand) (wireDialogue, error) {
	turns, err := buildWireTurns(app, proto, envelope, message, server, client, r)
	if err != nil {
		return wireDialogue{}, err
	}
	extras, err := wireDialectExtras(app, proto, envelope, message, server, client, r)
	if err != nil {
		return wireDialogue{}, err
	}
	return wireDialogue{turns: turns, extras: extras}, nil
}

func buildWireTurns(app, proto string, envelope wireEnvelope, message []byte, server, client wireAddress, r *rand.Rand) ([]wireTurn, error) {
	dialog, err := parseWireDialog(message)
	if err != nil {
		return nil, err
	}
	if dialog != nil && app != config.WireDialectRaw {
		return nil, fmt.Errorf("wire: @app %s builds the exchange itself, use @app: raw for a dialog", app)
	}
	if dialog != nil && proto == WireProtoICMP {
		return nil, fmt.Errorf("wire: @proto icmp has no dialog, put the payload in the body")
	}
	switch app {
	case config.WireDialectRaw:
		if dialog != nil {
			return dialog, nil
		}
		return []wireTurn{{fromClient: true, data: message}}, nil
	case config.WireDialectHTTP:
		return wireHTTPTurns(message, wireHostHeader(server)), nil
	case config.WireDialectSMTP:
		return wireSMTPTurns(envelope, message, server, time.Now(), r)
	case config.WireDialectDNS:
		return wireDNSTurns(envelope.dns, proto, message, r)
	case config.WireDialectTLS:
		return wireTLSTurns(envelope.tls, message, r)
	case config.WireDialectSSH:
		return wireSSHTurns(envelope.ssh, message, r)
	case config.WireDialectSNMP:
		return wireSNMPTurns(envelope.snmp, message, r)
	case config.WireDialectRADIUS:
		return wireRADIUSTurns(envelope.radius, message, client, r)
	case config.WireDialectDHCP:
		return wireDHCPTurns(envelope, message, server, client, r)
	case config.WireDialectQUIC:
		return wireQUICTurns(envelope.quic, message, r)
	case config.WireDialectMQTT:
		return wireMQTTTurns(envelope.mqtt, message, r)
	case config.WireDialectTFTP:
		return wireTFTPTurns(envelope.tftp, message, r)
	case config.WireDialectFTP:
		return wireFTPTurns(envelope.ftp, message, server, client, r)
	case config.WireDialectSIP:
		return wireSIPTurns(envelope.sip, message, server, client, r)
	case config.WireDialectIMAP:
		return wireIMAPTurns(envelope.imap, message)
	case config.WireDialectPOP3:
		return wirePOP3Turns(envelope.pop3)
	case config.WireDialectHTTP2:
		return wireHTTP2Turns(envelope.http2, message, server, r)
	case config.WireDialectLDAP:
		return wireLDAPTurns(envelope.ldap, message)
	case config.WireDialectKRB5:
		return wireKRB5Turns(envelope.krb5, message, r)
	case config.WireDialectSMB2:
		return wireSMB2Turns(envelope.smb2, message, r)
	case config.WireDialectRDP:
		return wireRDPTurns(envelope.rdp, message)
	case config.WireDialectDCERPC:
		return wireDCERPCTurns(envelope.dcerpc, message)
	case config.WireDialectNFS:
		return wireNFSTurns(envelope.nfs, proto, message, r)
	case config.WireDialectIKEv2:
		return wireIKEv2Turns(envelope.ikev2, message, r)
	}
	return nil, fmt.Errorf("wire: unsupported @app %q", app)
}
