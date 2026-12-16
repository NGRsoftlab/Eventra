package protocol

import (
	"fmt"
	"math/rand"
	"strings"
	"time"
)

type wireKRB5Keys struct {
	realm     string
	principal string
	service   string
}

func (k *wireKRB5Keys) set(key, value string) error {
	switch key {
	case "krb5.realm":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n/") {
			return fmt.Errorf("wire: @krb5.realm must be 1..255 bytes without spaces, slashes and line breaks")
		}
		k.realm = value
	case "krb5.principal":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @krb5.principal must be 1..255 bytes")
		}
		k.principal = value
	case "krb5.service":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @krb5.service must be 1..255 bytes")
		}
		k.service = value
	default:
		return fmt.Errorf("wire: unknown krb5 key @%s", key)
	}
	return nil
}

func (k *wireKRB5Keys) used() bool {
	return k.realm != "" || k.principal != "" || k.service != ""
}

func wireKRB5Turns(keys wireKRB5Keys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app krb5 builds the exchange from @krb5.* keys, the body after the envelope must be empty")
	}
	realm := keys.realm
	if realm == "" {
		realm = "EXAMPLE.COM"
	}
	principal := keys.principal
	if principal == "" {
		principal = "user1"
	}
	service := keys.service
	if service == "" {
		service = "krbtgt/" + realm
	}
	till := time.Now().UTC().Add(time.Hour).Format("20060102150405") + "Z"
	nonce := int32(r.Uint32() & 0x7fffffff)

	var body []byte
	body = append(body, wireKRB5Explicit(0, wireBERTLV(0x03, []byte{0, 0x40, 0, 0, 0}))...)
	body = append(body, wireKRB5Explicit(1, wireKRB5Principal(principal))...)
	body = append(body, wireKRB5Explicit(2, wireBERTLV(0x1b, []byte(realm)))...)
	body = append(body, wireKRB5Explicit(3, wireKRB5Principal(service))...)
	body = append(body, wireKRB5Explicit(5, wireBERTLV(0x18, []byte(till)))...)
	body = append(body, wireKRB5Explicit(7, wireBERInteger(nonce))...)
	body = append(body, wireKRB5Explicit(8, wireBERTLV(0x30, append(wireBERInteger(18), wireBERInteger(17)...)))...)
	request := wireKRB5Application(10, append(append(
		wireKRB5Explicit(1, wireBERInteger(5)),
		wireKRB5Explicit(2, wireBERInteger(10))...),
		wireKRB5Explicit(4, wireBERTLV(0x30, body))...))

	ticket := wireKRB5Application(1, append(append(append(
		wireKRB5Explicit(0, wireBERInteger(5)),
		wireKRB5Explicit(1, wireBERTLV(0x1b, []byte(realm)))...),
		wireKRB5Explicit(2, wireKRB5Principal(service))...),
		wireKRB5Explicit(3, wireKRB5EncryptedData(r))...))
	response := wireKRB5Application(11, append(append(append(append(
		wireKRB5Explicit(0, wireBERInteger(5)),
		wireKRB5Explicit(1, wireBERInteger(11))...),
		wireKRB5Explicit(2, wireBERTLV(0x1b, []byte(realm)))...),
		wireKRB5Explicit(3, wireKRB5Principal(principal))...),
		append(wireKRB5Explicit(5, ticket), wireKRB5Explicit(6, wireKRB5EncryptedData(r))...)...))
	return []wireTurn{{fromClient: true, data: request}, {data: response}}, nil
}

func wireKRB5Application(tag byte, fields []byte) []byte {
	return wireBERTLV(0x60|tag, wireBERTLV(0x30, fields))
}

func wireKRB5Explicit(tag byte, inner []byte) []byte {
	return wireBERTLV(0xa0|tag, inner)
}

func wireKRB5Principal(name string) []byte {
	var names []byte
	for _, part := range strings.Split(name, "/") {
		names = append(names, wireBERTLV(0x1b, []byte(part))...)
	}
	body := append(wireKRB5Explicit(0, wireBERInteger(1)), wireKRB5Explicit(1, wireBERTLV(0x30, names))...)
	return wireBERTLV(0x30, body)
}

func wireKRB5EncryptedData(r *rand.Rand) []byte {
	body := wireKRB5Explicit(0, wireBERInteger(18))
	body = append(body, wireKRB5Explicit(1, wireBERInteger(2))...)
	body = append(body, wireKRB5Explicit(2, wireBERTLV(0x04, wireRandomBytes(r, 64)))...)
	return wireBERTLV(0x30, body)
}
