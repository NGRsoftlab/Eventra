package protocol

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"epsgen/internal/config"
)

type OversizeError struct {
	Size     int
	MaxBytes int
	Policy   string
	Dropped  int
}

func (e *OversizeError) Error() string {
	if e.Dropped > 1 {
		return fmt.Sprintf(
			"udp payload is up to %d bytes, exceeds max_payload_bytes %d (oversize_policy=%s), dropped %d events",
			e.Size,
			e.MaxBytes,
			e.Policy,
			e.Dropped,
		)
	}
	return fmt.Sprintf(
		"udp payload is %d bytes, exceeds max_payload_bytes %d (oversize_policy=%s)",
		e.Size,
		e.MaxBytes,
		e.Policy,
	)
}

func IsOversize(err error) bool {
	var oversize *OversizeError
	return errors.As(err, &oversize)
}

type udpPayloadLimiter struct {
	maxBytes int
	policy   string
}

func newUDPPayloadLimiter(cfg config.UDPConfig) (udpPayloadLimiter, error) {
	if err := config.NormalizeUDPConfig(&cfg); err != nil {
		return udpPayloadLimiter{}, err
	}
	if cfg.MaxPayloadBytes == 0 {
		return udpPayloadLimiter{}, nil
	}
	return udpPayloadLimiter{maxBytes: cfg.MaxPayloadBytes, policy: cfg.OversizePolicy}, nil
}

func (l udpPayloadLimiter) fits(size int) bool {
	return l.maxBytes <= 0 || size <= l.maxBytes || l.policy == config.UDPOversizeAllow
}

func (l udpPayloadLimiter) limit(payload []byte) ([]byte, error) {
	if l.fits(len(payload)) {
		return payload, nil
	}
	if l.policy == config.UDPOversizeError {
		return nil, l.sizeError(len(payload))
	}
	return payload[:l.maxBytes], nil
}

func (l udpPayloadLimiter) limitSyslog(payload []byte) ([]byte, error) {
	if l.fits(len(payload)) {
		return payload, nil
	}
	if l.policy == config.UDPOversizeError {
		return nil, l.sizeError(len(payload))
	}

	messageBytes := syslogTruncationBytes(payload, l.maxBytes-1)
	truncated := make([]byte, messageBytes+1)
	copy(truncated, payload[:messageBytes])
	truncated[messageBytes] = '\n'
	return truncated, nil
}

func syslogTruncationBytes(payload []byte, maxBytes int) int {
	messageBytes := min(len(payload), maxBytes)
	if messageBytes <= 0 || messageBytes == len(payload) {
		return max(messageBytes, 0)
	}
	if utf8.RuneStart(payload[messageBytes]) {
		return messageBytes
	}
	for back := 1; back <= utf8.UTFMax-1 && messageBytes-back >= 0; back++ {
		if !utf8.RuneStart(payload[messageBytes-back]) {
			continue
		}
		if _, size := utf8.DecodeRune(payload[messageBytes-back:]); messageBytes-back+size > messageBytes {
			return messageBytes - back
		}
		return messageBytes
	}
	return messageBytes
}

func (l udpPayloadLimiter) sizeError(size int) error {
	return &OversizeError{Size: size, MaxBytes: l.maxBytes, Policy: l.policy, Dropped: 1}
}
