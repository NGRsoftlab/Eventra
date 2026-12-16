package filekind

import (
	"net/http"
	"strings"
)

const OctetStream = "application/octet-stream"

func Detect(head []byte) string {
	detected := http.DetectContentType(head)
	if index := strings.Index(detected, ";"); index >= 0 {
		detected = detected[:index]
	}
	detected = strings.ToLower(strings.TrimSpace(detected))
	if detected == "" {
		return OctetStream
	}
	return detected
}
