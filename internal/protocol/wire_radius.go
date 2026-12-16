package protocol

import (
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireRADIUSAccessRequest = 1
	wireRADIUSAccessAccept  = 2
	wireRADIUSAccessReject  = 3

	wireRADIUSAttrUserName    = 1
	wireRADIUSAttrNASIP       = 4
	wireRADIUSAttrServiceType = 6

	wireRADIUSHeaderSize    = 20
	wireRADIUSAuthenticator = 16
	wireRADIUSMaxUser       = 253
	wireRADIUSMaxSecret     = 128
	wireRADIUSDefaultUser   = "epsgen"
	wireRADIUSDefaultSecret = "testing123"
	wireRADIUSServiceLogin  = 1
)

type wireRADIUSKeys struct {
	user   string
	secret string
	nas    *[4]byte
	reject bool
}

func (k *wireRADIUSKeys) set(key, value string) error {
	switch key {
	case "radius.user":
		if value == "" || len(value) > wireRADIUSMaxUser {
			return fmt.Errorf("wire: @radius.user must be 1..%d characters, got %q", wireRADIUSMaxUser, value)
		}
		k.user = value
	case "radius.secret":
		if value == "" || len(value) > wireRADIUSMaxSecret {
			return fmt.Errorf("wire: @radius.secret must be 1..%d characters, got %q", wireRADIUSMaxSecret, value)
		}
		k.secret = value
	case "radius.nas":
		address, err := parseWireAddress(value)
		if err != nil {
			return fmt.Errorf("wire: @radius.nas: %w", err)
		}
		ip := address.ip
		k.nas = &ip
	case "radius.reply":
		switch strings.ToLower(value) {
		case "accept":
			k.reject = false
		case "reject":
			k.reject = true
		default:
			return fmt.Errorf("wire: @radius.reply must be accept or reject, got %q", value)
		}
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireRADIUSKeys) used() bool {
	return k.user != "" || k.secret != "" || k.nas != nil || k.reject
}

func wireRADIUSTurns(keys wireRADIUSKeys, message []byte, client wireAddress, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app radius builds the exchange from @radius.* keys, the body after the envelope must be empty")
	}
	user := cmp.Or(keys.user, wireRADIUSDefaultUser)
	secret := cmp.Or(keys.secret, wireRADIUSDefaultSecret)
	id := byte(r.Uint32())

	attributes := wireRADIUSAttribute(wireRADIUSAttrUserName, []byte(user))
	if keys.nas != nil {
		attributes = append(attributes, wireRADIUSAttribute(wireRADIUSAttrNASIP, keys.nas[:])...)
	} else if client.ip != ([4]byte{}) {
		attributes = append(attributes, wireRADIUSAttribute(wireRADIUSAttrNASIP, client.ip[:])...)
	}
	request, requestAuth := wireRADIUSPacket(wireRADIUSAccessRequest, id, attributes, secret, nil)

	code := byte(wireRADIUSAccessAccept)
	reply := wireRADIUSAttribute(wireRADIUSAttrServiceType, []byte{0, 0, 0, wireRADIUSServiceLogin})
	if keys.reject {
		code = wireRADIUSAccessReject
		reply = nil
	}
	response, _ := wireRADIUSPacket(code, id, reply, secret, requestAuth)
	return []wireTurn{{fromClient: true, data: request}, {data: response}}, nil
}

func wireRADIUSPacket(code, id byte, attributes []byte, secret string, requestAuth []byte) ([]byte, []byte) {
	length := wireRADIUSHeaderSize + len(attributes)
	packet := []byte{code, id, 0, 0}
	binary.BigEndian.PutUint16(packet[2:], uint16(length))
	if requestAuth == nil {
		packet = append(packet, make([]byte, wireRADIUSAuthenticator)...)
	} else {
		packet = append(packet, requestAuth...)
	}
	packet = append(packet, attributes...)
	sum := md5.Sum(append(append([]byte(nil), packet...), secret...))
	copy(packet[4:wireRADIUSHeaderSize], sum[:])
	auth := append([]byte(nil), sum[:]...)
	return packet, auth
}

func wireRADIUSAttribute(kind byte, value []byte) []byte {
	return append([]byte{kind, byte(len(value) + 2)}, value...)
}
