package protocol

import (
	"bytes"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestSNMPVersion(t *testing.T) {
	cases := []struct {
		in      string
		wantErr bool
	}{
		{in: "", wantErr: false},
		{in: "v2c", wantErr: false},
		{in: "2c", wantErr: false},
		{in: "v1", wantErr: false},
		{in: "1", wantErr: false},
		{in: "v3", wantErr: true},
	}
	for _, tc := range cases {
		_, err := snmpVersion(tc.in)
		if tc.wantErr && err == nil {
			t.Fatalf("snmpVersion(%q) expected error", tc.in)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("snmpVersion(%q) error = %v", tc.in, err)
		}
	}
}

func TestSplitTargetHostPort(t *testing.T) {
	host, port, err := splitTargetHostPort("127.0.0.1:162")
	if err != nil {
		t.Fatalf("splitTargetHostPort() error = %v", err)
	}
	if host != "127.0.0.1" || port != 162 {
		t.Fatalf("splitTargetHostPort() = %q:%d", host, port)
	}
}

func TestBuildTrapPDUsV2CIncludesPrefix(t *testing.T) {
	sender := &SNMPTrapSender{
		version:    "v2c",
		trapOID:    "1.3.6.1.6.3.1.1.5.1",
		messageOID: "1.3.6.1.4.1.99999.1",
	}
	pdus := sender.buildTrapPDUs([]byte("hello"))
	if len(pdus) != 3 {
		t.Fatalf("pdus len = %d, want 3", len(pdus))
	}
	if pdus[0].Name != "1.3.6.1.2.1.1.3.0" {
		t.Fatalf("pdu[0].Name = %q", pdus[0].Name)
	}
	if pdus[1].Name != "1.3.6.1.6.3.1.1.4.1.0" {
		t.Fatalf("pdu[1].Name = %q", pdus[1].Name)
	}
	if pdus[2].Name != "1.3.6.1.4.1.99999.1" {
		t.Fatalf("pdu[2].Name = %q", pdus[2].Name)
	}
}

func TestBuildTrapPDUsV1NoPrefix(t *testing.T) {
	sender := &SNMPTrapSender{
		version:    "v1",
		messageOID: "1.3.6.1.4.1.99999.1",
	}
	pdus := sender.buildTrapPDUs([]byte("hello"))
	if len(pdus) != 1 {
		t.Fatalf("pdus len = %d, want 1", len(pdus))
	}
	if pdus[0].Name != "1.3.6.1.4.1.99999.1" {
		t.Fatalf("pdu[0].Name = %q", pdus[0].Name)
	}
}

func TestAgentAddressForTrapUsesConfiguredIP(t *testing.T) {
	sender := &SNMPTrapSender{agentIP: "10.1.2.3"}
	if got := sender.agentAddressForTrap(); got != "10.1.2.3" {
		t.Fatalf("agentAddressForTrap() = %q, want 10.1.2.3", got)
	}
}

func TestParseMultiVarbindHintNonHintFallsThrough(t *testing.T) {
	if _, ok := parseMultiVarbindHint([]byte("plain text without DSL")); ok {
		t.Fatalf("plain text should not be treated as DSL")
	}
	if _, ok := parseMultiVarbindHint([]byte(`{"json":"payload"}`)); ok {
		t.Fatalf("json payload should not be treated as DSL")
	}
}

func TestParseMultiVarbindHintAllTypes(t *testing.T) {
	payload := []byte(`# header
oid=1.3.6.1.2.1.1.3.0     type=timeticks value=1234567
oid=1.3.6.1.6.3.1.1.4.1.0 type=oid       value=1.3.6.1.4.1.29690.1.0.7

# string with spaces
oid=1.3.6.1.4.1.29690.1.2.50 type=string value=Dr.Web Enterprise Security Suite
oid=1.3.6.1.4.1.29690.1.2.42 type=hex value=00:1a:2b:3c:4d:5e
oid=1.3.6.1.4.1.29690.1.2.1006 type=int value=1
oid=1.3.6.1.4.1.29690.1.2.1066 type=integer value=2
oid=1.3.6.1.4.1.29690.1.2.1068 type=counter32 value=99999
oid=1.3.6.1.4.1.29690.1.2.1014 type=gauge32 value=42
oid=1.3.6.1.4.1.29690.1.2.22 type=ipv4 value=192.0.2.50
oid=1.3.6.1.4.1.29690.1.2.51 type=hex value=07ea05080c000000
`)
	pdus, ok := parseMultiVarbindHint(payload)
	if !ok {
		t.Fatalf("parseMultiVarbindHint should succeed")
	}
	if len(pdus) != 10 {
		t.Fatalf("pdus = %d, want 10", len(pdus))
	}

	if pdus[0].Type != gosnmp.TimeTicks || pdus[0].Value.(uint32) != 1234567 {
		t.Errorf("timeticks pdu = %#v", pdus[0])
	}
	if pdus[1].Type != gosnmp.ObjectIdentifier || pdus[1].Value.(string) != "1.3.6.1.4.1.29690.1.0.7" {
		t.Errorf("oid pdu = %#v", pdus[1])
	}
	if pdus[2].Type != gosnmp.OctetString {
		t.Errorf("string pdu type = %v", pdus[2].Type)
	}
	if got, ok := pdus[2].Value.([]byte); !ok || string(got) != "Dr.Web Enterprise Security Suite" {
		t.Errorf("string value = %#v", pdus[2].Value)
	}
	wantMAC := []byte{0x00, 0x1A, 0x2B, 0x3C, 0x4D, 0x5E}
	if got, ok := pdus[3].Value.([]byte); !ok || !bytes.Equal(got, wantMAC) {
		t.Errorf("hex pdu value = %x, want %x", pdus[3].Value, wantMAC)
	}
	if pdus[4].Type != gosnmp.Integer || pdus[4].Value.(int) != 1 {
		t.Errorf("int pdu = %#v", pdus[4])
	}
	if pdus[6].Type != gosnmp.Counter32 || pdus[6].Value.(uint32) != 99999 {
		t.Errorf("counter32 pdu = %#v", pdus[6])
	}
	if pdus[7].Type != gosnmp.Gauge32 || pdus[7].Value.(uint32) != 42 {
		t.Errorf("gauge32 pdu = %#v", pdus[7])
	}
	if pdus[8].Type != gosnmp.IPAddress || pdus[8].Value.(string) != "192.0.2.50" {
		t.Errorf("ipv4 pdu = %#v", pdus[8])
	}
}

func TestParseMultiVarbindHintTolerantToBadLines(t *testing.T) {
	payload := []byte(`oid=1.3.6.1.2.1.1.3.0 type=timeticks value=100
this line is junk
oid=bad.line.no.value.specified
oid=1.3.6.1.4.1.99999.1 type=string value=ok-after-junk
`)
	pdus, ok := parseMultiVarbindHint(payload)
	if !ok {
		t.Fatalf("expected partial success")
	}
	if len(pdus) != 2 {
		t.Fatalf("pdus = %d, want 2 (junk lines skipped)", len(pdus))
	}
}

func TestBuildTrapPDUsUsesMultiVarbindWhenDSL(t *testing.T) {
	sender := &SNMPTrapSender{
		version:    "v2c",
		trapOID:    "1.3.6.1.6.3.1.1.5.1",
		messageOID: "1.3.6.1.4.1.99999.1",
	}
	dsl := []byte(`oid=1.3.6.1.2.1.1.3.0 type=timeticks value=999
oid=1.3.6.1.6.3.1.1.4.1.0 type=oid value=1.3.6.1.4.1.29690.1.0.41
oid=1.3.6.1.4.1.29690.1.2.60 type=string value=Dr.Web Anti-Virus
`)
	pdus := sender.buildTrapPDUs(dsl)
	if len(pdus) != 3 {
		t.Fatalf("pdus = %d, want 3", len(pdus))
	}

	if pdus[1].Value.(string) != "1.3.6.1.4.1.29690.1.0.41" {
		t.Errorf("snmpTrapOID.0 should come from DSL, got %v", pdus[1].Value)
	}
}

func TestStripHexSeparatorsHandlesAllForms(t *testing.T) {
	cases := map[string]string{
		"001a2b":             "001a2b",
		"00:1A:2B":           "001A2B",
		"00-1a-2b":           "001a2b",
		"00 1a 2b":           "001a2b",
		"  00 : 1a : 2b  ":   "001a2b",
		"07ea 0508 0c000000": "07ea05080c000000",
	}
	for input, want := range cases {
		if got := stripHexSeparators(input); got != want {
			t.Errorf("stripHexSeparators(%q) = %q, want %q", input, got, want)
		}
	}
}
