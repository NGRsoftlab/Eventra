package protocol

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

const (
	wireSIPDefaultAgent  = "Zoiper 5.6"
	wireSIPMediaPayload  = 160
	wireSIPMediaVoicePT  = 0
	wireSIPMediaPackets  = 20
	wireSIPMediaPortSkew = 2
)

type wireSIPKeys struct {
	user      string
	callee    string
	domain    string
	userAgent string
	media     *bool
	mediaPort *uint16
	packets   *int
}

func (k *wireSIPKeys) set(key, value string) error {
	switch key {
	case "sip.user":
		if value == "" || len(value) > 128 || strings.ContainsAny(value, "@ \r\n") {
			return fmt.Errorf("wire: @sip.user must be 1..128 bytes without spaces or @")
		}
		k.user = value
	case "sip.callee":
		if value == "" || len(value) > 128 || strings.ContainsAny(value, "@ \r\n") {
			return fmt.Errorf("wire: @sip.callee must be 1..128 bytes without spaces or @")
		}
		k.callee = value
	case "sip.domain":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @sip.domain must be 1..255 bytes without spaces")
		}
		k.domain = value
	case "sip.user-agent":
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @sip.user-agent must be one line")
		}
		k.userAgent = value
	case "sip.media":
		on, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @sip.media: %w", err)
		}
		k.media = &on
	case "sip.media-port":
		port, err := strconv.ParseUint(value, 10, 16)
		if err != nil || port < 2 {
			return fmt.Errorf("wire: @sip.media-port must be 2..65535, got %q", value)
		}
		tag := uint16(port)
		k.mediaPort = &tag
	case "sip.packets":
		count, err := strconv.Atoi(value)
		if err != nil || count < 1 || count > 400 {
			return fmt.Errorf("wire: @sip.packets must be 1..400, got %q", value)
		}
		k.packets = &count
	default:
		return fmt.Errorf("wire: unknown sip key @%s", key)
	}
	return nil
}

func (k *wireSIPKeys) used() bool {
	return k.user != "" || k.callee != "" || k.domain != "" || k.userAgent != "" ||
		k.media != nil || k.mediaPort != nil || k.packets != nil
}

func (k wireSIPKeys) mediaOn() bool {
	return k.media == nil || *k.media
}

func wireSIPMediaAddress(keys wireSIPKeys, server wireAddress) wireAddress {
	if keys.mediaPort != nil {
		server.port = *keys.mediaPort
		return server
	}
	server.port += wireSIPMediaPortSkew
	return server
}

func wireSIPTurns(keys wireSIPKeys, message []byte, server, client wireAddress, r *rand.Rand) ([]wireTurn, error) {
	caller := keys.user
	if caller == "" {
		caller = "1001"
	}
	callee := keys.callee
	if callee == "" {
		callee = "1002"
	}
	domain := keys.domain
	if domain == "" {
		domain = server.ipString()
	}
	agent := keys.userAgent
	if agent == "" {
		agent = wireSIPDefaultAgent
	}
	branch := fmt.Sprintf("z9hG4bK%08x", r.Uint32())
	fromTag := fmt.Sprintf("%08x", r.Uint32())
	toTag := fmt.Sprintf("%08x", r.Uint32())
	callID := fmt.Sprintf("%08x%08x@%s", r.Uint32(), r.Uint32(), client.ipString())
	media := wireSIPMediaAddress(keys, server)
	offer := wireSIPMedia(keys, client.ip, client.port, r)
	answer := wireSIPMedia(keys, server.ip, media.port, rand.New(rand.NewSource(r.Int63())))

	headers := []string{
		"Via: SIP/2.0/UDP " + client.String() + ";branch=" + branch + ";rport",
		"Max-Forwards: 70",
		`From: "Caller" <sip:` + caller + "@" + domain + ">;tag=" + fromTag,
		"To: <sip:" + callee + "@" + domain + ">",
		"Call-ID: " + callID,
		"CSeq: 1 INVITE",
		"Contact: <sip:" + caller + "@" + client.ipString() + ":" + strconv.Itoa(int(client.port)) + ">",
		"User-Agent: " + agent,
		"Content-Type: application/sdp",
	}
	invite := wireSIPRequest("INVITE", "sip:"+callee+"@"+domain, headers, offer)
	trying := wireSIPResponse(caller, callee, domain, branch, fromTag, "", callID, "100 Trying", "", nil)
	ringing := wireSIPResponse(caller, callee, domain, branch, fromTag, toTag, callID, "180 Ringing", "", nil)
	ok := wireSIPResponse(caller, callee, domain, branch, fromTag, toTag, callID, "200 OK",
		"Contact: <sip:"+callee+"@"+server.ipString()+":"+strconv.Itoa(int(server.port))+">", answer)
	ack := wireSIPRequest("ACK", "sip:"+callee+"@"+domain, []string{
		"Via: SIP/2.0/UDP " + client.String() + ";branch=" + branch + ";rport",
		"Max-Forwards: 70",
		`From: "Caller" <sip:` + caller + "@" + domain + ">;tag=" + fromTag,
		"To: <sip:" + callee + "@" + domain + ">;tag=" + toTag,
		"Call-ID: " + callID,
		"CSeq: 1 ACK",
	}, nil)
	bye := wireSIPRequest("BYE", "sip:"+callee+"@"+domain, []string{
		"Via: SIP/2.0/UDP " + client.String() + ";branch=" + branch + ";rport",
		"Max-Forwards: 70",
		`From: "Caller" <sip:` + caller + "@" + domain + ">;tag=" + fromTag,
		"To: <sip:" + callee + "@" + domain + ">;tag=" + toTag,
		"Call-ID: " + callID,
		"CSeq: 2 BYE",
	}, nil)
	byeOK := wireSIPResponse(caller, callee, domain, branch, fromTag, toTag, callID, "200 OK", "", nil)
	return []wireTurn{
		{fromClient: true, data: invite},
		{data: trying},
		{data: ringing},
		{data: ok},
		{fromClient: true, data: ack},
		{fromClient: true, data: bye},
		{data: byeOK},
	}, nil
}

func wireSIPRequest(method, uri string, headers []string, body []byte) []byte {
	var out strings.Builder
	out.WriteString(method + " " + uri + " SIP/2.0\r\n")
	for _, header := range headers {
		out.WriteString(header + "\r\n")
	}
	if len(body) > 0 {
		out.WriteString("Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n")
		out.Write(body)
		return []byte(out.String())
	}
	out.WriteString("Content-Length: 0\r\n\r\n")
	return []byte(out.String())
}

func wireSIPResponse(caller, callee, domain, branch, fromTag, toTag, callID, status, contact string, body []byte) []byte {
	var out strings.Builder
	out.WriteString("SIP/2.0 " + status + "\r\n")
	out.WriteString("Via: SIP/2.0/UDP " + domain + ";branch=" + branch + ";rport\r\n")
	out.WriteString(`From: "Caller" <sip:` + caller + "@" + domain + ">;tag=" + fromTag + "\r\n")
	out.WriteString("To: <sip:" + callee + "@" + domain + ">")
	if toTag != "" {
		out.WriteString(";tag=" + toTag)
	}
	out.WriteString("\r\nCall-ID: " + callID + "\r\nCSeq: 1 INVITE\r\n")
	if contact != "" {
		out.WriteString(contact + "\r\n")
	}
	out.WriteString("User-Agent: " + wireSIPDefaultAgent + "\r\n")
	if len(body) > 0 {
		out.WriteString("Content-Type: application/sdp\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n")
		out.Write(body)
		return []byte(out.String())
	}
	out.WriteString("Content-Length: 0\r\n\r\n")
	return []byte(out.String())
}

func wireSIPMedia(keys wireSIPKeys, ip [4]byte, port uint16, r *rand.Rand) []byte {
	lines := []string{
		"v=0",
		fmt.Sprintf("o=- %d %d IN IP4 %s", r.Uint32()&0x7fffffff, r.Uint32()&0x7fffffff, fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])),
		"s=epsgen call",
		"c=IN IP4 " + fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3]),
		"t=0 0",
		fmt.Sprintf("m=audio %d RTP/AVP 0 8 101", port),
		"a=rtpmap:0 PCMU/8000",
		"a=rtpmap:8 PCMA/8000",
		"a=rtpmap:101 telephone-event/8000",
		"a=sendrecv",
	}
	return []byte(strings.Join(lines, "\r\n") + "\r\n")
}

func wireSIPMediaTurns(keys wireSIPKeys, r *rand.Rand) []wireTurn {
	count := wireSIPMediaPackets
	if keys.packets != nil {
		count = *keys.packets
	}
	callerSSRC, calleeSSRC := r.Uint32(), r.Uint32()
	var fromClient, fromServer []wireTurn
	for index := 0; index < count; index++ {
		fromClient = append(fromClient, wireTurn{fromClient: true, data: wireSIPRTP(callerSSRC, uint16(index), uint32(index*wireSIPMediaPayload))})
		if len(fromServer) < count {
			fromServer = append(fromServer, wireTurn{data: wireSIPRTP(calleeSSRC, uint16(index), uint32(index*wireSIPMediaPayload))})
		}
	}
	turns := make([]wireTurn, 0, len(fromClient)+len(fromServer))
	for index := 0; index < count; index++ {
		turns = append(turns, fromClient[index], fromServer[index])
	}
	return turns
}

func wireSIPRTP(ssrc uint32, seq uint16, timestamp uint32) []byte {
	header := make([]byte, 12, 12+wireSIPMediaPayload)
	header[0] = 0x80
	header[1] = wireSIPMediaVoicePT
	binary.BigEndian.PutUint16(header[2:], seq)
	binary.BigEndian.PutUint32(header[4:], timestamp)
	binary.BigEndian.PutUint32(header[8:], ssrc)
	for index := 0; index < wireSIPMediaPayload; index++ {
		header = append(header, byte(0x7f+index))
	}
	return header
}
