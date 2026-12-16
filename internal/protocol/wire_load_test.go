package protocol

import (
	"context"
	"testing"
	"time"

	"epsgen/internal/config"
)

func TestBuildWireLoadPlanIMIX(t *testing.T) {
	plan, err := BuildWireLoadPlan(config.WireLoadConfig{Interface: "eth0", Flows: 20})
	if err != nil {
		t.Fatalf("BuildWireLoadPlan() error = %v", err)
	}
	if plan.Profile != config.WireLoadProfileIMIX {
		t.Fatalf("profile = %q", plan.Profile)
	}
	if len(plan.Frames) != 20 {
		t.Fatalf("frames = %d, want 20", len(plan.Frames))
	}
	for index, frame := range plan.Frames {
		want := wireLoadIMIXSizes[index%len(wireLoadIMIXSizes)]
		if len(frame) != want {
			t.Fatalf("frame %d is %d bytes, want %d", index, len(frame), want)
		}
		parsed := parseWireFrame(t, frame)
		if parsed.proto != wireIPProtoUDP {
			t.Fatalf("frame %d proto = %d, want udp", index, parsed.proto)
		}
		if parsed.dstPort != 53 {
			t.Fatalf("frame %d dst port = %d, want 53", index, parsed.dstPort)
		}
		if parsed.dstIP != wireLoadDefaultDstIP {
			t.Fatalf("frame %d dst ip = %v", index, parsed.dstIP)
		}
	}
	if got := plan.MeanFrameBytes(); got != 408 {
		t.Fatalf("mean frame = %v, want 408", got)
	}
}

func TestBuildWireLoadPlanProfiles(t *testing.T) {
	tests := []struct {
		profile string
		size    int
		proto   uint8
		flags   uint8
	}{
		{config.WireLoadProfileFixed, 64, wireIPProtoUDP, 0},
		{config.WireLoadProfileFixed, 1514, wireIPProtoUDP, 0},
		{config.WireLoadProfileSYN, 128, wireIPProtoTCP, wireTCPFlagSYN},
		{config.WireLoadProfileICMP, 100, wireIPProtoICMP, 0},
	}
	for _, test := range tests {
		plan, err := BuildWireLoadPlan(config.WireLoadConfig{Interface: "eth0", Profile: test.profile, FrameSize: test.size, Flows: 4})
		if err != nil {
			t.Fatalf("%s/%d: BuildWireLoadPlan() error = %v", test.profile, test.size, err)
		}
		for index, frame := range plan.Frames {
			if len(frame) != test.size {
				t.Fatalf("%s/%d: frame %d is %d bytes", test.profile, test.size, index, len(frame))
			}
			parsed := parseWireFrame(t, frame)
			if parsed.proto != test.proto {
				t.Fatalf("%s/%d: proto = %d, want %d", test.profile, test.size, parsed.proto, test.proto)
			}
			if test.flags != 0 && parsed.flags&test.flags == 0 {
				t.Fatalf("%s/%d: flags = %#x, want %#x", test.profile, test.size, parsed.flags, test.flags)
			}
		}
	}
}

func TestBuildWireLoadPlanVLAN(t *testing.T) {
	plan, err := BuildWireLoadPlan(config.WireLoadConfig{
		Interface: "eth0",
		Profile:   config.WireLoadProfileFixed,
		FrameSize: 1518,
		Flows:     2,
		VLAN:      100,
		DstMAC:    "02:00:00:00:00:aa",
	})
	if err != nil {
		t.Fatalf("BuildWireLoadPlan() error = %v", err)
	}
	for _, frame := range plan.Frames {
		if len(frame) != 1518 {
			t.Fatalf("frame is %d bytes, want 1518", len(frame))
		}
		parsed := parseWireFrame(t, frame)
		if parsed.vlan != 100 {
			t.Fatalf("vlan = %d, want 100", parsed.vlan)
		}
		if parsed.dstMAC != [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0xaa} {
			t.Fatalf("dst mac = %v", parsed.dstMAC)
		}
	}
}

func TestBuildWireLoadPlanRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.WireLoadConfig
	}{
		{"empty interface", config.WireLoadConfig{}},
		{"bad profile", config.WireLoadConfig{Interface: "eth0", Profile: "http"}},
		{"small frame", config.WireLoadConfig{Interface: "eth0", Profile: config.WireLoadProfileSYN, FrameSize: 40}},
		{"huge frame", config.WireLoadConfig{Interface: "eth0", FrameSize: 1600}},
		{"zero flows", config.WireLoadConfig{Interface: "eth0", Flows: -1}},
		{"bad src ip", config.WireLoadConfig{Interface: "eth0", SrcIP: "10.0.0.0/8"}},
		{"bad dst mac", config.WireLoadConfig{Interface: "eth0", DstMAC: "zz"}},
		{"same ip", config.WireLoadConfig{Interface: "eth0", SrcIP: "10.0.0.1", DstIP: "10.0.0.1"}},
		{"bad vlan", config.WireLoadConfig{Interface: "eth0", VLAN: 4095}},
	}
	for _, test := range tests {
		if _, err := BuildWireLoadPlan(test.cfg); err == nil {
			t.Fatalf("%s: BuildWireLoadPlan() error = nil", test.name)
		}
		if err := ValidateWireLoad(test.cfg); err == nil {
			t.Fatalf("%s: ValidateWireLoad() error = nil", test.name)
		}
	}
	if err := ValidateWireLoad(config.WireLoadConfig{Interface: "eth0", Profile: config.WireLoadProfileICMP, FrameSize: 64}); err != nil {
		t.Fatalf("ValidateWireLoad() error = %v", err)
	}
}

func TestWireLoadGbps(t *testing.T) {
	plan, err := BuildWireLoadPlan(config.WireLoadConfig{Interface: "eth0", Flows: 20})
	if err != nil {
		t.Fatalf("BuildWireLoadPlan() error = %v", err)
	}
	if got := WireLoadGbps(plan, 1_000_000); got < 3.42 || got > 3.43 {
		t.Fatalf("WireLoadGbps(1M pps) = %v, want 3.424", got)
	}
	if got := WireLoadGbps(nil, 1000); got != 0 {
		t.Fatalf("WireLoadGbps(nil) = %v", got)
	}
}

type wireLoadTestSink struct {
	frames   [][]byte
	bytes    int
	failAt   int
	sent     int
	progress []uint64
}

func (s *wireLoadTestSink) Name() string { return "test" }

func (s *wireLoadTestSink) Send(frame []byte) error {
	s.sent++
	if s.failAt > 0 && s.sent == s.failAt {
		return context.Canceled
	}
	s.frames = append(s.frames, frame)
	s.bytes += len(frame)
	return nil
}

func (s *wireLoadTestSink) Close() error { return nil }

func (s *wireLoadTestSink) Flush() error { return nil }

func TestRunWireLoadPacesAndCounts(t *testing.T) {
	plan, err := BuildWireLoadPlan(config.WireLoadConfig{Interface: "eth0", Profile: config.WireLoadProfileFixed, FrameSize: 100, Flows: 3})
	if err != nil {
		t.Fatalf("BuildWireLoadPlan() error = %v", err)
	}
	sink := &wireLoadTestSink{}
	var progress uint64
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	result, err := RunWireLoad(ctx, plan, WireLoadOptions{
		PPS:        func() float64 { return 10000 },
		OpenSink:   func(*WireLoadPlan) (WireLoadSink, error) { return sink, nil },
		OnProgress: func(frames, bytes uint64) { progress = frames },
	})
	if err != nil {
		t.Fatalf("RunWireLoad() error = %v", err)
	}
	if result.Frames != uint64(len(sink.frames)) {
		t.Fatalf("result frames = %d, sink = %d", result.Frames, len(sink.frames))
	}
	if result.Engine != "test" {
		t.Fatalf("engine = %q", result.Engine)
	}
	if result.Frames < 500 || result.Frames > 2000 {
		t.Fatalf("frames = %d, want about 1200 at 10k pps for 120ms", result.Frames)
	}
	if result.Bytes != uint64(sink.bytes) {
		t.Fatalf("bytes = %d, sink = %d", result.Bytes, sink.bytes)
	}
	if progress != result.Frames {
		t.Fatalf("progress = %d, result = %d", progress, result.Frames)
	}
	for index, frame := range sink.frames {
		if len(frame) != 100 {
			t.Fatalf("frame %d is %d bytes", index, len(frame))
		}
	}
}

func TestRunWireLoadStopsAtMaxFrames(t *testing.T) {
	plan, err := BuildWireLoadPlan(config.WireLoadConfig{Interface: "eth0", Flows: 2})
	if err != nil {
		t.Fatalf("BuildWireLoadPlan() error = %v", err)
	}
	sink := &wireLoadTestSink{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := RunWireLoad(ctx, plan, WireLoadOptions{
		PPS:       func() float64 { return 50000 },
		MaxFrames: 100,
		OpenSink:  func(*WireLoadPlan) (WireLoadSink, error) { return sink, nil },
	})
	if err != nil {
		t.Fatalf("RunWireLoad() error = %v", err)
	}
	if result.Frames != 100 || len(sink.frames) != 100 {
		t.Fatalf("frames = %d, sink = %d, want 100", result.Frames, len(sink.frames))
	}
}
