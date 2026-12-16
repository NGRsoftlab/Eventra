package protocol

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func TestWireSSHTurns(t *testing.T) {
	turns, err := wireSSHTurns(wireSSHKeys{}, nil, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatalf("wireSSHTurns() error = %v", err)
	}
	if len(turns) != 4 || turns[0].fromClient || !turns[1].fromClient || !turns[2].fromClient || turns[3].fromClient {
		t.Fatalf("turn directions = %+v", turns)
	}
	if string(turns[0].data) != wireSSHBannerPrefix+wireSSHDefaultServer+"\r\n" || string(turns[1].data) != wireSSHBannerPrefix+wireSSHDefaultSoftware+"\r\n" {
		t.Fatalf("banners = %q / %q", turns[0].data, turns[1].data)
	}
	for _, turn := range turns[2:] {
		data := turn.data
		if int(binary.BigEndian.Uint32(data)) != len(data)-4 {
			t.Fatalf("packet length %d, payload %d", binary.BigEndian.Uint32(data), len(data)-4)
		}
		if len(data)%wireSSHPacketAlign != 0 {
			t.Fatalf("packet of %d bytes is not aligned to %d", len(data), wireSSHPacketAlign)
		}
		padding := int(data[4])
		if padding < wireSSHMinPadding {
			t.Fatalf("padding = %d", padding)
		}
		payload := data[5 : len(data)-padding]
		if payload[0] != wireSSHMsgKexInit {
			t.Fatalf("payload starts with %#x", payload[0])
		}
		offset := 17
		for list := 0; list < 10; list++ {
			size := int(binary.BigEndian.Uint32(payload[offset:]))
			offset += 4 + size
		}
		if offset+5 != len(payload) || payload[offset] != 0 {
			t.Fatalf("kexinit tail = %x", payload[offset:])
		}
	}
	client := turns[2].data
	if !bytes.Contains(client, []byte("curve25519-sha256")) || !bytes.Contains(client, []byte("chacha20-poly1305@openssh.com")) {
		t.Fatal("client kexinit lacks default algorithms")
	}

	turns, err = wireSSHTurns(wireSSHKeys{software: "libssh-0.10", kex: []string{"diffie-hellman-group14-sha1"}}, nil, rand.New(rand.NewSource(1)))
	if err != nil || !bytes.Contains(turns[1].data, []byte("SSH-2.0-libssh-0.10")) || !bytes.Contains(turns[2].data, []byte("diffie-hellman-group14-sha1")) {
		t.Fatalf("custom banner or algorithms lost: %v", err)
	}
	if _, err := wireSSHTurns(wireSSHKeys{}, []byte("leftover"), rand.New(rand.NewSource(1))); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
}

func wireTestBER(t *testing.T, data []byte) (byte, []byte, []byte) {
	t.Helper()
	if len(data) < 2 {
		t.Fatalf("truncated ber %x", data)
	}
	tag := data[0]
	size := int(data[1])
	offset := 2
	if size&0x80 != 0 {
		count := size & 0x7f
		size = 0
		for i := 0; i < count; i++ {
			size = size<<8 | int(data[offset])
			offset++
		}
	}
	if len(data) < offset+size {
		t.Fatalf("ber length %d beyond %d bytes", size, len(data)-offset)
	}
	return tag, data[offset : offset+size], data[offset+size:]
}

func TestWireSNMPTurns(t *testing.T) {
	turns, err := wireSNMPTurns(wireSNMPKeys{}, nil, rand.New(rand.NewSource(2)))
	if err != nil {
		t.Fatalf("wireSNMPTurns() error = %v", err)
	}
	request, response := turns[0].data, turns[1].data
	if !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("directions = %v", turns)
	}
	tag, body, rest := wireTestBER(t, request)
	if tag != 0x30 || len(rest) != 0 {
		t.Fatalf("message tag = %#x, tail = %x", tag, rest)
	}
	tag, version, body := wireTestBER(t, body)
	if tag != 0x02 || !bytes.Equal(version, []byte{1}) {
		t.Fatalf("version = %#x %x", tag, version)
	}
	tag, community, body := wireTestBER(t, body)
	if tag != 0x04 || string(community) != wireSNMPDefaultCommunity {
		t.Fatalf("community = %#x %q", tag, community)
	}
	tag, pdu, body := wireTestBER(t, body)
	if tag != wireSNMPGetRequest || len(body) != 0 {
		t.Fatalf("pdu tag = %#x", tag)
	}
	_, requestID, pdu := wireTestBER(t, pdu)
	_, status, pdu := wireTestBER(t, pdu)
	_, index, pdu := wireTestBER(t, pdu)
	if !bytes.Equal(status, []byte{0}) || !bytes.Equal(index, []byte{0}) {
		t.Fatalf("error status/index = %x %x", status, index)
	}
	_, varbinds, _ := wireTestBER(t, pdu)
	_, binding, _ := wireTestBER(t, varbinds)
	tag, oid, binding := wireTestBER(t, binding)
	if tag != 0x06 || !bytes.HasSuffix(oid, []byte{0x01, 0x01, 0x01, 0x00}) {
		t.Fatalf("oid = %#x %x", tag, oid)
	}
	if tag, value, _ := wireTestBER(t, binding); tag != 0x05 || len(value) != 0 {
		t.Fatalf("request varbind must be null: %#x %x", tag, value)
	}

	_, responseBody, _ := wireTestBER(t, response)
	_, _, responseBody = wireTestBER(t, responseBody)
	_, _, responseBody = wireTestBER(t, responseBody)
	tag, responsePDU, _ := wireTestBER(t, responseBody)
	_, responseID, responsePDU := wireTestBER(t, responsePDU)
	if tag != wireSNMPGetResponse || !bytes.Equal(responseID, requestID) {
		t.Fatalf("response pdu = %#x, request id %x vs %x", tag, responseID, requestID)
	}
	if !bytes.Contains(response, []byte(wireSNMPDefaultValue)) {
		t.Fatalf("response lacks the value: %x", response)
	}

	version1 := wireSNMPVersion1
	turns, err = wireSNMPTurns(wireSNMPKeys{version: &version1, community: "s3cret", oid: "1.3.6.1.4.1.9.9.1.1.0"}, nil, rand.New(rand.NewSource(3)))
	if err != nil {
		t.Fatalf("v1: %v", err)
	}
	if !bytes.Contains(turns[0].data, []byte("s3cret")) || bytes.Contains(turns[0].data, []byte(wireSNMPDefaultOID)) {
		t.Fatalf("v1 message = %x", turns[0].data)
	}
	if _, err := wireSNMPTurns(wireSNMPKeys{}, []byte("leftover"), rand.New(rand.NewSource(4))); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
	for _, oid := range []string{"3.1.2", "1.40.2", "1..2", "1.2.x", "1"} {
		if _, err := encodeWireSNMPOID(oid); err == nil {
			t.Errorf("encodeWireSNMPOID(%q) error = nil", oid)
		}
	}
}

func TestWireRADIUSTurns(t *testing.T) {
	client := wireAddress{ip: [4]byte{10, 1, 2, 3}, port: 40000}
	turns, err := wireRADIUSTurns(wireRADIUSKeys{user: "ivanov"}, nil, client, rand.New(rand.NewSource(5)))
	if err != nil {
		t.Fatalf("wireRADIUSTurns() error = %v", err)
	}
	request, response := turns[0].data, turns[1].data
	if !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("directions = %v", turns)
	}
	if request[0] != wireRADIUSAccessRequest || response[0] != wireRADIUSAccessAccept || request[1] != response[1] {
		t.Fatalf("codes = %d/%d, identifiers %d/%d", request[0], response[0], request[1], response[1])
	}
	if int(binary.BigEndian.Uint16(request[2:])) != len(request) || int(binary.BigEndian.Uint16(response[2:])) != len(response) {
		t.Fatal("the length field must match the packet size")
	}
	if !bytes.Contains(request, append([]byte{wireRADIUSAttrUserName, byte(len("ivanov") + 2)}, "ivanov"...)) {
		t.Fatalf("user name attribute = %x", request[wireRADIUSHeaderSize:])
	}
	if !bytes.Contains(request, []byte{wireRADIUSAttrNASIP, 6, 10, 1, 2, 3}) {
		t.Fatalf("nas address attribute = %x", request[wireRADIUSHeaderSize:])
	}
	check := append([]byte(nil), request...)
	for i := 4; i < wireRADIUSHeaderSize; i++ {
		check[i] = 0
	}
	sum := md5.Sum(append(check, wireRADIUSDefaultSecret...))
	if !bytes.Equal(request[4:wireRADIUSHeaderSize], sum[:]) {
		t.Fatal("request authenticator is wrong")
	}
	check = append([]byte(nil), response...)
	copy(check[4:wireRADIUSHeaderSize], request[4:wireRADIUSHeaderSize])
	sum = md5.Sum(append(check, wireRADIUSDefaultSecret...))
	if !bytes.Equal(response[4:wireRADIUSHeaderSize], sum[:]) {
		t.Fatal("response authenticator must be built from the request authenticator")
	}

	turns, err = wireRADIUSTurns(wireRADIUSKeys{reject: true, secret: "s3cret"}, nil, client, rand.New(rand.NewSource(6)))
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if turns[1].data[0] != wireRADIUSAccessReject || len(turns[1].data) != wireRADIUSHeaderSize {
		t.Fatalf("reject packet = %x", turns[1].data)
	}
	if _, err := wireRADIUSTurns(wireRADIUSKeys{}, []byte("leftover"), client, rand.New(rand.NewSource(7))); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
}

func wireTestDHCPOptions(t *testing.T, packet []byte) map[byte][]byte {
	t.Helper()
	if len(packet) < wireDHCPMinSize || binary.BigEndian.Uint32(packet[236:]) != wireDHCPMagic {
		t.Fatalf("packet is %d bytes, magic %x", len(packet), packet[236:240])
	}
	options := map[byte][]byte{}
	for offset := 240; offset < len(packet); {
		kind := packet[offset]
		offset++
		if kind == wireDHCPOptEnd {
			break
		}
		if kind == 0 {
			continue
		}
		if offset >= len(packet) {
			t.Fatalf("truncated option %d", kind)
		}
		size := int(packet[offset])
		offset++
		if offset+size > len(packet) {
			t.Fatalf("option %d of %d bytes beyond the packet", kind, size)
		}
		options[kind] = packet[offset : offset+size]
		offset += size
	}
	return options
}

func TestWireDHCPTurns(t *testing.T) {
	server := wireAddress{ip: [4]byte{192, 168, 1, 1}, port: wireDHCPServerPort}
	client := wireAddress{ip: [4]byte{0, 0, 0, 0}, port: wireDHCPClientPort}
	mac := [6]byte{0x00, 0x1b, 0x21, 0xaa, 0xbb, 0xcc}
	envelope := wireEnvelope{clientMAC: &mac}
	turns, err := wireDHCPTurns(envelope, nil, server, client, rand.New(rand.NewSource(8)))
	if err != nil {
		t.Fatalf("wireDHCPTurns() error = %v", err)
	}
	if len(turns) != 4 || !turns[0].fromClient || turns[1].fromClient || !turns[2].fromClient || turns[3].fromClient {
		t.Fatalf("directions = %+v", turns)
	}
	want := []byte{wireDHCPDiscover, wireDHCPOffer, wireDHCPRequest, wireDHCPAck}
	xid := binary.BigEndian.Uint32(turns[0].data[4:])
	for i, turn := range turns {
		packet := turn.data
		if binary.BigEndian.Uint32(packet[4:]) != xid {
			t.Fatalf("turn %d has another transaction id", i)
		}
		if !bytes.Equal(packet[28:34], mac[:]) {
			t.Fatalf("turn %d chaddr = %x", i, packet[28:34])
		}
		if binary.BigEndian.Uint16(packet[10:]) != wireDHCPBroadcast {
			t.Fatalf("turn %d flags = %x", i, packet[10:12])
		}
		options := wireTestDHCPOptions(t, packet)
		if !bytes.Equal(options[wireDHCPOptMessage], want[i:i+1]) {
			t.Fatalf("turn %d message type = %x, want %d", i, options[wireDHCPOptMessage], want[i])
		}
		if i%2 == 0 && !bytes.Equal(options[wireDHCPOptHostName], []byte(wireDHCPDefaultHost)) {
			t.Fatalf("turn %d host name = %q", i, options[wireDHCPOptHostName])
		}
		if i%2 == 1 {
			if !bytes.Equal(options[wireDHCPOptServerID], server.ip[:]) || !bytes.Equal(options[wireDHCPOptDNS], wireDHCPDefaultDNS[:]) {
				t.Fatalf("turn %d server id or dns = %x %x", i, options[wireDHCPOptServerID], options[wireDHCPOptDNS])
			}
		}
	}
	if !bytes.Equal(turns[1].data[16:20], wireDHCPDefaultOffer[:]) || !bytes.Equal(turns[1].data[20:24], server.ip[:]) {
		t.Fatalf("offer addresses = %x %x", turns[1].data[16:20], turns[1].data[20:24])
	}
	if !bytes.Equal(wireTestDHCPOptions(t, turns[2].data)[wireDHCPOptRequested], wireDHCPDefaultOffer[:]) {
		t.Fatal("request must ask for the offered address")
	}

	requestMode, err := wireDHCPTurns(wireEnvelope{dhcp: wireDHCPKeys{mode: "request", hostname: "laptop-42"}}, nil, server, client, rand.New(rand.NewSource(9)))
	if err != nil || len(requestMode) != 2 || !bytes.Contains(requestMode[0].data, []byte("laptop-42")) {
		t.Fatalf("request mode = %v, %v", requestMode, err)
	}
	if _, err := wireDHCPTurns(wireEnvelope{}, []byte("leftover"), server, client, rand.New(rand.NewSource(10))); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
}

func wireTestQUICLength(t *testing.T, data []byte) (uint64, int) {
	t.Helper()
	first := data[0]
	size := 1 << (first >> 6)
	if len(data) < size {
		t.Fatalf("truncated varint %x", data)
	}
	value := uint64(first & 0x3f)
	for i := 1; i < size; i++ {
		value = value<<8 | uint64(data[i])
	}
	return value, size
}

func wireTestQUICDecrypt(t *testing.T, packet []byte, secrets wireQUICSecrets) ([]byte, []byte) {
	t.Helper()
	buffer := append([]byte(nil), packet...)
	offset := 1 + 4
	offset += 1 + int(buffer[offset])
	offset += 1 + int(buffer[offset])
	_, size := wireTestQUICLength(t, buffer[offset:])
	offset += size
	length, size := wireTestQUICLength(t, buffer[offset:])
	offset += size
	packetNumberOffset := offset

	protector, err := aes.NewCipher(secrets.hp)
	if err != nil {
		t.Fatalf("hp cipher: %v", err)
	}
	mask := make([]byte, 16)
	protector.Encrypt(mask, buffer[packetNumberOffset+wireQUICHeaderProtect:][:16])
	buffer[0] ^= mask[0] & 0x0f
	packetNumberSize := int(buffer[0]&0x03) + 1
	for i := 0; i < packetNumberSize; i++ {
		buffer[packetNumberOffset+i] ^= mask[1+i]
	}
	header := buffer[:packetNumberOffset+packetNumberSize]
	ciphertext := buffer[packetNumberOffset+packetNumberSize:][:int(length)-packetNumberSize]

	var number uint64
	for i := 0; i < packetNumberSize; i++ {
		number = number<<8 | uint64(header[packetNumberOffset+i])
	}
	block, err := aes.NewCipher(secrets.key)
	if err != nil {
		t.Fatalf("key cipher: %v", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	payload, err := aead.Open(nil, wireQUICNonce(secrets.iv, number), ciphertext, header)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	return header, payload
}

func TestWireQUICInitialKeys(t *testing.T) {
	dcid := []byte{0x83, 0x94, 0xc8, 0xf0, 0x3e, 0x51, 0x57, 0x08}
	client := wireQUICInitialSecrets(dcid, "client in")
	if got := wireHex(client.key); got != "1f369613dd76d5467730efcbe3b1a22d" {
		t.Fatalf("client key = %s", got)
	}
	if got := wireHex(client.iv); got != "fa044b2f42a3fd3b46fb255c" {
		t.Fatalf("client iv = %s", got)
	}
	if got := wireHex(client.hp); got != "9f50449e04a0e810283a1e9933adedd2" {
		t.Fatalf("client hp = %s", got)
	}
	server := wireQUICInitialSecrets(dcid, "server in")
	if got := wireHex(server.key); got != "cf3a5331653c364c88f0f379b6067e37" {
		t.Fatalf("server key = %s", got)
	}
	if got := wireHex(server.iv); got != "0ac1493ca1905853b0bba03e" {
		t.Fatalf("server iv = %s", got)
	}
	if got := wireHex(server.hp); got != "c206b8d9b9f0f37644430b490eeaa314" {
		t.Fatalf("server hp = %s", got)
	}
}

func wireHex(data []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(data)*2)
	for _, value := range data {
		out = append(out, digits[value>>4], digits[value&0x0f])
	}
	return string(out)
}

func TestWireQUICTurns(t *testing.T) {
	turns, err := wireQUICTurns(wireQUICKeys{sni: "cdn.example.com", alpn: []string{"h3"}}, nil, rand.New(rand.NewSource(11)))
	if err != nil {
		t.Fatalf("wireQUICTurns() error = %v", err)
	}
	client, server := turns[0].data, turns[1].data
	if !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("directions = %v", turns)
	}
	if len(client) < wireQUICMinDatagram || len(server) < wireQUICMinDatagram {
		t.Fatalf("datagrams of %d and %d bytes", len(client), len(server))
	}
	if binary.BigEndian.Uint32(client[1:]) != wireQUICVersion1 {
		t.Fatalf("version = %x", client[1:5])
	}
	dcid := client[6 : 6+int(client[5])]
	scidLen := int(client[6+len(dcid)])
	scid := client[7+len(dcid) : 7+len(dcid)+scidLen]
	if !bytes.Equal(server[6:6+len(scid)], scid) {
		t.Fatal("the server must echo the client source id as its destination id")
	}
	_, payload := wireTestQUICDecrypt(t, client, wireQUICInitialSecrets(dcid, "client in"))
	if payload[0] != wireQUICFrameCrypto {
		t.Fatalf("payload starts with frame %#x", payload[0])
	}
	size, offset := wireTestQUICLength(t, payload[2:])
	hello := payload[2+offset:][:size]
	if hello[0] != wireTLSClientHello {
		t.Fatalf("handshake starts with %#x", hello[0])
	}
	if !bytes.Contains(hello, append([]byte{0, 0, 15}, "cdn.example.com"...)) {
		t.Fatal("client hello lacks sni")
	}
	_, payload = wireTestQUICDecrypt(t, server, wireQUICInitialSecrets(dcid, "server in"))
	size, offset = wireTestQUICLength(t, payload[2:])
	if serverHello := payload[2+offset:][:size]; serverHello[0] != wireTLSServerHello {
		t.Fatalf("server handshake starts with %#x", serverHello[0])
	}
	if _, err := wireQUICTurns(wireQUICKeys{}, nil, rand.New(rand.NewSource(12))); err == nil {
		t.Fatal("sni is required")
	}
	if _, err := wireQUICTurns(wireQUICKeys{sni: "a.example.com"}, []byte("leftover"), rand.New(rand.NewSource(13))); err == nil {
		t.Fatal("body after the envelope must be rejected")
	}
}

func TestWireTLSTurnsVersions(t *testing.T) {
	r := rand.New(rand.NewSource(14))
	cases := map[string]struct {
		version uint16
		legacy  uint16
		suite   uint16
		modern  bool
	}{
		"1.3": {wireTLSVersion13, wireTLSVersion12, wireTLSAES128GCM, true},
		"1.2": {wireTLSVersion12, wireTLSVersion12, wireTLSSuiteECDHE, false},
		"1.1": {wireTLSVersion11, wireTLSVersion11, wireTLSSuiteCBC, false},
		"1.0": {wireTLSVersion10, wireTLSVersion10, wireTLSSuiteCBC, false},
	}
	for name, want := range cases {
		turns, err := wireTLSTurns(wireTLSKeys{sni: "example.com", version: want.version}, nil, r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		hello := wireTLSRecords(t, turns[0].data)[0]
		if binary.BigEndian.Uint16(hello[9:]) != want.legacy {
			t.Fatalf("%s: legacy version = %x", name, hello[9:11])
		}
		hasSupportedVersions := bytes.Contains(hello, []byte{0x00, 0x2b})
		hasKeyShare := bytes.Contains(hello, []byte{0x00, 0x33})
		if hasSupportedVersions != want.modern || hasKeyShare != want.modern {
			t.Fatalf("%s: supported_versions %v, key_share %v", name, hasSupportedVersions, hasKeyShare)
		}
		server := wireTLSRecords(t, turns[1].data)[0]
		if suite := binary.BigEndian.Uint16(server[76:]); suite != want.suite {
			t.Fatalf("%s: server suite = %#x, want %#x", name, suite, want.suite)
		}
		if len(turns) != 4 {
			t.Fatalf("%s: %d turns", name, len(turns))
		}
	}
	turns, err := wireTLSTurns(wireTLSKeys{version: wireTLSVersion12, ciphers: []uint16{0x1302, 0x1303}, curves: []uint16{0x0017}}, nil, r)
	if err != nil {
		t.Fatalf("explicit lists: %v", err)
	}
	hello := wireTLSRecords(t, turns[0].data)[0]
	if !bytes.Contains(hello, []byte{0x13, 0x02, 0x13, 0x03}) || bytes.Contains(hello, []byte{0x13, 0x01}) {
		t.Fatalf("cipher list = %x", hello)
	}
	if !bytes.Contains(hello, []byte{0x00, 0x0a, 0x00, 0x04, 0x00, 0x02, 0x00, 0x17}) {
		t.Fatalf("supported groups = %x", hello)
	}
}

func TestWireDNSTurnsEDNSAndFlags(t *testing.T) {
	r := rand.New(rand.NewSource(15))
	answer := "b64payload.example.ru"
	turns, err := wireDNSTurns(wireDNSKeys{qname: "x.example.ru", qtype: wireDNSTypeTXT, qclass: wireDNSClassCH, answer: &answer, edns: true}, WireProtoUDP, nil, r)
	if err != nil {
		t.Fatalf("edns: %v", err)
	}
	query, response := turns[0].data, turns[1].data
	if binary.BigEndian.Uint16(query[10:]) != 1 || binary.BigEndian.Uint16(response[10:]) != 1 {
		t.Fatalf("additional count query %d, response %d", binary.BigEndian.Uint16(query[10:]), binary.BigEndian.Uint16(response[10:]))
	}
	opt := []byte{0x00, 0x00, 0x29, 0x04, 0xd0, 0, 0, 0, 0, 0, 0}
	if !bytes.HasSuffix(query, opt) || !bytes.HasSuffix(response, opt) {
		t.Fatalf("opt record = %x / %x", query, response)
	}
	if binary.BigEndian.Uint16(query[12+len("\x01x\x07example\x02ru\x00")+2:]) != wireDNSClassCH {
		t.Fatalf("question class = %x", query)
	}
	value := "truncated"
	turns, err = wireDNSTurns(wireDNSKeys{qname: "big.example.ru", qtype: wireDNSTypeTXT, answer: &value, truncated: true}, WireProtoUDP, nil, r)
	if err != nil {
		t.Fatalf("truncated: %v", err)
	}
	response = turns[1].data
	if binary.BigEndian.Uint16(response[2:])&wireDNSTruncated == 0 || binary.BigEndian.Uint16(response[6:]) != 0 {
		t.Fatalf("truncated response = %x", response[:12])
	}
	if len(response) != 12+len("\x03big\x07example\x02ru\x00")+4 {
		t.Fatalf("truncated response must carry the question only: %x", response)
	}
}

func wireTestMQTTPacket(t *testing.T, data []byte) (byte, []byte) {
	t.Helper()
	if len(data) < 2 {
		t.Fatalf("mqtt packet %x", data)
	}
	size, offset := 0, 1
	for shift := uint(0); ; shift += 7 {
		if offset >= len(data) {
			t.Fatalf("mqtt remaining length of %x", data)
		}
		digit := data[offset]
		offset++
		size |= int(digit&0x7f) << shift
		if digit&0x80 == 0 {
			break
		}
	}
	if offset+size > len(data) {
		t.Fatalf("mqtt body of %x", data)
	}
	return data[0], data[offset : offset+size]
}

func TestWireMQTTTurns(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	turns, err := wireMQTTTurns(wireMQTTKeys{user: "sensor", pass: "s3cret", topic: "plant/line/1", payload: "42"}, nil, r)
	if err != nil {
		t.Fatalf("wireMQTTTurns() error = %v", err)
	}
	if len(turns) != 9 || !turns[0].fromClient || turns[1].fromClient || !turns[8].fromClient {
		t.Fatalf("turns = %+v", turns)
	}
	header, body := wireTestMQTTPacket(t, turns[0].data)
	if header != 0x10 || !bytes.HasPrefix(body, []byte{0, 4, 'M', 'Q', 'T', 'T'}) || body[6] != 4 || body[7] != 0xc2 {
		t.Fatalf("connect = %x", turns[0].data)
	}
	header, body = wireTestMQTTPacket(t, turns[4].data)
	if header != 0x32 || !bytes.Contains(body, []byte("plant/line/1")) || !bytes.HasSuffix(body, []byte("42")) {
		t.Fatalf("publish = %x", turns[4].data)
	}
	header, _ = wireTestMQTTPacket(t, turns[6].data)
	if header != 0xc0 || turns[6].data[1] != 0 {
		t.Fatalf("pingreq = %x", turns[6].data)
	}
	if _, err := wireMQTTTurns(wireMQTTKeys{pass: "x"}, nil, r); err == nil {
		t.Fatal("password without user must be rejected")
	}
}

func TestWireTFTPTurns(t *testing.T) {
	count := 2
	turns, err := wireTFTPTurns(wireTFTPKeys{file: "boot.img", blocks: &count}, nil, rand.New(rand.NewSource(4)))
	if err != nil {
		t.Fatalf("wireTFTPTurns() error = %v", err)
	}
	if len(turns) != 1+2*count || !turns[0].fromClient {
		t.Fatalf("turns = %+v", turns)
	}
	request := turns[0].data
	if binary.BigEndian.Uint16(request) != 1 || !bytes.HasPrefix(request[2:], []byte("boot.img\x00octet\x00")) {
		t.Fatalf("rrq = %x", request)
	}
	for index := 0; index < count; index++ {
		data, ack := turns[1+2*index], turns[2+2*index]
		block := binary.BigEndian.Uint16(data.data[2:4])
		if binary.BigEndian.Uint16(data.data) != 3 || data.fromClient || binary.BigEndian.Uint16(ack.data) != 4 || !ack.fromClient {
			t.Fatalf("block %d = %x / %x", index, data.data, ack.data)
		}
		if block != uint16(index+1) || binary.BigEndian.Uint16(ack.data[2:4]) != block {
			t.Fatalf("block numbers %d vs %d", block, binary.BigEndian.Uint16(ack.data[2:4]))
		}
		if index == 0 && len(data.data)-4 != wireTFTPBlockSize {
			t.Fatalf("first block is %d bytes", len(data.data)-4)
		}
	}
}

func TestWireFTPTurnsAndData(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	client := wireAddress{ip: [4]byte{10, 0, 0, 5}, port: 41000}
	server := wireAddress{ip: [4]byte{198, 51, 100, 10}, port: 21}
	envelope := wireEnvelope{ftp: wireFTPKeys{pass: "s3cret"}}
	turns, err := wireFTPTurns(envelope.ftp, nil, server, client, r)
	if err != nil {
		t.Fatalf("wireFTPTurns() error = %v", err)
	}
	text := strings.Join(wireTurnText(turns), "")
	port := uint16(40000 + client.port%2000)
	for _, want := range []string{
		"220 (vsFTPd 3.0.5)\r\n", "USER anonymous\r\n", "PASS s3cret\r\n", "230 Login successful.\r\n",
		"PASV\r\n", fmt.Sprintf("227 Entering Passive Mode (198,51,100,10,%d,%d).", port>>8, port&0xff),
		"RETR /pub/config.txt\r\n", "226 Transfer complete.\r\n", "QUIT\r\n", "221 Goodbye.\r\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("control %q lacks %q", text, want)
		}
	}
	extras, err := wireDialectExtras(config.WireDialectFTP, WireProtoTCP, envelope, nil, server, client, r)
	if err != nil || len(extras) != 1 {
		t.Fatalf("extras = %+v, %v", extras, err)
	}
	if extras[0].proto != WireProtoTCP || extras[0].server.port != port || extras[0].turns[0].fromClient {
		t.Fatalf("data flow = %+v", extras[0])
	}
	if extras[0].client.port == 0 || extras[0].client.port == client.port || extras[0].client.ip != client.ip {
		t.Fatalf("data client = %+v, control port %d", extras[0].client, client.port)
	}
	if !bytes.Contains(extras[0].turns[0].data, []byte("host=10.0.0.10")) {
		t.Fatalf("data body = %q", extras[0].turns[0].data)
	}
	off := false
	envelope = wireEnvelope{ftp: wireFTPKeys{data: &off}}
	extras, err = wireDialectExtras(config.WireDialectFTP, WireProtoTCP, envelope, nil, server, client, r)
	if err != nil || len(extras) != 0 {
		t.Fatalf("data off extras = %+v, %v", extras, err)
	}
}

func TestWireSIPTurnsAndMedia(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	client := wireAddress{ip: [4]byte{10, 0, 0, 5}, port: 5060}
	server := wireAddress{ip: [4]byte{198, 51, 100, 10}, port: 5060}
	envelope := wireEnvelope{sip: wireSIPKeys{callee: "2001"}}
	turns, err := wireSIPTurns(envelope.sip, nil, server, client, r)
	if err != nil {
		t.Fatalf("wireSIPTurns() error = %v", err)
	}
	if len(turns) != 7 || !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("turns = %+v", turns)
	}
	invite := string(turns[0].data)
	if !strings.HasPrefix(invite, "INVITE sip:2001@198.51.100.10 SIP/2.0\r\n") || !strings.Contains(invite, "CSeq: 1 INVITE\r\n") {
		t.Fatalf("invite = %q", invite)
	}
	_, sdp, ok := strings.Cut(invite, "\r\n\r\n")
	if !ok || !strings.Contains(invite, "Content-Length: "+strconv.Itoa(len(sdp))+"\r\n") {
		t.Fatalf("invite content length: %q", invite)
	}
	if !strings.Contains(string(turns[2].data), "180 Ringing") || !strings.Contains(string(turns[3].data), "200 OK") {
		t.Fatalf("responses = %q / %q", turns[2].data, turns[3].data)
	}
	extras, err := wireDialectExtras(config.WireDialectSIP, WireProtoUDP, envelope, nil, server, client, r)
	if err != nil || len(extras) != 1 {
		t.Fatalf("extras = %+v, %v", extras, err)
	}
	if extras[0].proto != WireProtoUDP || extras[0].server.port != 5062 || len(extras[0].turns) != 2*wireSIPMediaPackets {
		t.Fatalf("media flow = %+v", extras[0])
	}
	first := extras[0].turns[0]
	if !first.fromClient || first.data[0] != 0x80 || len(first.data) != 12+wireSIPMediaPayload || extras[0].turns[1].fromClient {
		t.Fatalf("rtp = %+v", first)
	}
}

func TestWireIMAPTurns(t *testing.T) {
	turns, err := wireIMAPTurns(wireIMAPKeys{user: "ivanov", pass: "secret"}, nil)
	if err != nil {
		t.Fatalf("wireIMAPTurns() error = %v", err)
	}
	text := strings.Join(wireTurnText(turns), "")
	for _, want := range []string{"* OK [CAPABILITY IMAP4rev1", "a001 CAPABILITY\r\n", "* CAPABILITY IMAP4rev1", "a002 LOGIN ivanov secret\r\n", "* 3 EXISTS", "a003 OK [READ-WRITE]", "a004 FETCH", "a005 LOGOUT"} {
		if !strings.Contains(text, want) {
			t.Fatalf("imap %q lacks %q", text, want)
		}
	}
}

func TestWirePOP3Turns(t *testing.T) {
	count := 2
	turns, err := wirePOP3Turns(wirePOP3Keys{messages: &count})
	if err != nil {
		t.Fatalf("wirePOP3Turns() error = %v", err)
	}
	text := strings.Join(wireTurnText(turns), "")
	for _, want := range []string{"+OK Dovecot ready.", "USER ivanov", "PASS secret", "STAT", "LIST", "RETR 1", "+OK 2 messages"} {
		if !strings.Contains(text, want) {
			t.Fatalf("pop3 %q lacks %q", text, want)
		}
	}
}

func TestWireSenderFTPWritesTwoSessions(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	target := testWireTarget()
	target.Wire.Dialect = config.WireDialectFTP
	target.Target = "198.51.100.10:21"
	sender, err := NewWireSender(target)
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("@app: ftp\n@ftp.user: deploy\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	syns, dataPorts := 0, map[uint16]bool{}
	for _, frame := range link.frames {
		packet := parseWireFrame(t, frame)
		if packet.proto != wireIPProtoTCP {
			t.Fatalf("frame protocol = %d", packet.proto)
		}
		if packet.flags == wireTCPFlagSYN {
			syns++
			dataPorts[packet.dstPort] = true
		}
	}
	if syns != 2 || !dataPorts[21] || len(dataPorts) != 2 {
		t.Fatalf("syns = %d, ports = %v", syns, dataPorts)
	}
}

func TestWireSenderSIPWritesMedia(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	target := testWireTarget()
	target.Wire.Dialect = config.WireDialectSIP
	target.Target = "198.51.100.10:5060"
	sender, err := NewWireSender(target)
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("@app: sip\n@sip.packets: 4\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if len(link.frames) != 7+8 {
		t.Fatalf("frames = %d", len(link.frames))
	}
	for index, frame := range link.frames[:7] {
		if packet := parseWireFrame(t, frame); packet.proto != wireIPProtoUDP || packet.srcPort != 5060 && packet.dstPort != 5060 {
			t.Fatalf("control frame %d = %+v", index, packet)
		}
	}
	for index, frame := range link.frames[7:] {
		packet := parseWireFrame(t, frame)
		if packet.srcPort != 5062 && packet.dstPort != 5062 {
			t.Fatalf("media frame %d = %+v", index, packet)
		}
	}
}

type wireTestH2Frame struct {
	typ    byte
	flags  byte
	stream uint32
	body   []byte
}

func wireTestH2Frames(t *testing.T, data []byte) []wireTestH2Frame {
	t.Helper()
	var frames []wireTestH2Frame
	for len(data) > 0 {
		if len(data) < 9 {
			t.Fatalf("truncated http2 frame %x", data)
		}
		length := int(data[0])<<16 | int(data[1])<<8 | int(data[2])
		if len(data) < 9+length {
			t.Fatalf("http2 frame of %d bytes in %d", length, len(data))
		}
		frames = append(frames, wireTestH2Frame{typ: data[3], flags: data[4], stream: binary.BigEndian.Uint32(append([]byte{0}, data[5:9]...)) & 0x7fffffff, body: data[9 : 9+length]})
		data = data[9+length:]
	}
	return frames
}

func TestWireHTTP2Turns(t *testing.T) {
	r := rand.New(rand.NewSource(21))
	server := wireAddress{ip: [4]byte{198, 51, 100, 10}, port: 80}
	turns, err := wireHTTP2Turns(wireHTTP2Keys{path: "/api/health", agent: "epsgen-test"}, nil, server, r)
	if err != nil {
		t.Fatalf("wireHTTP2Turns() error = %v", err)
	}
	if len(turns) != 8 || !turns[0].fromClient {
		t.Fatalf("turns = %d", len(turns))
	}
	open := turns[0].data
	if !bytes.HasPrefix(open, []byte(wireH2Preface)) {
		t.Fatalf("client preface = %q", open)
	}
	frames := wireTestH2Frames(t, open[len(wireH2Preface):])
	if len(frames) != 1 || frames[0].typ != wireH2FrameSettings || len(frames[0].body)%6 != 0 {
		t.Fatalf("client settings = %+v", frames)
	}
	request := wireTestH2Frames(t, turns[2].data)
	last := request[len(request)-1]
	if last.typ != wireH2FrameHeaders || last.flags&(wireH2FlagEndHeaders|wireH2FlagEndStream) != wireH2FlagEndHeaders|wireH2FlagEndStream || !bytes.Contains(last.body, []byte("/api/health")) || !bytes.Contains(last.body, []byte(":method")) {
		t.Fatalf("request = %+v", last)
	}
	response := wireTestH2Frames(t, turns[3].data)
	var data []byte
	for _, frame := range response {
		if frame.typ == wireH2FrameHeaders && !bytes.Contains(frame.body, []byte("200")) {
			t.Fatalf("response headers = %q", frame.body)
		}
		if frame.typ == wireH2FrameData {
			data = frame.body
		}
	}
	if string(data) != "epsgen http2 check\n" {
		t.Fatalf("response body = %q", data)
	}
}

func TestWireSNMPTrap(t *testing.T) {
	uptime := uint32(12456)
	turns, err := wireSNMPTurns(wireSNMPKeys{mode: "trap", uptime: &uptime}, nil, rand.New(rand.NewSource(22)))
	if err != nil {
		t.Fatalf("wireSNMPTurns() error = %v", err)
	}
	if len(turns) != 1 || !turns[0].fromClient {
		t.Fatalf("turns = %+v", turns)
	}
	tag, content, _ := wireTestBER(t, turns[0].data)
	if tag != 0x30 || len(content) < 12 || content[0] != 0x02 || content[2] != wireSNMPVersion2c {
		t.Fatalf("message = %x", turns[0].data)
	}
	if !bytes.Contains(content, []byte{0x04, 6, 'p', 'u', 'b', 'l', 'i', 'c'}) {
		t.Fatalf("community = %x", content)
	}
	if !bytes.Contains(content, []byte{0xa7}) {
		t.Fatalf("pdu tag = %x", content)
	}
	for _, want := range [][]byte{
		{0x2b, 0x06, 0x01, 0x02, 0x01, 0x01, 0x03, 0x00},
		{0x43, 0x02, 0x30, 0xa8},
		{0x2b, 0x06, 0x01, 0x06, 0x03, 0x01, 0x01, 0x05, 0x03},
	} {
		if !bytes.Contains(content, want) {
			t.Fatalf("trap lacks %x: %x", want, content)
		}
	}
	one := wireSNMPVersion1
	if _, err := wireSNMPTurns(wireSNMPKeys{mode: "trap", version: &one}, nil, rand.New(rand.NewSource(1))); err == nil {
		t.Fatal("v1 trap must be rejected")
	}
}

func wireTestQUICHeader(t *testing.T, packet []byte) (dcid, scid []byte) {
	t.Helper()
	if len(packet) < 7 {
		t.Fatalf("short quic packet %x", packet)
	}
	offset := 6
	dcid = packet[offset : offset+int(packet[5])]
	offset += int(packet[5])
	scid = packet[offset+1 : offset+1+int(packet[offset])]
	return dcid, scid
}

func TestWireQUICRetryAndNegotiation(t *testing.T) {
	negotiate := true
	turns, err := wireQUICTurns(wireQUICKeys{sni: "cdn.example.com", negotiate: &negotiate}, nil, rand.New(rand.NewSource(31)))
	if err != nil {
		t.Fatalf("negotiate: %v", err)
	}
	if len(turns) != 4 || !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("negotiate turns = %d", len(turns))
	}
	probe := turns[0].data
	if binary.BigEndian.Uint32(probe[1:5]) != wireQUICVersionProbe || len(probe) != wireQUICMinDatagram {
		t.Fatalf("probe version = %x, %d bytes", probe[1:5], len(probe))
	}
	vn := turns[1].data
	if binary.BigEndian.Uint32(vn[1:5]) != 0 || binary.BigEndian.Uint32(vn[len(vn)-8:]) != wireQUICVersion1 ||
		binary.BigEndian.Uint32(vn[len(vn)-4:]) != wireQUICVersionDraft {
		t.Fatalf("version negotiation = %x", vn)
	}

	retry := true
	turns, err = wireQUICTurns(wireQUICKeys{sni: "cdn.example.com", retry: &retry}, nil, rand.New(rand.NewSource(32)))
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(turns) != 4 {
		t.Fatalf("retry turns = %d", len(turns))
	}
	_, firstSCID := wireTestQUICHeader(t, turns[0].data)
	retryPacket := turns[1].data
	if retryPacket[0]&0xf0 != wireQUICLongRetry || binary.BigEndian.Uint32(retryPacket[1:5]) != wireQUICVersion1 {
		t.Fatalf("retry header = %x", retryPacket[:5])
	}
	if !bytes.Equal(retryPacket[6:6+len(firstSCID)], firstSCID) {
		t.Fatalf("retry dcid = %x, want %x", retryPacket[6:6+len(firstSCID)], firstSCID)
	}
	offset := 6 + len(firstSCID)
	newSCID := retryPacket[offset+1 : offset+1+int(retryPacket[offset])]
	token := retryPacket[offset+1+len(newSCID) : len(retryPacket)-wireQUICAEADTag]
	dcid, scid := wireTestQUICHeader(t, turns[2].data)
	if !bytes.Equal(dcid, newSCID) || len(scid) != 8 {
		t.Fatalf("second initial dcid = %x, scid = %x", dcid, scid)
	}
	headerEnd := 6 + len(dcid) + 1 + len(scid)
	size, _ := wireTestQUICLength(t, turns[2].data[headerEnd:])
	if !bytes.Equal(turns[2].data[headerEnd+1:headerEnd+1+int(size)], token) {
		t.Fatalf("second initial token = %x", turns[2].data[headerEnd:])
	}
	_, payload := wireTestQUICDecrypt(t, turns[3].data, wireQUICInitialSecrets(newSCID, "server in"))
	if len(payload) == 0 || payload[0] != wireQUICFrameCrypto {
		t.Fatalf("server initial payload = %x", payload)
	}
}

func TestWireSenderICMP(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	target := testWireTarget()
	target.Wire.Dialect = config.WireDialectRaw
	sender, err := NewWireSender(target)
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	if err := sender.Send(context.Background(), []byte("@proto: icmp\n@client: 10.77.0.9\nPING-PAYLOAD\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if len(link.frames) != 2 {
		t.Fatalf("frames = %d, want request and reply", len(link.frames))
	}
	request, reply := parseWireFrame(t, link.frames[0]), parseWireFrame(t, link.frames[1])
	if request.proto != wireIPProtoICMP || request.srcIP != [4]byte{10, 77, 0, 9} || request.dstIP != [4]byte{198, 51, 100, 10} {
		t.Fatalf("request = %+v", request)
	}
	if reply.srcIP != request.dstIP || reply.dstIP != request.srcIP {
		t.Fatalf("reply addresses = %+v", reply)
	}
	if request.payload[0] != wireICMPEchoRequest || reply.payload[0] != wireICMPEchoReply {
		t.Fatalf("icmp types = %d/%d", request.payload[0], reply.payload[0])
	}
	if !bytes.Equal(request.payload[4:8], reply.payload[4:8]) {
		t.Fatalf("id and seq must match: %x / %x", request.payload[4:8], reply.payload[4:8])
	}
	if !bytes.Equal(request.payload[8:], []byte("PING-PAYLOAD\n")) || !bytes.Equal(request.payload[8:], reply.payload[8:]) {
		t.Fatalf("payload = %q / %q", request.payload[8:], reply.payload[8:])
	}
	for _, bad := range []string{
		"@proto: icmp\n>>>\nPING\n",
		"@proto: icmp\n@app: http\nPING\n",
		"@proto: icmp\n@app: quic\nPING\n",
	} {
		if err := sender.Send(context.Background(), []byte(bad)); err == nil {
			t.Fatalf("Send(%q) error = nil", bad)
		}
	}
}

func TestReadWireImportICMP(t *testing.T) {
	flow := wireImportOne(t, wireImportPCAP(t, "@proto: icmp\n@client: 10.1.1.1\nPING\n"))
	if flow.Proto != WireProtoICMP || flow.Turns != 2 {
		t.Fatalf("flow = %+v", flow)
	}
	for _, want := range []string{"@proto: icmp\n", "@app: raw\n", "@client: 10.1.1.1\n", "@server: 10.2.2.2\n", ">>> lf\nPING\n", "<<< lf\nPING\n"} {
		if !strings.Contains(flow.Template, want) {
			t.Fatalf("template %q lacks %q", flow.Template, want)
		}
	}
}

func TestWireEnvelopeDialectKeys(t *testing.T) {
	payload := "@app: snmp\n@snmp.version: 1\n@snmp.community: public\n@snmp.oid: 1.3.6.1.2.1.1.5.0\n@snmp.value: core-sw-1\nbody"
	envelope, rest, err := parseWireEnvelope([]byte(payload))
	if err != nil || string(rest) != "body" || envelope.snmp.oid != "1.3.6.1.2.1.1.5.0" || envelope.snmp.version == nil || *envelope.snmp.version != wireSNMPVersion1 {
		t.Fatalf("snmp keys = %+v, %q, %v", envelope.snmp, rest, err)
	}
	for _, line := range []string{
		"@ssh.software: ", "@ssh.kex: a,,b", "@ssh.software: two\tlines",
		"@snmp.version: 3", "@snmp.community:", "@snmp.oid: 9.1", "@snmp.oid: 1.40.1.1",
		"@radius.user:", "@radius.nas: localhost", "@radius.reply: maybe",
		"@dhcp.mode: renew", "@dhcp.broadcast: maybe", "@dhcp.offered: 10.0.0", "@dhcp.fingerprint: 0,1",
		"@quic.sni: ", "@tls.version: 1.4", "@tls.ciphers: 0xzz", "@tls.curves: ,",
		"@dns.qclass: HS", "@dns.edns: ono", "@dns.tc: maybe",
		"@unknown.key: x",
	} {
		if _, _, err := parseWireEnvelope([]byte(line + "\nbody")); err == nil {
			t.Errorf("parseWireEnvelope(%q) error = nil", line)
		}
	}
	for _, item := range []struct{ app, line, owner string }{
		{"tls", "@snmp.community: public", "snmp"},
		{"http", "@ssh.kex: curve25519-sha256", "ssh"},
		{"snmp", "@radius.user: a", "radius"},
		{"radius", "@dhcp.mode: request", "dhcp"},
		{"dhcp", "@quic.sni: a.example.com", "quic"},
		{"quic", "@tls.sni: a.example.com", "tls"},
		{"smtp", "@dns.qname: a.ru", "dns"},
	} {
		envelope, _, err := parseWireEnvelope([]byte("@app: " + item.app + "\n" + item.line + "\nbody"))
		if err != nil {
			t.Fatalf("%s with %s: %v", item.app, item.line, err)
		}
		if err := envelope.checkApp(item.app); err == nil {
			t.Errorf("%s with %s must be rejected", item.app, item.line)
		}
		if err := envelope.checkApp(item.owner); err != nil {
			t.Errorf("%s with %s must be accepted: %v", item.owner, item.line, err)
		}
	}
}

func TestWireSenderNewDialects(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	cases := []struct {
		payload string
		port    uint16
		udp     bool
	}{
		{"@app: ssh\n", 22, false},
		{"@app: snmp\n", 161, true},
		{"@app: radius\n@radius.user: ivanov\n", 1812, true},
		{"@app: quic\n@quic.sni: example.com\n", 443, true},
	}
	for _, want := range cases {
		link.frames = nil
		if err := sender.Send(context.Background(), []byte(want.payload)); err != nil {
			t.Fatalf("%s: %v", want.payload, err)
		}
		first := parseWireFrame(t, link.frames[0])
		if first.dstPort != want.port {
			t.Fatalf("%s: port %d, want %d", want.payload, first.dstPort, want.port)
		}
		if want.udp != (first.proto == wireIPProtoUDP) || first.proto != wireIPProtoUDP && first.proto != wireIPProtoTCP {
			t.Fatalf("%s: proto %d", want.payload, first.proto)
		}
		if want.udp && len(link.frames) != 2 {
			t.Fatalf("%s: %d datagrams, want 2", want.payload, len(link.frames))
		}
		if !want.udp && len(link.frames) != 14 {
			t.Fatalf("%s: %d frames, want a full tcp session", want.payload, len(link.frames))
		}
	}

	link.frames = nil
	payload := "@app: dhcp\n@server: 192.168.1.1\n@client: 0.0.0.0\n@client-mac: 00:1b:21:aa:bb:cc\n"
	if err := sender.Send(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("dhcp: %v", err)
	}
	if len(link.frames) != 4 {
		t.Fatalf("dhcp frames = %d", len(link.frames))
	}
	for i, frame := range link.frames {
		packet := parseWireFrame(t, frame)
		if packet.dstIP != wireBroadcastIP || packet.dstMAC != wireBroadcastMAC {
			t.Fatalf("frame %d goes to %v/%v", i, packet.dstIP, packet.dstMAC)
		}
		if packet.srcMAC != [6]byte{0x00, 0x1b, 0x21, 0xaa, 0xbb, 0xcc} && i%2 == 0 {
			t.Fatalf("frame %d source mac = %v", i, packet.srcMAC)
		}
		if i%2 == 0 && (packet.srcPort != wireDHCPClientPort || packet.dstPort != wireDHCPServerPort) {
			t.Fatalf("frame %d ports = %d -> %d", i, packet.srcPort, packet.dstPort)
		}
		if i%2 == 1 && (packet.srcPort != wireDHCPServerPort || packet.dstPort != wireDHCPClientPort) {
			t.Fatalf("frame %d ports = %d -> %d", i, packet.srcPort, packet.dstPort)
		}
	}

	link.frames = nil
	if err := sender.Send(context.Background(), []byte("@app: dhcp\n@server: 192.168.1.1\n@client: 0.0.0.0\n@dhcp.broadcast: off\n")); err != nil {
		t.Fatalf("unicast dhcp: %v", err)
	}
	if packet := parseWireFrame(t, link.frames[0]); packet.dstIP != [4]byte{192, 168, 1, 1} {
		t.Fatalf("unicast dhcp goes to %v", packet.dstIP)
	}
}

func TestWireLDAPTurns(t *testing.T) {
	keys := wireLDAPKeys{dn: "cn=admin,dc=corp,dc=ru", pass: "s3cret"}
	turns, err := wireLDAPTurns(keys, nil)
	if err != nil || len(turns) != 3 || !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	tag, content, _ := wireTestBER(t, turns[0].data)
	if tag != 0x30 || content[0] != 0x02 || content[2] != 1 || content[3] != 0x60 {
		t.Fatalf("bind = %x", turns[0].data)
	}
	if !bytes.Contains(content, []byte("cn=admin,dc=corp,dc=ru")) || !bytes.Contains(content, []byte("s3cret")) {
		t.Fatalf("bind body = %x", content)
	}
	if tag, _, _ := wireTestBER(t, turns[1].data); tag != 0x30 {
		t.Fatalf("response tag = %#x", tag)
	}
}

func TestWireKRB5Turns(t *testing.T) {
	turns, err := wireKRB5Turns(wireKRB5Keys{realm: "CORP.RU", principal: "ivanov"}, nil, rand.New(rand.NewSource(41)))
	if err != nil || len(turns) != 2 || !turns[0].fromClient {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	if turns[0].data[0] != 0x6a || turns[1].data[0] != 0x6b {
		t.Fatalf("application tags = %#x / %#x", turns[0].data[0], turns[1].data[0])
	}
	for _, turn := range turns {
		data := turn.data
		offset := 1
		if data[offset]&0x80 != 0 {
			offset += int(data[offset]&0x7f) + 1
		} else {
			offset++
		}
		if data[offset] != 0x30 {
			t.Fatalf("application wrapper = %x", data[:offset+1])
		}
	}
	if !bytes.Contains(turns[0].data, []byte("CORP.RU")) || !bytes.Contains(turns[0].data, []byte("krbtgt")) || !bytes.Contains(turns[0].data, []byte("ivanov")) {
		t.Fatalf("as-req = %x", turns[0].data[:64])
	}
}

func TestWireSMB2Turns(t *testing.T) {
	turns, err := wireSMB2Turns(wireSMB2Keys{dialect: "3.1.1"}, nil, rand.New(rand.NewSource(42)))
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	request := turns[0].data
	if int(request[1])<<16|int(request[2])<<8|int(request[3]) != len(request)-4 {
		t.Fatalf("netbios length = %x", request[:4])
	}
	if !bytes.HasPrefix(request[4:], []byte{0xfe, 'S', 'M', 'B'}) {
		t.Fatalf("smb2 header = %x", request[4:8])
	}
	if len(request) != 4+64+44 {
		t.Fatalf("negotiate request length = %d, want %d", len(request), 4+64+44)
	}
	if binary.LittleEndian.Uint16(request[4+12:]) != 0 || binary.LittleEndian.Uint32(request[4+16:]) != 0 {
		t.Fatalf("negotiate request = %x", request[4:24])
	}
	response := turns[1].data
	if binary.LittleEndian.Uint32(response[4+16:]) != 1 || binary.LittleEndian.Uint16(response[4+64+4:]) != 0x0311 {
		t.Fatalf("negotiate response = %x", response[4:80])
	}
}

func TestWireRDPTurns(t *testing.T) {
	turns, err := wireRDPTurns(wireRDPKeys{cookie: "mstshash=ivanov"}, nil)
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	request := turns[0].data
	if request[0] != 3 || request[1] != 0 || int(binary.BigEndian.Uint16(request[2:])) != len(request) {
		t.Fatalf("tpkt = %x", request[:4])
	}
	if int(request[4]) != len(request)-4-1 || request[5] != 0xe0 || !bytes.Contains(request, []byte("Cookie: mstshash=ivanov\r\n")) {
		t.Fatalf("x224 = %x", request[4:])
	}
	if turns[1].data[5] != 0xd0 {
		t.Fatalf("x224 confirm = %x", turns[1].data[4:8])
	}
}

func TestWireDCERPCTurns(t *testing.T) {
	abstract, _ := wireUUIDBytes(wireDCERPCDefaultInterface)
	transfer, _ := wireUUIDBytes(wireDCERPCNDR)
	turns, err := wireDCERPCTurns(wireDCERPCKeys{}, nil)
	if err != nil || len(turns) != 2 || !turns[0].fromClient || turns[1].fromClient {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	bind := turns[0].data
	if bind[0] != 5 || bind[1] != 0 || bind[2] != 11 || bind[3] != 0x03 || bind[4] != 0x10 {
		t.Fatalf("bind header = %x", bind[:16])
	}
	if len(bind) != 72 || int(binary.LittleEndian.Uint16(bind[8:])) != len(bind) {
		t.Fatalf("bind size = %d, frag length %d", len(bind), binary.LittleEndian.Uint16(bind[8:]))
	}
	if bind[24] != 0x01 || bind[30] != 0x01 || bind[31] != 0x00 {
		t.Fatalf("bind items = %x", bind[16:32])
	}
	if !bytes.Equal(bind[32:48], abstract) || binary.LittleEndian.Uint16(bind[48:]) != 3 {
		t.Fatalf("interface uuid = %x", bind[32:52])
	}
	ack := turns[1].data
	if ack[2] != 12 || len(ack) != 72 || int(binary.LittleEndian.Uint16(ack[8:])) != len(ack) {
		t.Fatalf("bind ack = %x", ack[:24])
	}
	if !bytes.Contains(ack, []byte(wireDCERPCPipe)) {
		t.Fatalf("bind ack address = %x", ack[24:])
	}
	tail := ack[len(ack)-24:]
	if !bytes.Equal(tail[:4], []byte{0, 0, 0, 0}) || !bytes.Equal(tail[4:20], transfer) || !bytes.Equal(tail[20:], []byte{2, 0, 0, 0}) {
		t.Fatalf("bind ack result = %x", tail)
	}
}

func TestWireNFSTurns(t *testing.T) {
	turns, err := wireNFSTurns(wireNFSKeys{}, WireProtoUDP, nil, rand.New(rand.NewSource(43)))
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	call := turns[0].data
	if len(call) != 40 || len(turns[1].data) != 24 {
		t.Fatalf("rpc sizes = %d / %d", len(call), len(turns[1].data))
	}
	if binary.BigEndian.Uint32(call[4:]) != 0 || binary.BigEndian.Uint32(call[8:]) != 2 || binary.BigEndian.Uint32(call[12:]) != wireNFSDefaultProgram {
		t.Fatalf("rpc call = %x", call)
	}
	reply := turns[1].data
	if binary.BigEndian.Uint32(reply[0:]) != binary.BigEndian.Uint32(call[0:]) || binary.BigEndian.Uint32(reply[4:]) != 1 {
		t.Fatalf("rpc reply = %x", reply)
	}

	turns, err = wireNFSTurns(wireNFSKeys{}, WireProtoTCP, nil, rand.New(rand.NewSource(43)))
	if err != nil || len(turns) != 2 {
		t.Fatalf("tcp turns = %d, %v", len(turns), err)
	}
	for index, want := range []int{44, 28} {
		data := turns[index].data
		if len(data) != want || binary.BigEndian.Uint32(data) != 0x80000000|uint32(want-4) {
			t.Fatalf("tcp record %d = %x", index, data)
		}
	}
}

func TestWireIKEv2Turns(t *testing.T) {
	turns, err := wireIKEv2Turns(wireIKEv2Keys{}, nil, rand.New(rand.NewSource(44)))
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	request := turns[0].data
	if request[16] != wireIKEv2PayloadSA || request[17] != wireIKEv2Version || request[18] != wireIKEv2ExchangeInit {
		t.Fatalf("ike header = %x", request[:28])
	}
	if int(binary.BigEndian.Uint32(request[24:])) != len(request) {
		t.Fatalf("ike length = %d, want %d", binary.BigEndian.Uint32(request[24:]), len(request))
	}
	length := int(binary.BigEndian.Uint16(request[28+2:]))
	next := request[28]
	if next != wireIKEv2PayloadKE || length != 4+len(wireIKEv2SAPayload(1)) {
		t.Fatalf("sa payload = next %d, length %d", next, length)
	}
}

func TestWireSenderAllDialects(t *testing.T) {
	link := &wireFakeLink{mtu: 1500}
	withWireLink(t, link)
	sender, err := NewWireSender(testWireTarget())
	if err != nil {
		t.Fatalf("NewWireSender() error = %v", err)
	}
	cases := []struct {
		payload string
		port    uint16
		udp     bool
		frames  int
	}{
		{"@app: mqtt\n", 1883, false, 0},
		{"@app: tftp\n", 69, true, 5},
		{"@app: ftp\n", 21, false, 0},
		{"@app: imap\n@imap.user: ivanov\n", 143, false, 0},
		{"@app: pop3\n", 110, false, 0},
		{"@app: http2\n@http2.path: /health\n", 80, false, 0},
		{"@app: sip\n@sip.packets: 2\n", 5060, true, 11},
		{"@app: ldap\n", 389, false, 0},
		{"@app: krb5\n", 88, true, 2},
		{"@app: smb2\n", 445, false, 0},
		{"@app: rdp\n", 3389, false, 0},
		{"@app: dcerpc\n", 135, false, 0},
		{"@app: nfs\n", 2049, false, 0},
		{"@app: ikev2\n", 500, true, 2},
		{"@app: snmp\n@snmp.mode: trap\n", 162, true, 1},
		{"@proto: icmp\n@app: raw\nPING\n", 0, false, 2},
	}
	for _, want := range cases {
		link.frames = nil
		if err := sender.Send(context.Background(), []byte(want.payload)); err != nil {
			t.Fatalf("%s: %v", want.payload, err)
		}
		first := parseWireFrame(t, link.frames[0])
		if first.dstPort != want.port {
			t.Fatalf("%s: port %d, want %d", want.payload, first.dstPort, want.port)
		}
		if want.udp != (first.proto == wireIPProtoUDP) {
			t.Fatalf("%s: proto %d", want.payload, first.proto)
		}
		if want.frames > 0 && len(link.frames) != want.frames {
			t.Fatalf("%s: %d frames, want %d", want.payload, len(link.frames), want.frames)
		}
		if len(link.frames) == 0 {
			t.Fatalf("%s: no frames", want.payload)
		}
	}
}

func TestParseWireEnvelopeDigitKeys(t *testing.T) {
	envelope, rest, err := parseWireEnvelope([]byte("@app: http2\n@http2.path: /health\n@pop3.messages: 3\nbody"))
	if err != nil || string(rest) != "body" || envelope.http2.path != "/health" || envelope.pop3.messages == nil || *envelope.pop3.messages != 3 {
		t.Fatalf("digit keys = %+v, %q, %v", envelope, rest, err)
	}
	for _, payload := range []string{"@ikev2.proposals: 2\nbody", "@krb5.realm: CORP.LOCAL\nbody", "@smb2.dialect: 3.1.1\nbody"} {
		envelope, rest, err := parseWireEnvelope([]byte(payload))
		if err != nil || string(rest) != "body" {
			t.Fatalf("%q = %+v, %q, %v", payload, envelope, rest, err)
		}
	}
}

func wireTestQUICDecryptNoToken(t *testing.T, packet []byte, secrets wireQUICSecrets) ([]byte, []byte) {
	t.Helper()
	buffer := append([]byte(nil), packet...)
	offset := 5
	offset += 1 + int(buffer[offset])
	offset += 1 + int(buffer[offset])
	length, size := wireTestQUICLength(t, buffer[offset:])
	offset += size
	packetNumberOffset := offset

	protector, err := aes.NewCipher(secrets.hp)
	if err != nil {
		t.Fatalf("hp cipher: %v", err)
	}
	mask := make([]byte, 16)
	protector.Encrypt(mask, buffer[packetNumberOffset+wireQUICHeaderProtect:][:16])
	buffer[0] ^= mask[0] & 0x0f
	numberSize := int(buffer[0]&0x03) + 1
	for i := 0; i < numberSize; i++ {
		buffer[packetNumberOffset+i] ^= mask[1+i]
	}
	header := buffer[:packetNumberOffset+numberSize]
	ciphertext := buffer[packetNumberOffset+numberSize:][:int(length)-numberSize]
	var number uint64
	for i := 0; i < numberSize; i++ {
		number = number<<8 | uint64(header[packetNumberOffset+i])
	}
	block, err := aes.NewCipher(secrets.key)
	if err != nil {
		t.Fatalf("key cipher: %v", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	payload, err := aead.Open(nil, wireQUICNonce(secrets.iv, number), ciphertext, header)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	return header, payload
}

func wireTestQUICCrypto(t *testing.T, payload []byte) []byte {
	t.Helper()
	if len(payload) < 3 || payload[0] != wireQUICFrameCrypto {
		t.Fatalf("crypto frame = %x", payload[:min(8, len(payload))])
	}
	offset := 1
	_, size := wireTestQUICLength(t, payload[offset:])
	offset += size
	length, size := wireTestQUICLength(t, payload[offset:])
	offset += size
	return payload[offset : offset+int(length)]
}

func TestWireQUICEarlyData(t *testing.T) {
	early := true
	turns, err := wireQUICTurns(wireQUICKeys{sni: "cdn.example.com", earlyData: &early}, nil, rand.New(rand.NewSource(51)))
	if err != nil {
		t.Fatalf("wireQUICTurns() error = %v", err)
	}
	if len(turns) != 3 || !turns[0].fromClient || !turns[1].fromClient || turns[2].fromClient {
		t.Fatalf("turns = %d", len(turns))
	}
	initial := turns[0].data
	dcid, _ := wireTestQUICHeader(t, initial)
	_, payload := wireTestQUICDecrypt(t, initial, wireQUICInitialSecrets(dcid, "client in"))
	hello := wireTestQUICCrypto(t, payload)
	if len(hello) == 0 {
		t.Fatal("empty client hello")
	}
	if turns[1].data[0]&0xf0 != wireQUICLong0RTT {
		t.Fatalf("0-rtt type = %x", turns[1].data[0])
	}
	_, data := wireTestQUICDecryptNoToken(t, turns[1].data, wireQUIC0RTTSecrets(dcid, hello))
	if !bytes.Contains(data, []byte("GET / HTTP/3")) {
		t.Fatalf("0-rtt payload = %q", data)
	}
	retry := true
	if _, err := wireQUICTurns(wireQUICKeys{sni: "cdn.example.com", earlyData: &early, retry: &retry}, nil, rand.New(rand.NewSource(52))); err == nil {
		t.Fatal("0-rtt with retry must be rejected")
	}
}
