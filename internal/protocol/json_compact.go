package protocol

func appendCompactJSON(dst []byte, payload []byte, quote bool) []byte {
	inString := false
	escaped := false
	for _, char := range payload {
		if inString {
			switch {
			case escaped:
				escaped = false
			case char == '\\':
				escaped = true
			case char == '"':
				inString = false
			}
			if quote && (char == '\\' || char == '"') {
				dst = append(dst, '\\')
			}
			dst = append(dst, char)
			continue
		}
		if isJSONSpace(char) {
			continue
		}
		if char == '"' {
			inString = true
			if quote {
				dst = append(dst, '\\')
			}
		}
		dst = append(dst, char)
	}
	return dst
}
