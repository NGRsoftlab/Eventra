package protocol

import (
	"fmt"
	"strconv"
	"strings"
)

const wirePOP3DefaultBanner = "+OK Dovecot ready."

type wirePOP3Keys struct {
	user     string
	pass     string
	messages *int
	banner   string
}

func (k *wirePOP3Keys) set(key, value string) error {
	switch key {
	case "pop3.user":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, " \r\n") {
			return fmt.Errorf("wire: @pop3.user must be 1..255 bytes without spaces")
		}
		k.user = value
	case "pop3.pass":
		if value == "" || len(value) > 255 || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @pop3.pass must be 1..255 bytes without line breaks")
		}
		k.pass = value
	case "pop3.messages":
		count, err := strconv.Atoi(value)
		if err != nil || count < 1 || count > 100 {
			return fmt.Errorf("wire: @pop3.messages must be 1..100, got %q", value)
		}
		k.messages = &count
	case "pop3.banner":
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("wire: @pop3.banner must be one line")
		}
		k.banner = value
	default:
		return fmt.Errorf("wire: unknown pop3 key @%s", key)
	}
	return nil
}

func (k *wirePOP3Keys) used() bool {
	return k.user != "" || k.pass != "" || k.messages != nil || k.banner != ""
}

func wirePOP3Turns(keys wirePOP3Keys) ([]wireTurn, error) {
	user := keys.user
	if user == "" {
		user = "ivanov"
	}
	pass := keys.pass
	if pass == "" {
		pass = "secret"
	}
	count := 2
	if keys.messages != nil {
		count = *keys.messages
	}
	banner := keys.banner
	if banner == "" {
		banner = wirePOP3DefaultBanner
	}
	letter := "Return-Path: <alerts@example.ru>\r\n" +
		"From: Alertmanager <alerts@example.ru>\r\n" +
		"To: " + user + "@example.ru\r\n" +
		"Subject: disk usage on db-01\r\n" +
		"Date: Mon, 2 Nov 2026 09:14:00 +0000\r\n" +
		"Message-ID: <20261102091400.1@example.ru>\r\n" +
		"\r\n" +
		"Disk usage on db-01 reached 91 percent.\r\n"
	listing := "+OK " + strconv.Itoa(count) + " messages (585 octets)\r\n"
	for index := 1; index <= count; index++ {
		listing += strconv.Itoa(index) + " " + strconv.Itoa(512+index) + "\r\n"
	}
	listing += ".\r\n"
	out := func(text string) wireTurn { return wireTurn{data: []byte(text)} }
	in := func(text string) wireTurn { return wireTurn{fromClient: true, data: []byte(text)} }
	return []wireTurn{
		out(banner + "\r\n"),
		in("USER " + user + "\r\n"),
		out("+OK\r\n"),
		in("PASS " + pass + "\r\n"),
		out("+OK Logged in.\r\n"),
		in("STAT\r\n"),
		out("+OK " + strconv.Itoa(count) + " " + strconv.Itoa(585*count) + "\r\n"),
		in("LIST\r\n"),
		out(listing),
		in("RETR 1\r\n"),
		out("+OK " + strconv.Itoa(len(letter)) + " octets\r\n" + strings.ReplaceAll(letter, "\r\n.", "\r\n..") + "\r\n.\r\n"),
		in("QUIT\r\n"),
		out("+OK Logging out.\r\n"),
	}, nil
}
