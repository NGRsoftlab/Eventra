package protocol

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
)

const wireImportSample = "@proto: tcp\n@app: raw\n@client: 10.1.1.1:40000\n@server: 10.2.2.2:8080\n@ttl: 128/64\n@window: 64240/65535\n" +
	">>>\nPOST /upload HTTP/1.1\nHost: files.example.com\n\n" +
	">>> hex\n70617373 706f7274\n" +
	"<<<\nHTTP/1.1 200 OK\nContent-Length: 0\n\n"

const wireImportTemplate = "@proto: tcp\n@app: raw\n@client: 10.1.1.1\n@server: 10.2.2.2:8080\n@ttl: 128/64\n@window: 64240/65535\n" +
	">>>\nPOST /upload HTTP/1.1\nHost: files.example.com\n\n" +
	">>> hex\n70617373 706f7274\n" +
	"<<<\nHTTP/1.1 200 OK\nContent-Length: 0\n\n"

func wireImportPCAP(t *testing.T, payloads ...string) []byte {
	t.Helper()
	target := config.TargetConfig{Protocol: "wire", Target: "10.2.2.2:8080", Wire: config.WireConfig{Dialect: config.WireDialectRaw, MSS: 64}}
	sessions := make([]WireSession, 0, len(payloads))
	for _, payload := range payloads {
		sessions = append(sessions, WireSession{Target: target, Payload: []byte(payload)})
	}
	var out bytes.Buffer
	if err := WriteWirePCAP(&out, sessions, func() time.Time { return time.Unix(1700000000, 0) }); err != nil {
		t.Fatalf("WriteWirePCAP() error = %v", err)
	}
	return out.Bytes()
}

func wireImportFrames(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var frames [][]byte
	if err := readWireCaptureFile(data, func(packet wireImportPacket) { frames = append(frames, packet.data) }); err != nil {
		t.Fatalf("readWireCaptureFile() error = %v", err)
	}
	return frames
}

func wireImportRewrite(t *testing.T, frames [][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer, err := newWirePCAPWriter(&out, func() time.Time { return time.Unix(1700000000, 0) })
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range frames {
		if err := writer.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func wireImportOne(t *testing.T, data []byte) WireImportFlow {
	t.Helper()
	result, err := ReadWireImport(data)
	if err != nil {
		t.Fatalf("ReadWireImport() error = %v", err)
	}
	if len(result.Flows) != 1 {
		t.Fatalf("flows = %d, want 1: %+v", len(result.Flows), result)
	}
	return result.Flows[0]
}

func TestReadWireImportRoundTrip(t *testing.T) {
	flow := wireImportOne(t, wireImportPCAP(t, wireImportSample))
	if flow.Template != wireImportTemplate {
		t.Fatalf("template:\n%s\nwant:\n%s", flow.Template, wireImportTemplate)
	}
	if flow.Proto != "tcp" || flow.Client != "10.1.1.1:40000" || flow.Server != "10.2.2.2:8080" || flow.Turns != 2 || flow.Gaps {
		t.Fatalf("flow = %+v", flow)
	}
	if flow.Bytes != len("POST /upload HTTP/1.1\r\nHost: files.example.com\r\n\r\npassportHTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n") {
		t.Fatalf("bytes = %d", flow.Bytes)
	}
	if again := wireImportOne(t, wireImportPCAP(t, flow.Template)); again.Template != flow.Template {
		t.Fatalf("second import differs:\n%s", again.Template)
	}
}

func TestReadWireImportReordersAndDropsRetransmissions(t *testing.T) {
	long := "@app: raw\n@client: 10.1.1.1:40000\n>>>\n" + strings.Repeat("line of text\n", 30)
	frames := wireImportFrames(t, wireImportPCAP(t, long))
	if len(frames) < 8 {
		t.Fatalf("frames = %d, want a segmented session", len(frames))
	}
	shuffled := append([][]byte{}, frames[:3]...)
	shuffled = append(shuffled, frames[5], frames[4], frames[3], frames[4])
	shuffled = append(shuffled, frames[6:]...)
	flow := wireImportOne(t, wireImportRewrite(t, shuffled))
	if !strings.HasSuffix(flow.Template, ">>> lf\n"+strings.Repeat("line of text\n", 30)) && !strings.HasSuffix(flow.Template, ">>>\n"+strings.Repeat("line of text\n", 30)) {
		t.Fatalf("template:\n%s", flow.Template)
	}
	if flow.Gaps {
		t.Fatal("reordered stream must not report gaps")
	}
}

func TestReadWireImportMarksGaps(t *testing.T) {
	long := "@app: raw\n@client: 10.1.1.1:40000\n>>> hex\n" + strings.Repeat("00", 300) + "\n"
	frames := wireImportFrames(t, wireImportPCAP(t, long))
	flow := wireImportOne(t, wireImportRewrite(t, append(frames[:4:4], frames[5:]...)))
	if !flow.Gaps {
		t.Fatal("lost segment must be reported")
	}
}

func TestReadWireImportSplitsSessionsAndUDP(t *testing.T) {
	udp := "@proto: udp\n@client: 10.1.1.1:53000\n@server: 10.2.2.2:53\n>>> hex\n0102\n<<<\nanswer\n>>>\nagain\n"
	data := wireImportPCAP(t, wireImportSample, wireImportSample, udp)
	result, err := ReadWireImport(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flows) != 3 {
		t.Fatalf("flows = %d, want two tcp sessions on one tuple and one udp", len(result.Flows))
	}
	got := result.Flows[2]
	want := "@proto: udp\n@app: raw\n@client: 10.1.1.1\n@server: 10.2.2.2:53\n@ttl: 128/64\n>>> hex\n0102\n<<<\nanswer\n>>>\nagain\n"
	if got.Proto != "udp" || got.Template != want || got.Turns != 3 {
		t.Fatalf("udp flow = %+v\n%s", got, got.Template)
	}
}

func TestReadWireImportLeavesClientPortEphemeral(t *testing.T) {
	flow := wireImportOne(t, wireImportPCAP(t, wireImportSample))
	if strings.Contains(flow.Template, "10.1.1.1:") {
		t.Fatalf("template pins the client port:\n%s", flow.Template)
	}
	ports := map[uint16]bool{}
	for _, frame := range wireImportFrames(t, wireImportPCAP(t, flow.Template)) {
		if parsed := parseWireFrame(t, frame); parsed.flags == wireTCPFlagSYN {
			ports[parsed.srcPort] = true
		}
	}
	if len(ports) != 1 {
		t.Fatalf("syn ports = %v, want one fresh session", ports)
	}
	for port := range ports {
		if port < wireEphemeralPortMin {
			t.Fatalf("client port %d, want an ephemeral one", port)
		}
	}
}

func TestReadWireImportKeepsPlaceholdersAndMarkersAsHex(t *testing.T) {
	sample := "@app: raw\n@client: 10.1.1.1:40000\n>>>\nGET /a HTTP/1.1\n>>> hex\n" +
		strings.Join([]string{"7b69647d0d0a", "3e3e3e0d0a"}, "") + "\n"
	flow := wireImportOne(t, wireImportPCAP(t, sample))
	if !strings.Contains(flow.Template, ">>>\nGET /a HTTP/1.1\n>>> hex\n7b69647d 0d0a3e3e 3e0d0a\n") {
		t.Fatalf("template:\n%s", flow.Template)
	}
}

func TestReadWireImportPCAPNG(t *testing.T) {
	frames := wireImportFrames(t, wireImportPCAP(t, wireImportSample))
	block := func(kind uint32, body []byte) []byte {
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
		out := binary.BigEndian.AppendUint32(nil, kind)
		out = binary.BigEndian.AppendUint32(out, uint32(len(body)+12))
		out = append(out, body...)
		return binary.BigEndian.AppendUint32(out, uint32(len(body)+12))
	}
	section := binary.BigEndian.AppendUint32(nil, wireNGByteOrderMagic)
	section = append(section, 0, 1, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	data := block(wireNGSectionHeader, section)
	iface := []byte{0, wireLinkEthernet, 0, 0, 0, 0, 0, 0, 0, wireNGOptionTSResol, 0, 1, 9, 0, 0, 0, 0, 0, 0, 0}
	data = append(data, block(wireNGInterface, iface)...)
	data = append(data, block(0x0bad, []byte{1, 2, 3, 4})...)
	for index, frame := range frames {
		stamp := uint64(1700000000_000000000 + index)
		body := binary.BigEndian.AppendUint32(nil, 0)
		body = binary.BigEndian.AppendUint32(body, uint32(stamp>>32))
		body = binary.BigEndian.AppendUint32(body, uint32(stamp))
		body = binary.BigEndian.AppendUint32(body, uint32(len(frame)))
		body = binary.BigEndian.AppendUint32(body, uint32(len(frame)))
		data = append(data, block(wireNGEnhancedPacket, append(body, frame...))...)
	}
	flow := wireImportOne(t, data)
	if flow.Template != wireImportTemplate {
		t.Fatalf("template:\n%s", flow.Template)
	}
	if !flow.StartedAt.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("started at %s", flow.StartedAt)
	}
}

func TestReadWireImportSkipsForeignTraffic(t *testing.T) {
	frames := wireImportFrames(t, wireImportPCAP(t, wireImportSample))
	arp := append(make([]byte, 12), 0x08, 0x06, 0, 1)
	fragment := bytes.Clone(frames[3])
	fragment[wireEthernetHeaderSize+6] |= 0x20
	gre := bytes.Clone(frames[0])
	gre[wireEthernetHeaderSize+9] = 47
	result, err := ReadWireImport(wireImportRewrite(t, append([][]byte{arp, fragment, gre}, frames...)))
	if err != nil {
		t.Fatal(err)
	}
	if result.NonIPv4 != 1 || result.Fragments != 1 || result.OtherProtocols != 1 || len(result.Flows) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if _, err := ReadWireImport([]byte("definitely not a capture")); err == nil {
		t.Fatal("garbage must be rejected")
	}
}

func TestReadWireImportCountsEmptyFlows(t *testing.T) {
	frames := wireImportFrames(t, wireImportPCAP(t, wireImportSample))
	result, err := ReadWireImport(wireImportRewrite(t, frames[:3]))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flows) != 0 || result.EmptyFlows != 1 || result.Packets != 3 {
		t.Fatalf("result = %+v", result)
	}
}
