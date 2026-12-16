package uplink

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/coder/websocket"
)

const HandshakeTimeout = 10 * time.Second

func WriteEnvelope(ctx context.Context, conn *websocket.Conn, envelope Envelope) error {
	raw, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, raw)
}

func ReadEnvelope(ctx context.Context, conn *websocket.Conn, typ string) (Envelope, error) {
	ctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	defer cancel()
	kind, data, err := conn.Read(ctx)
	if err != nil {
		return Envelope{}, err
	}
	if kind != websocket.MessageText {
		return Envelope{}, fmt.Errorf("expected %s, got a binary frame", typ)
	}
	var envelope Envelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return Envelope{}, fmt.Errorf("decode %s: %w", typ, err)
	}
	if envelope.Err != nil {
		return Envelope{}, envelope.Err
	}
	if envelope.Type != typ {
		return Envelope{}, fmt.Errorf("expected %s, got %q", typ, envelope.Type)
	}
	return envelope, nil
}

func Refuse(ctx context.Context, conn *websocket.Conn, reason string) {
	_ = WriteEnvelope(ctx, conn, Envelope{Type: TypeWelcome, Err: &Error{Code: CodeRefused, Message: reason}})
	_ = conn.Close(websocket.StatusPolicyViolation, truncate(reason, 120))
}
