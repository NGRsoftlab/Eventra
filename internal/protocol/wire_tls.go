package protocol

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

const (
	wireTLSHandshake        = 0x16
	wireTLSChangeCipherSpec = 0x14
	wireTLSApplicationData  = 0x17
	wireTLSClientHello      = 0x01
	wireTLSServerHello      = 0x02
	wireTLSVersion10        = 0x0301
	wireTLSVersion11        = 0x0302
	wireTLSVersion12        = 0x0303
	wireTLSVersion13        = 0x0304
	wireTLSGroupX25519      = 0x001d
	wireTLSAES128GCM        = 0x1301
	wireTLSSuiteECDHE       = 0xc02f
	wireTLSSuiteCBC         = 0xc013
	wireTLSMaxPlaintext     = 16384
	wireTLSAEADOverhead     = 17
	wireTLSServerHandshake  = 2048
	wireTLSClientFinished   = 53
	wireTLSDefaultClient    = 1024
	wireTLSDefaultServer    = 8192

	wireTLSExtServerName       = 0x0000
	wireTLSExtSupportedGroups  = 0x000a
	wireTLSExtECPointFormats   = 0x000b
	wireTLSExtSignatureAlgs    = 0x000d
	wireTLSExtALPN             = 0x0010
	wireTLSExtSupportedVersion = 0x002b
	wireTLSExtPSKModes         = 0x002d
	wireTLSExtKeyShare         = 0x0033
)

var wireTLSCipherSuites13 = []uint16{
	0x1301, 0x1302, 0x1303, 0xc02b, 0xc02f, 0xc02c, 0xc030, 0xcca9, 0xcca8, 0xc013, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035,
}

var wireTLSCipherSuites12 = []uint16{
	0xc02b, 0xc02f, 0xc02c, 0xc030, 0xcca9, 0xcca8, 0xc013, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035,
}

var wireTLSCipherSuites10 = []uint16{0xc013, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035}

var wireTLSSignatureAlgs = []uint16{0x0403, 0x0804, 0x0401, 0x0503, 0x0805, 0x0501, 0x0806, 0x0601}

var wireTLSGroups = map[string]uint16{
	"X25519":     wireTLSGroupX25519,
	"SECP256R1":  0x0017,
	"SECP384R1":  0x0018,
	"SECP521R1":  0x0019,
	"X448":       0x001e,
	"FFDHE2048":  0x0100,
	"FFDHE3072":  0x0101,
	"PRIME256V1": 0x0017,
	"PRIME384V1": 0x0018,
}

type wireTLSKeys struct {
	sni     string
	alpn    []string
	bytes   *[2]int
	version uint16
	ciphers []uint16
	curves  []uint16
}

func (k *wireTLSKeys) set(key, value string) error {
	switch key {
	case "tls.sni":
		if value == "" || len(value) > 253 || strings.ContainsAny(value, " \t") {
			return fmt.Errorf("wire: @tls.sni must be a host name, got %q", value)
		}
		k.sni = value
	case "tls.alpn":
		k.alpn = nil
		for _, item := range strings.Split(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" || len(item) > 255 {
				return fmt.Errorf("wire: @tls.alpn: invalid protocol list %q", value)
			}
			k.alpn = append(k.alpn, item)
		}
	case "tls.bytes":
		values, err := parseWireSizes(value, MaxWireTLSBytes)
		if err != nil {
			return fmt.Errorf("wire: @tls.bytes: %w", err)
		}
		k.bytes = &values
	case "tls.version":
		version, ok := wireTLSVersions[strings.TrimSpace(value)]
		if !ok {
			return fmt.Errorf("wire: @tls.version must be 1.0, 1.1, 1.2 or 1.3, got %q", value)
		}
		k.version = version
	case "tls.ciphers":
		suites, err := parseWireTLSIds(value, nil)
		if err != nil {
			return fmt.Errorf("wire: @tls.ciphers: %w", err)
		}
		k.ciphers = suites
	case "tls.curves":
		groups, err := parseWireTLSIds(value, wireTLSGroups)
		if err != nil {
			return fmt.Errorf("wire: @tls.curves: %w", err)
		}
		k.curves = groups
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireTLSKeys) used() bool {
	return k.sni != "" || k.alpn != nil || k.bytes != nil || k.version != 0 || k.ciphers != nil || k.curves != nil
}

var wireTLSVersions = map[string]uint16{
	"1.0": wireTLSVersion10,
	"1.1": wireTLSVersion11,
	"1.2": wireTLSVersion12,
	"1.3": wireTLSVersion13,
}

func parseWireTLSIds(value string, names map[string]uint16) ([]uint16, error) {
	var ids []uint16
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if names != nil {
			if id, ok := names[strings.ToUpper(item)]; ok {
				ids = append(ids, id)
				continue
			}
		}
		text := strings.ToLower(strings.TrimPrefix(strings.ToLower(item), "0x"))
		id, err := strconv.ParseUint(text, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid value %q, want a hexadecimal code", item)
		}
		ids = append(ids, uint16(id))
	}
	if len(ids) == 0 {
		return nil, errors.New("empty list")
	}
	return ids, nil
}

func wireTLSTurns(keys wireTLSKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app tls builds the session from @tls.* keys, the body after the envelope must be empty")
	}
	sizes := [2]int{wireTLSDefaultClient, wireTLSDefaultServer}
	if keys.bytes != nil {
		sizes = *keys.bytes
	}
	version := cmp.Or(keys.version, uint16(wireTLSVersion13))
	suites := keys.ciphers
	if suites == nil {
		suites = wireTLSCipherSuites(version)
	}
	curves := keys.curves
	if curves == nil {
		curves = []uint16{wireTLSGroupX25519, 0x0017, 0x0018}
	}
	sessionID := wireRandomBytes(r, 32)
	recordVersion := version
	if version == wireTLSVersion13 {
		recordVersion = wireTLSVersion12
	}

	serverFlight := wireTLSRecord(nil, wireTLSHandshake, recordVersion, wireTLSServerHelloMessage(version, sessionID, r))
	serverFlight = wireTLSRecord(serverFlight, wireTLSChangeCipherSpec, recordVersion, []byte{1})
	serverFlight = wireTLSApplicationRecords(serverFlight, wireTLSServerHandshake, r)

	clientFlight := wireTLSRecord(nil, wireTLSChangeCipherSpec, recordVersion, []byte{1})
	clientFlight = wireTLSApplicationRecords(clientFlight, wireTLSClientFinished, r)
	clientFlight = wireTLSApplicationRecords(clientFlight, sizes[0], r)

	hello := wireTLSClientHelloMessage(keys, version, suites, curves, sessionID, r)
	turns := []wireTurn{
		{fromClient: true, data: wireTLSRecord(nil, wireTLSHandshake, wireTLSVersion10, hello)},
		{data: serverFlight},
		{fromClient: true, data: clientFlight},
	}
	if sizes[1] > 0 {
		turns = append(turns, wireTurn{data: wireTLSApplicationRecords(nil, sizes[1], r)})
	}
	return turns, nil
}

func wireTLSCipherSuites(version uint16) []uint16 {
	switch version {
	case wireTLSVersion13:
		return wireTLSCipherSuites13
	case wireTLSVersion12:
		return wireTLSCipherSuites12
	}
	return wireTLSCipherSuites10
}

func wireTLSClientHelloMessage(keys wireTLSKeys, version uint16, suites, curves []uint16, sessionID []byte, r *rand.Rand) []byte {
	legacy := uint16(wireTLSVersion12)
	if version < wireTLSVersion12 {
		legacy = version
	}
	body := binary.BigEndian.AppendUint16(nil, legacy)
	body = append(body, wireRandomBytes(r, 32)...)
	body = append(append(body, byte(len(sessionID))), sessionID...)
	body = binary.BigEndian.AppendUint16(body, uint16(2*len(suites)))
	for _, suite := range suites {
		body = binary.BigEndian.AppendUint16(body, suite)
	}
	body = append(body, 1, 0)

	var extensions []byte
	if keys.sni != "" {
		name := binary.BigEndian.AppendUint16([]byte{0}, uint16(len(keys.sni)))
		name = append(name, keys.sni...)
		extensions = wireTLSExtension(extensions, wireTLSExtServerName, wireTLSVector16(name))
	}
	extensions = wireTLSExtension(extensions, wireTLSExtSupportedGroups, wireTLSVector16(wireTLSUint16s(curves)))
	extensions = wireTLSExtension(extensions, wireTLSExtECPointFormats, []byte{1, 0})
	if version >= wireTLSVersion12 {
		extensions = wireTLSExtension(extensions, wireTLSExtSignatureAlgs, wireTLSVector16(wireTLSUint16s(wireTLSSignatureAlgs)))
		if len(keys.alpn) > 0 {
			var list []byte
			for _, protocol := range keys.alpn {
				list = append(append(list, byte(len(protocol))), protocol...)
			}
			extensions = wireTLSExtension(extensions, wireTLSExtALPN, wireTLSVector16(list))
		}
	}
	if version >= wireTLSVersion13 {
		versions := wireTLSUint16s([]uint16{wireTLSVersion13, wireTLSVersion12})
		extensions = wireTLSExtension(extensions, wireTLSExtSupportedVersion, append([]byte{byte(len(versions))}, versions...))
		extensions = wireTLSExtension(extensions, wireTLSExtPSKModes, []byte{1, 1})
		extensions = wireTLSExtension(extensions, wireTLSExtKeyShare, wireTLSVector16(wireTLSKeyShare(r)))
	}
	body = append(body, wireTLSVector16(extensions)...)
	return wireTLSHandshakeMessage(wireTLSClientHello, body)
}

func wireTLSServerHelloMessage(version uint16, sessionID []byte, r *rand.Rand) []byte {
	legacy := uint16(wireTLSVersion12)
	if version < wireTLSVersion12 {
		legacy = version
	}
	suite := uint16(wireTLSAES128GCM)
	switch version {
	case wireTLSVersion12:
		suite = wireTLSSuiteECDHE
	case wireTLSVersion10, wireTLSVersion11:
		suite = wireTLSSuiteCBC
	}
	body := binary.BigEndian.AppendUint16(nil, legacy)
	body = append(body, wireRandomBytes(r, 32)...)
	body = append(append(body, byte(len(sessionID))), sessionID...)
	body = binary.BigEndian.AppendUint16(body, suite)
	body = append(body, 0)
	var extensions []byte
	if version >= wireTLSVersion13 {
		extensions = wireTLSExtension(extensions, wireTLSExtSupportedVersion, binary.BigEndian.AppendUint16(nil, wireTLSVersion13))
		extensions = wireTLSExtension(extensions, wireTLSExtKeyShare, wireTLSKeyShare(r))
	}
	body = append(body, wireTLSVector16(extensions)...)
	return wireTLSHandshakeMessage(wireTLSServerHello, body)
}

func wireTLSKeyShare(r *rand.Rand) []byte {
	share := binary.BigEndian.AppendUint16(nil, wireTLSGroupX25519)
	return append(share, wireTLSVector16(wireRandomBytes(r, 32))...)
}

func wireTLSHandshakeMessage(kind byte, body []byte) []byte {
	message := []byte{kind, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	return append(message, body...)
}

func wireTLSApplicationRecords(dst []byte, size int, r *rand.Rand) []byte {
	for size > 0 {
		chunk := min(size, wireTLSMaxPlaintext)
		dst = wireTLSRecord(dst, wireTLSApplicationData, wireTLSVersion12, wireRandomBytes(r, chunk+wireTLSAEADOverhead))
		size -= chunk
	}
	return dst
}

func wireTLSRecord(dst []byte, kind byte, version uint16, payload []byte) []byte {
	dst = append(dst, kind)
	dst = binary.BigEndian.AppendUint16(dst, version)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(payload)))
	return append(dst, payload...)
}

func wireTLSExtension(dst []byte, kind uint16, data []byte) []byte {
	dst = binary.BigEndian.AppendUint16(dst, kind)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(data)))
	return append(dst, data...)
}

func wireTLSVector16(data []byte) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...)
}

func wireTLSUint16s(values []uint16) []byte {
	var data []byte
	for _, value := range values {
		data = binary.BigEndian.AppendUint16(data, value)
	}
	return data
}

func wireRandomBytes(r *rand.Rand, size int) []byte {
	data := make([]byte, size)
	r.Read(data)
	return data
}
