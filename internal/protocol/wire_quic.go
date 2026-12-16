package protocol

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireQUICVersion1      = 0x00000001
	wireQUICVersionDraft  = 0xff00001d
	wireQUICVersionProbe  = 0x1a2a3a4a
	wireQUICLongInitial   = 0xc0
	wireQUICLong0RTT      = 0xd0
	wireQUICLongRetry     = 0xf0
	wireQUICMinDatagram   = 1200
	wireQUICAEADTag       = 16
	wireQUICHeaderProtect = 4
	wireQUICMaxLength     = 1<<14 - 1
	wireQUICFrameCrypto   = 0x06
	wireQUICDefaultALPN   = "h3"
)

var wireQUICInitialSalt = []byte{
	0x38, 0x76, 0x2c, 0xf7, 0xf5, 0x59, 0x34, 0xb3, 0x4d, 0x17,
	0x9a, 0xe6, 0xa4, 0xc8, 0x0c, 0xad, 0xcc, 0xbb, 0x7f, 0x0a,
}

var wireQUICRetryKey = []byte{
	0xbe, 0x0c, 0x69, 0x0b, 0x9f, 0x66, 0x57, 0x5a,
	0x1d, 0x76, 0x6b, 0x54, 0xe3, 0x68, 0xc8, 0x4e,
}

var wireQUICRetryNonce = []byte{
	0x46, 0x15, 0x99, 0xd3, 0x5d, 0x63, 0x2b, 0xf2, 0x23, 0x98, 0x25, 0xbb,
}

type wireQUICKeys struct {
	sni       string
	alpn      []string
	retry     *bool
	negotiate *bool
	earlyData *bool
}

func (k *wireQUICKeys) set(key, value string) error {
	switch key {
	case "quic.sni":
		if value == "" || len(value) > 253 || strings.ContainsAny(value, " \t") {
			return fmt.Errorf("wire: @quic.sni must be a host name, got %q", value)
		}
		k.sni = value
	case "quic.alpn":
		k.alpn = nil
		for _, item := range strings.Split(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" || len(item) > 255 {
				return fmt.Errorf("wire: @quic.alpn: invalid protocol list %q", value)
			}
			k.alpn = append(k.alpn, item)
		}
	case "quic.retry":
		on, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @quic.retry: %w", err)
		}
		k.retry = &on
	case "quic.negotiate":
		on, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @quic.negotiate: %w", err)
		}
		k.negotiate = &on
	case "quic.early-data":
		on, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @quic.early-data: %w", err)
		}
		k.earlyData = &on
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireQUICKeys) used() bool {
	return k.sni != "" || k.alpn != nil || k.retry != nil || k.negotiate != nil || k.earlyData != nil
}

func (k wireQUICKeys) retryOn() bool {
	return k.retry != nil && *k.retry
}

func (k wireQUICKeys) negotiateOn() bool {
	return k.negotiate != nil && *k.negotiate
}

func (k wireQUICKeys) earlyOn() bool {
	return k.earlyData != nil && *k.earlyData
}

type wireQUICSecrets struct {
	key []byte
	iv  []byte
	hp  []byte
}

func wireQUICTurns(keys wireQUICKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app quic builds the exchange from @quic.* keys, the body after the envelope must be empty")
	}
	if keys.sni == "" {
		return nil, errors.New("wire: @app quic needs @quic.sni")
	}
	alpn := keys.alpn
	if len(alpn) == 0 {
		alpn = []string{wireQUICDefaultALPN}
	}
	dcid := wireRandomBytes(r, 8)
	scid := wireRandomBytes(r, 8)
	sessionID := wireRandomBytes(r, 32)
	hello := wireTLSClientHelloMessage(wireTLSKeys{sni: keys.sni, alpn: alpn}, wireTLSVersion13,
		wireTLSCipherSuites13, []uint16{wireTLSGroupX25519, 0x0017, 0x0018}, sessionID, r)
	serverHello := wireTLSServerHelloMessage(wireTLSVersion13, sessionID, r)

	clientInitial, err := wireQUICPacket(wireQUICInitialSecrets(dcid, "client in"), dcid, scid, nil, wireQUICCryptoFrame(hello))
	if err != nil {
		return nil, err
	}
	turns := make([]wireTurn, 0, 6)
	if keys.negotiateOn() {
		turns = append(turns,
			wireTurn{fromClient: true, data: wireQUICVersionNegotiationProbe(dcid, scid, r)},
			wireTurn{data: wireQUICVersionNegotiation(dcid, scid)},
		)
		dcid, scid = wireRandomBytes(r, 8), wireRandomBytes(r, 8)
		clientInitial, err = wireQUICPacket(wireQUICInitialSecrets(dcid, "client in"), dcid, scid, nil, wireQUICCryptoFrame(hello))
		if err != nil {
			return nil, err
		}
	}
	if keys.retryOn() {
		turns = append(turns, wireTurn{fromClient: true, data: clientInitial})
		retry, token, newSCID := wireQUICRetryPacket(dcid, scid, r)
		turns = append(turns, wireTurn{data: retry})
		dcid, scid = newSCID, wireRandomBytes(r, 8)
		clientInitial, err = wireQUICPacket(wireQUICInitialSecrets(dcid, "client in"), dcid, scid, token, wireQUICCryptoFrame(hello))
		if err != nil {
			return nil, err
		}
	}
	if keys.earlyOn() {
		if keys.retryOn() {
			return nil, fmt.Errorf("wire: @quic.early-data cannot be combined with @quic.retry")
		}
		early, err := wireQUICPacketType(wireQUICLong0RTT, wireQUIC0RTTSecrets(dcid, hello), dcid, scid, nil, wireQUICStreamFrame([]byte("GET / HTTP/3\r\n")))
		if err != nil {
			return nil, err
		}
		turns = append(turns, wireTurn{fromClient: true, data: clientInitial}, wireTurn{fromClient: true, data: early})
		clientInitial = nil
	}
	server, err := wireQUICPacket(wireQUICInitialSecrets(dcid, "server in"), scid, dcid, nil, wireQUICCryptoFrame(serverHello))
	if err != nil {
		return nil, err
	}
	if clientInitial != nil {
		turns = append(turns, wireTurn{fromClient: true, data: clientInitial})
	}
	return append(turns, wireTurn{data: server}), nil
}

func wireQUICVersionNegotiationProbe(dcid, scid []byte, r *rand.Rand) []byte {
	out := []byte{wireQUICLongInitial}
	out = binary.BigEndian.AppendUint32(out, wireQUICVersionProbe)
	out = append(out, byte(len(dcid)))
	out = append(out, dcid...)
	out = append(out, byte(len(scid)))
	out = append(out, scid...)
	out = append(out, 0)
	padding := wireQUICMinDatagram - len(out) - 2
	out = binary.BigEndian.AppendUint16(out, uint16(0x4000|padding))
	return append(out, wireRandomBytes(r, padding)...)
}

func wireQUICVersionNegotiation(dcid, scid []byte) []byte {
	out := []byte{0x80, 0, 0, 0, 0}
	out = append(out, byte(len(scid)))
	out = append(out, scid...)
	out = append(out, byte(len(dcid)))
	out = append(out, dcid...)
	out = binary.BigEndian.AppendUint32(out, wireQUICVersion1)
	return binary.BigEndian.AppendUint32(out, wireQUICVersionDraft)
}

func wireQUICRetryPacket(odcid, clientSCID []byte, r *rand.Rand) (packet, token, newSCID []byte) {
	newSCID = wireRandomBytes(r, 8)
	token = wireRandomBytes(r, 20)
	header := []byte{wireQUICLongRetry | byte(r.Intn(16))}
	header = binary.BigEndian.AppendUint32(header, wireQUICVersion1)
	header = append(header, byte(len(clientSCID)))
	header = append(header, clientSCID...)
	header = append(header, byte(len(newSCID)))
	header = append(header, newSCID...)
	header = append(header, token...)

	pseudo := append([]byte{byte(len(odcid))}, odcid...)
	pseudo = append(pseudo, header...)
	block, err := aes.NewCipher(wireQUICRetryKey)
	if err != nil {
		return nil, nil, nil
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, nil
	}
	return append(header, gcm.Seal(nil, wireQUICRetryNonce, nil, pseudo)...), token, newSCID
}

func wireQUICPacket(secrets wireQUICSecrets, dcid, scid, token, payload []byte) ([]byte, error) {
	return wireQUICPacketType(wireQUICLongInitial, secrets, dcid, scid, token, payload)
}

func wireQUICPacketType(ptype byte, secrets wireQUICSecrets, dcid, scid, token, payload []byte) ([]byte, error) {
	header := []byte{ptype}
	header = binary.BigEndian.AppendUint32(header, wireQUICVersion1)
	header = append(header, byte(len(dcid)))
	header = append(header, dcid...)
	header = append(header, byte(len(scid)))
	header = append(header, scid...)
	if ptype == wireQUICLongInitial {
		header = wireQUICAppendVarint(header, uint64(len(token)))
		header = append(header, token...)
	}
	lengthOffset := len(header)
	header = append(header, 0, 0)
	packetNumberOffset := len(header)
	header = append(header, 0)

	target := max(wireQUICMinDatagram, len(header)+wireQUICAEADTag+len(payload))
	payload = append(payload, make([]byte, target-len(header)-wireQUICAEADTag-len(payload))...)
	length := 1 + len(payload) + wireQUICAEADTag
	if length > wireQUICMaxLength {
		return nil, fmt.Errorf("wire: quic initial packet of %d bytes does not fit one datagram", length)
	}
	binary.BigEndian.PutUint16(header[lengthOffset:], uint16(0x4000|length))

	block, err := aes.NewCipher(secrets.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := wireQUICNonce(secrets.iv, 0)
	packet := append(header, gcm.Seal(nil, nonce, payload, header)...)

	sample := packet[packetNumberOffset+wireQUICHeaderProtect:][:16]
	protector, err := aes.NewCipher(secrets.hp)
	if err != nil {
		return nil, err
	}
	mask := make([]byte, 16)
	protector.Encrypt(mask, sample)
	packet[0] ^= mask[0] & 0x0f
	packet[packetNumberOffset] ^= mask[1]
	return packet, nil
}

func wireQUICNonce(iv []byte, packetNumber uint64) []byte {
	nonce := append([]byte(nil), iv...)
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], packetNumber)
	for i := range encoded {
		nonce[len(nonce)-len(encoded)+i] ^= encoded[i]
	}
	return nonce
}

func wireQUICCryptoFrame(handshake []byte) []byte {
	frame := []byte{wireQUICFrameCrypto, 0}
	frame = wireQUICAppendVarint(frame, uint64(len(handshake)))
	return append(frame, handshake...)
}

func wireQUICAppendVarint(dst []byte, value uint64) []byte {
	switch {
	case value < 1<<6:
		return append(dst, byte(value))
	case value < 1<<14:
		return binary.BigEndian.AppendUint16(dst, 0x4000|uint16(value))
	case value < 1<<30:
		return binary.BigEndian.AppendUint32(dst, 0x80000000|uint32(value))
	}
	return binary.BigEndian.AppendUint64(dst, 0xc000000000000000|value)
}

func wireQUIC0RTTSecrets(dcid, hello []byte) wireQUICSecrets {
	early := wireHKDFExtract(make([]byte, 32), dcid)
	hash := sha256.Sum256(hello)
	clientEarly := wireHKDFExpandLabelContext(early, "c e traffic", hash[:], 32)
	return wireQUICSecrets{
		key: wireHKDFExpandLabel(clientEarly, "quic key", 16),
		iv:  wireHKDFExpandLabel(clientEarly, "quic iv", 12),
		hp:  wireHKDFExpandLabel(clientEarly, "quic hp", 16),
	}
}

func wireQUICStreamFrame(data []byte) []byte {
	frame := []byte{0x0b, 0}
	frame = wireQUICAppendVarint(frame, uint64(len(data)))
	return append(frame, data...)
}

func wireHKDFExpandLabelContext(secret []byte, label string, context []byte, length int) []byte {
	name := "tls13 " + label
	info := binary.BigEndian.AppendUint16(nil, uint16(length))
	info = append(info, byte(len(name)))
	info = append(info, name...)
	info = append(info, byte(len(context)))
	info = append(info, context...)
	return wireHKDFExpand(secret, info, length)
}

func wireQUICInitialSecrets(dcid []byte, side string) wireQUICSecrets {
	initial := wireHKDFExtract(wireQUICInitialSalt, dcid)
	secret := wireHKDFExpandLabel(initial, side, 32)
	return wireQUICSecrets{
		key: wireHKDFExpandLabel(secret, "quic key", 16),
		iv:  wireHKDFExpandLabel(secret, "quic iv", 12),
		hp:  wireHKDFExpandLabel(secret, "quic hp", 16),
	}
}

func wireHKDFExtract(salt, input []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(input)
	return mac.Sum(nil)
}

func wireHKDFExpandLabel(secret []byte, label string, length int) []byte {
	name := "tls13 " + label
	info := binary.BigEndian.AppendUint16(nil, uint16(length))
	info = append(info, byte(len(name)))
	info = append(info, name...)
	info = append(info, 0)
	return wireHKDFExpand(secret, info, length)
}

func wireHKDFExpand(secret, info []byte, length int) []byte {
	var out, block []byte
	for counter := byte(1); len(out) < length; counter++ {
		mac := hmac.New(sha256.New, secret)
		mac.Write(block)
		mac.Write(info)
		mac.Write([]byte{counter})
		block = mac.Sum(nil)
		out = append(out, block...)
	}
	return out[:length]
}
