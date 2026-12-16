package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func wireTurnText(turns []wireTurn) []string {
	lines := make([]string, len(turns))
	for i, turn := range turns {
		side := "S: "
		if turn.fromClient {
			side = "C: "
		}
		lines[i] = side + string(turn.data)
	}
	return lines
}

func TestWireSMTPTurnsFromLetter(t *testing.T) {
	letter := "From: Иванов <ivanov@corp.example.ru>\nTo: partner@gmail.com\nCc: Boss <boss@example.ru>,\n audit@example.ru\nBcc: hidden@example.ru\n  , hidden2@example.ru\nSubject: отчёт\n\nстрока\n.точка в начале\n"
	server := wireAddress{ip: [4]byte{198, 51, 100, 25}, port: 25}
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	turns, err := wireSMTPTurns(wireEnvelope{}, []byte(letter), server, now, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatalf("wireSMTPTurns() error = %v", err)
	}
	text := wireTurnText(turns)
	want := []string{
		"S: 220 198.51.100.25 ESMTP\r\n",
		"C: EHLO corp.example.ru\r\n",
		"S: 250-198.51.100.25\r\n250-SIZE 52428800\r\n250 8BITMIME\r\n",
		"C: MAIL FROM:<ivanov@corp.example.ru>\r\n",
		"S: 250 2.1.0 Ok\r\n",
		"C: RCPT TO:<partner@gmail.com>\r\n", "S: 250 2.1.5 Ok\r\n",
		"C: RCPT TO:<boss@example.ru>\r\n", "S: 250 2.1.5 Ok\r\n",
		"C: RCPT TO:<audit@example.ru>\r\n", "S: 250 2.1.5 Ok\r\n",
		"C: RCPT TO:<hidden@example.ru>\r\n", "S: 250 2.1.5 Ok\r\n",
		"C: RCPT TO:<hidden2@example.ru>\r\n", "S: 250 2.1.5 Ok\r\n",
		"C: DATA\r\n",
		"S: 354 End data with <CR><LF>.<CR><LF>\r\n",
	}
	for i, line := range want {
		if text[i] != line {
			t.Fatalf("turn %d = %q, want %q", i, text[i], line)
		}
	}
	data := text[len(want)]
	for _, part := range []string{
		"C: From: Иванов <ivanov@corp.example.ru>\r\nTo: partner@gmail.com\r\nCc: Boss <boss@example.ru>,\r\n audit@example.ru\r\nSubject: отчёт\r\n",
		"Date: Wed, 28 Oct 2026 12:00:00 +0000\r\n",
		"@corp.example.ru>\r\n\r\nстрока\r\n..точка в начале\r\n\r\n.\r\n",
	} {
		if !strings.Contains(data, part) {
			t.Fatalf("letter %q lacks %q", data, part)
		}
	}
	if strings.Contains(data, "hidden") || !strings.Contains(data, "Message-ID: <") {
		t.Fatalf("letter must drop Bcc and get a Message-ID: %q", data)
	}
	if tail := text[len(text)-3:]; !strings.HasPrefix(tail[0], "S: 250 2.0.0 Ok: queued as ") || tail[1] != "C: QUIT\r\n" || tail[2] != "S: 221 2.0.0 Bye\r\n" {
		t.Fatalf("tail = %q", tail)
	}
}

func TestWireSMTPTurnsEnvelopeAndWrapping(t *testing.T) {
	server := wireAddress{ip: [4]byte{198, 51, 100, 25}, port: 25}
	r := rand.New(rand.NewSource(1))
	envelope := wireEnvelope{mailFrom: "bounce@corp.example.ru", rcptTo: []string{"a@example.ru"}}
	turns, err := wireSMTPTurns(envelope, []byte("From: x@example.ru\nTo: y@example.ru\nDate: today\nMessage-ID: <1@x>\n\nbody"), server, time.Now(), r)
	if err != nil {
		t.Fatalf("wireSMTPTurns() error = %v", err)
	}
	text := strings.Join(wireTurnText(turns), "")
	if !strings.Contains(text, "MAIL FROM:<bounce@corp.example.ru>") || !strings.Contains(text, "RCPT TO:<a@example.ru>") || strings.Contains(text, "RCPT TO:<y@example.ru>") {
		t.Fatalf("envelope ignored: %q", text)
	}
	if strings.Count(text, "Date:") != 1 || strings.Count(text, "Message-ID:") != 1 {
		t.Fatalf("existing Date and Message-ID must be kept as is: %q", text)
	}

	turns, err = wireSMTPTurns(wireEnvelope{}, []byte("CEF:0|epsgen|passport 4510 123456"), server, time.Now(), r)
	if err != nil {
		t.Fatalf("wrap plain event: %v", err)
	}
	text = strings.Join(wireTurnText(turns), "")
	if !strings.Contains(text, "From: epsgen@example.com\r\nTo: user@example.com\r\nSubject: epsgen\r\n") || !strings.Contains(text, "\r\n\r\nCEF:0|epsgen|passport 4510 123456\r\n.\r\n") {
		t.Fatalf("plain event not wrapped: %q", text)
	}

	if _, err := wireSMTPTurns(wireEnvelope{}, []byte("From: x@example.ru\n\nbody"), server, time.Now(), r); err == nil {
		t.Fatal("letter without recipients must be rejected")
	}
	if _, err := wireSMTPTurns(wireEnvelope{}, []byte("From: x@example.ru\nTo: not an address\n\nbody"), server, time.Now(), r); err == nil {
		t.Fatal("broken To must be rejected")
	}
}

func TestWireDNSTurns(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	answer := "192.0.2.1, 192.0.2.2"
	turns, err := wireDNSTurns(wireDNSKeys{qname: "aGVsbG8.tunnel.example.ru.", answer: &answer}, WireProtoUDP, nil, r)
	if err != nil {
		t.Fatalf("wireDNSTurns() error = %v", err)
	}
	query, response := turns[0].data, turns[1].data
	if !turns[0].fromClient || turns[1].fromClient || !bytes.Equal(query[:2], response[:2]) {
		t.Fatalf("query and response must share the id: %x / %x", query, response)
	}
	question := append([]byte{7}, "aGVsbG8\x06tunnel\x07example\x02ru\x00\x00\x01\x00\x01"...)
	if binary.BigEndian.Uint16(query[2:]) != 0x0100 || binary.BigEndian.Uint16(query[4:]) != 1 || !bytes.Equal(query[12:], question) {
		t.Fatalf("query = %x", query)
	}
	if binary.BigEndian.Uint16(response[2:]) != 0x8180 || binary.BigEndian.Uint16(response[6:]) != 2 {
		t.Fatalf("response header = %x", response[:12])
	}
	record := response[12+len(question):]
	if binary.BigEndian.Uint16(record) != 0xc00c || binary.BigEndian.Uint16(record[10:]) != 4 || !bytes.Equal(record[12:16], []byte{192, 0, 2, 1}) {
		t.Fatalf("first answer = %x", record)
	}

	turns, err = wireDNSTurns(wireDNSKeys{qname: "nope.example.ru", qtype: wireDNSTypeTXT}, WireProtoTCP, []byte("\n"), r)
	if err != nil {
		t.Fatalf("nxdomain over tcp: %v", err)
	}
	query, response = turns[0].data, turns[1].data
	if int(binary.BigEndian.Uint16(query)) != len(query)-2 || int(binary.BigEndian.Uint16(response)) != len(response)-2 {
		t.Fatalf("tcp messages need a length prefix: %x / %x", query, response)
	}
	if binary.BigEndian.Uint16(response[4:])&0x000f != wireDNSRcodeNX || binary.BigEndian.Uint16(response[8:]) != 0 {
		t.Fatalf("no answer must be nxdomain: %x", response)
	}

	txt := strings.Repeat("x", 300) + ", with a comma"
	mx := "5 mx1.example.ru, mx2.example.ru"
	refused := wireDNSRcodes["refused"]
	for name, keys := range map[string]wireDNSKeys{
		"txt":     {qname: "t.example.ru", qtype: wireDNSTypeTXT, answer: &txt},
		"mx":      {qname: "example.ru", qtype: wireDNSTypeMX, answer: &mx},
		"refused": {qname: "example.ru", rcode: &refused},
	} {
		turns, err := wireDNSTurns(keys, WireProtoUDP, nil, r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		response := turns[1].data
		switch name {
		case "txt":
			if !bytes.Contains(response, []byte{255}) || !bytes.HasSuffix(response, append([]byte{byte(len(txt) - 255)}, txt[255:]...)) {
				t.Fatalf("txt must be split into 255-byte strings: %x", response)
			}
		case "mx":
			if binary.BigEndian.Uint16(response[6:]) != 2 || !bytes.Contains(response, append([]byte{0, 5, 3}, "mx1"...)) || !bytes.Contains(response, append([]byte{0, 10, 3}, "mx2"...)) {
				t.Fatalf("mx = %x", response)
			}
		case "refused":
			if binary.BigEndian.Uint16(response[2:])&0x000f != 5 {
				t.Fatalf("rcode = %x", response[:4])
			}
		}
	}

	badA, badAAAA := "example.ru", "192.0.2.1"
	for name, keys := range map[string]wireDNSKeys{
		"no qname": {},
		"bad a":    {qname: "a.ru", answer: &badA},
		"bad aaaa": {qname: "a.ru", qtype: wireDNSTypeAAAA, answer: &badAAAA},
	} {
		if _, err := wireDNSTurns(keys, WireProtoUDP, nil, r); err == nil {
			t.Errorf("%s: error = nil", name)
		}
	}
	if _, err := wireDNSTurns(wireDNSKeys{qname: "a.ru"}, WireProtoUDP, []byte("leftover"), r); err == nil {
		t.Error("body after the envelope must be rejected")
	}
	for _, name := range []string{strings.Repeat("a", 64) + ".ru", "a..ru", strings.Repeat("abcdefghi.", 26)} {
		if _, err := encodeWireDNSName(name); err == nil {
			t.Errorf("encodeWireDNSName(%q) error = nil", name)
		}
	}
}

func wireTLSRecords(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var records [][]byte
	for len(data) > 0 {
		if len(data) < 5 {
			t.Fatalf("truncated record header %x", data)
		}
		size := int(binary.BigEndian.Uint16(data[3:]))
		if len(data) < 5+size {
			t.Fatalf("record of %d bytes, %d left", size, len(data)-5)
		}
		records = append(records, data[:5+size])
		data = data[5+size:]
	}
	return records
}

func TestWireTLSTurns(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	sizes := [2]int{20000, 0}
	turns, err := wireTLSTurns(wireTLSKeys{sni: "drive.example.com", alpn: []string{"h2", "http/1.1"}, bytes: &sizes}, nil, r)
	if err != nil {
		t.Fatalf("wireTLSTurns() error = %v", err)
	}
	if len(turns) != 3 || !turns[0].fromClient || turns[1].fromClient || !turns[2].fromClient {
		t.Fatalf("turns = %d, want hello, server flight and client data without a server tail", len(turns))
	}
	hello := wireTLSRecords(t, turns[0].data)
	if len(hello) != 1 || hello[0][0] != 0x16 || hello[0][5] != 0x01 {
		t.Fatalf("client hello = %x", turns[0].data[:10])
	}
	sni := append([]byte{0, 0x11}, "drive.example.com"...)
	if !bytes.Contains(hello[0], sni) || !bytes.Contains(hello[0], append([]byte{2}, "h2\x08http/1.1"...)) {
		t.Fatal("client hello lacks sni or alpn")
	}
	server := wireTLSRecords(t, turns[1].data)
	if server[0][0] != 0x16 || server[0][5] != 0x02 || server[1][0] != 0x14 || server[2][0] != 0x17 {
		t.Fatalf("server flight starts with %x %x %x", server[0][:6], server[1][:1], server[2][:1])
	}
	if !bytes.Equal(server[0][44:76], hello[0][44:76]) {
		t.Fatal("server hello must echo the session id")
	}
	client := wireTLSRecords(t, turns[2].data)
	application := 0
	for _, record := range client[2:] {
		if record[0] != 0x17 || len(record)-5 > wireTLSMaxPlaintext+wireTLSAEADOverhead {
			t.Fatalf("client record %x of %d bytes", record[:5], len(record))
		}
		application += len(record) - 5 - wireTLSAEADOverhead
	}
	if client[0][0] != 0x14 || application != 20000 {
		t.Fatalf("client data = %d bytes, want 20000", application)
	}

	turns, err = wireTLSTurns(wireTLSKeys{}, nil, r)
	if err != nil || len(turns) != 4 || bytes.Contains(turns[0].data, sni) {
		t.Fatalf("defaults: %d turns, %v", len(turns), err)
	}
	if _, err := wireTLSTurns(wireTLSKeys{}, []byte("leftover"), r); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
}

func TestWireSenderPicksAppPortAndProto(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("@app: dns\n@server: 192.0.2.53\n@dns.qname: example.ru\n")); err != nil {
		t.Fatalf("dns: %v", err)
	}
	query := parseWireFrame(t, link.frames[0])
	if len(link.frames) != 2 || query.proto != 17 || query.dstPort != 53 {
		t.Fatalf("dns must default to udp/53: %d frames, %+v", len(link.frames), query)
	}

	link.frames = nil
	if err := sender.Send(context.Background(), []byte("@app: tls\n@tls.sni: example.com\n")); err != nil {
		t.Fatalf("tls: %v", err)
	}
	if syn := parseWireFrame(t, link.frames[0]); syn.proto != 6 || syn.dstPort != 443 || syn.dstIP != [4]byte{198, 51, 100, 10} {
		t.Fatalf("tls must default to tcp/443 on the scenario server: %+v", syn)
	}

	for _, payload := range []string{
		"@dns.qname: example.ru\nGET / HTTP/1.1\n",
		"@app: tls\n@mail-from: a@example.ru\n",
		"@app: smtp\n@proto: udp\nFrom: a@example.ru\nTo: b@example.ru\n\nx",
		"@app: http\n@proto: udp\nGET / HTTP/1.1\n",
	} {
		if err := sender.Send(context.Background(), []byte(payload)); err == nil {
			t.Errorf("Send(%q) error = nil", payload)
		}
	}
}
