package protocol

import (
	"math/rand"

	"epsgen/internal/config"
)

type wireExtra struct {
	proto  string
	client wireAddress
	server wireAddress
	turns  []wireTurn
}

type wireDialogue struct {
	turns  []wireTurn
	extras []wireExtra
}

func wireDialectExtras(app, proto string, envelope wireEnvelope, message []byte, server, client wireAddress, r *rand.Rand) ([]wireExtra, error) {
	switch app {
	case config.WireDialectFTP:
		extra, ok, err := wireFTPData(envelope.ftp, message, server, client, r)
		if err != nil || !ok {
			return nil, err
		}
		return []wireExtra{extra}, nil
	case config.WireDialectSIP:
		if !envelope.sip.mediaOn() {
			return nil, nil
		}
		return []wireExtra{{
			proto:  WireProtoUDP,
			server: wireSIPMediaAddress(envelope.sip, server),
			turns:  wireSIPMediaTurns(envelope.sip, r),
		}}, nil
	}
	return nil, nil
}
