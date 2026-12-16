package protocol

import (
	"encoding/binary"
	"math/rand"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
)

func TestParseFlowHintEmpty(t *testing.T) {
	hint := parseFlowHint(nil)
	if hint != (flowHint{}) {
		t.Fatalf("empty seed should produce zero hint, got %#v", hint)
	}
	hint = parseFlowHint([]byte("plain rendered text without markers"))
	if hint != (flowHint{}) {
		t.Fatalf("non-hint payload should produce zero hint, got %#v", hint)
	}
}

func TestParseFlowHintKeyValueAllFields(t *testing.T) {
	seed := []byte("src=10.1.2.3 dst=10.4.5.6 sport=443 dport=12345 proto=udp " +
		"flags=PSH+ACK bytes=4096 pkts=8 dir=egress tos=46 src_mask=24 dst_mask=16 " +
		"in_snmp=11 out_snmp=22 src_as=64600 dst_as=64700 next_hop=10.0.0.1")
	hint := parseFlowHint(seed)

	if !hint.hasSourceIP || hint.sourceIP != mustIP(t, "10.1.2.3") {
		t.Errorf("sourceIP = %d (set=%v), want %d", hint.sourceIP, hint.hasSourceIP, mustIP(t, "10.1.2.3"))
	}
	if !hint.hasDestinationIP || hint.destinationIP != mustIP(t, "10.4.5.6") {
		t.Errorf("destinationIP = %d (set=%v)", hint.destinationIP, hint.hasDestinationIP)
	}
	if !hint.hasNextHopIP || hint.nextHopIP != mustIP(t, "10.0.0.1") {
		t.Errorf("nextHopIP = %d (set=%v)", hint.nextHopIP, hint.hasNextHopIP)
	}
	if !hint.hasSourcePort || hint.sourcePort != 443 {
		t.Errorf("sourcePort = %d (set=%v), want 443", hint.sourcePort, hint.hasSourcePort)
	}
	if !hint.hasDestinationPort || hint.destinationPort != 12345 {
		t.Errorf("destinationPort = %d (set=%v), want 12345", hint.destinationPort, hint.hasDestinationPort)
	}
	if !hint.hasProtocol || hint.protocol != 17 {
		t.Errorf("protocol = %d (set=%v), want 17 (udp)", hint.protocol, hint.hasProtocol)
	}
	if !hint.hasTCPFlags || hint.tcpFlags != 0x18 {
		t.Errorf("tcpFlags = 0x%02x (set=%v), want 0x18 (PSH+ACK)", hint.tcpFlags, hint.hasTCPFlags)
	}
	if !hint.hasBytes || hint.bytes != 4096 {
		t.Errorf("bytes = %d (set=%v), want 4096", hint.bytes, hint.hasBytes)
	}
	if !hint.hasPackets || hint.packets != 8 {
		t.Errorf("packets = %d (set=%v), want 8", hint.packets, hint.hasPackets)
	}
	if !hint.hasDirection || hint.direction != 1 {
		t.Errorf("direction = %d (set=%v), want 1 (egress)", hint.direction, hint.hasDirection)
	}
	if !hint.hasTOS || hint.tos != 46 {
		t.Errorf("tos = %d (set=%v), want 46", hint.tos, hint.hasTOS)
	}
	if !hint.hasSrcMask || hint.srcMask != 24 {
		t.Errorf("srcMask = %d (set=%v), want 24", hint.srcMask, hint.hasSrcMask)
	}
	if !hint.hasDstMask || hint.dstMask != 16 {
		t.Errorf("dstMask = %d (set=%v), want 16", hint.dstMask, hint.hasDstMask)
	}
	if !hint.hasInputSNMP || hint.inputSNMP != 11 {
		t.Errorf("inputSNMP = %d (set=%v), want 11", hint.inputSNMP, hint.hasInputSNMP)
	}
	if !hint.hasOutputSNMP || hint.outputSNMP != 22 {
		t.Errorf("outputSNMP = %d (set=%v), want 22", hint.outputSNMP, hint.hasOutputSNMP)
	}
	if !hint.hasSrcAS || hint.srcAS != 64600 {
		t.Errorf("srcAS = %d (set=%v), want 64600", hint.srcAS, hint.hasSrcAS)
	}
	if !hint.hasDstAS || hint.dstAS != 64700 {
		t.Errorf("dstAS = %d (set=%v), want 64700", hint.dstAS, hint.hasDstAS)
	}
}

func TestParseFlowHintIgnoresJunkAndUnknownKeys(t *testing.T) {
	seed := []byte("src=not-an-ip dst=10.0.0.2 sport=99999 unknown=value flags=BOGUS bytes=abc proto=tcp")
	hint := parseFlowHint(seed)
	if hint.hasSourceIP {
		t.Errorf("invalid source ip should not set hint")
	}
	if !hint.hasDestinationIP {
		t.Errorf("valid destination ip should be parsed despite junk siblings")
	}
	if hint.hasSourcePort {
		t.Errorf("out-of-range sport should not set hint, got %d", hint.sourcePort)
	}
	if !hint.hasProtocol || hint.protocol != 6 {
		t.Errorf("protocol = %d (set=%v), want 6 (tcp)", hint.protocol, hint.hasProtocol)
	}
	if hint.hasTCPFlags {
		t.Errorf("BOGUS flag token should not set hint")
	}
	if hint.hasBytes {
		t.Errorf("non-numeric bytes should not set hint")
	}
}

func TestParseFlowHintLegacyShorthand(t *testing.T) {
	hint := parseFlowHint([]byte("10.1.1.1:5000->10.2.2.2:80"))
	if !hint.hasSourceIP || hint.sourceIP != mustIP(t, "10.1.1.1") {
		t.Errorf("legacy sourceIP = %d (set=%v)", hint.sourceIP, hint.hasSourceIP)
	}
	if !hint.hasDestinationIP || hint.destinationIP != mustIP(t, "10.2.2.2") {
		t.Errorf("legacy destinationIP = %d (set=%v)", hint.destinationIP, hint.hasDestinationIP)
	}
	if !hint.hasSourcePort || hint.sourcePort != 5000 {
		t.Errorf("legacy sourcePort = %d (set=%v)", hint.sourcePort, hint.hasSourcePort)
	}
	if !hint.hasDestinationPort || hint.destinationPort != 80 {
		t.Errorf("legacy destinationPort = %d (set=%v)", hint.destinationPort, hint.hasDestinationPort)
	}
	if hint.hasProtocol || hint.hasBytes {
		t.Errorf("legacy form must not populate fields beyond ip/port")
	}
}

func TestParseProtocolNamesAndNumbers(t *testing.T) {
	cases := map[string]uint8{
		"6": 6, "17": 17, "tcp": 6, "TCP": 6, "udp": 17,
		"icmp": 1, "sctp": 132, "dccp": 33, "icmpv6": 58,
	}
	for input, want := range cases {
		got, ok := parseProtocol(input)
		if !ok || got != want {
			t.Errorf("parseProtocol(%q) = (%d, %v), want (%d, true)", input, got, ok, want)
		}
	}
	if _, ok := parseProtocol("nope"); ok {
		t.Errorf("parseProtocol(\"nope\") should fail")
	}
}

func TestParseTCPFlagsCombinations(t *testing.T) {
	cases := map[string]uint8{
		"SYN":         0x02,
		"SYN+ACK":     0x12,
		"FIN,PSH,ACK": 0x19,
		"24":          24,
		"0":           0,
	}
	for input, want := range cases {
		got, ok := parseTCPFlags(input)
		if !ok || got != want {
			t.Errorf("parseTCPFlags(%q) = (0x%02x, %v), want (0x%02x, true)", input, got, ok, want)
		}
	}
	if _, ok := parseTCPFlags("BOGUS"); ok {
		t.Errorf("parseTCPFlags(\"BOGUS\") should fail")
	}
}

func TestNetFlowV5RecordHonoursHint(t *testing.T) {
	hint := flowHint{
		sourceIP: mustIP(t, "10.0.0.1"), hasSourceIP: true,
		destinationIP: mustIP(t, "10.0.0.2"), hasDestinationIP: true,
		nextHopIP: mustIP(t, "10.0.0.3"), hasNextHopIP: true,
		sourcePort: 1111, hasSourcePort: true,
		destinationPort: 2222, hasDestinationPort: true,
		protocol: 17, hasProtocol: true,
		tcpFlags: 0x12, hasTCPFlags: true,
		bytes: 9999, hasBytes: true,
		packets: 7, hasPackets: true,
		tos: 32, hasTOS: true,
		srcMask: 24, hasSrcMask: true,
		dstMask: 16, hasDstMask: true,
		inputSNMP: 11, hasInputSNMP: true,
		outputSNMP: 22, hasOutputSNMP: true,
		srcAS: 64600, hasSrcAS: true,
		dstAS: 64700, hasDstAS: true,
	}
	var rec [netflowV5RecordSize]byte
	r := rand.New(rand.NewSource(1))
	fillNetFlowV5Record(rec[:], r, 1000, hint, flowProfile{})

	assertUint32(t, "src", rec[0:4], mustIP(t, "10.0.0.1"))
	assertUint32(t, "dst", rec[4:8], mustIP(t, "10.0.0.2"))
	assertUint32(t, "next_hop", rec[8:12], mustIP(t, "10.0.0.3"))
	assertUint16(t, "input_snmp", rec[12:14], 11)
	assertUint16(t, "output_snmp", rec[14:16], 22)
	assertUint32(t, "packets", rec[16:20], 7)
	assertUint32(t, "bytes", rec[20:24], 9999)
	assertUint16(t, "src_port", rec[32:34], 1111)
	assertUint16(t, "dst_port", rec[34:36], 2222)
	if rec[36] != 0 {
		t.Errorf("pad1 = %d, want 0", rec[36])
	}
	if rec[37] != 0x12 {
		t.Errorf("tcp_flags = 0x%02x, want 0x12", rec[37])
	}
	if rec[38] != 17 {
		t.Errorf("protocol = %d, want 17", rec[38])
	}
	if rec[39] != 32 {
		t.Errorf("tos = %d, want 32", rec[39])
	}
	assertUint16(t, "src_as", rec[40:42], 64600)
	assertUint16(t, "dst_as", rec[42:44], 64700)
	if rec[44] != 24 {
		t.Errorf("src_mask = %d, want 24", rec[44])
	}
	if rec[45] != 16 {
		t.Errorf("dst_mask = %d, want 16", rec[45])
	}
}

func TestNetFlowV5RecordRandomFallback(t *testing.T) {
	var rec [netflowV5RecordSize]byte
	r := rand.New(rand.NewSource(42))
	fillNetFlowV5Record(rec[:], r, 5000, flowHint{}, flowProfile{})
	if rec[38] != 6 {
		t.Errorf("protocol fallback = %d, want 6 (TCP)", rec[38])
	}
	if rec[39] != 0 {
		t.Errorf("tos fallback = %d, want 0", rec[39])
	}
}

func TestNetFlowV9RecordHonoursHint(t *testing.T) {
	hint := flowHint{
		sourceIP: mustIP(t, "192.168.1.10"), hasSourceIP: true,
		destinationIP: mustIP(t, "192.168.1.20"), hasDestinationIP: true,
		nextHopIP: mustIP(t, "192.168.1.1"), hasNextHopIP: true,
		sourcePort: 5000, hasSourcePort: true,
		destinationPort: 80, hasDestinationPort: true,
		protocol: 6, hasProtocol: true,
		tcpFlags: 0x18, hasTCPFlags: true,
		tos:       46,
		hasTOS:    true,
		direction: 1, hasDirection: true,
		bytes: 1500, hasBytes: true,
		packets: 3, hasPackets: true,
		inputSNMP: 5, hasInputSNMP: true,
		outputSNMP: 9, hasOutputSNMP: true,
		srcAS: 64512, hasSrcAS: true,
		dstAS: 64513, hasDstAS: true,
		srcMask: 24, hasSrcMask: true,
		dstMask: 24, hasDstMask: true,
	}
	var rec [netflowRecordSize]byte
	r := rand.New(rand.NewSource(1))
	fillNetFlowRecord(rec[:], r, 1000, hint, flowProfile{})

	assertUint32(t, "src", rec[0:4], mustIP(t, "192.168.1.10"))
	assertUint32(t, "dst", rec[4:8], mustIP(t, "192.168.1.20"))
	assertUint32(t, "next_hop", rec[8:12], mustIP(t, "192.168.1.1"))
	assertUint16(t, "src_port", rec[12:14], 5000)
	assertUint16(t, "dst_port", rec[14:16], 80)
	if rec[16] != 6 {
		t.Errorf("protocol = %d, want 6", rec[16])
	}
	if rec[17] != 0x18 {
		t.Errorf("tcp_flags = 0x%02x, want 0x18", rec[17])
	}
	if rec[18] != 46 {
		t.Errorf("tos = %d, want 46", rec[18])
	}
	if rec[19] != 4 {
		t.Errorf("ip_protocol_version = %d, want 4", rec[19])
	}
	if rec[20] != 1 {
		t.Errorf("direction = %d, want 1", rec[20])
	}
	assertUint32(t, "bytes", rec[21:25], 1500)
	assertUint32(t, "packets", rec[25:29], 3)
	assertUint16(t, "input_snmp", rec[37:39], 5)
	assertUint16(t, "output_snmp", rec[39:41], 9)
	assertUint16(t, "src_as", rec[41:43], 64512)
	assertUint16(t, "dst_as", rec[43:45], 64513)
	if rec[45] != 24 {
		t.Errorf("src_mask = %d, want 24", rec[45])
	}
	if rec[46] != 24 {
		t.Errorf("dst_mask = %d, want 24", rec[46])
	}
}

func TestParseFlowHintMACAndVLAN(t *testing.T) {
	seed := []byte("src_mac=00:11:22:33:44:55 dst_mac=AA-BB-CC-DD-EE-FF vlan=120 dst_vlan=200")
	hint := parseFlowHint(seed)
	want := [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}
	if !hint.hasSrcMAC || hint.srcMAC != want {
		t.Errorf("srcMAC = %v (set=%v), want %v", hint.srcMAC, hint.hasSrcMAC, want)
	}
	want = [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	if !hint.hasDstMAC || hint.dstMAC != want {
		t.Errorf("dstMAC = %v (set=%v), want %v", hint.dstMAC, hint.hasDstMAC, want)
	}
	if !hint.hasSrcVLAN || hint.srcVLAN != 120 {
		t.Errorf("srcVLAN = %d (set=%v), want 120", hint.srcVLAN, hint.hasSrcVLAN)
	}
	if !hint.hasDstVLAN || hint.dstVLAN != 200 {
		t.Errorf("dstVLAN = %d (set=%v), want 200", hint.dstVLAN, hint.hasDstVLAN)
	}
	if _, ok := parseMAC("not-a-mac"); ok {
		t.Errorf("parseMAC should fail for junk")
	}
}

func TestNetFlowRecordWritesMACAndVLAN(t *testing.T) {
	hint := flowHint{
		srcMAC: [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, hasSrcMAC: true,
		dstMAC: [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}, hasDstMAC: true,
		srcVLAN: 120, hasSrcVLAN: true,
		dstVLAN: 200, hasDstVLAN: true,
	}
	var rec [netflowRecordSize]byte
	r := rand.New(rand.NewSource(1))
	fillNetFlowRecord(rec[:], r, 1000, hint, flowProfile{})

	if [6]byte(rec[47:53]) != hint.srcMAC {
		t.Errorf("src_mac = %v, want %v", rec[47:53], hint.srcMAC)
	}
	if [6]byte(rec[53:59]) != hint.dstMAC {
		t.Errorf("dst_mac = %v, want %v", rec[53:59], hint.dstMAC)
	}
	assertUint16(t, "src_vlan", rec[59:61], 120)
	assertUint16(t, "dst_vlan", rec[61:63], 200)
}

func TestNetFlowTemplateAdvertisesNewFields(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setID uint16
	}{
		{"v9", 0},
		{"v10", 2},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			var buf [netflowTemplateSetSize]byte
			writeNetFlowTemplateSet(buf[:], tc.setID, 256)

			gotSetID := binary.BigEndian.Uint16(buf[0:2])
			if gotSetID != tc.setID {
				t.Errorf("setID = %d, want %d", gotSetID, tc.setID)
			}
			templateID := binary.BigEndian.Uint16(buf[4:6])
			if templateID != 256 {
				t.Errorf("templateID = %d, want 256", templateID)
			}
			fieldCount := binary.BigEndian.Uint16(buf[6:8])
			if int(fieldCount) != netflowTemplateFieldCnt {
				t.Errorf("fieldCount = %d, want %d", fieldCount, netflowTemplateFieldCnt)
			}

			want := map[uint16]uint16{
				15: 4,
				5:  1,
				60: 1,
				61: 1,
			}
			for index := 0; index < int(fieldCount); index++ {
				base := 8 + index*4
				typ := binary.BigEndian.Uint16(buf[base : base+2])
				length := binary.BigEndian.Uint16(buf[base+2 : base+4])
				if expected, ok := want[typ]; ok {
					if length != expected {
						t.Errorf("field %d length = %d, want %d", typ, length, expected)
					}
					delete(want, typ)
				}
			}
			if len(want) != 0 {
				t.Errorf("template missing fields: %v", want)
			}
		})
	}
}

func TestPacketV10HeaderLayout(t *testing.T) {
	sender := newBenchSender(10)
	pkt, err := sender.packet(3, []byte("plain"))
	if err != nil {
		t.Fatalf("packet error: %v", err)
	}
	if v := binary.BigEndian.Uint16(pkt[0:2]); v != 10 {
		t.Errorf("version = %d, want 10", v)
	}
	if length := binary.BigEndian.Uint16(pkt[2:4]); int(length) != len(pkt) {
		t.Errorf("length = %d, want %d", length, len(pkt))
	}

	templateSetID := binary.BigEndian.Uint16(pkt[netflowV10HeaderSize : netflowV10HeaderSize+2])
	if templateSetID != 2 {
		t.Errorf("template setID = %d, want 2", templateSetID)
	}
}

func TestPacketV5VersionHeader(t *testing.T) {
	sender := newBenchSender(5)
	pkt, err := sender.packet(2, nil)
	if err != nil {
		t.Fatalf("packet error: %v", err)
	}
	if v := binary.BigEndian.Uint16(pkt[0:2]); v != 5 {
		t.Errorf("version = %d, want 5", v)
	}
	if c := binary.BigEndian.Uint16(pkt[2:4]); c != 2 {
		t.Errorf("count = %d, want 2", c)
	}
	if len(pkt) != 24+2*netflowV5RecordSize {
		t.Errorf("packet len = %d, want %d", len(pkt), 24+2*netflowV5RecordSize)
	}
}

func TestPacketV9VersionHeader(t *testing.T) {
	sender := newBenchSender(9)
	pkt, err := sender.packet(2, nil)
	if err != nil {
		t.Fatalf("packet error: %v", err)
	}
	if v := binary.BigEndian.Uint16(pkt[0:2]); v != 9 {
		t.Errorf("version = %d, want 9", v)
	}

	templateSetID := binary.BigEndian.Uint16(pkt[netflowV9HeaderSize : netflowV9HeaderSize+2])
	if templateSetID != 0 {
		t.Errorf("template setID = %d, want 0", templateSetID)
	}
}

func TestPacketUnsupportedVersion(t *testing.T) {
	sender := &NetFlowSender{config: config.NetFlowConfig{Version: 7, TemplateInterval: 20}, bootTime: time.Now()}
	if _, err := sender.packet(1, nil); err == nil {
		t.Fatalf("expected error for unsupported version")
	}
}

func TestParseFlowHintFastPathSkipsNonHints(t *testing.T) {
	if looksLikeHint([]byte("2026-05-07T12:00:00Z host application: started")) {
		t.Fatalf("plain log line should not look like a hint")
	}
	if !looksLikeHint([]byte("src=1.1.1.1")) {
		t.Fatalf("k=v payload should look like a hint")
	}
	if !looksLikeHint([]byte("1.1.1.1:80->2.2.2.2:443")) {
		t.Fatalf("legacy form should look like a hint")
	}
}

func mustIP(t *testing.T, value string) uint32 {
	t.Helper()
	ip, ok := parseIPv4(value)
	if !ok {
		t.Fatalf("parseIPv4(%q) failed", value)
	}
	return ip
}

func assertUint32(t *testing.T, label string, b []byte, want uint32) {
	t.Helper()
	got := binary.BigEndian.Uint32(b)
	if got != want {
		t.Errorf("%s = %d, want %d", label, got, want)
	}
}

func assertUint16(t *testing.T, label string, b []byte, want uint16) {
	t.Helper()
	got := binary.BigEndian.Uint16(b)
	if got != want {
		t.Errorf("%s = %d, want %d", label, got, want)
	}
}

func newBenchSender(version int) *NetFlowSender {
	return &NetFlowSender{
		config: config.NetFlowConfig{
			Version:          version,
			TemplateInterval: 20,
			TemplateID:       256,
		},
		bootTime: time.Now().Add(-time.Hour),
	}
}

func benchmarkPacket(b *testing.B, sender *NetFlowSender, seed []byte) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, err := sender.packet(30, seed)
		if err != nil {
			b.Fatalf("packet error: %v", err)
		}
	}
}

func BenchmarkNetFlowPacketV5NoHint(b *testing.B) {
	benchmarkPacket(b, newBenchSender(5), []byte("plain rendered payload without hint markers"))
}

func BenchmarkNetFlowPacketV5WithHint(b *testing.B) {
	seed := []byte("src=10.0.0.1 dst=10.0.0.2 sport=443 dport=12345 proto=tcp flags=PSH+ACK bytes=1500 pkts=2")
	benchmarkPacket(b, newBenchSender(5), seed)
}

func BenchmarkNetFlowPacketV9NoHint(b *testing.B) {
	benchmarkPacket(b, newBenchSender(9), []byte("plain rendered payload without hint markers"))
}

func BenchmarkNetFlowPacketV9WithHint(b *testing.B) {
	seed := []byte("src=10.0.0.1 dst=10.0.0.2 sport=443 dport=12345 proto=tcp flags=PSH+ACK bytes=1500 pkts=2")
	benchmarkPacket(b, newBenchSender(9), seed)
}

func BenchmarkNetFlowPacketV10NoHint(b *testing.B) {
	benchmarkPacket(b, newBenchSender(10), []byte("plain rendered payload without hint markers"))
}

func BenchmarkNetFlowPacketV10WithHint(b *testing.B) {
	seed := []byte("src=10.0.0.1 dst=10.0.0.2 sport=443 dport=12345 proto=tcp flags=PSH+ACK bytes=1500 pkts=2")
	benchmarkPacket(b, newBenchSender(10), seed)
}

func BenchmarkParseFlowHintNonMatching(b *testing.B) {
	seed := []byte("application emitted a structured log entry without any flow markers")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = parseFlowHint(seed)
	}
}

func BenchmarkParseFlowHintKeyValue(b *testing.B) {
	seed := []byte("src=10.0.0.1 dst=10.0.0.2 sport=443 dport=12345 proto=tcp flags=PSH+ACK bytes=1500 pkts=2")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = parseFlowHint(seed)
	}
}

func TestPreviewNetFlowUsesFiltersWithoutDialing(t *testing.T) {
	target := config.TargetConfig{
		Protocol:   "netflow",
		Transport:  "udp",
		Target:     "collector.invalid:2055",
		SourcePort: 6212,
		NetFlow: config.NetFlowConfig{
			Version:          9,
			TemplateID:       256,
			TemplateInterval: 20,
			SrcSubnets:       []string{"10.20.1.5"},
			DstSubnets:       []string{"10.10.1.2"},
			DstPorts:         []uint16{443},
			Protocols:        []string{"udp"},
		},
	}

	payload, wireBytes, err := PreviewNetFlow(target, nil)
	if err != nil {
		t.Fatalf("PreviewNetFlow() error = %v", err)
	}
	if wireBytes != 192 {
		t.Fatalf("wire bytes = %d, want 192", wireBytes)
	}
	for _, expected := range []string{
		"NetFlow v9\n",
		"destination: collector.invalid:2055\n",
		"exporter_source_port: 6212\n",
		"packet_bytes: 192\n",
		"template_id: 256\n",
		"template_included: true\n",
		"  source_ip: 10.20.1.5\n",
		"  destination_ip: 10.10.1.2\n",
		"  destination_port: 443\n",
		"  protocol: 17\n",
		"hex:\n",
		"00 09 00 02",
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("preview does not contain %q:\n%s", expected, payload)
		}
	}
}

func TestPreviewNetFlowPacketSizes(t *testing.T) {
	for _, tc := range []struct {
		version int
		want    int
	}{
		{version: 5, want: 72},
		{version: 9, want: 192},
		{version: 10, want: 188},
	} {
		target := config.TargetConfig{
			Target: "collector.invalid:2055",
			NetFlow: config.NetFlowConfig{
				Version:          tc.version,
				TemplateID:       256,
				TemplateInterval: 20,
			},
		}
		_, wireBytes, err := PreviewNetFlow(target, nil)
		if err != nil {
			t.Fatalf("PreviewNetFlow(v%d) error = %v", tc.version, err)
		}
		if wireBytes != tc.want {
			t.Fatalf("PreviewNetFlow(v%d) wire bytes = %d, want %d", tc.version, wireBytes, tc.want)
		}
	}
}
