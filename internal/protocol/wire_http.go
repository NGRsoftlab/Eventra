package protocol

const (
	wireHTTPUploadPath = "/upload"
	wireHTTPResponse   = "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
)

func wireHTTPTurns(message []byte, host string) []wireTurn {
	start, header, body, ok := splitHTTPMessage(message, httpRequestLine)
	if !ok {
		start = "POST " + wireHTTPUploadPath + " HTTP/1.1"
		header = [][2]string{{"Host", host}, {"Content-Type", "text/plain; charset=utf-8"}}
		body = message
	}
	if !hasHeader(header, "Host") {
		header = append([][2]string{{"Host", host}}, header...)
	}
	request := buildHTTPHeader(start, header, body)
	request = append(request, body...)
	return []wireTurn{
		{fromClient: true, data: request},
		{data: []byte(wireHTTPResponse)},
	}
}
