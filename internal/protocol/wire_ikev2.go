package protocol

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireIKEv2PayloadSA    = 33
	wireIKEv2PayloadKE    = 34
	wireIKEv2PayloadNonce = 40

	wireIKEv2ExchangeInit = 34
	wireIKEv2Version      = 0x20
	wireIKEv2FlagInit     = 0x08
	wireIKEv2FlagResponse = 0x20
	wireIKEv2GroupDiffie  = 14
)

type wireIKEv2Keys struct {
	proposals *int
}

func (k *wireIKEv2Keys) set(key, value string) error {
	switch key {
	case "ikev2.proposals":
		count, err := parseWireUint32(value)
		if err != nil || count < 1 || count > 8 {
			return fmt.Errorf("wire: @ikev2.proposals must be 1..8, got %q", value)
		}
		tag := int(count)
		k.proposals = &tag
	default:
		return fmt.Errorf("wire: unknown ikev2 key @%s", key)
	}
	return nil
}

func (k *wireIKEv2Keys) used() bool {
	return k.proposals != nil
}

func wireIKEv2Turns(keys wireIKEv2Keys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app ikev2 builds the exchange from @ikev2.* keys, the body after the envelope must be empty")
	}
	count := 1
	if keys.proposals != nil {
		count = *keys.proposals
	}
	initiatorSPI := wireRandomBytes(r, 8)
	responderSPI := make([]byte, 8)
	request := wireIKEv2Packet(initiatorSPI, responderSPI, wireIKEv2FlagInit, count, r, true)
	response := wireIKEv2Packet(initiatorSPI, wireRandomBytes(r, 8), wireIKEv2FlagResponse, count, r, false)
	return []wireTurn{{fromClient: true, data: request}, {data: response}}, nil
}

func wireIKEv2Packet(spiInit, spiResp []byte, flags byte, proposals int, r *rand.Rand, initiator bool) []byte {
	payloads := wireIKEv2Chain([]byte{wireIKEv2PayloadSA, wireIKEv2PayloadKE, wireIKEv2PayloadNonce}, [][]byte{
		wireIKEv2SAPayload(proposals),
		wireIKEv2KE(r),
		wireRandomBytes(r, 32),
	})
	header := append([]byte(nil), spiInit...)
	header = append(header, spiResp...)
	header = append(header, wireIKEv2PayloadSA, wireIKEv2Version, wireIKEv2ExchangeInit, flags)
	header = binary.BigEndian.AppendUint32(header, 0)
	header = binary.BigEndian.AppendUint32(header, uint32(28+len(payloads)))
	return append(header, payloads...)
}

func wireIKEv2Chain(types []byte, bodies [][]byte) []byte {
	var out []byte
	for index, body := range bodies {
		next := byte(0)
		if index+1 < len(bodies) {
			next = types[index+1]
		}
		out = append(out, next, 0)
		out = binary.BigEndian.AppendUint16(out, uint16(4+len(body)))
		out = append(out, body...)
	}
	return out
}

func wireIKEv2SAPayload(proposals int) []byte {
	var body []byte
	for index := 0; index < proposals; index++ {
		transforms := [][2]byte{{1, byte(12 + index)}, {3, 5}, {4, wireIKEv2GroupDiffie}}
		var encoded []byte
		for position, transform := range transforms {
			last := byte(0)
			if position == len(transforms)-1 {
				last = 1
			}
			encoded = append(encoded, last, 0)
			encoded = binary.BigEndian.AppendUint16(encoded, 6)
			encoded = append(encoded, transform[0], transform[1])
		}
		proposal := []byte{0, 0, 0, 0, byte(index + 1), 1, 0, byte(len(transforms))}
		proposal = append(proposal, encoded...)
		binary.BigEndian.PutUint16(proposal[2:], uint16(len(proposal)))
		if index == proposals-1 {
			proposal[0] = 1
		}
		body = append(body, proposal...)
	}
	return body
}

func wireIKEv2KE(r *rand.Rand) []byte {
	body := binary.BigEndian.AppendUint16(nil, wireIKEv2GroupDiffie)
	body = binary.BigEndian.AppendUint16(body, 0)
	return append(body, wireRandomBytes(r, 256)...)
}
