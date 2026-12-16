package protocol

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"epsgen/internal/config"
)

const (
	lumberjackVersionV1 = byte('1')
	lumberjackVersionV2 = byte('2')
	lumberjackWindow    = byte('W')
	lumberjackJSON      = byte('J')
	lumberjackAck       = byte('A')
)

const beatsWindowSize = 512

const beatsDefaultTimeout = 5 * time.Second

const (
	defaultBeatsBeat    = "winlogbeat"
	defaultBeatsVersion = "8.19.22"
)

type BeatsSender struct {
	mu          sync.Mutex
	conn        net.Conn
	reader      *bufio.Reader
	meta        beatsMetadata
	encodeBuf   []byte
	single      [1][]byte
	sendTimeout time.Duration
}

func NewBeatsSender(target config.TargetConfig) (*BeatsSender, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: localAddr("tcp", target.SourcePort)}
	beatsTLS := target.TLS
	if strings.TrimSpace(beatsTLS.CACertPEM) == "" {
		beatsTLS.InsecureSkipVerify = true
	}
	tlsConfig, err := BuildTLSConfig(beatsTLS, target.Target)
	if err != nil {
		return nil, err
	}
	conn, err := tls.DialWithDialer(dialer, "tcp", target.Target, tlsConfig)
	if err != nil {
		return nil, err
	}
	sendTimeout := target.SendTimeout
	if sendTimeout <= 0 {
		sendTimeout = beatsDefaultTimeout
	}
	return &BeatsSender{
		conn:        conn,
		reader:      bufio.NewReader(conn),
		meta:        newBeatsMetadata(target.Beats),
		sendTimeout: sendTimeout,
	}, nil
}

func (s *BeatsSender) Send(ctx context.Context, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.single[0] = payload
	err := s.writeWindow(ctx, s.single[:])
	s.single[0] = nil
	return err
}

func (s *BeatsSender) SendBatch(ctx context.Context, payloads [][]byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sent := 0
	for len(payloads) > 0 {
		size := min(len(payloads), beatsWindowSize)
		if err := s.writeWindow(ctx, payloads[:size]); err != nil {
			return sent, err
		}
		sent += size
		payloads = payloads[size:]
	}
	return sent, nil
}

func (s *BeatsSender) SendWindow(ctx context.Context, payloads [][]byte) (int, error) {
	if len(payloads) == 0 {
		return 0, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.writeWindow(ctx, payloads); err != nil {
		return 0, err
	}
	return len(payloads), nil
}

func (s *BeatsSender) writeWindow(ctx context.Context, payloads [][]byte) error {
	if len(payloads) == 0 {
		return nil
	}
	if err := s.applyDeadline(ctx); err != nil {
		return err
	}
	if err := writeWindowFrame(s.conn, uint32(len(payloads))); err != nil {
		return err
	}
	for index, payload := range payloads {
		encoded := appendBeatsPayload(s.encodeBuf[:0], payload, s.meta)
		if err := writeJSONFrame(s.conn, uint32(index+1), encoded); err != nil {
			return err
		}
		s.encodeBuf = encoded[:0]
	}
	return s.readAckUntil(uint32(len(payloads)))
}

func (s *BeatsSender) Close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func (s *BeatsSender) NeedsPerSendTimeout() bool {
	return false
}

func (s *BeatsSender) AllowsPayloadReuse() bool {
	return true
}

func (s *BeatsSender) applyDeadline(ctx context.Context) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(s.sendTimeout)
	}
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return s.conn.SetReadDeadline(deadline)
}

func (s *BeatsSender) readAckUntil(target uint32) error {
	for {
		ack, err := s.readAck()
		if err != nil {
			return err
		}
		if ack >= target {
			return nil
		}
	}
}

func (s *BeatsSender) readAck() (uint32, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(s.reader, header); err != nil {
		return 0, err
	}
	if (header[0] != lumberjackVersionV1 && header[0] != lumberjackVersionV2) || header[1] != lumberjackAck {
		return 0, fmt.Errorf("unexpected lumberjack ack header %q", string(header))
	}
	var ack uint32
	if err := binary.Read(s.reader, binary.BigEndian, &ack); err != nil {
		return 0, err
	}
	return ack, nil
}

func writeWindowFrame(w io.Writer, window uint32) error {
	frame := []byte{lumberjackVersionV2, lumberjackWindow, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(frame[2:], window)
	_, err := w.Write(frame)
	return err
}

func writeJSONFrame(w io.Writer, sequence uint32, payload []byte) error {
	frame := []byte{lumberjackVersionV2, lumberjackJSON, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(frame[2:6], sequence)
	binary.BigEndian.PutUint32(frame[6:10], uint32(len(payload)))
	if _, err := w.Write(frame); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func ensureBeatsPayload(payload []byte, meta beatsMetadata) []byte {
	return appendBeatsPayload(nil, payload, meta)
}

var (
	beatsAgentKey    = []byte(`"agent"`)
	beatsMetadataKey = []byte(`"@metadata"`)
)

type beatsJSONFields struct {
	count         int
	closeBrace    int
	agentStart    int
	agentEnd      int
	metadataStart int
	metadataEnd   int
}

func appendBeatsPayload(dst []byte, payload []byte, meta beatsMetadata) []byte {
	if meta.plain {
		return appendBeatsPlainPayload(dst, payload, meta)
	}
	if fields, ok := scanBeatsJSONFields(payload); ok {
		metadata := meta.forAgent(payload[fields.agentStart:fields.agentEnd])
		if fields.metadataStart >= 0 {
			dst = append(dst, payload[:fields.metadataStart]...)
			dst = append(dst, metadata...)
			return append(dst, payload[fields.metadataEnd:]...)
		}
		dst = append(dst, payload[:fields.closeBrace]...)
		if fields.count > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `"@metadata":`...)
		dst = append(dst, metadata...)
		return append(dst, payload[fields.closeBrace:]...)
	}

	wrapped, err := json.Marshal(struct {
		Message  string          `json:"message"`
		Type     string          `json:"type"`
		Metadata json.RawMessage `json:"@metadata"`
	}{
		Message:  string(payload),
		Type:     "epsgen",
		Metadata: meta.withoutAgent,
	})
	if err != nil {
		return []byte(`{"message":"epsgen","type":"epsgen","@metadata":{"beat":"winlogbeat","type":"_doc","version":"8.19.22"}}`)
	}
	return append(dst, wrapped...)
}

func appendBeatsPlainPayload(dst []byte, payload []byte, meta beatsMetadata) []byte {
	dst = append(dst, `{"message":"`...)
	if json.Valid(payload) {
		dst = appendCompactJSON(dst, payload, true)
	} else {
		dst = appendJSONStringContent(dst, payload)
	}
	dst = append(dst, `","type":"epsgen","@metadata":`...)
	dst = append(dst, meta.withoutAgent...)
	return append(dst, '}')
}

func appendJSONStringContent(dst []byte, value []byte) []byte {
	const hex = "0123456789abcdef"
	start := 0
	for index, char := range value {
		if char >= 0x20 && char != '"' && char != '\\' {
			continue
		}
		dst = append(dst, value[start:index]...)
		switch char {
		case '\\', '"':
			dst = append(dst, '\\', char)
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', hex[char>>4], hex[char&0x0f])
		}
		start = index + 1
	}
	return append(dst, value[start:]...)
}

func scanBeatsJSONFields(payload []byte) (beatsJSONFields, bool) {
	fields := beatsJSONFields{agentStart: 0, agentEnd: 0, metadataStart: -1, metadataEnd: -1}
	if !json.Valid(payload) {
		return fields, false
	}
	start := skipJSONSpace(payload, 0)
	end := len(payload)
	for end > start && isJSONSpace(payload[end-1]) {
		end--
	}
	if end-start < 2 || payload[start] != '{' || payload[end-1] != '}' {
		return fields, false
	}
	fields.closeBrace = end - 1
	pos := skipJSONSpace(payload, start+1)
	if pos == fields.closeBrace {
		return fields, true
	}
	for pos < fields.closeBrace {
		keyStart := pos
		keyEnd := scanJSONString(payload, keyStart)
		if keyEnd <= keyStart {
			return fields, false
		}
		pos = skipJSONSpace(payload, keyEnd)
		if pos >= fields.closeBrace || payload[pos] != ':' {
			return fields, false
		}
		valueStart := skipJSONSpace(payload, pos+1)
		valueEnd := scanJSONValue(payload, valueStart, fields.closeBrace)
		if valueEnd <= valueStart {
			return fields, false
		}
		key := payload[keyStart:keyEnd]
		switch {
		case jsonKeyEqual(key, beatsAgentKey):
			fields.agentStart, fields.agentEnd = valueStart, valueEnd
		case jsonKeyEqual(key, beatsMetadataKey):
			fields.metadataStart, fields.metadataEnd = valueStart, valueEnd
		}
		fields.count++
		pos = skipJSONSpace(payload, valueEnd)
		if pos == fields.closeBrace {
			return fields, true
		}
		if payload[pos] != ',' {
			return fields, false
		}
		pos = skipJSONSpace(payload, pos+1)
	}
	return fields, false
}

func scanJSONString(payload []byte, start int) int {
	if start >= len(payload) || payload[start] != '"' {
		return -1
	}
	escaped := false
	for pos := start + 1; pos < len(payload); pos++ {
		if escaped {
			escaped = false
			continue
		}
		switch payload[pos] {
		case '\\':
			escaped = true
		case '"':
			return pos + 1
		}
	}
	return -1
}

func scanJSONValue(payload []byte, start int, objectEnd int) int {
	if start >= objectEnd {
		return -1
	}
	if payload[start] == '"' {
		return scanJSONString(payload, start)
	}
	if payload[start] != '{' && payload[start] != '[' {
		pos := start
		for pos < objectEnd && payload[pos] != ',' && payload[pos] != '}' {
			pos++
		}
		for pos > start && isJSONSpace(payload[pos-1]) {
			pos--
		}
		return pos
	}
	depth := 0
	inString := false
	escaped := false
	for pos := start; pos < objectEnd; pos++ {
		current := payload[pos]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch current {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch current {
		case '"':
			inString = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return pos + 1
			}
		}
	}
	return -1
}

func jsonKeyEqual(raw []byte, expected []byte) bool {
	if bytes.Equal(raw, expected) {
		return true
	}
	if !bytes.ContainsRune(raw, '\\') {
		return false
	}
	var decoded string
	return json.Unmarshal(raw, &decoded) == nil && decoded == string(expected[1:len(expected)-1])
}

func skipJSONSpace(payload []byte, pos int) int {
	for pos < len(payload) && isJSONSpace(payload[pos]) {
		pos++
	}
	return pos
}

func isJSONSpace(value byte) bool {
	return value == ' ' || value == '\n' || value == '\r' || value == '\t'
}

type beatsMetadata struct {
	cfg          config.BeatsConfig
	withoutAgent json.RawMessage
	ignoresAgent bool
	plain        bool
}

func newBeatsMetadata(cfg config.BeatsConfig) beatsMetadata {
	meta := beatsMetadata{
		cfg:          cfg,
		ignoresAgent: cfg.Beat != "" && cfg.Version != "",
		plain:        strings.EqualFold(strings.TrimSpace(cfg.Codec), config.BeatsCodecPlain),
	}
	meta.withoutAgent = meta.build(nil)
	return meta
}

func (m beatsMetadata) forAgent(agent json.RawMessage) json.RawMessage {
	if m.ignoresAgent || len(agent) == 0 {
		return m.withoutAgent
	}
	return m.build(agent)
}

func (m beatsMetadata) build(agent json.RawMessage) json.RawMessage {
	beat, version := defaultBeatsBeat, defaultBeatsVersion
	if len(agent) > 0 {
		var parsed struct {
			Type    string `json:"type"`
			Version string `json:"version"`
		}
		if json.Unmarshal(agent, &parsed) == nil {
			if parsed.Type != "" {
				beat = parsed.Type
			}
			if parsed.Version != "" {
				version = parsed.Version
			}
		}
	}
	if m.cfg.Beat != "" {
		beat = m.cfg.Beat
	}
	if m.cfg.Version != "" {
		version = m.cfg.Version
	}
	out, _ := json.Marshal(struct {
		Beat      string `json:"beat"`
		Type      string `json:"type"`
		Version   string `json:"version"`
		Namespace string `json:"namespace,omitempty"`
	}{
		Beat:      beat,
		Type:      "_doc",
		Version:   version,
		Namespace: m.cfg.Namespace,
	})
	return out
}
