package protocol

import (
	"bytes"
	"context"
	"math/rand"
	"strings"
	"testing"
)

func TestParseWireEnvelopeSessionHeader(t *testing.T) {
	payload := "@proto: UDP\n@app: raw\n@client-mac: 00-50-56-01-02-03\n@server-mac: 00:50:56:aa:bb:cc\n@vlan: 0\n@dscp: 46\n@ttl: 128/60\n@window: 1024\n@mss: 1380\n@vlan: 4095\nbody"
	envelope, rest, err := parseWireEnvelope([]byte(payload))
	if err == nil {
		t.Fatalf("invalid duplicate @vlan accepted: %+v", envelope)
	}
	payload = strings.Replace(payload, "@vlan: 4095", "@vlan: 7", 1)
	envelope, rest, err = parseWireEnvelope([]byte(payload))
	if err != nil {
		t.Fatalf("parseWireEnvelope() error = %v", err)
	}
	if string(rest) != "body" || envelope.proto != WireProtoUDP || envelope.app != "raw" || envelope.mss != 1380 {
		t.Fatalf("envelope = %+v, rest = %q", envelope, rest)
	}
	if envelope.vlan == nil || *envelope.vlan != 0 {
		t.Fatalf("first @vlan must win, got %v", envelope.vlan)
	}
	if *envelope.clientMAC != [6]byte{0, 0x50, 0x56, 1, 2, 3} || *envelope.serverMAC != [6]byte{0, 0x50, 0x56, 0xaa, 0xbb, 0xcc} {
		t.Fatalf("macs = %x %x", *envelope.clientMAC, *envelope.serverMAC)
	}
	if *envelope.dscp != 46 || envelope.ttl != [2]uint8{128, 60} || envelope.window != [2]uint16{1024, 1024} {
		t.Fatalf("dscp/ttl/window = %d %v %v", *envelope.dscp, envelope.ttl, envelope.window)
	}

	envelope, _, err = parseWireEnvelope([]byte("@client: 10.0.0.1\n@client: 10.0.0.2\n@rcpt-to: a@example.ru\n@rcpt-to: b@example.ru\nx"))
	if err != nil || envelope.client.ip != [4]byte{10, 0, 0, 1} || len(envelope.rcptTo) != 2 {
		t.Fatalf("step lines must win over template lines: %+v, %v", envelope, err)
	}
}

func TestParseWireEnvelopeRejectsBadSessionHeader(t *testing.T) {
	for _, line := range []string{
		"@proto: sctp", "@app: nntp", "@vlan: 4095", "@vlan: -1", "@dscp: 64", "@ttl: 0", "@ttl: 64/256",
		"@ttl: 1/2/3", "@window: 70000", "@mss: 10", "@mss: 9999", "@client-mac: zz", "@server-mac: 00:11:22:33:44:55:66:77",
	} {
		if _, _, err := parseWireEnvelope([]byte(line + "\nbody")); err == nil {
			t.Errorf("parseWireEnvelope(%q) error = nil", line)
		}
	}
}

func TestParseWireDialog(t *testing.T) {
	message := "\n<<<\n+OK POP3 ready\n>>>\nUSER ivanov\r\nPASS secret\n>>> lf\nline\n<<< hex\n16 03 01\n00 05\n>>>\nGET / HTTP/1.1\nHost: x\n\n"
	turns, err := parseWireDialog([]byte(message))
	if err != nil {
		t.Fatalf("parseWireDialog() error = %v", err)
	}
	want := []wireTurn{
		{data: []byte("+OK POP3 ready\r\n")},
		{fromClient: true, data: []byte("USER ivanov\r\nPASS secret\r\n")},
		{fromClient: true, data: []byte("line\n")},
		{data: []byte{0x16, 0x03, 0x01, 0x00, 0x05}},
		{fromClient: true, data: []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n")},
	}
	if len(turns) != len(want) {
		t.Fatalf("turns = %v", turns)
	}
	for i := range want {
		if turns[i].fromClient != want[i].fromClient || !bytes.Equal(turns[i].data, want[i].data) {
			t.Fatalf("turn %d = %v, want %v", i, turns[i], want[i])
		}
	}

	turns, err = parseWireDialog([]byte("GET / HTTP/1.1\nHost: x\n"))
	if err != nil || turns != nil {
		t.Fatalf("plain message = %v, %v", turns, err)
	}
	for _, bad := range []string{
		"hello\n>>>\nUSER x",
		">>> base64\nAAAA",
		">>> hex\nzz",
		">>> hex\nabc",
		">>>\n<<<\n",
	} {
		if _, err := parseWireDialog([]byte(bad)); err == nil {
			t.Errorf("parseWireDialog(%q) error = nil", bad)
		}
	}
}

func TestBuildWireTurnsByApp(t *testing.T) {
	server := wireAddress{ip: [4]byte{198, 51, 100, 10}, port: 80}
	client := wireAddress{ip: [4]byte{10, 0, 0, 5}, port: 41000}
	r := rand.New(rand.NewSource(1))
	turns, err := buildWireTurns("raw", "tcp", wireEnvelope{}, []byte("\x00\x01binary as is"), server, client, r)
	if err != nil || len(turns) != 1 || !turns[0].fromClient || string(turns[0].data) != "\x00\x01binary as is" {
		t.Fatalf("raw without markers = %v, %v", turns, err)
	}
	for _, app := range []string{"http", "smtp", "dns", "tls", "ssh", "snmp", "radius", "dhcp", "quic"} {
		if _, err := buildWireTurns(app, "tcp", wireEnvelope{}, []byte(">>>\nGET / HTTP/1.1\n"), server, client, r); err == nil {
			t.Errorf("%s with a dialog must be rejected", app)
		}
	}
	if _, err := buildWireTurns("nntp", "tcp", wireEnvelope{}, []byte("x"), server, client, r); err == nil {
		t.Fatal("unknown app must be rejected")
	}
	for _, app := range []string{"snmp", "dhcp", "quic"} {
		if _, err := wireAppProto(app, "tcp"); err == nil {
			t.Errorf("%s over tcp must be rejected", app)
		}
	}
	for app, want := range map[string]string{
		"dns": "udp", "snmp": "udp", "radius": "udp", "dhcp": "udp", "quic": "udp",
		"http": "tcp", "smtp": "tcp", "tls": "tcp", "ssh": "tcp", "raw": "tcp",
	} {
		if proto, err := wireAppProto(app, ""); err != nil || proto != want {
			t.Errorf("%s defaults to %q, want %q (%v)", app, proto, want, err)
		}
	}
}

func wireStreams(t *testing.T, frames [][]byte, client [4]byte) (fromClient, fromServer []byte) {
	t.Helper()
	for _, frame := range frames {
		p := parseWireFrame(t, frame)
		if p.srcIP == client {
			fromClient = append(fromClient, p.payload...)
		} else {
			fromServer = append(fromServer, p.payload...)
		}
	}
	return fromClient, fromServer
}

func TestWireSenderRawDialogWithSessionHeader(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	payload := "@client: 10.9.8.7\n@server: 198.51.100.110:110\n@app: raw\n@client-mac: 00:50:56:01:02:03\n@server-mac: 00:50:56:aa:bb:cc\n@vlan: 0\n@dscp: 10\n@ttl: 100/50\n@window: 4096/8192\n@mss: 536\n" +
		"<<<\n+OK POP3 ready\n>>>\nUSER ivanov\n<<<\n+OK\n>>>\nQUIT\n"
	if err := sender.Send(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	client := [4]byte{10, 9, 8, 7}
	syn := parseWireFrame(t, link.frames[0])
	if syn.vlan != 0 || syn.srcMAC != [6]byte{0, 0x50, 0x56, 1, 2, 3} || syn.dstMAC != [6]byte{0, 0x50, 0x56, 0xaa, 0xbb, 0xcc} {
		t.Fatalf("syn l2 = %+v", syn)
	}
	if syn.ttl != 100 || syn.tos != 10<<2 || syn.window != 4096 || syn.dstPort != 110 || !bytes.Equal(syn.options, []byte{2, 4, 0x02, 0x18}) {
		t.Fatalf("syn l3/l4 = %+v", syn)
	}
	synAck := parseWireFrame(t, link.frames[1])
	if synAck.ttl != 50 || synAck.window != 8192 || synAck.srcMAC != [6]byte{0, 0x50, 0x56, 0xaa, 0xbb, 0xcc} {
		t.Fatalf("syn-ack = %+v", synAck)
	}
	fromClient, fromServer := wireStreams(t, link.frames, client)
	if string(fromClient) != "USER ivanov\r\nQUIT\r\n" || string(fromServer) != "+OK POP3 ready\r\n+OK\r\n" {
		t.Fatalf("streams = %q / %q", fromClient, fromServer)
	}

	link.frames = nil
	if err := sender.Send(context.Background(), []byte("@mss: 1500\n>>>\nx\n")); err == nil {
		t.Fatal("@mss beyond the mtu must be rejected")
	}
}

func TestWireSenderUDPDatagrams(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	payload := "@proto: udp\n@app: raw\n@client: 10.1.1.1:5353\n@server: 192.0.2.53:53\n>>> hex\nab cd 01 00\n<<< hex\nab cd 81 80\n>>> lf\n<13>Oct 28 host app: odd\n"
	if err := sender.Send(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if len(link.frames) != 3 {
		t.Fatalf("frames = %d, want one per datagram", len(link.frames))
	}
	query, answer, syslog := parseWireFrame(t, link.frames[0]), parseWireFrame(t, link.frames[1]), parseWireFrame(t, link.frames[2])
	if query.proto != 17 || query.srcPort != 5353 || query.dstPort != 53 || query.vlan != 30 || !bytes.Equal(query.payload, []byte{0xab, 0xcd, 1, 0}) {
		t.Fatalf("query = %+v", query)
	}
	if answer.srcIP != [4]byte{192, 0, 2, 53} || answer.dstPort != 5353 || !bytes.Equal(answer.payload, []byte{0xab, 0xcd, 0x81, 0x80}) {
		t.Fatalf("answer = %+v", answer)
	}
	if string(syslog.payload) != "<13>Oct 28 host app: odd\n" || syslog.ipID != query.ipID+1 {
		t.Fatalf("syslog = %+v", syslog)
	}

	big := "@proto: udp\n@app: raw\n>>>\n" + strings.Repeat("a", 1500-28-1) + "\n"
	if err := sender.Send(context.Background(), []byte(big)); err == nil {
		t.Fatal("datagram beyond the mtu must be rejected")
	}
}

func TestWireSenderDefaultsToScenarioDialect(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	target := testWireTarget()
	target.Wire.Dialect = "raw"
	sender, err := NewWireSender(target)
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("@client: 172.16.5.9\nPING\r\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	fromClient, _ := wireStreams(t, link.frames, [4]byte{172, 16, 5, 9})
	if string(fromClient) != "PING\r\n" {
		t.Fatalf("raw dialect changed the message: %q", fromClient)
	}
}
