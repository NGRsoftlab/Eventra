package protocol

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	wireDCERPCDefaultInterface = "e1af8308-5d1f-11c9-91a4-08002b14a0fa"
	wireDCERPCDefaultVersion   = 3
	wireDCERPCNDR              = "8a885d04-1ceb-11c9-9fe8-08e1c4b3a5d6"
	wireDCERPCNDRVersion       = 2
	wireDCERPCPipe             = "\\pipe\\epmapper"
)

type wireDCERPCKeys struct {
	iface   string
	version *uint16
}

func (k *wireDCERPCKeys) set(key, value string) error {
	switch key {
	case "dcerpc.interface":
		if _, err := wireUUIDBytes(value); err != nil {
			return fmt.Errorf("wire: @dcerpc.interface: %w", err)
		}
		k.iface = value
	case "dcerpc.version":
		version, err := parseWireUint32(value)
		if err != nil || version < 1 || version > 0xffff {
			return fmt.Errorf("wire: @dcerpc.version must be 1..65535, got %q", value)
		}
		tag := uint16(version)
		k.version = &tag
	default:
		return fmt.Errorf("wire: unknown dcerpc key @%s", key)
	}
	return nil
}

func (k *wireDCERPCKeys) used() bool {
	return k.iface != "" || k.version != nil
}

func wireDCERPCTurns(keys wireDCERPCKeys, message []byte) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app dcerpc builds the exchange from @dcerpc.* keys, the body after the envelope must be empty")
	}
	iface := wireDCERPCDefaultInterface
	if keys.iface != "" {
		iface = keys.iface
	}
	version := uint16(wireDCERPCDefaultVersion)
	if keys.version != nil {
		version = *keys.version
	}
	abstract, _ := wireUUIDBytes(iface)
	transfer, _ := wireUUIDBytes(wireDCERPCNDR)

	bind := wireDCERPCHeader(11)
	bind = binary.LittleEndian.AppendUint16(bind, 4280)
	bind = binary.LittleEndian.AppendUint16(bind, 4280)
	bind = binary.LittleEndian.AppendUint32(bind, 0)
	bind = append(bind, 1, 0, 0, 0)
	bind = binary.LittleEndian.AppendUint16(bind, 0)
	bind = append(bind, 1, 0)
	bind = append(bind, abstract...)
	bind = binary.LittleEndian.AppendUint16(bind, version)
	bind = binary.LittleEndian.AppendUint16(bind, 0)
	bind = append(bind, transfer...)
	bind = binary.LittleEndian.AppendUint16(bind, wireDCERPCNDRVersion)
	bind = binary.LittleEndian.AppendUint16(bind, 0)
	binary.LittleEndian.PutUint16(bind[8:], uint16(len(bind)))

	ack := wireDCERPCHeader(12)
	ack = binary.LittleEndian.AppendUint16(ack, 4280)
	ack = binary.LittleEndian.AppendUint16(ack, 4280)
	ack = binary.LittleEndian.AppendUint32(ack, 1)
	address := append([]byte(wireDCERPCPipe), 0)
	ack = binary.LittleEndian.AppendUint16(ack, uint16(len(address)))
	ack = append(ack, address...)
	for len(ack)%4 != 0 {
		ack = append(ack, 0)
	}
	ack = append(ack, 1, 0, 0, 0)
	ack = binary.LittleEndian.AppendUint16(ack, 0)
	ack = binary.LittleEndian.AppendUint16(ack, 0)
	ack = append(ack, transfer...)
	ack = binary.LittleEndian.AppendUint32(ack, wireDCERPCNDRVersion)
	binary.LittleEndian.PutUint16(ack[8:], uint16(len(ack)))

	return []wireTurn{
		{fromClient: true, data: bind},
		{data: ack},
	}, nil
}

func wireDCERPCHeader(ptype byte) []byte {
	out := []byte{5, 0, ptype, 0x03, 0x10, 0, 0, 0, 0, 0, 0, 0}
	return binary.LittleEndian.AppendUint32(out, 1)
}

func wireUUIDBytes(text string) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(text), "-")
	sizes := []int{8, 4, 4, 4, 12}
	if len(parts) != len(sizes) {
		return nil, fmt.Errorf("want a uuid, got %q", text)
	}
	raw := make([]byte, 0, 16)
	for index, part := range parts {
		if len(part) != sizes[index] {
			return nil, fmt.Errorf("want a uuid, got %q", text)
		}
		decoded, err := hex.DecodeString(part)
		if err != nil {
			return nil, fmt.Errorf("want a uuid, got %q", text)
		}
		raw = append(raw, decoded...)
	}
	out := make([]byte, 16)
	binary.LittleEndian.PutUint32(out, binary.BigEndian.Uint32(raw[0:4]))
	binary.LittleEndian.PutUint16(out[4:], binary.BigEndian.Uint16(raw[4:6]))
	binary.LittleEndian.PutUint16(out[6:], binary.BigEndian.Uint16(raw[6:8]))
	copy(out[8:], raw[8:])
	return out, nil
}
