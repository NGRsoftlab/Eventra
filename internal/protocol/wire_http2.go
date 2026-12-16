package protocol

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireH2Preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

	wireH2FrameData         = 0x0
	wireH2FrameHeaders      = 0x1
	wireH2FrameSettings     = 0x4
	wireH2FramePing         = 0x6
	wireH2FrameGoAway       = 0x7
	wireH2FrameWindowUpdate = 0x8

	wireH2FlagEndStream  = 0x1
	wireH2FlagAck        = 0x1
	wireH2FlagEndHeaders = 0x4
)

type wireHTTP2Keys struct {
	path      string
	authority string
	method    string
	agent     string
}

func (k *wireHTTP2Keys) set(key, value string) error {
	switch key {
	case "http2.path":
		if value == "" || !strings.HasPrefix(value, "/") || len(value) > 1024 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @http2.path must start with / and be one token, got %q", value)
		}
		k.path = value
	case "http2.authority":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n/") {
			return fmt.Errorf("wire: @http2.authority must be a host or host:port, got %q", value)
		}
		k.authority = value
	case "http2.method":
		method := strings.ToUpper(value)
		if method == "" || len(method) > 16 || strings.Trim(method, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			return fmt.Errorf("wire: @http2.method must be an uppercase token, got %q", value)
		}
		k.method = method
	case "http2.user-agent":
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @http2.user-agent must be one line")
		}
		k.agent = value
	default:
		return fmt.Errorf("wire: unknown http2 key @%s", key)
	}
	return nil
}

func (k *wireHTTP2Keys) used() bool {
	return k.path != "" || k.authority != "" || k.method != "" || k.agent != ""
}

func wireHTTP2Turns(keys wireHTTP2Keys, message []byte, server wireAddress, r *rand.Rand) ([]wireTurn, error) {
	path := keys.path
	if path == "" {
		path = "/"
	}
	method := keys.method
	if method == "" {
		method = "GET"
	}
	authority := keys.authority
	if authority == "" {
		authority = wireHostHeader(server)
	}
	agent := keys.agent
	if agent == "" {
		agent = "epsgen/1.0"
	}
	body := bytes.TrimSpace(message)
	if len(body) == 0 {
		body = []byte("epsgen http2 check\n")
	}
	var requestHeaders []byte
	for _, header := range [][2]string{
		{":method", method},
		{":scheme", "http"},
		{":authority", authority},
		{":path", path},
		{"user-agent", agent},
		{"accept", "*/*"},
	} {
		requestHeaders = append(requestHeaders, 0x00)
		requestHeaders = wireHPACKInt(requestHeaders, 7, 0, len(header[0]))
		requestHeaders = append(requestHeaders, header[0]...)
		requestHeaders = wireHPACKInt(requestHeaders, 7, 0, len(header[1]))
		requestHeaders = append(requestHeaders, header[1]...)
	}
	var responseHeaders []byte
	for _, header := range [][2]string{
		{":status", "200"},
		{"content-type", "text/plain; charset=utf-8"},
		{"server", "epsgen"},
		{"content-length", fmt.Sprintf("%d", len(body))},
	} {
		responseHeaders = append(responseHeaders, 0x00)
		responseHeaders = wireHPACKInt(responseHeaders, 7, 0, len(header[0]))
		responseHeaders = append(responseHeaders, header[0]...)
		responseHeaders = wireHPACKInt(responseHeaders, 7, 0, len(header[1]))
		responseHeaders = append(responseHeaders, header[1]...)
	}
	settings := wireH2Settings()
	settingsAck := wireH2Frame(nil, wireH2FrameSettings, wireH2FlagAck, 0, nil)
	request := wireH2Frame(nil, wireH2FrameHeaders, wireH2FlagEndHeaders|wireH2FlagEndStream, 1, requestHeaders)
	response := append(wireH2Frame(nil, wireH2FrameHeaders, wireH2FlagEndHeaders, 1, responseHeaders),
		wireH2Frame(nil, wireH2FrameData, wireH2FlagEndStream, 1, body)...)
	window := wireH2Frame(nil, wireH2FrameWindowUpdate, 0, 1, binary.BigEndian.AppendUint32(nil, 65535))
	pingData := wireRandomBytes(r, 8)
	goAway := wireH2Frame(nil, wireH2FrameGoAway, 0, 0, append(binary.BigEndian.AppendUint32(nil, 1), binary.BigEndian.AppendUint32(nil, 0)...))

	clientOpen := append([]byte(wireH2Preface), settings...)
	clientRequest := append(append(append([]byte(nil), settingsAck...), window...), request...)
	serverOpen := append(append([]byte(nil), settings...), settingsAck...)
	ping := wireH2Frame(nil, wireH2FramePing, 0, 0, pingData)
	return []wireTurn{
		{fromClient: true, data: clientOpen},
		{data: serverOpen},
		{fromClient: true, data: clientRequest},
		{data: response},
		{fromClient: true, data: ping},
		{data: wireH2Frame(nil, wireH2FramePing, wireH2FlagAck, 0, pingData)},
		{fromClient: true, data: goAway},
		{data: goAway},
	}, nil
}

func wireH2Settings() []byte {
	payload := binary.BigEndian.AppendUint16(nil, 0x0001)
	payload = binary.BigEndian.AppendUint32(payload, 4096)
	payload = binary.BigEndian.AppendUint16(payload, 0x0003)
	payload = binary.BigEndian.AppendUint32(payload, 100)
	payload = binary.BigEndian.AppendUint16(payload, 0x0004)
	payload = binary.BigEndian.AppendUint32(payload, 65535)
	return wireH2Frame(nil, wireH2FrameSettings, 0, 0, payload)
}

func wireH2Frame(dst []byte, typ, flags byte, stream uint32, payload []byte) []byte {
	dst = append(dst, byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload)))
	dst = append(dst, typ, flags, byte(stream>>24)&0x7f, byte(stream>>16), byte(stream>>8), byte(stream))
	return append(dst, payload...)
}

func wireHPACKInt(dst []byte, prefix uint8, first byte, value int) []byte {
	limit := 1<<prefix - 1
	if value < limit {
		return append(dst, first|byte(value))
	}
	dst = append(dst, first|byte(limit))
	value -= limit
	for value >= 128 {
		dst = append(dst, byte(value%128)|0x80)
		value /= 128
	}
	return append(dst, byte(value))
}
