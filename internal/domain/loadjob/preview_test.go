package loadjob

import (
	"strings"
	"testing"

	"epsgen/internal/config"
	"epsgen/internal/executor"
)

func TestPreviewBuildsNetFlowPackets(t *testing.T) {
	cfg := executor.Config{Sources: []executor.SourceConfig{{
		Name: "netflow",
		Type: "netflow",
		Receiver: executor.ReceiverConfig{
			Host:      "collector.invalid",
			Port:      2055,
			Transport: "udp",
		},
		Sender:     executor.SenderConfig{SourcePort: 6212},
		Generation: executor.GenerationConfig{EPS: 5},
		NetFlow: config.NetFlowConfig{
			Version:          9,
			TemplateID:       256,
			TemplateInterval: 20,
			SrcSubnets:       []string{"10.20.0.0/16", "10.20.1.5"},
			DstSubnets:       []string{"10.30.0.0/24", "10.10.1.2"},
			DstPorts:         []uint16{443, 22, 80, 53, 5602},
			Protocols:        []string{"tcp", "udp", "icmp"},
		},
	}}}

	items, err := Preview(cfg, 3)
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("preview items = %d, want 3", len(items))
	}
	for index, item := range items {
		if item.WireBytes != 192 {
			t.Fatalf("item %d wire bytes = %d, want 192", index, item.WireBytes)
		}
		for _, expected := range []string{"NetFlow v9", "flow:\n", "hex:\n", "exporter_source_port: 6212"} {
			if !strings.Contains(item.Payload, expected) {
				t.Fatalf("item %d does not contain %q:\n%s", index, expected, item.Payload)
			}
		}
	}
}
