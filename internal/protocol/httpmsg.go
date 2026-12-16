package protocol

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

var httpRequestLine = regexp.MustCompile(`^[A-Z]+ \S+ HTTP/\d\.\d$`)

func splitHTTPMessage(payload []byte, startLine *regexp.Regexp) (string, [][2]string, []byte, bool) {
	head, body, found := bytes.Cut(payload, []byte("\r\n\r\n"))
	if lf := bytes.Index(payload, []byte("\n\n")); lf >= 0 && (!found || lf < len(head)) {
		head, body, found = payload[:lf], payload[lf+2:], true
	}
	if !found {
		head, body = payload, nil
	}
	lines := strings.Split(strings.ReplaceAll(string(head), "\r\n", "\n"), "\n")
	start := strings.TrimSpace(lines[0])
	if !startLine.MatchString(start) {
		return "", nil, nil, false
	}
	header := make([][2]string, 0, len(lines)-1)
	for _, line := range lines[1:] {
		name, value, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			continue
		}
		header = append(header, [2]string{name, strings.TrimSpace(value)})
	}
	return start, header, body, true
}

func buildHTTPHeader(start string, header [][2]string, body []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(start)
	buf.WriteString("\r\n")
	hasLength := false
	for _, field := range header {
		switch {
		case strings.EqualFold(field[0], "Transfer-Encoding"):
			continue
		case strings.EqualFold(field[0], "Content-Length"):
			hasLength = true
			writeHeader(&buf, field[0], strconv.Itoa(len(body)))
		default:
			writeHeader(&buf, field[0], field[1])
		}
	}
	if !hasLength && len(body) > 0 {
		writeHeader(&buf, "Content-Length", strconv.Itoa(len(body)))
	}
	buf.WriteString("\r\n")
	return buf.Bytes()
}

func writeHeader(buf *bytes.Buffer, name, value string) {
	buf.WriteString(name)
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
}

func hasHeader(header [][2]string, name string) bool {
	for _, field := range header {
		if strings.EqualFold(field[0], name) {
			return true
		}
	}
	return false
}
