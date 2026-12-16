package uplink

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	Path            = "/agent/v1/connect"
	Subprotocol     = "epsgen.agent.v1"
	ProtocolVersion = "1"

	RoleGenerator    = "generator"
	RoleScriptRunner = "script_runner"

	ChunkBytes      = 256 << 10
	InlineBytes     = 512 << 10
	MaxFrameBytes   = 1 << 20
	MaxMessageBytes = 128 << 20

	headerBytes = 8
)

const (
	TypeHello     = "hello"
	TypeWelcome   = "welcome"
	TypeTelemetry = "telemetry"
	TypeStatus    = "status"
	TypeLease     = "lease"
	TypeStart     = "start"
	TypeStop      = "stop"
	TypeResize    = "resize"
	TypeStopAll   = "stop_all"
	TypeSendOne   = "send_one"
	TypeSendBatch = "send_batch"
)

const (
	CodeUnsupported = "unsupported"
	CodeInternal    = "internal"
	CodeRefused     = "refused"
)

const (
	flagEnd      byte = 1 << 0
	flagAbort    byte = 1 << 1
	flagEnvelope byte = 1 << 2
)

var ErrClosed = errors.New("uplink is closed")

type Envelope struct {
	Type    string          `json:"t,omitempty"`
	ID      uint64          `json:"id,omitempty"`
	Re      uint64          `json:"re,omitempty"`
	Payload json.RawMessage `json:"p,omitempty"`
	Err     *Error          `json:"err,omitempty"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Stage   string `json:"stage,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Message
}

type Hello struct {
	Role       string          `json:"role"`
	Version    string          `json:"version,omitempty"`
	InstanceID string          `json:"instance_id"`
	State      json.RawMessage `json:"state,omitempty"`
}

type Welcome struct {
	Session     string `json:"session"`
	HostID      int64  `json:"host_id"`
	Version     string `json:"version,omitempty"`
	TelemetryMS int64  `json:"telemetry_ms,omitempty"`
}

type Link struct {
	Peer    *Peer
	Hello   Hello
	Session string
	Serial  string
}

type StopRequest struct {
	ID string `json:"id"`
}

func Marshal(typ string, id uint64, payload any) ([]byte, error) {
	envelope := Envelope{Type: typ, ID: id}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", typ, err)
		}
		envelope.Payload = raw
	}
	return json.Marshal(envelope)
}

func Decode(raw json.RawMessage, out any) error {
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func Identity(role string, hostID int64) string {
	name := "epsgen-" + strings.ReplaceAll(role, "_", "-")
	if hostID <= 0 {
		return name
	}
	return name + "-" + strconv.FormatInt(hostID, 10)
}

func ParseIdentity(commonName string) (string, int64, bool) {
	commonName = strings.TrimSpace(commonName)
	for _, role := range []string{RoleScriptRunner, RoleGenerator} {
		prefix := Identity(role, 0)
		if commonName == prefix {
			return role, 0, true
		}
		rest, ok := strings.CutPrefix(commonName, prefix+"-")
		if !ok {
			continue
		}
		hostID, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || hostID <= 0 {
			return "", 0, false
		}
		return role, hostID, true
	}
	return "", 0, false
}

func chunkHeader(stream uint32, flags byte) []byte {
	header := make([]byte, headerBytes)
	binary.BigEndian.PutUint32(header, stream)
	header[4] = flags
	return header
}

func parseChunk(frame []byte) (uint32, byte, []byte, error) {
	if len(frame) < headerBytes {
		return 0, 0, nil, fmt.Errorf("binary frame is shorter than its header: %d bytes", len(frame))
	}
	return binary.BigEndian.Uint32(frame), frame[4], frame[headerBytes:], nil
}
