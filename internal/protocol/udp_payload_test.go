package protocol

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"epsgen/internal/config"
)

func TestUDPPayloadLimiterKeepsTruncatedSyslogUTF8Valid(t *testing.T) {
	limiter, err := newUDPPayloadLimiter(config.UDPConfig{
		MaxPayloadBytes: 4,
		OversizePolicy:  config.UDPOversizeTruncate,
	})
	if err != nil {
		t.Fatalf("newUDPPayloadLimiter() error = %v", err)
	}

	got, err := limiter.limitSyslog([]byte("язык\n"))
	if err != nil {
		t.Fatalf("limitSyslog() error = %v", err)
	}
	if !utf8.Valid(got) {
		t.Fatalf("limited payload is not valid UTF-8: %x", got)
	}
	if string(got) != "я\n" {
		t.Fatalf("limited payload = %q, want %q", got, "я\n")
	}
}

func TestUDPPayloadLimiterAllowKeepsOversizedPayload(t *testing.T) {
	limiter, err := newUDPPayloadLimiter(config.UDPConfig{
		MaxPayloadBytes: 2,
		OversizePolicy:  config.UDPOversizeAllow,
	})
	if err != nil {
		t.Fatalf("newUDPPayloadLimiter() error = %v", err)
	}

	payload := []byte("oversized")
	got, err := limiter.limit(payload)
	if err != nil {
		t.Fatalf("limit() error = %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("limited payload = %q, want %q", got, payload)
	}
}

func TestSyslogTruncationBytesKeepsRuneBoundary(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		maxBytes int
		want     int
	}{
		{"ascii", "abcdef", 3, 3},
		{"rune boundary exact", strings.Repeat("Ж", 8), 6, 6},
		{"rune boundary shaved", strings.Repeat("Ж", 8), 7, 6},
		{"four byte rune", strings.Repeat("\U0001F600", 4), 6, 4},
		{"whole payload", "abc", 10, 3},
		{"zero", "abc", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := syslogTruncationBytes([]byte(tc.payload), tc.maxBytes)
			if got != tc.want {
				t.Fatalf("syslogTruncationBytes() = %d, want %d", got, tc.want)
			}
			if !utf8.Valid([]byte(tc.payload)[:got]) {
				t.Fatalf("prefix of %d bytes is not valid UTF-8", got)
			}
		})
	}
}

func TestSyslogTruncationBytesLeavesInvalidUTF8Alone(t *testing.T) {
	payload := bytes.Repeat([]byte{0xff}, 40)
	if got := syslogTruncationBytes(payload, 16); got != 16 {
		t.Fatalf("syslogTruncationBytes() = %d, want 16", got)
	}
}

func TestUDPPayloadLimiterRejectsPolicyWithoutLimit(t *testing.T) {
	_, err := newUDPPayloadLimiter(config.UDPConfig{OversizePolicy: config.UDPOversizeTruncate})
	if err == nil {
		t.Fatal("newUDPPayloadLimiter() error = nil, want a missing limit error")
	}
}

func TestUDPPayloadLimiterRejectsLimitAboveMax(t *testing.T) {
	_, err := newUDPPayloadLimiter(config.UDPConfig{
		MaxPayloadBytes: config.MaxUDPPayloadBytes + 1,
		OversizePolicy:  config.UDPOversizeTruncate,
	})
	if err == nil {
		t.Fatal("newUDPPayloadLimiter() error = nil, want a limit range error")
	}
}
