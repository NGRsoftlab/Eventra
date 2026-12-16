package protocol

import (
	"strings"
	"testing"

	"epsgen/internal/config"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestKafkaSASLMechanismMaps(t *testing.T) {
	cases := []struct {
		mode  string
		empty bool
	}{
		{"none", true},
		{"", true},
		{"plain", false},
		{"scram-sha-256", false},
		{"scram-sha-512", false},
	}
	for _, tc := range cases {
		mech, err := kafkaSASLMechanism(config.KafkaAuthConfig{Mode: tc.mode, Username: "u", Password: "p"})
		if err != nil {
			t.Fatalf("mode=%q: unexpected error: %v", tc.mode, err)
		}
		if tc.empty && mech != nil {
			t.Fatalf("mode=%q: expected nil mechanism, got %v", tc.mode, mech)
		}
		if !tc.empty && mech == nil {
			t.Fatalf("mode=%q: expected mechanism, got nil", tc.mode)
		}
	}
}

func TestKafkaSASLMechanismRejectsUnknown(t *testing.T) {
	_, err := kafkaSASLMechanism(config.KafkaAuthConfig{Mode: "kerberos", Username: "u"})
	if err == nil || !strings.Contains(err.Error(), "kerberos") {
		t.Fatalf("expected error about unknown mode, got %v", err)
	}
}

func TestKafkaAcksMapping(t *testing.T) {
	cases := map[string]kgo.Acks{
		"":       kgo.AllISRAcks(),
		"all":    kgo.AllISRAcks(),
		"leader": kgo.LeaderAck(),
		"none":   kgo.NoAck(),
		"BOGUS":  kgo.AllISRAcks(),
	}
	for in, want := range cases {
		if got := kafkaAcks(in); got != want {
			t.Fatalf("kafkaAcks(%q) = %v, want %v", in, got, want)
		}
	}
}
