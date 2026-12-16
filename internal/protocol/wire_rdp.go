package protocol

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

const wireRDPProtocolsDefault = 0x0b

type wireRDPKeys struct {
	cookie    string
	protocols *uint32
}

func (k *wireRDPKeys) set(key, value string) error {
	switch key {
	case "rdp.cookie":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @rdp.cookie must be 1..255 bytes without line breaks")
		}
		k.cookie = value
	case "rdp.protocols":
		protocols, err := parseWireUint32(value)
		if err != nil || protocols > 0x0f {
			return fmt.Errorf("wire: @rdp.protocols must be 0..15, got %q", value)
		}
		k.protocols = &protocols
	default:
		return fmt.Errorf("wire: unknown rdp key @%s", key)
	}
	return nil
}

func (k *wireRDPKeys) used() bool {
	return k.cookie != "" || k.protocols != nil
}

func wireRDPTurns(keys wireRDPKeys, message []byte) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app rdp builds the exchange from @rdp.* keys, the body after the envelope must be empty")
	}
	protocols := uint32(wireRDPProtocolsDefault)
	if keys.protocols != nil {
		protocols = *keys.protocols
	}
	cookie := ""
	if keys.cookie != "" {
		cookie = "Cookie: " + keys.cookie + "\r\n"
	}
	x224 := []byte{0, 0xe0, 0, 0, 0, 0, 0}
	x224 = append(x224, []byte(cookie)...)
	x224 = append(x224, 0x01, 0x00)
	x224 = binary.LittleEndian.AppendUint16(x224, 8)
	x224 = binary.LittleEndian.AppendUint32(x224, protocols)
	x224[0] = byte(len(x224) - 1)
	request := x224

	confirm := []byte{0, 0xd0, 0, 0, 0, 0, 0}
	confirm = append(confirm, 0x02, 0x00)
	confirm = binary.LittleEndian.AppendUint16(confirm, 8)
	confirm = binary.LittleEndian.AppendUint32(confirm, protocols&wireRDPProtocolsDefault)
	confirm[0] = byte(len(confirm) - 1)
	return []wireTurn{
		{fromClient: true, data: wireTPKT(request)},
		{data: wireTPKT(confirm)},
	}, nil
}

func wireTPKT(payload []byte) []byte {
	out := []byte{3, 0}
	out = binary.BigEndian.AppendUint16(out, uint16(4+len(payload)))
	return append(out, payload...)
}

func parseWireUint32(value string) (uint32, error) {
	number, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("want a number, got %q", value)
	}
	return uint32(number), nil
}
