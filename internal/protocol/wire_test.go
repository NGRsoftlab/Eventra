package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"net"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
)

type wireCapture struct {
	frames [][]byte
	failAt int
}

func (c *wireCapture) WriteFrame(frame []byte) error {
	if c.failAt > 0 && len(c.frames)+1 == c.failAt {
		return errors.New("sink full")
	}
	c.frames = append(c.frames, bytes.Clone(frame))
	return nil
}

type wireParsed struct {
	dstMAC, srcMAC [6]byte
	vlan           uint16
	srcIP, dstIP   [4]byte
	ipID           uint16
	ttl            uint8
	tos            uint8
	proto          uint8
	df             bool
	srcPort        uint16
	dstPort        uint16
	seq, ack       uint32
	flags          uint8
	window         uint16
	options        []byte
	payload        []byte
}

func foldSum(data []byte, sum uint32) uint32 {
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(data[i])<<8 | uint32(data[i+1])
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum >> 16) + (sum & 0xffff)
	}
	return sum
}

func parseWireFrame(t *testing.T, frame []byte) wireParsed {
	t.Helper()
	if len(frame) < wireMinFrameSize {
		t.Fatalf("frame is %d bytes, ethernet minimum is %d", len(frame), wireMinFrameSize)
	}
	var p wireParsed
	copy(p.dstMAC[:], frame[0:6])
	copy(p.srcMAC[:], frame[6:12])
	offset := 12
	etherType := binary.BigEndian.Uint16(frame[offset:])
	if etherType == 0x8100 {
		p.vlan = binary.BigEndian.Uint16(frame[offset+2:]) & 0x0fff
		offset += 4
		etherType = binary.BigEndian.Uint16(frame[offset:])
	}
	if etherType != 0x0800 {
		t.Fatalf("ethertype = %#x, want ipv4", etherType)
	}
	ip := frame[offset+2:]
	if ip[0] != 0x45 {
		t.Fatalf("ip version/ihl = %#x", ip[0])
	}
	total := int(binary.BigEndian.Uint16(ip[2:]))
	if total > len(ip) {
		t.Fatalf("ip total length %d beyond frame %d", total, len(ip))
	}
	if foldSum(ip[:20], 0) != 0xffff {
		t.Fatal("ip header checksum is wrong")
	}
	p.proto = ip[9]
	p.tos = ip[1]
	p.ipID = binary.BigEndian.Uint16(ip[4:])
	p.df = binary.BigEndian.Uint16(ip[6:])&0x4000 != 0
	p.ttl = ip[8]
	copy(p.srcIP[:], ip[12:16])
	copy(p.dstIP[:], ip[16:20])

	tcp := ip[20:total]
	if p.proto == wireIPProtoICMP {
		if len(tcp) < wireICMPHeaderSize {
			t.Fatalf("icmp packet of %d bytes", len(tcp))
		}
		if foldSum(tcp, 0) != 0xffff {
			t.Fatal("icmp checksum is wrong")
		}
		p.payload = tcp
		return p
	}
	pseudo := make([]byte, 0, 12)
	pseudo = append(pseudo, p.srcIP[:]...)
	pseudo = append(pseudo, p.dstIP[:]...)
	pseudo = append(pseudo, 0, p.proto, byte(len(tcp)>>8), byte(len(tcp)))
	if foldSum(tcp, foldSum(pseudo, 0)) != 0xffff {
		t.Fatalf("checksum of ip protocol %d is wrong", p.proto)
	}
	if p.proto == 17 {
		if int(binary.BigEndian.Uint16(tcp[4:])) != len(tcp) {
			t.Fatalf("udp length = %d, want %d", binary.BigEndian.Uint16(tcp[4:]), len(tcp))
		}
		p.srcPort = binary.BigEndian.Uint16(tcp[0:])
		p.dstPort = binary.BigEndian.Uint16(tcp[2:])
		p.payload = tcp[8:]
		return p
	}
	if p.proto != 6 {
		t.Fatalf("ip protocol = %d, want tcp or udp", p.proto)
	}
	p.srcPort = binary.BigEndian.Uint16(tcp[0:])
	p.dstPort = binary.BigEndian.Uint16(tcp[2:])
	p.seq = binary.BigEndian.Uint32(tcp[4:])
	p.ack = binary.BigEndian.Uint32(tcp[8:])
	headerLen := int(tcp[12]>>4) * 4
	p.flags = tcp[13]
	p.window = binary.BigEndian.Uint16(tcp[14:])
	p.options = tcp[20:headerLen]
	p.payload = tcp[headerLen:]
	return p
}

func testWireFlow() wireFlow {
	return wireFlow{
		client:  wireEndpoint{ip: [4]byte{10, 20, 30, 40}, port: 51515},
		server:  wireEndpoint{ip: [4]byte{93, 184, 216, 34}, port: 25},
		gateway: [6]byte{0x02, 0, 0, 0, 0, 1},
	}
}

func TestWireSessionHandshakeTransferAndClose(t *testing.T) {
	flow := testWireFlow()
	flow.mss = 100
	request := []byte(strings.Repeat("A", 250))
	response := []byte("250 ok\r\n")
	sink := &wireCapture{}
	if err := writeWireSession(sink, flow, []wireTurn{{fromClient: true, data: request}, {data: response}}, rand.New(rand.NewSource(7))); err != nil {
		t.Fatalf("writeWireSession() error = %v", err)
	}

	frames := make([]wireParsed, len(sink.frames))
	for i, raw := range sink.frames {
		frames[i] = parseWireFrame(t, raw)
	}
	clientMAC := [6]byte{0x02, 0x00, 10, 20, 30, 40}
	isClient := func(p wireParsed) bool { return p.srcIP == flow.client.ip }
	for i, p := range frames {
		if isClient(p) {
			if p.srcMAC != clientMAC || p.dstMAC != flow.gateway || p.dstIP != flow.server.ip ||
				p.srcPort != 51515 || p.dstPort != 25 || p.ttl != wireClientTTL {
				t.Fatalf("frame %d client addressing = %+v", i, p)
			}
		} else if p.srcMAC != flow.gateway || p.dstMAC != clientMAC || p.srcIP != flow.server.ip ||
			p.srcPort != 25 || p.dstPort != 51515 || p.ttl != wireServerTTL {
			t.Fatalf("frame %d server addressing = %+v", i, p)
		}
		if !p.df {
			t.Fatalf("frame %d without DF", i)
		}
		if len(p.payload) > flow.mss {
			t.Fatalf("frame %d payload %d exceeds mss %d", i, len(p.payload), flow.mss)
		}
	}

	syn, synAck, ack := frames[0], frames[1], frames[2]
	if !isClient(syn) || syn.flags != wireTCPFlagSYN || !bytes.Equal(syn.options, []byte{2, 4, 0, 100}) {
		t.Fatalf("syn = %+v", syn)
	}
	if isClient(synAck) || synAck.flags != wireTCPFlagSYN|wireTCPFlagACK || synAck.ack != syn.seq+1 {
		t.Fatalf("syn-ack = %+v", synAck)
	}
	if !isClient(ack) || ack.flags != wireTCPFlagACK || ack.seq != syn.seq+1 || ack.ack != synAck.seq+1 {
		t.Fatalf("handshake ack = %+v", ack)
	}

	streams := map[bool][]byte{}
	nextSeq := map[bool]uint32{true: syn.seq + 1, false: synAck.seq + 1}
	lastIPID := map[bool]uint16{true: syn.ipID - 1, false: synAck.ipID - 1}
	for i, p := range frames {
		side := isClient(p)
		if p.ipID != lastIPID[side]+1 {
			t.Fatalf("frame %d ip id %d, want %d", i, p.ipID, lastIPID[side]+1)
		}
		lastIPID[side] = p.ipID
		if i >= 2 && p.flags&wireTCPFlagACK == 0 {
			t.Fatalf("frame %d without ACK", i)
		}
		if i < 2 {
			continue
		}
		if p.seq != nextSeq[side] {
			t.Fatalf("frame %d seq %d, want %d", i, p.seq, nextSeq[side])
		}
		if p.ack > nextSeq[!side] {
			t.Fatalf("frame %d acks %d beyond peer seq %d", i, p.ack, nextSeq[!side])
		}
		streams[side] = append(streams[side], p.payload...)
		nextSeq[side] += uint32(len(p.payload))
		if p.flags&wireTCPFlagFIN != 0 {
			nextSeq[side]++
		}
	}
	if !bytes.Equal(streams[true], request) || !bytes.Equal(streams[false], response) {
		t.Fatalf("reassembled client=%q server=%q", streams[true], streams[false])
	}

	var dataFlags []uint8
	acksAfterRequest := 0
	for _, p := range frames[3:] {
		if isClient(p) && len(p.payload) > 0 {
			dataFlags = append(dataFlags, p.flags)
		}
		if !isClient(p) && len(p.payload) == 0 && p.flags == wireTCPFlagACK {
			acksAfterRequest++
		}
	}
	if len(dataFlags) != 3 || dataFlags[0] != wireTCPFlagACK || dataFlags[2] != wireTCPFlagACK|wireTCPFlagPSH {
		t.Fatalf("client data flags = %v, want 3 segments with PSH on the last", dataFlags)
	}
	if acksAfterRequest != 2 {
		t.Fatalf("server acks for request = %d, want 2 (every second segment and the last)", acksAfterRequest)
	}

	n := len(frames)
	finClient, finServer, lastAck := frames[n-3], frames[n-2], frames[n-1]
	if !isClient(finClient) || finClient.flags != wireTCPFlagFIN|wireTCPFlagACK {
		t.Fatalf("client fin = %+v", finClient)
	}
	if isClient(finServer) || finServer.flags != wireTCPFlagFIN|wireTCPFlagACK || finServer.ack != finClient.seq+1 {
		t.Fatalf("server fin = %+v", finServer)
	}
	if !isClient(lastAck) || lastAck.flags != wireTCPFlagACK || lastAck.ack != finServer.seq+1 || lastAck.seq != finClient.seq+1 {
		t.Fatalf("last ack = %+v", lastAck)
	}
}

func TestWireFrameVLANAndPadding(t *testing.T) {
	flow := testWireFlow()
	flow.vlan = 4093
	sink := &wireCapture{}
	if err := writeWireSession(sink, flow, nil, rand.New(rand.NewSource(1))); err != nil {
		t.Fatalf("writeWireSession() error = %v", err)
	}
	if len(sink.frames) != 6 {
		t.Fatalf("frames = %d, want handshake and close only", len(sink.frames))
	}
	for i, raw := range sink.frames {
		if len(raw) < wireMinFrameSize {
			t.Fatalf("frame %d is %d bytes, not padded", i, len(raw))
		}
		if got := parseWireFrame(t, raw).vlan; got != 4093 {
			t.Fatalf("frame %d vlan = %d", i, got)
		}
	}
}

func TestWireChecksumOddPayload(t *testing.T) {
	flow := testWireFlow()
	sink := &wireCapture{}
	if err := writeWireSession(sink, flow, []wireTurn{{fromClient: true, data: []byte("odd")}}, rand.New(rand.NewSource(3))); err != nil {
		t.Fatalf("writeWireSession() error = %v", err)
	}
	if got := parseWireFrame(t, sink.frames[3]).payload; string(got) != "odd" {
		t.Fatalf("payload = %q", got)
	}
}

func TestWireSessionDefaultsAndErrors(t *testing.T) {
	flow := testWireFlow()
	sink := &wireCapture{}
	if err := writeWireSession(sink, flow, []wireTurn{{fromClient: true, data: make([]byte, 3000)}}, rand.New(rand.NewSource(5))); err != nil {
		t.Fatalf("writeWireSession() error = %v", err)
	}
	if got := parseWireFrame(t, sink.frames[0]).options; !bytes.Equal(got, []byte{2, 4, 0x05, 0xb4}) {
		t.Fatalf("default mss option = %v, want 1460", got)
	}
	if got := len(parseWireFrame(t, sink.frames[3]).payload); got != wireDefaultMSS {
		t.Fatalf("first segment = %d bytes, want %d", got, wireDefaultMSS)
	}

	flow.mss = 10
	if err := writeWireSession(&wireCapture{}, flow, nil, rand.New(rand.NewSource(5))); err == nil {
		t.Fatal("writeWireSession() accepted mss 10")
	}

	flow.mss = 0
	failing := &wireCapture{failAt: 4}
	err := writeWireSession(failing, flow, []wireTurn{{fromClient: true, data: []byte("x")}}, rand.New(rand.NewSource(5)))
	if err == nil || len(failing.frames) != 3 {
		t.Fatalf("writeWireSession() error = %v after %d frames, want sink error at frame 4", err, len(failing.frames))
	}
}

func TestWirePCAPWriter(t *testing.T) {
	var out bytes.Buffer
	ts := time.Unix(1_800_000_000, 123_456_789)
	writer, err := newWirePCAPWriter(&out, func() time.Time { return ts })
	if err != nil {
		t.Fatalf("newWirePCAPWriter() error = %v", err)
	}
	sink := &wireCapture{}
	if err := writeWireSession(sink, testWireFlow(), []wireTurn{{fromClient: true, data: []byte("hello")}}, rand.New(rand.NewSource(9))); err != nil {
		t.Fatalf("writeWireSession() error = %v", err)
	}
	for _, frame := range sink.frames {
		if err := writer.WriteFrame(frame); err != nil {
			t.Fatalf("WriteFrame() error = %v", err)
		}
	}

	data := out.Bytes()
	if !bytes.Equal(data[:4], []byte{0xd4, 0xc3, 0xb2, 0xa1}) {
		t.Fatalf("magic = % x", data[:4])
	}
	if binary.LittleEndian.Uint16(data[4:]) != 2 || binary.LittleEndian.Uint16(data[6:]) != 4 ||
		binary.LittleEndian.Uint32(data[20:]) != 1 {
		t.Fatalf("global header = % x", data[:24])
	}
	offset := 24
	for i, frame := range sink.frames {
		record := data[offset:]
		if binary.LittleEndian.Uint32(record[0:]) != 1_800_000_000 || binary.LittleEndian.Uint32(record[4:]) != 123_456 {
			t.Fatalf("record %d timestamp = % x", i, record[:8])
		}
		size := int(binary.LittleEndian.Uint32(record[8:]))
		if size != len(frame) || binary.LittleEndian.Uint32(record[12:]) != uint32(size) {
			t.Fatalf("record %d length = %d, want %d", i, size, len(frame))
		}
		if !bytes.Equal(record[16:16+size], frame) {
			t.Fatalf("record %d body differs", i)
		}
		offset += 16 + size
	}
	if offset != len(data) {
		t.Fatalf("pcap has %d trailing bytes", len(data)-offset)
	}
}

func TestParseWireEnvelope(t *testing.T) {
	payload := "@client: 10.1.2.3\r\n@Server: 198.51.100.25:2525\n@mail-from: Иванов <ivanov@corp.example.ru>\n@rcpt-to: partner@gmail.com, Boss <boss@example.ru>\n@rcpt-to: audit@example.ru\nFrom: ivanov@corp.example.ru\n\nbody"
	envelope, rest, err := parseWireEnvelope([]byte(payload))
	if err != nil {
		t.Fatalf("parseWireEnvelope() error = %v", err)
	}
	if string(rest) != "From: ivanov@corp.example.ru\n\nbody" {
		t.Fatalf("rest = %q", rest)
	}
	if envelope.client == nil || envelope.client.ip != [4]byte{10, 1, 2, 3} || envelope.client.port != 0 {
		t.Fatalf("client = %+v", envelope.client)
	}
	if envelope.server == nil || envelope.server.ip != [4]byte{198, 51, 100, 25} || envelope.server.port != 2525 {
		t.Fatalf("server = %+v", envelope.server)
	}
	if envelope.mailFrom != "ivanov@corp.example.ru" {
		t.Fatalf("mailFrom = %q", envelope.mailFrom)
	}
	if strings.Join(envelope.rcptTo, ",") != "partner@gmail.com,boss@example.ru,audit@example.ru" {
		t.Fatalf("rcptTo = %v", envelope.rcptTo)
	}
}

func TestParseWireEnvelopeLeavesPlainMessages(t *testing.T) {
	for _, payload := range []string{
		"POST /upload HTTP/1.1\nHost: a\n\nx",
		"@channel hello there",
		"",
		"text\n@client: 10.0.0.1",
	} {
		envelope, rest, err := parseWireEnvelope([]byte(payload))
		if err != nil || string(rest) != payload || envelope.client != nil {
			t.Fatalf("parseWireEnvelope(%q) = %+v, %q, %v", payload, envelope, rest, err)
		}
	}
	envelope, rest, err := parseWireEnvelope([]byte("@client: 10.0.0.1"))
	if err != nil || len(rest) != 0 || envelope.client == nil {
		t.Fatalf("envelope only = %+v, %q, %v", envelope, rest, err)
	}
}

func TestParseWireEnvelopeRejectsBadLines(t *testing.T) {
	for _, payload := range []string{
		"@cliant: 10.0.0.1\nbody",
		"@client: mail.example.ru\nbody",
		"@client: ::1\nbody",
		"@server: 10.0.0.1:0\nbody",
		"@server: 10.0.0.1:http\nbody",
		"@mail-from: not an address\nbody",
		"@rcpt-to:\nbody",
	} {
		if _, _, err := parseWireEnvelope([]byte(payload)); err == nil {
			t.Fatalf("parseWireEnvelope(%q) error = nil", payload)
		}
	}
}

func TestWireHTTPTurnsKeepsTemplateRequest(t *testing.T) {
	turns := wireHTTPTurns([]byte("POST /compose/send HTTP/1.1\nHost: mail.example.ru\nContent-Length: 1\nTransfer-Encoding: chunked\n\nto=partner&text=secret"), "93.184.216.34")
	if len(turns) != 2 || !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("turns = %+v", turns)
	}
	want := "POST /compose/send HTTP/1.1\r\nHost: mail.example.ru\r\nContent-Length: 22\r\n\r\nto=partner&text=secret"
	if string(turns[0].data) != want {
		t.Fatalf("request = %q, want %q", turns[0].data, want)
	}
	if !strings.HasPrefix(string(turns[1].data), "HTTP/1.1 200 OK\r\n") {
		t.Fatalf("response = %q", turns[1].data)
	}
}

func TestWireHTTPTurnsAddsHostAndWrapsPlainEvents(t *testing.T) {
	turns := wireHTTPTurns([]byte("GET /search?q=resume HTTP/1.1\n"), "93.184.216.34")
	if want := "GET /search?q=resume HTTP/1.1\r\nHost: 93.184.216.34\r\n\r\n"; string(turns[0].data) != want {
		t.Fatalf("request = %q, want %q", turns[0].data, want)
	}

	turns = wireHTTPTurns([]byte("CEF:0|epsgen|passport 4510 123456"), "93.184.216.34")
	want := "POST /upload HTTP/1.1\r\nHost: 93.184.216.34\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: 33\r\n\r\nCEF:0|epsgen|passport 4510 123456"
	if string(turns[0].data) != want {
		t.Fatalf("request = %q, want %q", turns[0].data, want)
	}
}

type wireFakeLink struct {
	wireCapture
	mtu    int
	closed bool
}

func (l *wireFakeLink) MTU() int     { return l.mtu }
func (l *wireFakeLink) Close() error { l.closed = true; return nil }

func withWireLink(t *testing.T, link *wireFakeLink) {
	t.Helper()
	previous := openWireLink
	openWireLink = func(name string) (wireLink, error) {
		if name != "ens224" {
			return nil, errors.New("no such interface " + name)
		}
		return link, nil
	}
	t.Cleanup(func() { openWireLink = previous })
}

func testWireTarget() config.TargetConfig {
	return config.TargetConfig{
		Protocol: "wire",
		Target:   "198.51.100.10:80",
		Wire:     config.WireConfig{Interface: "ens224", ClientSubnets: []string{"172.16.5.0/24"}, VLAN: 30},
	}
}

func TestWireSenderWritesOneSessionPerEvent(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("GET /a HTTP/1.1\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	first := parseWireFrame(t, link.frames[0])
	if first.flags != wireTCPFlagSYN || first.vlan != 30 || first.dstIP != [4]byte{198, 51, 100, 10} || first.dstPort != 80 {
		t.Fatalf("first frame = %+v", first)
	}
	if first.srcIP[0] != 172 || first.srcIP[1] != 16 || first.srcIP[2] != 5 || first.srcPort < wireEphemeralPortMin {
		t.Fatalf("client = %v:%d, want 172.16.5.0/24 and ephemeral port", first.srcIP, first.srcPort)
	}
	var request []byte
	for _, frame := range link.frames {
		p := parseWireFrame(t, frame)
		if p.srcIP == first.srcIP {
			request = append(request, p.payload...)
		}
	}
	if want := "GET /a HTTP/1.1\r\nHost: 198.51.100.10\r\n\r\n"; string(request) != want {
		t.Fatalf("request = %q, want %q", request, want)
	}

	link.frames = nil
	if err := sender.Send(context.Background(), []byte("@client: 10.1.2.3:40000\n@server: 203.0.113.7:8080\nGET /b HTTP/1.1\n")); err != nil {
		t.Fatalf("Send(envelope) error = %v", err)
	}
	first = parseWireFrame(t, link.frames[0])
	if first.srcIP != [4]byte{10, 1, 2, 3} || first.srcPort != 40000 || first.dstIP != [4]byte{203, 0, 113, 7} || first.dstPort != 8080 {
		t.Fatalf("envelope ignored: %+v", first)
	}
	if err := sender.Close(); err != nil || !link.closed {
		t.Fatalf("Close() error = %v, closed = %v", err, link.closed)
	}
}

func TestNewWireSenderValidates(t *testing.T) {
	withWireLink(t, &wireFakeLink{mtu: 1500})
	cases := map[string]func(*config.TargetConfig){
		"dialect":   func(c *config.TargetConfig) { c.Wire.Dialect = "nntp" },
		"server":    func(c *config.TargetConfig) { c.Target = "mail.example.ru:25" },
		"port":      func(c *config.TargetConfig) { c.Target = "198.51.100.10" },
		"subnet":    func(c *config.TargetConfig) { c.Wire.ClientSubnets = []string{"fd00::/8"} },
		"mac":       func(c *config.TargetConfig) { c.Wire.GatewayMAC = "zz" },
		"vlan":      func(c *config.TargetConfig) { c.Wire.VLAN = 4095 },
		"interface": func(c *config.TargetConfig) { c.Wire.Interface = "" },
		"unknown":   func(c *config.TargetConfig) { c.Wire.Interface = "eth9" },
		"mss":       func(c *config.TargetConfig) { c.Wire.MSS = 1461 },
	}
	for name, mutate := range cases {
		target := testWireTarget()
		mutate(&target)
		if _, err := NewWireSender(target); err == nil {
			t.Errorf("%s: NewWireSender() error = nil", name)
		}
	}
}

func TestNewWireSenderDefaultsMSSFromMTU(t *testing.T) {
	withWireLink(t, &wireFakeLink{mtu: 1400})
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if sender.mss != 1360 {
		t.Fatalf("mss = %d, want 1360", sender.mss)
	}
}

func TestCheckWireInterface(t *testing.T) {
	routes := parseDefaultRoutes("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"ens192\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"ens192\t0000A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n")
	if !routes["ens192"] || routes["ens224"] {
		t.Fatalf("default routes = %v", routes)
	}
	if err := checkWireInterface("ens224", net.FlagUp|net.FlagBroadcast, routes); err != nil {
		t.Fatalf("checkWireInterface(ens224) error = %v", err)
	}
	if checkWireInterface("ens192", net.FlagUp, routes) == nil {
		t.Fatal("interface with the default route accepted")
	}
	if checkWireInterface("lo", net.FlagUp|net.FlagLoopback, routes) == nil {
		t.Fatal("loopback accepted")
	}
	if checkWireInterface("ens224", 0, routes) == nil {
		t.Fatal("down interface accepted")
	}
}

func TestWriteWirePCAPWritesEverySession(t *testing.T) {
	target := testWireTarget()
	target.Wire.Interface = ""
	other := target
	other.Wire.VLAN = 0
	other.Wire.MSS = 100
	var out bytes.Buffer
	err := WriteWirePCAP(&out, []WireSession{
		{Target: target, Payload: []byte("GET /a HTTP/1.1\n")},
		{Target: other, Payload: []byte("@client: 10.9.9.9\nPOST /b HTTP/1.1\n\n" + strings.Repeat("x", 250))},
	}, func() time.Time { return time.Unix(1700000000, 0) })
	if err != nil {
		t.Fatalf("WriteWirePCAP() error = %v", err)
	}
	data := out.Bytes()
	if binary.LittleEndian.Uint32(data[0:4]) != wirePCAPMagic {
		t.Fatal("pcap magic is missing")
	}
	var frames []wireParsed
	for offset := wirePCAPHeaderSize; offset < len(data); {
		size := int(binary.LittleEndian.Uint32(data[offset+8:]))
		offset += wirePCAPRecordSize
		frames = append(frames, parseWireFrame(t, data[offset:offset+size]))
		offset += size
	}
	var syns, vlanSyns int
	for _, frame := range frames {
		if frame.flags == wireTCPFlagSYN {
			syns++
			if frame.vlan == 30 {
				vlanSyns++
			}
		}
		if frame.srcIP == [4]byte{10, 9, 9, 9} && len(frame.payload) > 100 {
			t.Fatalf("segment of %d bytes exceeds mss 100", len(frame.payload))
		}
	}
	if syns != 2 || vlanSyns != 1 {
		t.Fatalf("syns = %d, vlan syns = %d, want 2 and 1", syns, vlanSyns)
	}
}

func TestWriteWirePCAPGivesEverySessionItsOwnPortAndSequence(t *testing.T) {
	target := testWireTarget()
	target.Wire.Interface = ""
	sessions := make([]WireSession, 4)
	for i := range sessions {
		sessions[i] = WireSession{Target: target, Payload: []byte("@client: 10.9.9.9\nGET / HTTP/1.1\n")}
	}
	var out bytes.Buffer
	if err := WriteWirePCAP(&out, sessions, nil); err != nil {
		t.Fatalf("WriteWirePCAP() error = %v", err)
	}
	data := out.Bytes()
	ports := map[uint16]bool{}
	sequences := map[uint32]bool{}
	for offset := wirePCAPHeaderSize; offset < len(data); {
		size := int(binary.LittleEndian.Uint32(data[offset+8:]))
		offset += wirePCAPRecordSize
		if frame := parseWireFrame(t, data[offset:offset+size]); frame.flags == wireTCPFlagSYN {
			ports[frame.srcPort] = true
			sequences[frame.seq] = true
		}
		offset += size
	}
	if len(ports) < 2 || len(sequences) != 4 {
		t.Fatalf("sessions share ports %v or sequences %v: a sensor would glue them into one", ports, sequences)
	}
}
