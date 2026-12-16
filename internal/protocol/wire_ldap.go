package protocol

import (
	"fmt"
	"strings"
)

type wireLDAPKeys struct {
	dn      string
	pass    string
	version *int
}

func (k *wireLDAPKeys) set(key, value string) error {
	switch key {
	case "ldap.dn":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @ldap.dn must be 1..255 bytes")
		}
		k.dn = value
	case "ldap.pass":
		if len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @ldap.pass must be at most 255 bytes")
		}
		k.pass = value
	case "ldap.version":
		version := 0
		switch strings.ToLower(value) {
		case "2":
			version = 2
		case "3":
			version = 3
		default:
			return fmt.Errorf("wire: @ldap.version must be 2 or 3, got %q", value)
		}
		k.version = &version
	default:
		return fmt.Errorf("wire: unknown ldap key @%s", key)
	}
	return nil
}

func (k *wireLDAPKeys) used() bool {
	return k.dn != "" || k.pass != "" || k.version != nil
}

func wireLDAPTurns(keys wireLDAPKeys, message []byte) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, fmt.Errorf("wire: @app ldap builds the exchange from @ldap.* keys, the body after the envelope must be empty")
	}
	version := 3
	if keys.version != nil {
		version = *keys.version
	}
	dn := keys.dn
	if dn == "" {
		dn = "cn=admin,dc=example,dc=com"
	}
	pass := keys.pass
	if pass == "" {
		pass = "secret"
	}
	var bind []byte
	bind = append(bind, wireBERInteger(int32(version))...)
	bind = append(bind, wireBERTLV(0x04, []byte(dn))...)
	bind = append(bind, wireBERTLV(0x80, []byte(pass))...)
	request := wireLDAPMessage(1, wireBERTLV(0x60, bind))
	var response []byte
	response = append(response, wireBERTLV(0x0a, []byte{0})...)
	response = append(response, wireBERTLV(0x04, nil)...)
	response = append(response, wireBERTLV(0x04, nil)...)
	unbind := wireLDAPMessage(2, wireBERTLV(0x42, nil))
	return []wireTurn{
		{fromClient: true, data: request},
		{data: wireLDAPMessage(1, wireBERTLV(0x61, response))},
		{fromClient: true, data: unbind},
	}, nil
}

func wireLDAPMessage(id int32, op []byte) []byte {
	return wireBERTLV(0x30, append(wireBERInteger(id), op...))
}
