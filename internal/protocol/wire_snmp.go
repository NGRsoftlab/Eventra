package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

const (
	wireSNMPVersion1    = 0
	wireSNMPVersion2c   = 1
	wireSNMPGetRequest  = 0xa0
	wireSNMPGetResponse = 0xa2
	wireSNMPTrap        = 0xa7

	wireSNMPDefaultCommunity = "public"
	wireSNMPDefaultOID       = "1.3.6.1.2.1.1.1.0"
	wireSNMPDefaultValue     = "epsgen traffic generator"
	wireSNMPDefaultTrapOID   = "1.3.6.1.6.3.1.1.5.3"
	wireSNMPUptimeOID        = "1.3.6.1.2.1.1.3.0"
	wireSNMPTrapOIDOID       = "1.3.6.1.6.3.1.1.4.1.0"
	wireSNMPDefaultUptime    = 12456
	wireSNMPTrapPort         = 162
	wireSNMPMaxText          = 255
	wireSNMPMaxOID           = 128
	wireSNMPMaxArcs          = 32
)

type wireSNMPKeys struct {
	version   *int
	community string
	oid       string
	value     string
	mode      string
	trapOID   string
	uptime    *uint32
}

func (k *wireSNMPKeys) set(key, value string) error {
	switch key {
	case "snmp.version":
		version := 0
		switch strings.ToLower(value) {
		case "1", "v1":
			version = wireSNMPVersion1
		case "2", "2c", "v2c":
			version = wireSNMPVersion2c
		default:
			return fmt.Errorf("wire: @snmp.version must be 1 or 2c, got %q", value)
		}
		k.version = &version
	case "snmp.community":
		if value == "" || len(value) > wireSNMPMaxText {
			return fmt.Errorf("wire: @snmp.community must be 1..%d characters, got %q", wireSNMPMaxText, value)
		}
		k.community = value
	case "snmp.oid":
		if _, err := encodeWireSNMPOID(value); err != nil {
			return fmt.Errorf("wire: @snmp.oid: %w", err)
		}
		k.oid = value
	case "snmp.value":
		if len(value) > wireSNMPMaxText {
			return fmt.Errorf("wire: @snmp.value is longer than %d characters", wireSNMPMaxText)
		}
		k.value = value
	case "snmp.mode":
		mode := strings.ToLower(value)
		if mode != "get" && mode != "trap" {
			return fmt.Errorf("wire: @snmp.mode must be get or trap, got %q", value)
		}
		k.mode = mode
	case "snmp.trap-oid":
		if _, err := encodeWireSNMPOID(value); err != nil {
			return fmt.Errorf("wire: @snmp.trap-oid: %w", err)
		}
		k.trapOID = value
	case "snmp.uptime":
		uptime, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return fmt.Errorf("wire: @snmp.uptime must be a number of ticks, got %q", value)
		}
		tag := uint32(uptime)
		k.uptime = &tag
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireSNMPKeys) used() bool {
	return k.version != nil || k.community != "" || k.oid != "" || k.value != "" ||
		k.mode != "" || k.trapOID != "" || k.uptime != nil
}

func (k wireSNMPKeys) trapOn() bool {
	return k.mode == "trap"
}

func wireSNMPTurns(keys wireSNMPKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app snmp builds the exchange from @snmp.* keys, the body after the envelope must be empty")
	}
	if keys.trapOn() {
		return wireSNMPTrapTurns(keys, r)
	}
	version := wireSNMPVersion2c
	if keys.version != nil {
		version = *keys.version
	}
	community := cmp.Or(keys.community, wireSNMPDefaultCommunity)
	oid, err := encodeWireSNMPOID(cmp.Or(keys.oid, wireSNMPDefaultOID))
	if err != nil {
		return nil, fmt.Errorf("wire: @snmp.oid: %w", err)
	}
	value := cmp.Or(keys.value, wireSNMPDefaultValue)
	requestID := int32(r.Uint32() & 0x7fffffff)

	request := wireSNMPMessage(version, community, wireSNMPGetRequest, requestID, append(wireBERTLV(0x06, oid), 0x05, 0x00))
	response := wireSNMPMessage(version, community, wireSNMPGetResponse, requestID, append(wireBERTLV(0x06, oid), wireBERTLV(0x04, []byte(value))...))
	return []wireTurn{{fromClient: true, data: request}, {data: response}}, nil
}

func wireSNMPTrapTurns(keys wireSNMPKeys, r *rand.Rand) ([]wireTurn, error) {
	if keys.version != nil && *keys.version == wireSNMPVersion1 {
		return nil, errors.New("wire: @snmp.mode: trap needs @snmp.version: 2c")
	}
	community := cmp.Or(keys.community, wireSNMPDefaultCommunity)
	uptime := uint32(wireSNMPDefaultUptime)
	if keys.uptime != nil {
		uptime = *keys.uptime
	}
	uptimeOID, err := encodeWireSNMPOID(wireSNMPUptimeOID)
	if err != nil {
		return nil, err
	}
	trapOIDName, err := encodeWireSNMPOID(cmp.Or(keys.trapOID, wireSNMPDefaultTrapOID))
	if err != nil {
		return nil, fmt.Errorf("wire: @snmp.trap-oid: %w", err)
	}
	trapOIDField, err := encodeWireSNMPOID(wireSNMPTrapOIDOID)
	if err != nil {
		return nil, err
	}
	oid, err := encodeWireSNMPOID(cmp.Or(keys.oid, wireSNMPDefaultOID))
	if err != nil {
		return nil, fmt.Errorf("wire: @snmp.oid: %w", err)
	}
	value := cmp.Or(keys.value, wireSNMPDefaultValue)
	varbinds := wireBERTLV(0x30, append(wireBERTLV(0x06, uptimeOID), wireBERTimeticks(uptime)...))
	varbinds = append(varbinds, wireBERTLV(0x30, append(wireBERTLV(0x06, trapOIDField), wireBERTLV(0x06, trapOIDName)...))...)
	varbinds = append(varbinds, wireBERTLV(0x30, append(wireBERTLV(0x06, oid), wireBERTLV(0x04, []byte(value))...))...)
	message := wireSNMPMessageVarbinds(wireSNMPVersion2c, community, wireSNMPTrap, int32(r.Uint32()&0x7fffffff), varbinds)
	return []wireTurn{{fromClient: true, data: message}}, nil
}

func wireSNMPMessage(version int, community string, pdu byte, requestID int32, varbind []byte) []byte {
	return wireSNMPMessageVarbinds(version, community, pdu, requestID, wireBERTLV(0x30, varbind))
}

func wireSNMPMessageVarbinds(version int, community string, pdu byte, requestID int32, varbinds []byte) []byte {
	pduBody := wireBERInteger(requestID)
	pduBody = append(pduBody, wireBERInteger(0)...)
	pduBody = append(pduBody, wireBERInteger(0)...)
	pduBody = append(pduBody, wireBERTLV(0x30, varbinds)...)

	body := wireBERInteger(int32(version))
	body = append(body, wireBERTLV(0x04, []byte(community))...)
	body = append(body, wireBERTLV(pdu, pduBody)...)
	return wireBERTLV(0x30, body)
}

func wireBERTimeticks(value uint32) []byte {
	content := []byte{}
	for current := value; ; {
		content = append([]byte{byte(current)}, content...)
		current >>= 8
		if current == 0 {
			break
		}
	}
	if content[0]&0x80 != 0 {
		content = append([]byte{0}, content...)
	}
	return wireBERTLV(0x43, content)
}

func wireBERTLV(tag byte, content []byte) []byte {
	out := append([]byte{tag}, wireBERLength(len(content))...)
	return append(out, content...)
}

func wireBERLength(size int) []byte {
	switch {
	case size < 0x80:
		return []byte{byte(size)}
	case size <= 0xff:
		return []byte{0x81, byte(size)}
	}
	return []byte{0x82, byte(size >> 8), byte(size)}
}

func wireBERInteger(value int32) []byte {
	if value == 0 {
		return []byte{0x02, 0x01, 0x00}
	}
	var content []byte
	for current := value; current != 0 && current != -1; current >>= 8 {
		content = append([]byte{byte(current)}, content...)
	}
	if value > 0 && content[0]&0x80 != 0 {
		content = append([]byte{0}, content...)
	}
	if value < 0 && content[0]&0x80 == 0 {
		content = append([]byte{0xff}, content...)
	}
	return wireBERTLV(0x02, content)
}

func encodeWireSNMPOID(value string) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(value), ".")
	if len(parts) < 2 || len(parts) > wireSNMPMaxArcs {
		return nil, fmt.Errorf("want 2..%d arcs, got %q", wireSNMPMaxArcs, value)
	}
	arcs := make([]uint32, len(parts))
	for i, part := range parts {
		number, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid arc %q", part)
		}
		arcs[i] = uint32(number)
	}
	if arcs[0] > 2 {
		return nil, errors.New("the first arc must be 0, 1 or 2")
	}
	if arcs[0] < 2 && arcs[1] > 39 {
		return nil, errors.New("the second arc must be 0..39 for the first arcs 0 and 1")
	}
	data := wireBERBase128(arcs[0]*40 + arcs[1])
	for _, arc := range arcs[2:] {
		data = append(data, wireBERBase128(arc)...)
	}
	if len(data) > wireSNMPMaxOID {
		return nil, fmt.Errorf("the oid is longer than %d bytes", wireSNMPMaxOID)
	}
	return data, nil
}

func wireBERBase128(value uint32) []byte {
	if value == 0 {
		return []byte{0}
	}
	var data []byte
	for value > 0 {
		data = append([]byte{byte(value & 0x7f)}, data...)
		value >>= 7
	}
	for i := 0; i < len(data)-1; i++ {
		data[i] |= 0x80
	}
	return data
}
