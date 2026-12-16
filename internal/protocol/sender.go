package protocol

import (
	"context"
	"fmt"
	"strings"

	"epsgen/internal/config"
)

type Sender interface {
	Send(ctx context.Context, payload []byte) error
	Close() error
}

type TimeoutAwareSender interface {
	Sender
	NeedsPerSendTimeout() bool
}

type SourceIPSender interface {
	Sender
	SendFrom(ctx context.Context, payload []byte, sourceIP string, sourcePort int) error
}

type PayloadReuseAwareSender interface {
	Sender
	AllowsPayloadReuse() bool
}

type BatchSender interface {
	Sender
	SendBatch(ctx context.Context, payloads [][]byte) (int, error)
}

type WindowSender interface {
	Sender
	SendWindow(ctx context.Context, payloads [][]byte) (int, error)
}

func AllowsPayloadReuse(sender Sender) bool {
	aware, ok := sender.(PayloadReuseAwareSender)
	if !ok {
		return false
	}
	return aware.AllowsPayloadReuse()
}

func AsBatchSender(sender Sender) (BatchSender, bool) {
	b, ok := sender.(BatchSender)
	return b, ok
}

func NewSender(target config.TargetConfig) (Sender, error) {
	switch strings.ToLower(target.Protocol) {
	case "syslog":
		return NewSyslogSender(target)
	case "raw":
		return NewRawSender(target)
	case "beats":
		return NewBeatsSender(target)
	case "netflow":
		return NewNetFlowSender(target)
	case "jdbc":
		return NewJDBCSender(target)
	case "http":
		return NewHTTPSender(target)
	case "kafka":
		return NewKafkaSender(target)
	case "snmptrap":
		return NewSNMPTrapSender(target)
	case "wire":
		return NewWireSender(target)
	default:
		return nil, fmt.Errorf("unsupported protocol %q", target.Protocol)
	}
}
