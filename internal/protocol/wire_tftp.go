package protocol

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

const wireTFTPBlockSize = 512

type wireTFTPKeys struct {
	file   string
	mode   string
	data   string
	blocks *int
}

func (k *wireTFTPKeys) set(key, value string) error {
	switch key {
	case "tftp.file":
		if value == "" || len(value) > 255 || strings.ContainsRune(value, 0) {
			return fmt.Errorf("wire: @tftp.file must be 1..255 bytes")
		}
		k.file = value
	case "tftp.mode":
		mode := strings.ToLower(value)
		if mode != "octet" && mode != "netascii" {
			return fmt.Errorf("wire: @tftp.mode must be octet or netascii, got %q", value)
		}
		k.mode = mode
	case "tftp.data":
		k.data = value
	case "tftp.blocks":
		blocks, err := strconv.Atoi(value)
		if err != nil || blocks < 1 || blocks > 64 {
			return fmt.Errorf("wire: @tftp.blocks must be 1..64, got %q", value)
		}
		k.blocks = &blocks
	default:
		return fmt.Errorf("wire: unknown tftp key @%s", key)
	}
	return nil
}

func (k *wireTFTPKeys) used() bool {
	return k.file != "" || k.mode != "" || k.data != "" || k.blocks != nil
}

func wireTFTPTurns(keys wireTFTPKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	file := keys.file
	if file == "" {
		file = "config.txt"
	}
	mode := keys.mode
	if mode == "" {
		mode = "octet"
	}
	data := keys.data
	if text := bytes.TrimRight(message, "\r\n"); len(text) > 0 {
		data = string(text)
	}
	chunks := wireTFTPChunks(data, keys.blocks)
	request := []byte{0, 1}
	request = append(request, file...)
	request = append(request, 0)
	request = append(request, mode...)
	request = append(request, 0)
	turns := []wireTurn{{fromClient: true, data: request}}
	for index, chunk := range chunks {
		block := uint16(index + 1)
		data := binary.BigEndian.AppendUint16([]byte{0, 3}, block)
		data = append(data, chunk...)
		ack := binary.BigEndian.AppendUint16([]byte{0, 4}, block)
		turns = append(turns, wireTurn{data: data}, wireTurn{fromClient: true, data: ack})
	}
	return turns, nil
}

func wireTFTPChunks(data string, blocks *int) [][]byte {
	if data == "" {
		count := 2
		if blocks != nil {
			count = *blocks
		}
		var filler strings.Builder
		for filler.Len() < count*wireTFTPBlockSize {
			filler.WriteString("epsgen tftp payload line\r\n")
		}
		data = filler.String()[:count*wireTFTPBlockSize-24]
	}
	chunks := make([][]byte, 0, 4)
	for rest := []byte(data); len(rest) > 0; {
		size := min(len(rest), wireTFTPBlockSize)
		chunks = append(chunks, bytes.Clone(rest[:size]))
		rest = rest[size:]
	}
	if len(chunks) > 1 && len(chunks[len(chunks)-1]) == wireTFTPBlockSize {
		chunks = append(chunks, nil)
	}
	return chunks
}
