package protocol

import (
	"fmt"
	"strconv"
	"strings"
)

const wireIMAPDefaultBanner = "* OK [CAPABILITY IMAP4rev1 SASL-IR LOGIN-REFERRALS ID ENABLE IDLE LITERAL+ STARTTLS AUTH=PLAIN] Dovecot ready."

type wireIMAPKeys struct {
	user    string
	pass    string
	mailbox string
	banner  string
}

func (k *wireIMAPKeys) set(key, value string) error {
	switch key {
	case "imap.user":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @imap.user must be 1..255 bytes without spaces")
		}
		k.user = value
	case "imap.pass":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @imap.pass must be 1..255 bytes without line breaks")
		}
		k.pass = value
	case "imap.mailbox":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @imap.mailbox must be 1..255 bytes without line breaks")
		}
		k.mailbox = value
	case "imap.banner":
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @imap.banner must be one line")
		}
		k.banner = value
	default:
		return fmt.Errorf("wire: unknown imap key @%s", key)
	}
	return nil
}

func (k *wireIMAPKeys) used() bool {
	return k.user != "" || k.pass != "" || k.mailbox != "" || k.banner != ""
}

func wireIMAPTurns(keys wireIMAPKeys, message []byte) ([]wireTurn, error) {
	user := keys.user
	if user == "" {
		user = "ivanov"
	}
	pass := keys.pass
	if pass == "" {
		pass = "secret"
	}
	mailbox := keys.mailbox
	if mailbox == "" {
		mailbox = "INBOX"
	}
	banner := keys.banner
	if banner == "" {
		banner = wireIMAPDefaultBanner
	}
	header := "From: alerts@example.ru\r\nSubject: disk usage on db-01\r\nDate: Mon, 2 Nov 2026 09:14:00 +0000\r\n"
	out := func(text string) wireTurn { return wireTurn{data: []byte(text)} }
	in := func(text string) wireTurn { return wireTurn{fromClient: true, data: []byte(text)} }
	return []wireTurn{
		out(banner + "\r\n"),
		in("a001 CAPABILITY\r\n"),
		out("* CAPABILITY IMAP4rev1 SASL-IR LOGIN-REFERRALS ID ENABLE IDLE LITERAL+ STARTTLS AUTH=PLAIN\r\na001 OK Capability completed.\r\n"),
		in("a002 LOGIN " + user + " " + pass + "\r\n"),
		out("a002 OK [CAPABILITY IMAP4rev1 SASL-IR LOGIN-REFERRALS ID ENABLE IDLE LITERAL+ STARTTLS AUTH=PLAIN] Logged in\r\n"),
		in("a003 SELECT " + mailbox + "\r\n"),
		out("* 3 EXISTS\r\n* 0 RECENT\r\n* OK [UIDVALIDITY 1700000001] UIDs valid\r\n* OK [UIDNEXT 4] Predicted next UID\r\na003 OK [READ-WRITE] Select completed (0.001 + 0.000 secs).\r\n"),
		in("a004 FETCH 1 (BODY.PEEK[HEADER.FIELDS (SUBJECT FROM)])\r\n"),
		out("* 1 FETCH (BODY[HEADER.FIELDS (SUBJECT FROM)] {" + strconv.Itoa(len(header)) + "}\r\n" + header + ")\r\na004 OK Fetch completed (0.001 + 0.000 secs).\r\n"),
		in("a005 LOGOUT\r\n"),
		out("* BYE Logging out\r\na005 OK Logout completed (0.001 + 0.000 secs).\r\n"),
	}, nil
}
