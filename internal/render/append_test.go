package render

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

var appendEquivalencePlaceholders = []string{
	"full_name", "first_name", "last_name", "email", "phone", "company", "company_suffix",
	"job_title", "domain_name", "department", "ip", "local_ip", "source_ip", "public_ip",
	"destination_ip", "host_ip", "gateway", "mac", "dst_mac", "src_mac", "ipv6",
	"uuid", "bracketed_upper_uuid", "loguid", "db_tag", "pid", "parent_pid", "thread_id",
	"record_id", "port", "source_port", "destination_port", "octet", "method", "url",
	"url_slug", "status_code", "bytes", "cpu_pct", "mem_pct", "memory_pct", "cpu_threshold",
	"rate_count", "burst_rate", "average_rate", "packet_count", "byte_count", "marker",
	"interface_name", "interface_index", "vlan_id", "session_id", "file_extension",
	"file_mime_type", "sid", "process_guid", "logon_id", "sha1", "md5", "sha256", "imphash",
	"netflow_packets", "netflow_bytes", "id", "test_data", "user_agent", "city", "country",
	"street", "zip", "latitude", "longitude", "instance_id", "app_name", "app_version",
	"programming_language", "lorem_sentence", "hacker_phrase",
	"faker.name", "faker.email", "faker.username", "faker.uuid", "faker.ipv4", "faker.mac",
	"faker.city", "faker.date", "faker.word", "faker.sentence", "faker.hacker_phrase",
	"hostname", "win_host", "dns_domain", "src_type", "source_type", "template_group",
	"source_group", "agent_name", "hostname_in_domain", "random_pc_in_domain",
	"src_mac_not_splited", "dst_mac_not_splited", "unknown_placeholder", "faker.unknown",
}

func TestAppendMatchesRenderForPlaceholders(t *testing.T) {
	for _, name := range appendEquivalencePlaceholders {
		t.Run(name, func(t *testing.T) {
			for _, body := range []string{
				"{" + name + "}",
				"prefix-{" + name + "}-suffix",
				"{" + name + "}{" + name + "}",
			} {
				assertAppendMatchesRender(t, body, nil)
			}
		})
	}
}

func TestAppendMatchesRenderForLayouts(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"plain", "<134>1 {pid} {hostname} EPSGEN {record_id} src={source_ip} dst={destination_ip} bytes={bytes}"},
		{"no placeholders", "static payload without tokens"},
		{"empty", ""},
		{"dangling brace", "open { and close } and lonely {brace"},
		{"json object", `{"user":"{full_name}","src":"{source_ip}"}`},
		{"json array", `[{"a":"{session_id}"},{"b":"{md5}"}]`},
		{"utf8 literals", "привет-{full_name}-мир-{city}"},
		{"adjacent braces", "{ip}{{{{ip}}{mac}"},
		{"newlines", "line1\n{ip}\r\nline2\t{port}\n"},
		{"long literals", strings.Repeat("x", 4096) + "{ip}" + strings.Repeat("y", 4096)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertAppendMatchesRender(t, tc.body, nil)
		})
	}
}

func TestAppendMatchesRenderForOverrideRules(t *testing.T) {
	overrides := map[string]any{
		"literal":     "static-value",
		"choice":      []any{"a", "b", "c"},
		"template":    map[string]any{"type": "template", "value": "node-{rand.hex:8}-{rand.int:10:99}"},
		"uuid_rule":   map[string]any{"type": "template", "value": "{uuid}"},
		"ref_rule":    map[string]any{"type": "template", "value": "{ref:src_type}-{ref:port}"},
		"quoted":      "value with \"quotes\" and \\backslash\\",
		"control":     "tab\there\nnewline",
		"unicode":     "значение-ü-☃",
		"rand_alpha":  map[string]any{"type": "template", "value": "{rand.alpha:12}"},
		"rand_num":    map[string]any{"type": "template", "value": "{rand.num:6}"},
		"upper_alnum": map[string]any{"type": "template", "value": "{rand.upper_alnum:9}"},
	}
	bodies := []string{
		"{literal}|{choice}|{template}",
		"{uuid_rule}|{ref_rule}|{rand_alpha}",
		`{"quoted":"{quoted}","control":"{control}","unicode":"{unicode}"}`,
		"{rand_num}-{upper_alnum}-{literal}",
		"{choice}{choice}{choice}{choice}",
		"{missing_override}",
	}
	for index, body := range bodies {
		t.Run("rule-"+strconv.Itoa(index), func(t *testing.T) {
			assertAppendMatchesRender(t, body, overrides)
		})
	}
}

func TestAppendMatchesRenderJSONForOverrideRules(t *testing.T) {
	overrides := map[string]any{
		"quoted":  "he said \"hi\"",
		"slash":   `C:\temp\file`,
		"control": "tab\there\nnewline",
		"unicode": "значение-ü-☃",
		"plain":   "plain",
	}
	body := `{"a":"{quoted}","b":"{slash}","c":"{control}","d":"{unicode}","e":"{plain}"}`
	for seed := int64(1); seed <= 8; seed++ {
		left := New(seed, overrides)
		right := New(seed, overrides)
		got := string(CompileTemplate(body).AppendJSON(nil, right))
		want := CompileTemplate(body).RenderJSON(left)
		if got != want {
			t.Fatalf("seed %d:\n append: %s\n render: %s", seed, got, want)
		}
	}
}

func TestTimestampPlaceholderShapes(t *testing.T) {
	date := `\d{4}-\d{2}-\d{2}`
	clock := `\d{2}:\d{2}:\d{2}`
	month := `[A-Z][a-z]{2}`
	offset := `[+-]\d{2}:\d{2}`
	offsetShort := `[+-]\d{4}`
	cases := []struct {
		name    string
		pattern string
	}{
		{"timestamp", `^\d{4}-\d{2}-\d{2}T` + clock + `(\.\d+)?Z$`},
		{"timestamp_ms", `^` + date + `T` + clock + `\.\d{3}Z$`},
		{"timestamp_date", `^` + date + `$`},
		{"timestamp_time", `^` + clock + `$`},
		{"syslog_timestamp", `^` + month + ` \d{2} ` + clock + `$`},
		{"timestamp_iso_8601_3_ms", `^` + date + `T` + clock + `\.\d{3}$`},
		{"win_event_time", `^` + date + ` ` + clock + `\.\d{3}$`},
		{"unix_ms", `^\d{13}$`},
		{"timestamp_int", `^\d{10}$`},
		{"timestamp_float", `^\d+\.\d{3}$`},
		{"timestamp_format_mmm_dd_HH_MM_SS_fff", `^` + month + ` \d{2} ` + clock + `\.\d{3}$`},
		{"timestamp_format_mmm_dd_YY_HH_MM_SS", `^` + month + ` \d{2} \d{2} ` + clock + `$`},
		{"timestamp_format_mmm_dd_YY_HH_MM_SS_fff", `^` + month + ` \d{2} \d{2} ` + clock + `\.\d{3}$`},
		{"timestamp_format_mmm_dd_HH_YY_MM_SS_+ZZ_ZZ", `^` + month + ` \d{2} \d{2} \d{2} \d{2} \d{2} ` + offset + `$`},
		{"timestamp_format_YYYY_mm_ddTHH_MM_SS_ffZ", `^` + date + `T` + clock + `\.\d{2}Z$`},
		{"timestamp_format_YYYY_mm_ddTHH_MM_SSZ", `^` + date + `T` + clock + `Z$`},
		{"timestamp_format_YYYY_mm_dd_HH_MM_SS_fffZ", `^` + date + ` ` + clock + `\.\d{3}Z$`},
		{"timestamp_format_YYYY_mm_dd_HH_MM_SS_fff_+ZZ_ZZ", `^` + date + ` ` + clock + `\.\d{3} ` + offset + `$`},
		{"timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff", `^` + date + ` ` + clock + `\.\d{6}$`},
		{"timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff+ZZZZ", `^` + date + ` ` + clock + `\.\d{6}` + offsetShort + `$`},
		{"timestamp_format_YYYY_mm_ddTHH_MM_SS+ZZZZ", `^` + date + `T` + clock + offset + `$`},
		{"timestamp_format_dd_mm_YY+HH_MM_SS", `^\d{2}\.\d{2}\.\d{2}\+` + clock + `$`},
		{"timestamp_format_dd_mm_YY_HH_MM_SS", `^\d{2}\.\d{2}\.\d{2} ` + clock + `$`},
		{"england_time_format", `^\d{2}/` + month + `/\d{4}:` + clock + ` ` + offsetShort + `$`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pattern := regexp.MustCompile(tc.pattern)
			body := "{" + tc.name + "}"
			rendered := CompileTemplate(body).Render(New(7, nil))
			appended := string(CompileTemplate(body).Append(nil, New(7, nil)))
			if !pattern.MatchString(rendered) {
				t.Fatalf("render produced %q, want %s", rendered, tc.pattern)
			}
			if !pattern.MatchString(appended) {
				t.Fatalf("append produced %q, want %s", appended, tc.pattern)
			}
		})
	}
}

func TestTimestampOffsets(t *testing.T) {
	cases := []struct {
		name   string
		layout string
		offset time.Duration
	}{
		{"timestamp:-3", time.RFC3339Nano, -3 * time.Hour},
		{"timestamp:+3", time.RFC3339Nano, 3 * time.Hour},
		{"timestamp_ms:-3", "2006-01-02T15:04:05.000Z", -3 * time.Hour},
		{"timestamp_format_YYYY_mm_dd_HH_MM_SS_fffZ:+2", "2006-01-02 15:04:05.000Z", 2 * time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := time.Now().UTC()
			body := "{" + tc.name + "}"
			rendered := CompileTemplate(body).Render(New(7, nil))
			appended := string(CompileTemplate(body).Append(nil, New(7, nil)))
			after := time.Now().UTC()
			for _, value := range []string{rendered, appended} {
				parsed, err := time.Parse(tc.layout, value)
				if err != nil {
					t.Fatalf("parse %q: %v", value, err)
				}
				if parsed.Before(before.Add(tc.offset).Add(-time.Second)) || parsed.After(after.Add(tc.offset).Add(time.Second)) {
					t.Fatalf("timestamp %q is outside expected range with offset %s", value, tc.offset)
				}
			}
		})
	}
}

func TestUnixTimestampOffsets(t *testing.T) {
	before := time.Now()
	rendered := CompileTemplate("{timestamp_int:-3}|{unix_ms:-3}|{unix_s:+2}").Render(New(7, nil))
	after := time.Now()
	parts := strings.Split(rendered, "|")
	seconds, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	milliseconds, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	positiveSeconds, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if seconds < before.Add(-3*time.Hour).Unix() || seconds > after.Add(-3*time.Hour).Unix() {
		t.Fatalf("timestamp_int:-3 = %d", seconds)
	}
	if milliseconds < before.Add(-3*time.Hour).UnixMilli() || milliseconds > after.Add(-3*time.Hour).UnixMilli() {
		t.Fatalf("unix_ms:-3 = %d", milliseconds)
	}
	if positiveSeconds < before.Add(2*time.Hour).Unix() || positiveSeconds > after.Add(2*time.Hour).Unix() {
		t.Fatalf("unix_s:+2 = %d", positiveSeconds)
	}
}

func TestTimestampOffsetAppendDoesNotAllocate(t *testing.T) {
	template := CompileTemplate("{timestamp:-3}|{timestamp_ms:+3}|{unix_ms:-1}|{syslog_timestamp:-3}")
	gen := New(11, nil)
	dst := template.Append(nil, gen)
	allocations := testing.AllocsPerRun(1000, func() {
		dst = template.Append(dst[:0], gen)
	})
	if allocations != 0 {
		t.Fatalf("timestamp offset append allocated %v times per run", allocations)
	}
}

func TestAppendReusesDestinationBuffer(t *testing.T) {
	template := CompileTemplate("<134>1 {ip} {port} {md5}")
	gen := New(11, nil)
	first := template.Append(nil, gen)
	second := template.Append(first[:0], gen)
	if len(second) == 0 {
		t.Fatal("append into a reused buffer produced nothing")
	}
	if !strings.HasPrefix(string(second), "<134>1 ") {
		t.Fatalf("appended payload = %q", second)
	}
}

func TestAppendWithoutPlaceholdersKeepsRawBytes(t *testing.T) {
	body := "static payload with { and } but no tokens"
	template := CompileTemplate(body)
	if got := string(template.Append(nil, New(3, nil))); got != body {
		t.Fatalf("append = %q, want the raw body", got)
	}
	if got := template.Render(New(3, nil)); got != body {
		t.Fatalf("render = %q, want the raw body", got)
	}
}

func TestAppendOwnedMatchesLockedAppend(t *testing.T) {
	bodies := []string{
		"{ip}|{port}|{md5}|{session_id}|{sid}|{latitude}",
		`{"a":"{full_name}","b":"{city}"}`,
		"{hostname}-{src_type}",
	}
	for _, body := range bodies {
		for seed := int64(1); seed <= 8; seed++ {
			locked := string(CompileTemplate(body).Append(nil, New(seed, nil)))
			owned := string(CompileTemplate(body).AppendOwned(nil, New(seed, nil)))
			if locked != owned {
				t.Fatalf("seed %d body %q: locked %q, owned %q", seed, body, locked, owned)
			}
			lockedJSON := CompileTemplate(body).RenderJSON(New(seed, nil))
			ownedJSON := string(CompileTemplate(body).AppendJSONOwned(nil, New(seed, nil)))
			if lockedJSON != ownedJSON {
				t.Fatalf("seed %d body %q: locked json %q, owned json %q", seed, body, lockedJSON, ownedJSON)
			}
		}
	}
}

func BenchmarkTemplateAppendOwned(b *testing.B) {
	benchmarkTemplateAppend(b, func(template Template, gen *Generator) []byte {
		return template.AppendOwned(nil, gen)
	})
}

func BenchmarkTemplateAppendLocked(b *testing.B) {
	benchmarkTemplateAppend(b, func(template Template, gen *Generator) []byte {
		return template.Append(nil, gen)
	})
}

func benchmarkTemplateAppend(b *testing.B, render func(template Template, gen *Generator) []byte) {
	template := CompileTemplate("<134>1 {pid} {hostname} EPSGEN {record_id} src={source_ip} port={port} bytes={bytes} user={full_name} session={session_id} hash={md5}")
	gen := New(7, nil)
	b.ReportAllocs()
	b.SetBytes(int64(len(template.Raw())))
	var sink int
	for i := 0; i < b.N; i++ {
		sink += len(render(template, gen))
	}
	_ = sink
}

func assertAppendMatchesRender(t *testing.T, body string, overrides map[string]any) {
	t.Helper()
	template := CompileTemplate(body)
	for seed := int64(1); seed <= 16; seed++ {
		want := template.Render(New(seed, overrides))
		got := string(template.Append(nil, New(seed, overrides)))
		if got != want {
			t.Fatalf("seed %d body %q:\n append: %q\n render: %q", seed, body, got, want)
		}
	}
}
