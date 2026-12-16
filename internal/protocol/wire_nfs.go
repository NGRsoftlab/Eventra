package protocol

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireNFSDefaultProgram = 100003
	wireNFSDefaultVersion = 3
)

type wireNFSKeys struct {
	program *uint32
	version *uint32
}

func (k *wireNFSKeys) set(key, value string) error {
	switch key {
	case "nfs.program":
		number, err := parseWireUint32(value)
		if err != nil || number == 0 {
			return fmt.Errorf("wire: @nfs.program must be 1..4294967295, got %q", value)
		}
		k.program = &number
	case "nfs.version":
		number, err := parseWireUint32(value)
		if err != nil || number < 2 || number > 4 {
			return fmt.Errorf("wire: @nfs.version must be 2..4, got %q", value)
		}
		k.version = &number
	default:
		return fmt.Errorf("wire: unknown nfs key @%s", key)
	}
	return nil
}

func (k *wireNFSKeys) used() bool {
	return k.program != nil || k.version != nil
}

func wireNFSTurns(keys wireNFSKeys, proto string, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app nfs builds the exchange from @nfs.* keys, the body after the envelope must be empty")
	}
	program, version := uint32(wireNFSDefaultProgram), uint32(wireNFSDefaultVersion)
	if keys.program != nil {
		program = *keys.program
	}
	if keys.version != nil {
		version = *keys.version
	}
	xid := r.Uint32()
	var call []byte
	call = binary.BigEndian.AppendUint32(call, xid)
	call = binary.BigEndian.AppendUint32(call, 0)
	call = binary.BigEndian.AppendUint32(call, 2)
	call = binary.BigEndian.AppendUint32(call, program)
	call = binary.BigEndian.AppendUint32(call, version)
	call = binary.BigEndian.AppendUint32(call, 0)
	call = binary.BigEndian.AppendUint32(call, 0)
	call = binary.BigEndian.AppendUint32(call, 0)
	call = binary.BigEndian.AppendUint32(call, 0)
	call = binary.BigEndian.AppendUint32(call, 0)

	var reply []byte
	reply = binary.BigEndian.AppendUint32(reply, xid)
	reply = binary.BigEndian.AppendUint32(reply, 1)
	reply = binary.BigEndian.AppendUint32(reply, 0)
	reply = binary.BigEndian.AppendUint32(reply, 0)
	reply = binary.BigEndian.AppendUint32(reply, 0)
	reply = binary.BigEndian.AppendUint32(reply, 0)
	if proto == WireProtoTCP {
		call = wireNFSRecord(call)
		reply = wireNFSRecord(reply)
	}
	return []wireTurn{{fromClient: true, data: call}, {data: reply}}, nil
}

func wireNFSRecord(message []byte) []byte {
	record := make([]byte, 0, 4+len(message))
	record = binary.BigEndian.AppendUint32(record, 0x80000000|uint32(len(message)))
	return append(record, message...)
}
