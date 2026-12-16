package protocol

import (
	"bytes"
	"testing"
)

func TestRawJSONLinesCompactsJSON(t *testing.T) {
	sender := &RawSender{encoding: "text", jsonLines: true}
	input := []byte("{\n  \"msg\": \"a  b\",\n  \"path\": \"C:\\\\x\",\n  \"q\": \"say \\\"hi\\\"\",\n  \"n\": [1, 2]\n}\n")
	out, err := sender.encode(input)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	want := "{\"msg\":\"a  b\",\"path\":\"C:\\\\x\",\"q\":\"say \\\"hi\\\"\",\"n\":[1,2]}\n"
	if string(out) != want {
		t.Fatalf("encode = %q, want %q", out, want)
	}
}

func TestRawJSONLinesTerminatesText(t *testing.T) {
	sender := &RawSender{encoding: "text", jsonLines: true}
	for input, want := range map[string]string{
		"plain line":     "plain line\n",
		"already ends\n": "already ends\n",
		"":               "\n",
	} {
		out, err := sender.encode([]byte(input))
		if err != nil {
			t.Fatalf("encode(%q): %v", input, err)
		}
		if string(out) != want {
			t.Fatalf("encode(%q) = %q, want %q", input, out, want)
		}
	}
}

func TestRawJSONLinesRequiresTextEncoding(t *testing.T) {
	if _, err := rawJSONLines("json_lines", "hex"); err == nil {
		t.Fatal("json_lines with hex encoding must be rejected")
	}
	if _, err := rawJSONLines("ndjson", "text"); err == nil {
		t.Fatal("unknown codec must be rejected")
	}
	if on, err := rawJSONLines(" JSON_LINES ", "text"); err != nil || !on {
		t.Fatalf("rawJSONLines(json_lines, text) = %v, %v", on, err)
	}
}

func TestNormalizeRawEncoding(t *testing.T) {
	cases := map[string]string{
		"":        "text",
		"text":    "text",
		"TEXT":    "text",
		"  hex  ": "hex",
		"Base64":  "base64",
	}
	for input, want := range cases {
		got, err := normalizeRawEncoding(input)
		if err != nil {
			t.Fatalf("normalizeRawEncoding(%q) error = %v", input, err)
		}
		if got != want {
			t.Fatalf("normalizeRawEncoding(%q) = %q, want %q", input, got, want)
		}
	}
	if _, err := normalizeRawEncoding("utf-16"); err == nil {
		t.Fatalf("normalizeRawEncoding(unsupported) error = nil, want error")
	}
}

func TestDecodeRawPayloadText(t *testing.T) {
	input := []byte("hello\nworld")
	out, err := decodeRawPayload("text", input)
	if err != nil {
		t.Fatalf("decodeRawPayload() error = %v", err)
	}
	if !bytes.Equal(out, input) {
		t.Fatalf("decodeRawPayload(text) = %q, want %q", out, input)
	}
	if &out[0] != &input[0] {
		t.Fatalf("text passthrough should not copy the payload")
	}
}

func TestDecodeRawPayloadHex(t *testing.T) {
	out, err := decodeRawPayload("hex", []byte("de ad be ef\n"))
	if err != nil {
		t.Fatalf("decodeRawPayload() error = %v", err)
	}
	want := []byte{0xde, 0xad, 0xbe, 0xef}
	if !bytes.Equal(out, want) {
		t.Fatalf("decodeRawPayload(hex) = % x, want % x", out, want)
	}
	if _, err := decodeRawPayload("hex", []byte("zz")); err == nil {
		t.Fatalf("decodeRawPayload(invalid hex) error = nil, want error")
	}
}

func TestDecodeRawPayloadBase64(t *testing.T) {
	out, err := decodeRawPayload("base64", []byte("aGVsbG8=\n"))
	if err != nil {
		t.Fatalf("decodeRawPayload() error = %v", err)
	}
	if string(out) != "hello" {
		t.Fatalf("decodeRawPayload(base64) = %q, want %q", out, "hello")
	}
	if _, err := decodeRawPayload("base64", []byte("!!!!")); err == nil {
		t.Fatalf("decodeRawPayload(invalid base64) error = nil, want error")
	}
}
