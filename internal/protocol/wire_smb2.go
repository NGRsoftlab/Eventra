package protocol

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"strings"
)

var wireSMB2Dialects = map[string]uint16{
	"2.0.2": 0x0202,
	"2.1":   0x0210,
	"3.0.2": 0x0302,
	"3.1.1": 0x0311,
}

type wireSMB2Keys struct {
	dialect string
}

func (k *wireSMB2Keys) set(key, value string) error {
	switch key {
	case "smb2.dialect":
		if _, ok := wireSMB2Dialects[value]; !ok {
			return fmt.Errorf("wire: @smb2.dialect must be one of 2.0.2, 2.1, 3.0.2 or 3.1.1, got %q", value)
		}
		k.dialect = value
	default:
		return fmt.Errorf("wire: unknown smb2 key @%s", key)
	}
	return nil
}

func (k *wireSMB2Keys) used() bool {
	return k.dialect != ""
}

func wireSMB2Turns(keys wireSMB2Keys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app smb2 builds the exchange from @smb2.* keys, the body after the envelope must be empty")
	}
	dialects := []uint16{0x0311, 0x0302, 0x0210, 0x0202}
	selected := uint16(0x0311)
	if keys.dialect != "" {
		selected = wireSMB2Dialects[keys.dialect]
	}
	clientGUID, serverGUID := wireRandomBytes(r, 16), wireRandomBytes(r, 16)

	var request []byte
	request = binary.LittleEndian.AppendUint16(request, 36)
	request = binary.LittleEndian.AppendUint16(request, uint16(len(dialects)))
	request = binary.LittleEndian.AppendUint16(request, 1)
	request = binary.LittleEndian.AppendUint16(request, 0)
	request = binary.LittleEndian.AppendUint32(request, 0)
	request = append(request, clientGUID...)
	request = binary.LittleEndian.AppendUint32(request, 0)
	request = binary.LittleEndian.AppendUint16(request, 0)
	request = binary.LittleEndian.AppendUint16(request, 0)
	for _, dialect := range dialects {
		request = binary.LittleEndian.AppendUint16(request, dialect)
	}

	var response []byte
	response = binary.LittleEndian.AppendUint16(response, 65)
	response = binary.LittleEndian.AppendUint16(response, 1)
	response = binary.LittleEndian.AppendUint16(response, selected)
	response = binary.LittleEndian.AppendUint16(response, 0)
	response = append(response, serverGUID...)
	response = binary.LittleEndian.AppendUint32(response, 0)
	for range 3 {
		response = binary.LittleEndian.AppendUint32(response, 8388608)
	}
	response = binary.LittleEndian.AppendUint64(response, uint64(r.Uint32())<<32)
	response = binary.LittleEndian.AppendUint64(response, 0)
	response = binary.LittleEndian.AppendUint16(response, 0)
	response = binary.LittleEndian.AppendUint16(response, 0)
	response = binary.LittleEndian.AppendUint32(response, 0)
	response = append(response, 0)
	return []wireTurn{
		{fromClient: true, data: wireSMB2Frame(0, 0, 0, request)},
		{data: wireSMB2Frame(0, 1, 1, response)},
	}, nil
}

func wireSMB2Frame(command uint16, flags uint32, messageID uint64, body []byte) []byte {
	header := make([]byte, 0, 64)
	header = append(header, 0xfe, 'S', 'M', 'B')
	header = binary.LittleEndian.AppendUint16(header, 64)
	header = binary.LittleEndian.AppendUint16(header, 1)
	header = binary.LittleEndian.AppendUint32(header, 0)
	header = binary.LittleEndian.AppendUint16(header, command)
	header = binary.LittleEndian.AppendUint16(header, 1)
	header = binary.LittleEndian.AppendUint32(header, flags)
	header = binary.LittleEndian.AppendUint32(header, 0)
	header = binary.LittleEndian.AppendUint64(header, messageID)
	header = binary.LittleEndian.AppendUint32(header, 0xfeff)
	header = binary.LittleEndian.AppendUint32(header, 0)
	header = binary.LittleEndian.AppendUint64(header, 0)
	header = append(header, make([]byte, 16)...)
	packet := append(header, body...)
	framer := []byte{0, byte(len(packet) >> 16), byte(len(packet) >> 8), byte(len(packet))}
	return append(framer, packet...)
}
