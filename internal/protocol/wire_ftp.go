package protocol

import (
	"bytes"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

const (
	wireFTPDefaultBanner = "220 (vsFTPd 3.0.5)"
	wireFTPDefaultFile   = "user=deploy\nhost=10.0.0.10\nport=5432\nmode=read-only\n"
)

type wireFTPKeys struct {
	user     string
	pass     string
	path     string
	banner   string
	dataBody string
	data     *bool
	dataPort *uint16
}

func (k *wireFTPKeys) set(key, value string) error {
	switch key {
	case "ftp.user":
		if value == "" || len(value) > 255 {
			return fmt.Errorf("wire: @ftp.user must be 1..255 bytes")
		}
		k.user = value
	case "ftp.pass":
		if len(value) > 255 {
			return fmt.Errorf("wire: @ftp.pass must be at most 255 bytes")
		}
		k.pass = value
	case "ftp.path":
		if value == "" || !strings.HasPrefix(value, "/") {
			return fmt.Errorf("wire: @ftp.path must start with /, got %q", value)
		}
		k.path = value
	case "ftp.banner":
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @ftp.banner must be one line")
		}
		k.banner = value
	case "ftp.data-body":
		k.dataBody = value
	case "ftp.data":
		on, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @ftp.data: %w", err)
		}
		k.data = &on
	case "ftp.data-port":
		port, err := strconv.ParseUint(value, 10, 16)
		if err != nil || port == 0 || port == 21 {
			return fmt.Errorf("wire: @ftp.data-port must be 1..65535 and not 21, got %q", value)
		}
		tag := uint16(port)
		k.dataPort = &tag
	default:
		return fmt.Errorf("wire: unknown ftp key @%s", key)
	}
	return nil
}

func (k *wireFTPKeys) used() bool {
	return k.user != "" || k.pass != "" || k.path != "" || k.banner != "" || k.dataBody != "" || k.data != nil || k.dataPort != nil
}

func (k wireFTPKeys) dataOn() bool {
	return k.data == nil || *k.data
}

func wireFTPTurns(keys wireFTPKeys, message []byte, server, client wireAddress, r *rand.Rand) ([]wireTurn, error) {
	user := keys.user
	if user == "" {
		user = "anonymous"
	}
	pass := keys.pass
	if pass == "" {
		pass = "epsgen@example.ru"
	}
	path := keys.path
	if path == "" {
		path = "/pub/config.txt"
	}
	banner := keys.banner
	if banner == "" {
		banner = wireFTPDefaultBanner
	}
	out := func(line string) wireTurn { return wireTurn{data: []byte(line + "\r\n")} }
	in := func(line string) wireTurn { return wireTurn{fromClient: true, data: []byte(line + "\r\n")} }
	turns := []wireTurn{
		out(banner),
		in("USER " + user),
		out("331 Please specify the password."),
		in("PASS " + pass),
		out("230 Login successful."),
		in("TYPE I"),
		out("200 Switching to Binary mode."),
	}
	if keys.dataOn() {
		port := wireFTPDataPort(keys, client.port)
		turns = append(turns,
			in("PASV"),
			out(fmt.Sprintf("227 Entering Passive Mode (%d,%d,%d,%d,%d,%d).",
				server.ip[0], server.ip[1], server.ip[2], server.ip[3], port>>8, port&0xff)),
			in("RETR "+path),
			out("150 Opening BINARY mode data connection for "+path+"."),
			out("226 Transfer complete."),
		)
	}
	turns = append(turns, in("QUIT"), out("221 Goodbye."))
	return turns, nil
}

func wireFTPData(keys wireFTPKeys, message []byte, server, client wireAddress, r *rand.Rand) (wireExtra, bool, error) {
	if !keys.dataOn() {
		return wireExtra{}, false, nil
	}
	body := keys.dataBody
	if text := bytes.TrimRight(message, "\r\n"); len(text) > 0 {
		body = string(text) + "\r\n"
	}
	if body == "" {
		body = wireFTPDefaultFile
	}
	return wireExtra{
		proto:  WireProtoTCP,
		client: wireAddress{ip: client.ip, port: wireFTPDataClientPort(r, client.port)},
		server: wireAddress{ip: server.ip, port: wireFTPDataPort(keys, client.port)},
		turns:  []wireTurn{{data: []byte(body)}},
	}, true, nil
}

func wireFTPDataClientPort(r *rand.Rand, controlPort uint16) uint16 {
	port := uint16(wireEphemeralPortMin + r.Intn(wireEphemeralPortSpan))
	if port == controlPort {
		port++
	}
	return port
}

func wireFTPDataPort(keys wireFTPKeys, clientPort uint16) uint16 {
	if keys.dataPort != nil {
		return *keys.dataPort
	}
	return 40000 + clientPort%2000
}
