package protocol

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"epsgen/internal/config"
)

type RawSender struct {
	transport  string
	encoding   string
	jsonLines  bool
	lineBuf    []byte
	stream     *tcpStream
	conn       net.Conn
	raw        *rawUDPSender
	target     config.TargetConfig
	udpLimiter udpPayloadLimiter
}

func NewRawSender(target config.TargetConfig) (*RawSender, error) {
	network := config.NormalizeTransport(target.Transport)
	if network == "" {
		network = config.TransportUDP
	}
	if !config.IsStreamTransport(network) && network != config.TransportUDP {
		return nil, fmt.Errorf("raw sender supports tcp, tls or udp transport, got %q", target.Transport)
	}
	encoding, err := normalizeRawEncoding(target.Raw.Encoding)
	if err != nil {
		return nil, err
	}
	jsonLines, err := rawJSONLines(target.Raw.Codec, encoding)
	if err != nil {
		return nil, err
	}
	sender := &RawSender{transport: network, encoding: encoding, jsonLines: jsonLines, target: target}
	if config.IsStreamTransport(network) {
		stream, err := newTCPStream("raw", target)
		if err != nil {
			return nil, err
		}
		sender.stream = stream
		return sender, nil
	}
	limiter, err := newUDPPayloadLimiter(target.UDP)
	if err != nil {
		return nil, err
	}
	conn, err := dialWithTarget("udp", target)
	if err != nil {
		return nil, err
	}
	sender.conn = conn
	sender.udpLimiter = limiter
	return sender, nil
}

func (s *RawSender) Send(ctx context.Context, payload []byte) error {
	decoded, err := s.encode(payload)
	if err != nil {
		return err
	}
	if s.stream != nil {
		return s.stream.write(ctx, decoded)
	}
	decoded, err = s.udpLimiter.limit(decoded)
	if err != nil {
		return err
	}
	_, err = s.conn.Write(decoded)
	return err
}

func (s *RawSender) SendFrom(ctx context.Context, payload []byte, sourceIP string, sourcePort int) error {
	if s.transport != config.TransportUDP || sourceIP == "" {
		return s.Send(ctx, payload)
	}
	decoded, err := s.encode(payload)
	if err != nil {
		return err
	}
	raw, err := s.rawSender()
	if err != nil {
		return err
	}
	decoded, err = s.udpLimiter.limit(decoded)
	if err != nil {
		return err
	}
	return raw.Send(ctx, decoded, sourceIP, sourcePort)
}

func (s *RawSender) NeedsPerSendTimeout() bool {
	return false
}

func (s *RawSender) AllowsPayloadReuse() bool {
	return true
}

func (s *RawSender) Close() error {
	if s.raw != nil {
		_ = s.raw.Close()
	}
	if s.stream != nil {
		return s.stream.close()
	}
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func (s *RawSender) rawSender() (*rawUDPSender, error) {
	if s.raw != nil {
		return s.raw, nil
	}
	raw, err := newRawUDPSender(s.target.Target)
	if err != nil {
		return nil, err
	}
	s.raw = raw
	return raw, nil
}

func (s *RawSender) encode(payload []byte) ([]byte, error) {
	if s.jsonLines {
		s.lineBuf = appendJSONLine(s.lineBuf[:0], payload)
		return s.lineBuf, nil
	}
	return decodeRawPayload(s.encoding, payload)
}

func rawJSONLines(codec string, encoding string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "":
		return false, nil
	case config.RawCodecJSONLines:
		if encoding != "text" {
			return false, fmt.Errorf("raw codec json_lines requires text encoding, got %q", encoding)
		}
		return true, nil
	default:
		return false, fmt.Errorf("unsupported raw codec %q", codec)
	}
}

func appendJSONLine(dst []byte, payload []byte) []byte {
	if json.Valid(payload) {
		dst = appendCompactJSON(dst, payload, false)
	} else {
		dst = append(dst, payload...)
	}
	if len(dst) == 0 || dst[len(dst)-1] != '\n' {
		dst = append(dst, '\n')
	}
	return dst
}

func normalizeRawEncoding(encoding string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "text":
		return "text", nil
	case "hex":
		return "hex", nil
	case "base64":
		return "base64", nil
	default:
		return "", fmt.Errorf("unsupported raw encoding %q", encoding)
	}
}

func decodeRawPayload(encoding string, payload []byte) ([]byte, error) {
	switch encoding {
	case "", "text":
		return payload, nil
	case "hex":
		trimmed := stripASCIIWhitespace(payload)
		decoded := make([]byte, hex.DecodedLen(len(trimmed)))
		n, err := hex.Decode(decoded, trimmed)
		if err != nil {
			return nil, fmt.Errorf("raw hex payload: %w", err)
		}
		return decoded[:n], nil
	case "base64":
		trimmed := stripASCIIWhitespace(payload)
		decoded := make([]byte, base64.StdEncoding.DecodedLen(len(trimmed)))
		n, err := base64.StdEncoding.Decode(decoded, trimmed)
		if err != nil {
			return nil, fmt.Errorf("raw base64 payload: %w", err)
		}
		return decoded[:n], nil
	default:
		return nil, fmt.Errorf("unsupported raw encoding %q", encoding)
	}
}

func stripASCIIWhitespace(b []byte) []byte {
	hasSpace := false
	for _, c := range b {
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			hasSpace = true
			break
		}
	}
	if !hasSpace {
		return b
	}
	out := make([]byte, 0, len(b))
	for _, c := range b {
		switch c {
		case ' ', '\n', '\r', '\t':
			continue
		}
		out = append(out, c)
	}
	return out
}
