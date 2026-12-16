package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"strings"
)

const (
	wireSSHBannerPrefix    = "SSH-2.0-"
	wireSSHMsgKexInit      = 20
	wireSSHMaxSoftware     = 200
	wireSSHMaxName         = 128
	wireSSHPacketAlign     = 8
	wireSSHMinPadding      = 4
	wireSSHDefaultSoftware = "OpenSSH_9.6p1 Ubuntu-3ubuntu13.5"
	wireSSHDefaultServer   = "OpenSSH_9.2p1 Debian-2+deb12u3"
)

var (
	wireSSHDefaultKex = []string{
		"curve25519-sha256", "curve25519-sha256@libssh.org",
		"ecdh-sha2-nistp256", "ecdh-sha2-nistp384", "ecdh-sha2-nistp521",
		"sntrup761x25519-sha512@openssh.com",
		"diffie-hellman-group-exchange-sha256", "diffie-hellman-group16-sha512",
		"diffie-hellman-group18-sha512", "diffie-hellman-group14-sha256",
	}
	wireSSHDefaultHostKeys = []string{
		"ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521",
		"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com",
		"rsa-sha2-512", "rsa-sha2-256",
	}
	wireSSHDefaultCiphers = []string{
		"chacha20-poly1305@openssh.com", "aes128-ctr", "aes192-ctr", "aes256-ctr",
		"aes128-gcm@openssh.com", "aes256-gcm@openssh.com",
	}
	wireSSHDefaultMACs = []string{
		"umac-64-etm@openssh.com", "umac-128-etm@openssh.com",
		"hmac-sha2-256-etm@openssh.com", "hmac-sha2-512-etm@openssh.com",
		"hmac-sha1-etm@openssh.com", "umac-64@openssh.com", "umac-128@openssh.com",
		"hmac-sha2-256", "hmac-sha2-512", "hmac-sha1",
	}
	wireSSHCompression = []string{"none", "zlib@openssh.com"}
)

type wireSSHKeys struct {
	software string
	server   string
	kex      []string
	hostKeys []string
	ciphers  []string
	macs     []string
}

func (k *wireSSHKeys) set(key, value string) error {
	switch key {
	case "ssh.software", "ssh.server":
		if err := checkWireSSHSoftware(key, value); err != nil {
			return err
		}
		if key == "ssh.software" {
			k.software = value
		} else {
			k.server = value
		}
	case "ssh.kex", "ssh.host-keys", "ssh.ciphers", "ssh.macs":
		items, err := parseWireSSHList(key, value)
		if err != nil {
			return err
		}
		switch key {
		case "ssh.kex":
			k.kex = items
		case "ssh.host-keys":
			k.hostKeys = items
		case "ssh.ciphers":
			k.ciphers = items
		default:
			k.macs = items
		}
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireSSHKeys) used() bool {
	return k.software != "" || k.server != "" || k.kex != nil || k.hostKeys != nil || k.ciphers != nil || k.macs != nil
}

func checkWireSSHSoftware(key, value string) error {
	if value == "" || len(value) > wireSSHMaxSoftware {
		return fmt.Errorf("wire: @%s must be 1..%d characters, got %q", key, wireSSHMaxSoftware, value)
	}
	if strings.ContainsAny(value, "\r\n\t") {
		return fmt.Errorf("wire: @%s must be one line without control characters, got %q", key, value)
	}
	return nil
}

func parseWireSSHList(key, value string) ([]string, error) {
	var items []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" || len(item) > wireSSHMaxName || strings.ContainsAny(item, " \t") {
			return nil, fmt.Errorf("wire: @%s: invalid algorithm list %q", key, value)
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("wire: @%s: empty algorithm list", key)
	}
	return items, nil
}

func wireSSHTurns(keys wireSSHKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app ssh builds the exchange from @ssh.* keys, the body after the envelope must be empty")
	}
	client := keys.softwareOrDefault()
	server := keys.serverOrDefault()
	kex, hostKeys := keys.lists()
	return []wireTurn{
		{data: []byte(wireSSHBannerPrefix + server + "\r\n")},
		{fromClient: true, data: []byte(wireSSHBannerPrefix + client + "\r\n")},
		{fromClient: true, data: wireSSHKexInit(kex, hostKeys, firstOf(keys.ciphers, wireSSHDefaultCiphers), firstOf(keys.macs, wireSSHDefaultMACs), r)},
		{data: wireSSHKexInit(kex, hostKeys, firstOf(keys.ciphers, wireSSHDefaultCiphers), firstOf(keys.macs, wireSSHDefaultMACs), r)},
	}, nil
}

func (k wireSSHKeys) softwareOrDefault() string {
	if k.software != "" {
		return k.software
	}
	return wireSSHDefaultSoftware
}

func (k wireSSHKeys) serverOrDefault() string {
	if k.server != "" {
		return k.server
	}
	return wireSSHDefaultServer
}

func (k wireSSHKeys) lists() ([]string, []string) {
	return firstOf(k.kex, wireSSHDefaultKex), firstOf(k.hostKeys, wireSSHDefaultHostKeys)
}

func firstOf(value, fallback []string) []string {
	if len(value) > 0 {
		return value
	}
	return fallback
}

func wireSSHKexInit(kex, hostKeys, ciphers, macs []string, r *rand.Rand) []byte {
	payload := []byte{wireSSHMsgKexInit}
	payload = append(payload, wireRandomBytes(r, 16)...)
	payload = appendWireSSHNameList(payload, kex)
	payload = appendWireSSHNameList(payload, hostKeys)
	payload = appendWireSSHNameList(payload, ciphers)
	payload = appendWireSSHNameList(payload, ciphers)
	payload = appendWireSSHNameList(payload, macs)
	payload = appendWireSSHNameList(payload, macs)
	payload = appendWireSSHNameList(payload, wireSSHCompression)
	payload = appendWireSSHNameList(payload, wireSSHCompression)
	payload = appendWireSSHNameList(payload, nil)
	payload = appendWireSSHNameList(payload, nil)
	payload = append(payload, 0)
	payload = binary.BigEndian.AppendUint32(payload, 0)
	return wireSSHPacket(payload, r)
}

func wireSSHPacket(payload []byte, r *rand.Rand) []byte {
	padding := wireSSHPacketAlign - (len(payload)+5)%wireSSHPacketAlign
	if padding < wireSSHMinPadding {
		padding += wireSSHPacketAlign
	}
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+padding+1))
	packet = append(packet, byte(padding))
	packet = append(packet, payload...)
	return append(packet, wireRandomBytes(r, padding)...)
}

func appendWireSSHNameList(dst []byte, items []string) []byte {
	value := strings.Join(items, ",")
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(value)))
	return append(dst, value...)
}
