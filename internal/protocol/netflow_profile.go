package protocol

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"strings"

	"epsgen/internal/config"
)

const (
	MaxNetFlowSubnets   = 64
	MaxNetFlowDstPorts  = 256
	MaxNetFlowProtocols = 16
)

type ipv4Range struct {
	first  uint32
	count  uint64
	prefix uint8
}

type flowProfile struct {
	srcRanges []ipv4Range
	dstRanges []ipv4Range
	dstPorts  []uint16
	protocols []uint8
}

func ValidateNetFlowConfig(cfg config.NetFlowConfig) error {
	_, err := compileFlowProfile(cfg)
	return err
}

func compileFlowProfile(cfg config.NetFlowConfig) (flowProfile, error) {
	profile := flowProfile{}
	var err error
	if profile.srcRanges, err = parseSubnets("src_subnets", cfg.SrcSubnets); err != nil {
		return flowProfile{}, err
	}
	if profile.dstRanges, err = parseSubnets("dst_subnets", cfg.DstSubnets); err != nil {
		return flowProfile{}, err
	}
	if len(cfg.DstPorts) > MaxNetFlowDstPorts {
		return flowProfile{}, fmt.Errorf("dst_ports: at most %d ports allowed", MaxNetFlowDstPorts)
	}
	for _, port := range cfg.DstPorts {
		if port == 0 {
			return flowProfile{}, fmt.Errorf("dst_ports: port must be between 1 and 65535")
		}
	}
	profile.dstPorts = cfg.DstPorts
	if len(cfg.Protocols) > MaxNetFlowProtocols {
		return flowProfile{}, fmt.Errorf("protocols: at most %d protocols allowed", MaxNetFlowProtocols)
	}
	for _, name := range cfg.Protocols {
		proto, ok := parseProtocol(strings.TrimSpace(name))
		if !ok {
			return flowProfile{}, fmt.Errorf("protocols: unknown protocol %q", name)
		}
		profile.protocols = append(profile.protocols, proto)
	}
	return profile, nil
}

func parseSubnets(field string, values []string) ([]ipv4Range, error) {
	if len(values) > MaxNetFlowSubnets {
		return nil, fmt.Errorf("%s: at most %d subnets allowed", field, MaxNetFlowSubnets)
	}
	ranges := make([]ipv4Range, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !strings.Contains(value, "/") {
			value += "/32"
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid subnet %q", field, value)
		}
		v4 := network.IP.To4()
		if v4 == nil {
			return nil, fmt.Errorf("%s: only IPv4 subnets are supported, got %q", field, value)
		}
		ones, _ := network.Mask.Size()
		ranges = append(ranges, subnetRange(binary.BigEndian.Uint32(v4), uint8(ones)))
	}
	return ranges, nil
}

func subnetRange(base uint32, prefix uint8) ipv4Range {
	size := uint64(1) << (32 - uint64(prefix))
	if size <= 2 {
		return ipv4Range{first: base, count: size, prefix: prefix}
	}
	return ipv4Range{first: base + 1, count: size - 2, prefix: prefix}
}

func pickAddress(r *rand.Rand, ranges []ipv4Range) (uint32, uint8) {
	subnet := ranges[r.Intn(len(ranges))]
	return subnet.first + uint32(r.Int63n(int64(subnet.count))), subnet.prefix
}
