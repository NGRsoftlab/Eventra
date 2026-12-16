package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"math/rand"
	"net"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
)

type NetFlowSender struct {
	conn     net.Conn
	config   config.NetFlowConfig
	profile  flowProfile
	sequence uint32
	bootTime time.Time
}

type flowHint struct {
	sourceIP        uint32
	destinationIP   uint32
	nextHopIP       uint32
	sourcePort      uint16
	destinationPort uint16
	protocol        uint8
	tcpFlags        uint8
	bytes           uint32
	packets         uint32
	direction       uint8
	tos             uint8
	srcMask         uint8
	dstMask         uint8
	inputSNMP       uint16
	outputSNMP      uint16
	srcAS           uint16
	dstAS           uint16
	srcMAC          [6]byte
	dstMAC          [6]byte
	srcVLAN         uint16
	dstVLAN         uint16

	hasSourceIP        bool
	hasDestinationIP   bool
	hasNextHopIP       bool
	hasSourcePort      bool
	hasDestinationPort bool
	hasProtocol        bool
	hasTCPFlags        bool
	hasBytes           bool
	hasPackets         bool
	hasDirection       bool
	hasTOS             bool
	hasSrcMask         bool
	hasDstMask         bool
	hasInputSNMP       bool
	hasOutputSNMP      bool
	hasSrcAS           bool
	hasDstAS           bool
	hasSrcMAC          bool
	hasDstMAC          bool
	hasSrcVLAN         bool
	hasDstVLAN         bool
}

const (
	netflowRecordSize        = 63
	netflowV5RecordSize      = 48
	netflowTemplateFieldCnt  = 24
	netflowTemplateSetSize   = 4 + 4 + netflowTemplateFieldCnt*4
	netflowV9HeaderSize      = 20
	netflowV10HeaderSize     = 16
	netflowDataSetHeaderSize = 4
)

var templateFields = [...]struct {
	typ    uint16
	length uint16
}{
	{8, 4},
	{12, 4},
	{15, 4},
	{7, 2},
	{11, 2},
	{4, 1},
	{6, 1},
	{5, 1},
	{60, 1},
	{61, 1},
	{1, 4},
	{2, 4},
	{22, 4},
	{21, 4},
	{10, 2},
	{14, 2},
	{16, 2},
	{17, 2},
	{9, 1},
	{13, 1},
	{56, 6},
	{80, 6},
	{58, 2},
	{59, 2},
}

func newNetFlowPacketBuilder(cfg config.NetFlowConfig) (*NetFlowSender, error) {
	profile, err := compileFlowProfile(cfg)
	if err != nil {
		return nil, fmt.Errorf("netflow: %w", err)
	}
	return &NetFlowSender{
		config:   cfg,
		profile:  profile,
		bootTime: time.Now().Add(-1 * time.Hour),
	}, nil
}

func NewNetFlowSender(target config.TargetConfig) (*NetFlowSender, error) {
	sender, err := newNetFlowPacketBuilder(target.NetFlow)
	if err != nil {
		return nil, err
	}
	conn, err := dialWithTarget("udp", target)
	if err != nil {
		return nil, err
	}
	sender.conn = conn
	return sender, nil
}

func PreviewNetFlow(target config.TargetConfig, seed []byte) (string, int, error) {
	sender, err := newNetFlowPacketBuilder(target.NetFlow)
	if err != nil {
		return "", 0, err
	}
	packet, err := sender.packet(1, seed)
	if err != nil {
		return "", 0, err
	}
	return formatNetFlowPreview(target, packet), len(packet), nil
}

func (s *NetFlowSender) Send(ctx context.Context, payload []byte) error {
	packet, err := s.packet(1, payload)
	if err != nil {
		return err
	}
	_, err = s.conn.Write(packet)
	return err
}

func (s *NetFlowSender) NeedsPerSendTimeout() bool {
	return false
}

func (s *NetFlowSender) AllowsPayloadReuse() bool {
	return true
}

func (s *NetFlowSender) Close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func formatNetFlowPreview(target config.TargetConfig, packet []byte) string {
	version := target.NetFlow.Version
	recordOffset := 24
	switch version {
	case 9:
		recordOffset = netflowV9HeaderSize + netflowTemplateSetSize + netflowDataSetHeaderSize
	case 10:
		recordOffset = netflowV10HeaderSize + netflowTemplateSetSize + netflowDataSetHeaderSize
	}
	record := decodeNetFlowPreviewRecord(packet[recordOffset:], version)

	var out strings.Builder
	fmt.Fprintf(&out, "NetFlow v%d\n", version)
	fmt.Fprintf(&out, "destination: %s\n", target.Target)
	if target.SourcePort > 0 {
		fmt.Fprintf(&out, "exporter_source_port: %d\n", target.SourcePort)
	} else {
		out.WriteString("exporter_source_port: auto\n")
	}
	fmt.Fprintf(&out, "packet_bytes: %d\n", len(packet))
	if version == 5 {
		fmt.Fprintf(&out, "engine_type: %d\n", target.NetFlow.EngineType)
		fmt.Fprintf(&out, "engine_id: %d\n", target.NetFlow.EngineID)
		fmt.Fprintf(&out, "sampling_interval: %d\n", target.NetFlow.SamplingInterval)
	} else {
		fmt.Fprintf(&out, "template_id: %d\n", target.NetFlow.TemplateID)
		out.WriteString("template_included: true\n")
		fmt.Fprintf(&out, "source_id: %d\n", target.NetFlow.EngineID)
	}
	out.WriteString("flow:\n")
	fmt.Fprintf(&out, "  source_ip: %s\n", netFlowPreviewIPv4(record.sourceIP))
	fmt.Fprintf(&out, "  destination_ip: %s\n", netFlowPreviewIPv4(record.destinationIP))
	fmt.Fprintf(&out, "  next_hop_ip: %s\n", netFlowPreviewIPv4(record.nextHopIP))
	fmt.Fprintf(&out, "  source_port: %d\n", record.sourcePort)
	fmt.Fprintf(&out, "  destination_port: %d\n", record.destinationPort)
	fmt.Fprintf(&out, "  protocol: %d\n", record.protocol)
	fmt.Fprintf(&out, "  tcp_flags: 0x%02x\n", record.tcpFlags)
	fmt.Fprintf(&out, "  tos: %d\n", record.tos)
	if version != 5 {
		fmt.Fprintf(&out, "  direction: %d\n", record.direction)
	}
	fmt.Fprintf(&out, "  bytes: %d\n", record.bytes)
	fmt.Fprintf(&out, "  packets: %d\n", record.packets)
	fmt.Fprintf(&out, "  start_ms: %d\n", record.start)
	fmt.Fprintf(&out, "  end_ms: %d\n", record.end)
	fmt.Fprintf(&out, "  input_snmp: %d\n", record.inputSNMP)
	fmt.Fprintf(&out, "  output_snmp: %d\n", record.outputSNMP)
	fmt.Fprintf(&out, "  source_as: %d\n", record.srcAS)
	fmt.Fprintf(&out, "  destination_as: %d\n", record.dstAS)
	fmt.Fprintf(&out, "  source_mask: %d\n", record.srcMask)
	fmt.Fprintf(&out, "  destination_mask: %d\n", record.dstMask)
	if version != 5 {
		fmt.Fprintf(&out, "  source_mac: %s\n", net.HardwareAddr(record.srcMAC[:]).String())
		fmt.Fprintf(&out, "  destination_mac: %s\n", net.HardwareAddr(record.dstMAC[:]).String())
		fmt.Fprintf(&out, "  source_vlan: %d\n", record.srcVLAN)
		fmt.Fprintf(&out, "  destination_vlan: %d\n", record.dstVLAN)
	}
	out.WriteString("hex:\n")
	out.WriteString(hex.Dump(packet))
	return out.String()
}

func decodeNetFlowPreviewRecord(src []byte, version int) resolvedRecord {
	record := resolvedRecord{}
	if version == 5 {
		record.sourceIP = binary.BigEndian.Uint32(src[0:4])
		record.destinationIP = binary.BigEndian.Uint32(src[4:8])
		record.nextHopIP = binary.BigEndian.Uint32(src[8:12])
		record.inputSNMP = binary.BigEndian.Uint16(src[12:14])
		record.outputSNMP = binary.BigEndian.Uint16(src[14:16])
		record.packets = binary.BigEndian.Uint32(src[16:20])
		record.bytes = binary.BigEndian.Uint32(src[20:24])
		record.start = binary.BigEndian.Uint32(src[24:28])
		record.end = binary.BigEndian.Uint32(src[28:32])
		record.sourcePort = binary.BigEndian.Uint16(src[32:34])
		record.destinationPort = binary.BigEndian.Uint16(src[34:36])
		record.tcpFlags = src[37]
		record.protocol = src[38]
		record.tos = src[39]
		record.srcAS = binary.BigEndian.Uint16(src[40:42])
		record.dstAS = binary.BigEndian.Uint16(src[42:44])
		record.srcMask = src[44]
		record.dstMask = src[45]
		return record
	}
	record.sourceIP = binary.BigEndian.Uint32(src[0:4])
	record.destinationIP = binary.BigEndian.Uint32(src[4:8])
	record.nextHopIP = binary.BigEndian.Uint32(src[8:12])
	record.sourcePort = binary.BigEndian.Uint16(src[12:14])
	record.destinationPort = binary.BigEndian.Uint16(src[14:16])
	record.protocol = src[16]
	record.tcpFlags = src[17]
	record.tos = src[18]
	record.direction = src[20]
	record.bytes = binary.BigEndian.Uint32(src[21:25])
	record.packets = binary.BigEndian.Uint32(src[25:29])
	record.start = binary.BigEndian.Uint32(src[29:33])
	record.end = binary.BigEndian.Uint32(src[33:37])
	record.inputSNMP = binary.BigEndian.Uint16(src[37:39])
	record.outputSNMP = binary.BigEndian.Uint16(src[39:41])
	record.srcAS = binary.BigEndian.Uint16(src[41:43])
	record.dstAS = binary.BigEndian.Uint16(src[43:45])
	record.srcMask = src[45]
	record.dstMask = src[46]
	copy(record.srcMAC[:], src[47:53])
	copy(record.dstMAC[:], src[53:59])
	record.srcVLAN = binary.BigEndian.Uint16(src[59:61])
	record.dstVLAN = binary.BigEndian.Uint16(src[61:63])
	return record
}

func netFlowPreviewIPv4(value uint32) string {
	return net.IPv4(byte(value>>24), byte(value>>16), byte(value>>8), byte(value)).String()
}

func (s *NetFlowSender) packet(records int, seed []byte) ([]byte, error) {
	switch s.config.Version {
	case 5:
		return s.packetV5(records, seed), nil
	case 9:
		return s.packetV9(records, seed), nil
	case 10:
		return s.packetV10(records, seed), nil
	default:
		return nil, fmt.Errorf("unsupported netflow version %d", s.config.Version)
	}
}

func (s *NetFlowSender) packetV5(records int, seed []byte) []byte {
	now := time.Now()
	uptime := uint32(now.Sub(s.bootTime).Milliseconds())
	hint := parseFlowHint(seed)

	pkt := make([]byte, 24+records*netflowV5RecordSize)
	binary.BigEndian.PutUint16(pkt[0:2], 5)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(records))
	binary.BigEndian.PutUint32(pkt[4:8], uptime)
	binary.BigEndian.PutUint32(pkt[8:12], uint32(now.Unix()))
	binary.BigEndian.PutUint32(pkt[12:16], uint32(now.Nanosecond()))
	binary.BigEndian.PutUint32(pkt[16:20], s.sequence)
	pkt[20] = s.config.EngineType
	pkt[21] = s.config.EngineID
	binary.BigEndian.PutUint16(pkt[22:24], s.config.SamplingInterval)

	r := rand.New(rand.NewSource(int64(hash(seed)) + int64(s.sequence)))
	offset := 24
	for i := 0; i < records; i++ {
		fillNetFlowV5Record(pkt[offset:offset+netflowV5RecordSize], r, uptime, hint, s.profile)
		offset += netflowV5RecordSize
		s.sequence++
	}
	return pkt
}

func (s *NetFlowSender) packetV9(records int, seed []byte) []byte {
	now := time.Now()
	uptime := uint32(now.Sub(s.bootTime).Milliseconds())
	hint := parseFlowHint(seed)
	r := rand.New(rand.NewSource(int64(hash(seed)) + int64(s.sequence)))
	includeTemplate := s.sequence == 0 || s.sequence%uint32(s.config.TemplateInterval) == 0

	flowSetCount := uint16(1)
	templateBytes := 0
	if includeTemplate {
		flowSetCount = 2
		templateBytes = netflowTemplateSetSize
	}
	dataPayload := records * netflowRecordSize
	dataPadding := (4 - dataPayload%4) % 4
	dataSetSize := netflowDataSetHeaderSize + dataPayload + dataPadding

	pkt := make([]byte, netflowV9HeaderSize+templateBytes+dataSetSize)
	binary.BigEndian.PutUint16(pkt[0:2], 9)
	binary.BigEndian.PutUint16(pkt[2:4], flowSetCount)
	binary.BigEndian.PutUint32(pkt[4:8], uptime)
	binary.BigEndian.PutUint32(pkt[8:12], uint32(now.Unix()))
	binary.BigEndian.PutUint32(pkt[12:16], s.sequence)
	binary.BigEndian.PutUint32(pkt[16:20], uint32(s.config.EngineID))

	offset := netflowV9HeaderSize
	if includeTemplate {
		writeNetFlowTemplateSet(pkt[offset:offset+netflowTemplateSetSize], 0, s.config.TemplateID)
		offset += netflowTemplateSetSize
	}
	binary.BigEndian.PutUint16(pkt[offset:offset+2], s.config.TemplateID)
	binary.BigEndian.PutUint16(pkt[offset+2:offset+4], uint16(dataSetSize))
	offset += netflowDataSetHeaderSize
	for i := 0; i < records; i++ {
		fillNetFlowRecord(pkt[offset:offset+netflowRecordSize], r, uptime, hint, s.profile)
		offset += netflowRecordSize
		s.sequence++
	}
	return pkt
}

func (s *NetFlowSender) packetV10(records int, seed []byte) []byte {
	now := time.Now()
	uptime := uint32(now.Sub(s.bootTime).Milliseconds())
	hint := parseFlowHint(seed)
	r := rand.New(rand.NewSource(int64(hash(seed)) + int64(s.sequence)))
	includeTemplate := s.sequence == 0 || s.sequence%uint32(s.config.TemplateInterval) == 0

	templateBytes := 0
	if includeTemplate {
		templateBytes = netflowTemplateSetSize
	}
	dataPayload := records * netflowRecordSize
	dataPadding := (4 - dataPayload%4) % 4
	dataSetSize := netflowDataSetHeaderSize + dataPayload + dataPadding
	totalLen := netflowV10HeaderSize + templateBytes + dataSetSize

	pkt := make([]byte, totalLen)
	binary.BigEndian.PutUint16(pkt[0:2], 10)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(totalLen))
	binary.BigEndian.PutUint32(pkt[4:8], uint32(now.Unix()))
	binary.BigEndian.PutUint32(pkt[8:12], s.sequence)
	binary.BigEndian.PutUint32(pkt[12:16], uint32(s.config.EngineID))

	offset := netflowV10HeaderSize
	if includeTemplate {
		writeNetFlowTemplateSet(pkt[offset:offset+netflowTemplateSetSize], 2, s.config.TemplateID)
		offset += netflowTemplateSetSize
	}
	binary.BigEndian.PutUint16(pkt[offset:offset+2], s.config.TemplateID)
	binary.BigEndian.PutUint16(pkt[offset+2:offset+4], uint16(dataSetSize))
	offset += netflowDataSetHeaderSize
	for i := 0; i < records; i++ {
		fillNetFlowRecord(pkt[offset:offset+netflowRecordSize], r, uptime, hint, s.profile)
		offset += netflowRecordSize
		s.sequence++
	}
	return pkt
}

func writeNetFlowTemplateSet(dst []byte, setID, templateID uint16) {
	binary.BigEndian.PutUint16(dst[0:2], setID)
	binary.BigEndian.PutUint16(dst[2:4], netflowTemplateSetSize)
	binary.BigEndian.PutUint16(dst[4:6], templateID)
	binary.BigEndian.PutUint16(dst[6:8], netflowTemplateFieldCnt)
	offset := 8
	for _, field := range templateFields {
		binary.BigEndian.PutUint16(dst[offset:offset+2], field.typ)
		binary.BigEndian.PutUint16(dst[offset+2:offset+4], field.length)
		offset += 4
	}
}

func fillNetFlowV5Record(dst []byte, r *rand.Rand, uptime uint32, hint flowHint, profile flowProfile) {
	rec := resolveFlowRecord(r, uptime, hint, profile)

	binary.BigEndian.PutUint32(dst[0:4], rec.sourceIP)
	binary.BigEndian.PutUint32(dst[4:8], rec.destinationIP)
	binary.BigEndian.PutUint32(dst[8:12], rec.nextHopIP)
	binary.BigEndian.PutUint16(dst[12:14], rec.inputSNMP)
	binary.BigEndian.PutUint16(dst[14:16], rec.outputSNMP)
	binary.BigEndian.PutUint32(dst[16:20], rec.packets)
	binary.BigEndian.PutUint32(dst[20:24], rec.bytes)
	binary.BigEndian.PutUint32(dst[24:28], rec.start)
	binary.BigEndian.PutUint32(dst[28:32], rec.end)
	binary.BigEndian.PutUint16(dst[32:34], rec.sourcePort)
	binary.BigEndian.PutUint16(dst[34:36], rec.destinationPort)
	dst[36] = 0
	dst[37] = rec.tcpFlags
	dst[38] = rec.protocol
	dst[39] = rec.tos
	binary.BigEndian.PutUint16(dst[40:42], rec.srcAS)
	binary.BigEndian.PutUint16(dst[42:44], rec.dstAS)
	dst[44] = rec.srcMask
	dst[45] = rec.dstMask
	dst[46] = 0
	dst[47] = 0
}

func fillNetFlowRecord(dst []byte, r *rand.Rand, uptime uint32, hint flowHint, profile flowProfile) {
	rec := resolveFlowRecord(r, uptime, hint, profile)

	binary.BigEndian.PutUint32(dst[0:4], rec.sourceIP)
	binary.BigEndian.PutUint32(dst[4:8], rec.destinationIP)
	binary.BigEndian.PutUint32(dst[8:12], rec.nextHopIP)
	binary.BigEndian.PutUint16(dst[12:14], rec.sourcePort)
	binary.BigEndian.PutUint16(dst[14:16], rec.destinationPort)
	dst[16] = rec.protocol
	dst[17] = rec.tcpFlags
	dst[18] = rec.tos
	dst[19] = 4
	dst[20] = rec.direction
	binary.BigEndian.PutUint32(dst[21:25], rec.bytes)
	binary.BigEndian.PutUint32(dst[25:29], rec.packets)
	binary.BigEndian.PutUint32(dst[29:33], rec.start)
	binary.BigEndian.PutUint32(dst[33:37], rec.end)
	binary.BigEndian.PutUint16(dst[37:39], rec.inputSNMP)
	binary.BigEndian.PutUint16(dst[39:41], rec.outputSNMP)
	binary.BigEndian.PutUint16(dst[41:43], rec.srcAS)
	binary.BigEndian.PutUint16(dst[43:45], rec.dstAS)
	dst[45] = rec.srcMask
	dst[46] = rec.dstMask
	copy(dst[47:53], rec.srcMAC[:])
	copy(dst[53:59], rec.dstMAC[:])
	binary.BigEndian.PutUint16(dst[59:61], rec.srcVLAN)
	binary.BigEndian.PutUint16(dst[61:63], rec.dstVLAN)
}

type resolvedRecord struct {
	sourceIP        uint32
	destinationIP   uint32
	nextHopIP       uint32
	sourcePort      uint16
	destinationPort uint16
	protocol        uint8
	tcpFlags        uint8
	tos             uint8
	direction       uint8
	srcMask         uint8
	dstMask         uint8
	inputSNMP       uint16
	outputSNMP      uint16
	srcAS           uint16
	dstAS           uint16
	bytes           uint32
	packets         uint32
	start           uint32
	end             uint32
	srcMAC          [6]byte
	dstMAC          [6]byte
	srcVLAN         uint16
	dstVLAN         uint16
}

func resolveFlowRecord(r *rand.Rand, uptime uint32, hint flowHint, profile flowProfile) resolvedRecord {
	rec := resolvedRecord{
		sourceIP:        hint.sourceIP,
		destinationIP:   hint.destinationIP,
		nextHopIP:       hint.nextHopIP,
		sourcePort:      hint.sourcePort,
		destinationPort: hint.destinationPort,
		protocol:        hint.protocol,
		tcpFlags:        hint.tcpFlags,
		tos:             hint.tos,
		direction:       hint.direction,
		srcMask:         hint.srcMask,
		dstMask:         hint.dstMask,
		inputSNMP:       hint.inputSNMP,
		outputSNMP:      hint.outputSNMP,
		srcAS:           hint.srcAS,
		dstAS:           hint.dstAS,
		bytes:           hint.bytes,
		packets:         hint.packets,
		srcMAC:          hint.srcMAC,
		dstMAC:          hint.dstMAC,
		srcVLAN:         hint.srcVLAN,
		dstVLAN:         hint.dstVLAN,
	}
	rec.start = uptime - uint32(r.Intn(10000)+1)
	rec.end = rec.start + uint32(r.Intn(1000)+1)
	srcMask, dstMask := uint8(0), uint8(0)
	if !hint.hasSourceIP {
		if len(profile.srcRanges) > 0 {
			rec.sourceIP, srcMask = pickAddress(r, profile.srcRanges)
		} else {
			rec.sourceIP = randomPrivateIPv4(r)
		}
	}
	if !hint.hasDestinationIP {
		if len(profile.dstRanges) > 0 {
			rec.destinationIP, dstMask = pickAddress(r, profile.dstRanges)
		} else {
			rec.destinationIP = randomPrivateIPv4(r)
		}
	}
	if !hint.hasProtocol {
		if len(profile.protocols) > 0 {
			rec.protocol = profile.protocols[r.Intn(len(profile.protocols))]
		} else {
			rec.protocol = 6
		}
	}
	icmp := rec.protocol == 1 || rec.protocol == 58
	if !hint.hasSourcePort {
		if icmp {
			rec.sourcePort = 0
		} else {
			rec.sourcePort = uint16(r.Intn(60000) + 1024)
		}
	}
	if !hint.hasDestinationPort {
		switch {
		case len(profile.dstPorts) > 0:
			rec.destinationPort = profile.dstPorts[r.Intn(len(profile.dstPorts))]
		case icmp:
			rec.destinationPort = randomICMPTypeCode(r, rec.protocol)
		default:
			rec.destinationPort = uint16(r.Intn(60000) + 1024)
		}
	}
	if !hint.hasTCPFlags && rec.protocol == 6 {
		rec.tcpFlags = randomTCPFlags(r)
	}
	if !hint.hasBytes {
		rec.bytes = uint32(r.Intn(250000) + 64)
	}
	if !hint.hasPackets {
		rec.packets = uint32(r.Intn(200) + 1)
	}
	if !hint.hasSrcMask {
		if srcMask > 0 {
			rec.srcMask = srcMask
		} else {
			rec.srcMask = uint8(r.Intn(32) + 1)
		}
	}
	if !hint.hasDstMask {
		if dstMask > 0 {
			rec.dstMask = dstMask
		} else {
			rec.dstMask = uint8(r.Intn(32) + 1)
		}
	}
	if !hint.hasInputSNMP {
		rec.inputSNMP = uint16(r.Intn(32) + 1)
	}
	if !hint.hasOutputSNMP {
		rec.outputSNMP = uint16(r.Intn(32) + 1)
	}
	if !hint.hasSrcAS {
		rec.srcAS = uint16(64512 + r.Intn(512))
	}
	if !hint.hasDstAS {
		rec.dstAS = uint16(64512 + r.Intn(512))
	}
	return rec
}

func parseFlowHint(seed []byte) flowHint {
	if len(seed) == 0 {
		return flowHint{}
	}
	if !looksLikeHint(seed) {
		return flowHint{}
	}
	if bytes.IndexByte(seed, '=') < 0 {
		return parseLegacyFlowHint(seed)
	}
	return parseKeyValueFlowHint(seed)
}

func looksLikeHint(seed []byte) bool {
	if bytes.IndexByte(seed, '=') >= 0 {
		return true
	}
	for index := 0; index < len(seed)-1; index++ {
		if seed[index] == '-' && seed[index+1] == '>' {
			return true
		}
	}
	return false
}

func parseKeyValueFlowHint(seed []byte) flowHint {
	hint := flowHint{}
	tokens := strings.Fields(string(seed))
	for _, token := range tokens {
		eq := strings.IndexByte(token, '=')
		if eq <= 0 || eq == len(token)-1 {
			continue
		}
		key := token[:eq]
		value := token[eq+1:]
		applyHintField(&hint, key, value)
	}
	return hint
}

func applyHintField(hint *flowHint, key, value string) {
	switch strings.ToLower(key) {
	case "src", "src_ip", "srcip", "source_ip":
		if ip, ok := parseIPv4(value); ok {
			hint.sourceIP = ip
			hint.hasSourceIP = true
		}
	case "dst", "dst_ip", "dstip", "destination_ip":
		if ip, ok := parseIPv4(value); ok {
			hint.destinationIP = ip
			hint.hasDestinationIP = true
		}
	case "next_hop", "nexthop":
		if ip, ok := parseIPv4(value); ok {
			hint.nextHopIP = ip
			hint.hasNextHopIP = true
		}
	case "sport", "src_port", "srcport":
		if port, ok := parseUint16(value); ok {
			hint.sourcePort = port
			hint.hasSourcePort = true
		}
	case "dport", "dst_port", "dstport":
		if port, ok := parseUint16(value); ok {
			hint.destinationPort = port
			hint.hasDestinationPort = true
		}
	case "proto", "protocol":
		if proto, ok := parseProtocol(value); ok {
			hint.protocol = proto
			hint.hasProtocol = true
		}
	case "flags", "tcp_flags":
		if flags, ok := parseTCPFlags(value); ok {
			hint.tcpFlags = flags
			hint.hasTCPFlags = true
		}
	case "bytes":
		if v, ok := parseUint32(value); ok {
			hint.bytes = v
			hint.hasBytes = true
		}
	case "pkts", "packets":
		if v, ok := parseUint32(value); ok {
			hint.packets = v
			hint.hasPackets = true
		}
	case "dir", "direction":
		if dir, ok := parseDirection(value); ok {
			hint.direction = dir
			hint.hasDirection = true
		}
	case "tos", "src_tos":
		if v, ok := parseUint8(value); ok {
			hint.tos = v
			hint.hasTOS = true
		}
	case "src_mask", "srcmask":
		if v, ok := parseUint8(value); ok {
			hint.srcMask = v
			hint.hasSrcMask = true
		}
	case "dst_mask", "dstmask":
		if v, ok := parseUint8(value); ok {
			hint.dstMask = v
			hint.hasDstMask = true
		}
	case "in_snmp", "input_snmp":
		if v, ok := parseUint16(value); ok {
			hint.inputSNMP = v
			hint.hasInputSNMP = true
		}
	case "out_snmp", "output_snmp":
		if v, ok := parseUint16(value); ok {
			hint.outputSNMP = v
			hint.hasOutputSNMP = true
		}
	case "src_as", "srcas":
		if v, ok := parseUint16(value); ok {
			hint.srcAS = v
			hint.hasSrcAS = true
		}
	case "dst_as", "dstas":
		if v, ok := parseUint16(value); ok {
			hint.dstAS = v
			hint.hasDstAS = true
		}
	case "src_mac", "srcmac":
		if mac, ok := parseMAC(value); ok {
			hint.srcMAC = mac
			hint.hasSrcMAC = true
		}
	case "dst_mac", "dstmac":
		if mac, ok := parseMAC(value); ok {
			hint.dstMAC = mac
			hint.hasDstMAC = true
		}
	case "vlan", "src_vlan", "srcvlan":
		if v, ok := parseUint16(value); ok {
			hint.srcVLAN = v
			hint.hasSrcVLAN = true
		}
	case "dst_vlan", "dstvlan":
		if v, ok := parseUint16(value); ok {
			hint.dstVLAN = v
			hint.hasDstVLAN = true
		}
	}
}

func parseMAC(value string) ([6]byte, bool) {
	hw, err := net.ParseMAC(value)
	if err != nil || len(hw) != 6 {
		return [6]byte{}, false
	}
	var mac [6]byte
	copy(mac[:], hw)
	return mac, true
}

func parseLegacyFlowHint(seed []byte) flowHint {
	text := strings.TrimSpace(string(seed))
	arrow := strings.Index(text, "->")
	if arrow < 0 {
		return flowHint{}
	}
	left := text[:arrow]
	right := text[arrow+2:]
	srcIP, srcPort, ok := splitIPPort(left)
	if !ok {
		return flowHint{}
	}
	dstIP, dstPort, ok := splitIPPort(right)
	if !ok {
		return flowHint{}
	}
	return flowHint{
		sourceIP:           srcIP,
		destinationIP:      dstIP,
		sourcePort:         srcPort,
		destinationPort:    dstPort,
		hasSourceIP:        true,
		hasDestinationIP:   true,
		hasSourcePort:      true,
		hasDestinationPort: true,
	}
}

func splitIPPort(value string) (uint32, uint16, bool) {
	colon := strings.LastIndexByte(value, ':')
	if colon <= 0 || colon == len(value)-1 {
		return 0, 0, false
	}
	ip, ok := parseIPv4(value[:colon])
	if !ok {
		return 0, 0, false
	}
	port, ok := parseUint16(value[colon+1:])
	if !ok {
		return 0, 0, false
	}
	return ip, port, true
}

func parseIPv4(value string) (uint32, bool) {
	parsed := net.ParseIP(value)
	if parsed == nil {
		return 0, false
	}
	v4 := parsed.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(v4), true
}

func parseUint8(value string) (uint8, bool) {
	v, err := strconv.ParseUint(value, 10, 8)
	if err != nil {
		return 0, false
	}
	return uint8(v), true
}

func parseUint16(value string) (uint16, bool) {
	v, err := strconv.ParseUint(value, 10, 16)
	if err != nil {
		return 0, false
	}
	return uint16(v), true
}

func parseUint32(value string) (uint32, bool) {
	v, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func parseProtocol(value string) (uint8, bool) {
	if v, err := strconv.ParseUint(value, 10, 8); err == nil {
		return uint8(v), true
	}
	switch strings.ToLower(value) {
	case "icmp":
		return 1, true
	case "igmp":
		return 2, true
	case "tcp":
		return 6, true
	case "udp":
		return 17, true
	case "gre":
		return 47, true
	case "esp":
		return 50, true
	case "ah":
		return 51, true
	case "icmpv6", "ipv6-icmp":
		return 58, true
	case "ospf":
		return 89, true
	case "sctp":
		return 132, true
	case "dccp":
		return 33, true
	}
	return 0, false
}

func parseTCPFlags(value string) (uint8, bool) {
	if v, err := strconv.ParseUint(value, 10, 8); err == nil {
		return uint8(v), true
	}
	var flags uint8
	any := false
	for _, part := range splitFlagTokens(value) {
		bit, ok := tcpFlagBit(part)
		if !ok {
			return 0, false
		}
		flags |= bit
		any = true
	}
	if !any {
		return 0, false
	}
	return flags, true
}

func splitFlagTokens(value string) []string {
	tokens := strings.FieldsFunc(value, func(r rune) bool {
		return r == '+' || r == ',' || r == '|'
	})
	for index, token := range tokens {
		tokens[index] = strings.TrimSpace(token)
	}
	return tokens
}

func tcpFlagBit(name string) (uint8, bool) {
	switch strings.ToUpper(name) {
	case "FIN":
		return 0x01, true
	case "SYN":
		return 0x02, true
	case "RST":
		return 0x04, true
	case "PSH":
		return 0x08, true
	case "ACK":
		return 0x10, true
	case "URG":
		return 0x20, true
	case "ECE":
		return 0x40, true
	case "CWR":
		return 0x80, true
	}
	return 0, false
}

func parseDirection(value string) (uint8, bool) {
	switch strings.ToLower(value) {
	case "0", "ingress", "in":
		return 0, true
	case "1", "egress", "out":
		return 1, true
	}
	return 0, false
}

func randomPrivateIPv4(r *rand.Rand) uint32 {
	switch r.Intn(3) {
	case 0:
		return packIPv4(10, byte(r.Intn(255)), byte(r.Intn(255)), byte(r.Intn(254)+1))
	case 1:
		return packIPv4(172, byte(16+r.Intn(16)), byte(r.Intn(255)), byte(r.Intn(254)+1))
	default:
		return packIPv4(192, 168, byte(r.Intn(255)), byte(r.Intn(254)+1))
	}
}

func randomICMPTypeCode(r *rand.Rand, proto uint8) uint16 {
	if proto == 58 {
		return [...]uint16{0x8000, 0x8100}[r.Intn(2)]
	}
	return [...]uint16{0x0800, 0x0000, 0x0303, 0x0b00}[r.Intn(4)]
}

func packIPv4(a, b, c, d byte) uint32 {
	return uint32(a)<<24 | uint32(b)<<16 | uint32(c)<<8 | uint32(d)
}

func randomTCPFlags(r *rand.Rand) byte {
	flags := []byte{
		0x10,
		0x10,
		0x18,
		0x18,
		0x02,
		0x12,
		0x11,
		0x14,
		0x04,
		0x19,
		0x30,
		0x10 | 0x40,
		0x02 | 0x40 | 0x80,
	}
	return flags[r.Intn(len(flags))]
}

func hash(seed []byte) uint32 {
	h := fnv.New32a()
	_, _ = h.Write(seed)
	return h.Sum32()
}
