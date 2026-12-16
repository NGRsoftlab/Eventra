package protocol

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"strconv"
)

const (
	wireMQTTDefaultTopic     = "sensors/host/telemetry"
	wireMQTTDefaultKeepalive = 60
	wireMQTTMaxIDBytes       = 128
)

type wireMQTTKeys struct {
	version   *int
	clientID  string
	topic     string
	payload   string
	keepalive *int
	user      string
	pass      string
}

func (k *wireMQTTKeys) set(key, value string) error {
	switch key {
	case "mqtt.version":
		version, err := strconv.Atoi(value)
		if err != nil || version != 3 && version != 4 {
			return fmt.Errorf("wire: @mqtt.version must be 3 or 4, got %q", value)
		}
		k.version = &version
	case "mqtt.client-id":
		if value == "" || len(value) > wireMQTTMaxIDBytes {
			return fmt.Errorf("wire: @mqtt.client-id must be 1..%d bytes", wireMQTTMaxIDBytes)
		}
		k.clientID = value
	case "mqtt.topic":
		if value == "" || len(value) > 65535 {
			return fmt.Errorf("wire: @mqtt.topic must be 1..65535 bytes")
		}
		k.topic = value
	case "mqtt.payload":
		k.payload = value
	case "mqtt.keepalive":
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds < 1 || seconds > 65535 {
			return fmt.Errorf("wire: @mqtt.keepalive must be 1..65535, got %q", value)
		}
		k.keepalive = &seconds
	case "mqtt.user":
		if value == "" || len(value) > 65535 {
			return fmt.Errorf("wire: @mqtt.user must be 1..65535 bytes")
		}
		k.user = value
	case "mqtt.pass":
		if len(value) > 65535 {
			return fmt.Errorf("wire: @mqtt.pass must be at most 65535 bytes")
		}
		k.pass = value
	default:
		return fmt.Errorf("wire: unknown mqtt key @%s", key)
	}
	return nil
}

func (k *wireMQTTKeys) used() bool {
	return k.version != nil || k.clientID != "" || k.topic != "" || k.payload != "" ||
		k.keepalive != nil || k.user != "" || k.pass != ""
}

func wireMQTTTurns(keys wireMQTTKeys, message []byte, r *rand.Rand) ([]wireTurn, error) {
	payload := keys.payload
	if text := bytes.TrimRight(message, "\r\n"); len(text) > 0 {
		payload = string(text)
	}
	if payload == "" {
		payload = `{"value":42,"unit":"C","device":"epsgen"}`
	}
	if keys.pass != "" && keys.user == "" {
		return nil, fmt.Errorf("wire: @mqtt.pass requires @mqtt.user")
	}
	topic := keys.topic
	if topic == "" {
		topic = wireMQTTDefaultTopic
	}
	clientID := keys.clientID
	if clientID == "" {
		clientID = fmt.Sprintf("epsgen-%08x", r.Uint32())
	}
	keepalive := wireMQTTDefaultKeepalive
	if keys.keepalive != nil {
		keepalive = *keys.keepalive
	}
	level, name := byte(4), "MQTT"
	if keys.version != nil && *keys.version == 3 {
		level, name = 3, "MQIsdp"
	}
	flags := byte(0x02)
	if keys.user != "" {
		flags |= 0x40
		if keys.pass != "" {
			flags |= 0x80
		}
	}
	var connect []byte
	connect = append(connect, wireMQTTString(name)...)
	connect = append(connect, level, flags)
	connect = binary.BigEndian.AppendUint16(connect, uint16(keepalive))
	connect = append(connect, wireMQTTString(clientID)...)
	if keys.user != "" {
		connect = append(connect, wireMQTTString(keys.user)...)
		if keys.pass != "" {
			connect = append(connect, wireMQTTString(keys.pass)...)
		}
	}
	subscribe := binary.BigEndian.AppendUint16(nil, 1)
	subscribe = append(subscribe, wireMQTTString(topic)...)
	subscribe = append(subscribe, 0)
	publish := wireMQTTString(topic)
	publish = binary.BigEndian.AppendUint16(publish, 2)
	publish = append(publish, payload...)
	return []wireTurn{
		{fromClient: true, data: wireMQTTPacket(0x10, connect)},
		{data: wireMQTTPacket(0x20, []byte{0, 0})},
		{fromClient: true, data: wireMQTTPacket(0x82, subscribe)},
		{data: wireMQTTPacket(0x90, []byte{0, 1, 0})},
		{fromClient: true, data: wireMQTTPacket(0x32, publish)},
		{data: wireMQTTPacket(0x40, []byte{0, 2})},
		{fromClient: true, data: wireMQTTPacket(0xc0, nil)},
		{data: wireMQTTPacket(0xd0, nil)},
		{fromClient: true, data: wireMQTTPacket(0xe0, nil)},
	}, nil
}

func wireMQTTString(value string) []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(len(value)))
	return append(out, value...)
}

func wireMQTTPacket(header byte, body []byte) []byte {
	out := []byte{header}
	for size := len(body); ; {
		digit := byte(size % 128)
		size /= 128
		if size > 0 {
			digit |= 0x80
		}
		out = append(out, digit)
		if size == 0 {
			break
		}
	}
	return append(out, body...)
}
