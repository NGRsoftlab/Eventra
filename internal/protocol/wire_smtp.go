package protocol

import (
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/mail"
	"regexp"
	"strings"
	"time"
)

const (
	wireSMTPDefaultFrom = "epsgen@example.com"
	wireSMTPDefaultTo   = "user@example.com"
	wireSMTPSubject     = "epsgen"
	wireSMTPHelo        = "epsgen.local"
)

var wireMailHeaderLine = regexp.MustCompile(`^[!-9;-~]+:`)

func wireSMTPTurns(envelope wireEnvelope, message []byte, server wireAddress, now time.Time, r *rand.Rand) ([]wireTurn, error) {
	header, body, ok := splitWireMail(string(message))
	if !ok || (wireMailField(header, "From") == "" && wireMailField(header, "To") == "") {
		header = []string{"From: " + wireSMTPDefaultFrom, "To: " + wireSMTPDefaultTo, "Subject: " + wireSMTPSubject}
		body = strings.Split(strings.ReplaceAll(string(message), "\r\n", "\n"), "\n")
	}

	from := envelope.mailFrom
	if from == "" {
		from = wireSMTPDefaultFrom
		if address, err := mail.ParseAddress(wireMailField(header, "From")); err == nil {
			from = address.Address
		}
	}
	recipients := envelope.rcptTo
	if len(recipients) == 0 {
		for _, name := range []string{"To", "Cc", "Bcc"} {
			value := wireMailField(header, name)
			if value == "" {
				continue
			}
			addresses, err := mail.ParseAddressList(value)
			if err != nil {
				return nil, fmt.Errorf("wire: smtp: %s: %w", name, err)
			}
			for _, address := range addresses {
				recipients = append(recipients, address.Address)
			}
		}
	}
	if len(recipients) == 0 {
		return nil, errors.New("wire: smtp: the letter has no recipients, set To or @rcpt-to")
	}

	header = dropWireMailField(header, "Bcc")
	if wireMailField(header, "Date") == "" {
		header = append(header, "Date: "+now.Format(time.RFC1123Z))
	}
	domain := wireMailDomain(from)
	if wireMailField(header, "Message-ID") == "" {
		header = append(header, fmt.Sprintf("Message-ID: <%016x@%s>", r.Uint64(), domain))
	}

	var data strings.Builder
	for _, line := range append(append(header, ""), body...) {
		if strings.HasPrefix(line, ".") {
			data.WriteString(".")
		}
		data.WriteString(line)
		data.WriteString("\r\n")
	}
	data.WriteString(".\r\n")

	name := net.IP(server.ip[:]).String()
	turns := []wireTurn{
		{data: []byte("220 " + name + " ESMTP\r\n")},
		{fromClient: true, data: []byte("EHLO " + domain + "\r\n")},
		{data: []byte("250-" + name + "\r\n250-SIZE 52428800\r\n250 8BITMIME\r\n")},
		{fromClient: true, data: []byte("MAIL FROM:<" + from + ">\r\n")},
		{data: []byte("250 2.1.0 Ok\r\n")},
	}
	for _, recipient := range recipients {
		turns = append(turns,
			wireTurn{fromClient: true, data: []byte("RCPT TO:<" + recipient + ">\r\n")},
			wireTurn{data: []byte("250 2.1.5 Ok\r\n")})
	}
	return append(turns,
		wireTurn{fromClient: true, data: []byte("DATA\r\n")},
		wireTurn{data: []byte("354 End data with <CR><LF>.<CR><LF>\r\n")},
		wireTurn{fromClient: true, data: []byte(data.String())},
		wireTurn{data: []byte(fmt.Sprintf("250 2.0.0 Ok: queued as %010X\r\n", r.Uint64()>>24))},
		wireTurn{fromClient: true, data: []byte("QUIT\r\n")},
		wireTurn{data: []byte("221 2.0.0 Bye\r\n")},
	), nil
}

func splitWireMail(message string) ([]string, []string, bool) {
	lines := strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			return lines[:i], lines[i+1:], i > 0
		}
		if i > 0 && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		if !wireMailHeaderLine.MatchString(line) {
			return nil, nil, false
		}
	}
	return lines, nil, len(lines) > 0
}

func wireMailField(header []string, name string) string {
	var value strings.Builder
	found := false
	for _, line := range header {
		if found && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			value.WriteString(" " + strings.TrimSpace(line))
			continue
		}
		if found {
			break
		}
		if field, rest, ok := strings.Cut(line, ":"); ok && strings.EqualFold(field, name) {
			found = true
			value.WriteString(strings.TrimSpace(rest))
		}
	}
	return value.String()
}

func dropWireMailField(header []string, name string) []string {
	result := make([]string, 0, len(header))
	dropping := false
	for _, line := range header {
		if dropping && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			continue
		}
		field, _, _ := strings.Cut(line, ":")
		dropping = strings.EqualFold(field, name)
		if !dropping {
			result = append(result, line)
		}
	}
	return result
}

func wireMailDomain(address string) string {
	if _, domain, ok := strings.Cut(address, "@"); ok && domain != "" {
		return domain
	}
	return wireSMTPHelo
}
