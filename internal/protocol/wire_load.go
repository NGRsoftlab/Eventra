package protocol

import (
	"fmt"
	"net"
	"strings"

	"epsgen/internal/config"
)

const (
	WireLoadDefaultFlows     = 512
	WireLoadDefaultFrameSize = 1514
	WireLoadMinFrameSize     = wireMinFrameSize
	WireLoadMaxFrameSize     = 1514
	WireLoadMaxFlows         = 4096
	WireLoadBurstFrames      = 4096
)

var (
	wireLoadDefaultSrcIP = [4]byte{10, 0, 0, 1}
	wireLoadDefaultDstIP = [4]byte{198, 51, 100, 1}
	wireLoadSourceMAC    = [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	wireLoadIMIXSizes    = [20]int{64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 570, 570, 570, 570, 570, 1514, 1514, 1514}
)

type WireLoadPlan struct {
	Interface string
	Profile   string
	FrameSize int
	Flows     int
	Frames    [][]byte
	VLAN      uint16
}

func (p *WireLoadPlan) FramesCount() int {
	return len(p.Frames)
}

func (p *WireLoadPlan) MeanFrameBytes() float64 {
	if p == nil || len(p.Frames) == 0 {
		return 0
	}
	total := 0
	for _, frame := range p.Frames {
		total += len(frame)
	}
	return float64(total) / float64(len(p.Frames))
}

func WireLoadGbps(plan *WireLoadPlan, pps float64) float64 {
	if plan == nil || pps <= 0 {
		return 0
	}
	return pps * (plan.MeanFrameBytes() + 20) * 8 / 1e9
}

func BuildWireLoadPlan(cfg config.WireLoadConfig) (*WireLoadPlan, error) {
	shape, err := resolveWireLoadShape(cfg)
	if err != nil {
		return nil, err
	}
	plan := &WireLoadPlan{
		Interface: shape.iface,
		Profile:   shape.profile,
		FrameSize: shape.frameSize,
		Flows:     shape.flows,
		Frames:    make([][]byte, 0, shape.flows),
		VLAN:      shape.vlan,
	}
	for index := 0; index < shape.flows; index++ {
		size := shape.frameSize
		if shape.profile == config.WireLoadProfileIMIX {
			size = wireLoadIMIXSizes[index%len(wireLoadIMIXSizes)]
		}
		frame, err := buildWireLoadFrame(shape.profile, size, index, shape.srcIP, shape.dstIP, shape.dstMAC, shape.vlan)
		if err != nil {
			return nil, err
		}
		plan.Frames = append(plan.Frames, frame)
	}
	return plan, nil
}

func ValidateWireLoad(cfg config.WireLoadConfig) error {
	_, err := resolveWireLoadShape(cfg)
	return err
}

type wireLoadShape struct {
	iface     string
	profile   string
	frameSize int
	flows     int
	srcIP     [4]byte
	dstIP     [4]byte
	dstMAC    [6]byte
	vlan      uint16
}

func resolveWireLoadShape(cfg config.WireLoadConfig) (wireLoadShape, error) {
	var shape wireLoadShape
	profile := strings.ToLower(strings.TrimSpace(cfg.Profile))
	if profile == "" {
		profile = config.WireLoadProfileIMIX
	}
	if !config.IsWireLoadProfile(profile) {
		return shape, fmt.Errorf("wire_load.profile must be imix, fixed, syn or icmp, got %q", cfg.Profile)
	}
	iface := strings.TrimSpace(cfg.Interface)
	if iface == "" {
		return shape, fmt.Errorf("wire_load.interface is required")
	}
	if cfg.VLAN > MaxWireVLAN {
		return shape, fmt.Errorf("wire_load.vlan must be 0..%d", MaxWireVLAN)
	}
	maxFrame := WireLoadMaxFrameSize
	if cfg.VLAN > 0 {
		maxFrame += wireVLANTagSize
	}
	frameSize := cfg.FrameSize
	if frameSize == 0 {
		frameSize = WireLoadDefaultFrameSize
	}
	if frameSize < WireLoadMinFrameSize || frameSize > maxFrame {
		return shape, fmt.Errorf("wire_load.frame_size must be %d..%d (vlan %d), got %d", WireLoadMinFrameSize, maxFrame, cfg.VLAN, frameSize)
	}
	flows := cfg.Flows
	if flows == 0 {
		flows = WireLoadDefaultFlows
	}
	if flows < 1 || flows > WireLoadMaxFlows {
		return shape, fmt.Errorf("wire_load.flows must be 1..%d, got %d", WireLoadMaxFlows, flows)
	}
	srcIP, err := parseWireLoadIP(cfg.SrcIP, wireLoadDefaultSrcIP, "wire_load.src_ip")
	if err != nil {
		return shape, err
	}
	dstIP, err := parseWireLoadIP(cfg.DstIP, wireLoadDefaultDstIP, "wire_load.dst_ip")
	if err != nil {
		return shape, err
	}
	if srcIP == dstIP {
		return shape, fmt.Errorf("wire_load.src_ip and dst_ip must differ")
	}
	dstMAC := wireBroadcastMAC
	if value := strings.TrimSpace(cfg.DstMAC); value != "" {
		mac, err := net.ParseMAC(value)
		if err != nil || len(mac) != 6 {
			return shape, fmt.Errorf("wire_load.dst_mac: invalid mac %q", value)
		}
		copy(dstMAC[:], mac)
	}
	shape = wireLoadShape{
		iface:     iface,
		profile:   profile,
		frameSize: frameSize,
		flows:     flows,
		srcIP:     srcIP,
		dstIP:     dstIP,
		dstMAC:    dstMAC,
		vlan:      cfg.VLAN,
	}
	if profile != config.WireLoadProfileIMIX {
		if _, err := buildWireLoadFrame(profile, frameSize, 0, srcIP, dstIP, dstMAC, cfg.VLAN); err != nil {
			return shape, err
		}
	}
	return shape, nil
}

func parseWireLoadIP(value string, fallback [4]byte, label string) ([4]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback, nil
	}
	ip := net.ParseIP(value).To4()
	if ip == nil {
		return [4]byte{}, fmt.Errorf("%s must be an IPv4 address, got %q", label, value)
	}
	var out [4]byte
	copy(out[:], ip)
	return out, nil
}

func buildWireLoadFrame(profile string, size, index int, srcIP, dstIP [4]byte, dstMAC [6]byte, vlan uint16) ([]byte, error) {
	overhead := wireEthernetHeaderSize + wireIPv4HeaderSize
	if vlan > 0 {
		overhead += wireVLANTagSize
	}
	src := wireEndpoint{mac: wireLoadSourceMAC, ip: srcIP, port: uint16(1024 + index%64000)}
	dst := wireEndpoint{mac: dstMAC, ip: dstIP}
	ipID := uint16(index)
	var (
		frame   []byte
		payload int
	)
	switch profile {
	case config.WireLoadProfileICMP:
		payload = size - overhead - wireICMPHeaderSize
		if payload < 0 {
			return nil, wireLoadSizeError(profile, size, overhead+wireICMPHeaderSize)
		}
		frame = appendWireICMPEcho(frame, src, dst, vlan, 0, 64, ipID, wireICMPEchoRequest, 0, uint16(index+1), uint16(index+1),
			make([]byte, payload))
	case config.WireLoadProfileSYN:
		payload = size - overhead - wireTCPHeaderSize
		if payload < 0 {
			return nil, wireLoadSizeError(profile, size, overhead+wireTCPHeaderSize)
		}
		dst.port = 80
		frame = appendWireFrame(frame, src, dst, vlan, wireSegment{
			seq:     uint32(index)*2654435761 + 1,
			flags:   wireTCPFlagSYN,
			window:  65535,
			ipID:    ipID,
			ttl:     64,
			payload: make([]byte, payload),
		})
	default:
		payload = size - overhead - wireUDPHeaderSize
		if payload < 0 {
			return nil, wireLoadSizeError(profile, size, overhead+wireUDPHeaderSize)
		}
		dst.port = 53
		frame = appendWireDatagram(frame, src, dst, vlan, 0, 64, ipID, make([]byte, payload))
	}
	return frame, nil
}

func wireLoadSizeError(profile string, size, minimum int) error {
	return fmt.Errorf("wire_load.frame_size %d is too small for the %s profile, need at least %d", size, profile, minimum)
}
