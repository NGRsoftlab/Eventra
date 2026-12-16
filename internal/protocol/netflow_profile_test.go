package protocol

import (
	"math/rand"
	"testing"

	"epsgen/internal/config"
)

func TestFlowProfileKeepsRecordsInsideConfiguredSubnets(t *testing.T) {
	profile, err := compileFlowProfile(config.NetFlowConfig{
		SrcSubnets: []string{"10.20.0.0/24"},
		DstSubnets: []string{"192.0.2.10", "198.51.100.0/30"},
		DstPorts:   []uint16{53, 443},
		Protocols:  []string{"udp", "tcp"},
	})
	if err != nil {
		t.Fatalf("compileFlowProfile: %v", err)
	}
	srcNet := mustIP(t, "10.20.0.0")
	single := mustIP(t, "192.0.2.10")
	pair := mustIP(t, "198.51.100.0")
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 2000; i++ {
		rec := resolveFlowRecord(r, 100000, flowHint{}, profile)
		if rec.sourceIP <= srcNet || rec.sourceIP >= srcNet+255 {
			t.Fatalf("source %d outside 10.20.0.1-254", rec.sourceIP)
		}
		if rec.srcMask != 24 {
			t.Fatalf("srcMask = %d, want 24", rec.srcMask)
		}
		switch {
		case rec.destinationIP == single:
			if rec.dstMask != 32 {
				t.Fatalf("dstMask = %d, want 32", rec.dstMask)
			}
		case rec.destinationIP == pair+1 || rec.destinationIP == pair+2:
			if rec.dstMask != 30 {
				t.Fatalf("dstMask = %d, want 30", rec.dstMask)
			}
		default:
			t.Fatalf("destination %d outside configured subnets", rec.destinationIP)
		}
		if rec.destinationPort != 53 && rec.destinationPort != 443 {
			t.Fatalf("destination port = %d", rec.destinationPort)
		}
		if rec.protocol != 6 && rec.protocol != 17 {
			t.Fatalf("protocol = %d", rec.protocol)
		}
	}
}

func TestFlowProfileHintWins(t *testing.T) {
	profile, err := compileFlowProfile(config.NetFlowConfig{SrcSubnets: []string{"10.20.0.0/24"}, DstPorts: []uint16{53}})
	if err != nil {
		t.Fatalf("compileFlowProfile: %v", err)
	}
	hint := parseFlowHint([]byte("src=172.16.0.5 dport=8080"))
	rec := resolveFlowRecord(rand.New(rand.NewSource(1)), 100000, hint, profile)
	if rec.sourceIP != mustIP(t, "172.16.0.5") || rec.destinationPort != 8080 {
		t.Fatalf("hint ignored: src=%d dport=%d", rec.sourceIP, rec.destinationPort)
	}
}

func TestFlowProfileICMPHasNoPorts(t *testing.T) {
	profile, err := compileFlowProfile(config.NetFlowConfig{Protocols: []string{"icmp"}})
	if err != nil {
		t.Fatalf("compileFlowProfile: %v", err)
	}
	rec := resolveFlowRecord(rand.New(rand.NewSource(1)), 100000, flowHint{}, profile)
	if rec.protocol != 1 || rec.sourcePort != 0 || rec.tcpFlags != 0 {
		t.Fatalf("icmp record = %+v", rec)
	}
}

func TestValidateNetFlowConfigRejectsBadInput(t *testing.T) {
	cases := []config.NetFlowConfig{
		{SrcSubnets: []string{"10.0.0.0/33"}},
		{DstSubnets: []string{"not-an-ip"}},
		{SrcSubnets: []string{"2001:db8::/32"}},
		{DstPorts: []uint16{0}},
		{Protocols: []string{"quic"}},
	}
	for _, cfg := range cases {
		if err := ValidateNetFlowConfig(cfg); err == nil {
			t.Errorf("ValidateNetFlowConfig(%+v) = nil, want error", cfg)
		}
	}
	if err := ValidateNetFlowConfig(config.NetFlowConfig{SrcSubnets: []string{"0.0.0.0/0"}, Protocols: []string{"47"}}); err != nil {
		t.Errorf("valid config rejected: %v", err)
	}
}
