package render

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func (g *Generator) valueLocked(name string) string {
	if value, ok := g.overrides.Value(name, g); ok {
		return value
	}
	if fakerName, ok := strings.CutPrefix(name, "faker."); ok {
		return g.fakerValueLocked(fakerName)
	}
	timeName, offset, ok := splitTimestampOffset(name)
	if ok {
		if layout, found := lookupTimestampLayout(timeName); found {
			return time.Now().UTC().Add(offset).Format(layout)
		}
		switch timeName {
		case "timestamp":
			return time.Now().UTC().Add(offset).Format(time.RFC3339Nano)
		case "timestamp_ms":
			return time.Now().UTC().Add(offset).Format("2006-01-02T15:04:05.000Z")
		case "unix_ms":
			return strconv.FormatInt(time.Now().Add(offset).UnixMilli(), 10)
		case "unix_s", "timestamp_int":
			return strconv.FormatInt(time.Now().Add(offset).Unix(), 10)
		case "timestamp_float":
			return strconv.FormatFloat(float64(time.Now().Add(offset).UnixNano())/1e9, 'f', 3, 64)
		}
	}

	switch name {
	case "full_name":
		return g.fake.Name()
	case "first_name":
		return g.fake.FirstName()
	case "last_name":
		return g.fake.LastName()
	case "email":
		return g.fake.Email()
	case "phone":
		return g.fake.Phone()
	case "company":
		return g.fake.Company()
	case "company_suffix":
		return g.fake.CompanySuffix()
	case "job_title":
		return g.fake.JobTitle()
	case "domain_name":
		return g.fake.DomainName()
	case "department":
		return departmentName(g.rand)
	case "ip", "local_ip", "source_ip":
		return privateIPv4(g.rand)
	case "public_ip":
		return publicIPv4(g.rand)
	case "destination_ip":
		return ipv4String(10, g.rand.IntN(255), g.rand.IntN(255), g.rand.IntN(254)+1)
	case "host_ip":
		return choice(g.rand, "10.20.101.80", "192.168.1.93", "192.168.56.1", privateIPv4(g.rand))
	case "gateway":
		return choice(g.rand, "gw-"+twoDigit(g.rand.IntN(99)+1), "vpn-gw-"+twoDigit(g.rand.IntN(40)+1), privateIPv4(g.rand))
	case "mac":
		return randomMAC(g.rand, "-", true)
	case "dst_mac", "src_mac":
		return randomMAC(g.rand, ":", false)
	case "ipv6":
		return g.fake.IPv6Address()
	case "uuid":
		return g.fake.UUID()
	case "bracketed_upper_uuid":
		return "{" + strings.ToUpper(g.fake.UUID()) + "}"
	case "loguid":
		return "{" + g.fake.UUID() + "}"
	case "db_tag":
		return randomHexLower(g.rand, 16)
	case "pid":
		return strconv.Itoa(g.rand.IntN(60000) + 100)
	case "parent_pid":
		return strconv.Itoa(g.rand.IntN(60000) + 100)
	case "thread_id":
		return strconv.Itoa(g.rand.IntN(60000) + 100)
	case "record_id":
		return strconv.Itoa(g.rand.IntN(900000) + 100000)
	case "port", "source_port", "destination_port":
		return strconv.Itoa(g.rand.IntN(60000) + 1024)
	case "octet":
		return strconv.Itoa(g.rand.IntN(254) + 1)
	case "method":
		return g.fake.HTTPMethod()
	case "url":
		return g.fake.URL()
	case "url_slug":
		return g.fake.UrlSlug(3)
	case "status_code":
		return strconv.Itoa(g.fake.HTTPStatusCodeSimple())
	case "bytes":
		return strconv.Itoa(g.rand.IntN(8192) + 64)
	case "cpu_pct", "mem_pct":
		return strconv.Itoa(g.rand.IntN(85) + 5)
	case "memory_pct":
		return strconv.Itoa(g.rand.IntN(45) + 55)
	case "cpu_threshold":
		return strconv.Itoa(g.rand.IntN(30) + 70)
	case "rate_count", "burst_rate", "average_rate":
		return strconv.Itoa(g.rand.IntN(5000) + 1)
	case "packet_count":
		return strconv.Itoa(g.rand.IntN(500000) + 1)
	case "byte_count":
		return strconv.Itoa(g.rand.IntN(900000000) + 1024)
	case "marker":
		return "EPSGEN-" + g.fake.UUID()
	case "interface_name":
		return interfaceName(g.rand)
	case "interface_index":
		return strconv.Itoa(g.rand.IntN(9000) + 1)
	case "vlan_id":
		return strconv.Itoa(g.rand.IntN(4094) + 1)
	case "session_id":
		return fmt.Sprintf("%08x", g.rand.Uint32())
	case "file_extension":
		return g.fake.FileExtension()
	case "file_mime_type":
		return g.fake.FileMimeType()
	case "sid":
		return fmt.Sprintf("S-1-5-21-%d-%d-%d-%d", g.rand.IntN(1<<31), g.rand.IntN(1<<31), g.rand.IntN(1<<31), g.rand.IntN(1000)+1000)
	case "process_guid":
		return "{" + g.fake.UUID() + "}"
	case "logon_id":
		return fmt.Sprintf("0x%x", g.rand.IntN(0xfffffff))
	case "sha1":
		return randomHex(g.rand, 20)
	case "md5":
		return randomHex(g.rand, 16)
	case "sha256":
		return randomHex(g.rand, 32)
	case "imphash":
		return randomHex(g.rand, 16)
	case "netflow_packets":
		return strconv.Itoa(g.rand.IntN(2000) + 1)
	case "netflow_bytes":
		return strconv.Itoa(g.rand.IntN(900000) + 512)
	case "hostname_in_domain":
		return g.valueLocked("hostname") + "." + g.valueLocked("domain_name")
	case "random_pc_in_domain":
		return g.valueLocked("win_host") + "." + g.valueLocked("dns_domain")
	case "src_mac_not_splited":
		return strings.ReplaceAll(g.valueLocked("src_mac"), ":", "")
	case "dst_mac_not_splited":
		return strings.ReplaceAll(g.valueLocked("dst_mac"), ":", "")
	case "id":
		return strconv.Itoa(g.rand.IntN(900000) + 100000)
	case "test_data":
		return "TEST-" + randomHexLower(g.rand, 8)
	case "user_agent":
		return g.fake.UserAgent()
	case "browser_user_agent":
		return choice(g.rand, g.fake.ChromeUserAgent(), g.fake.FirefoxUserAgent(), g.fake.SafariUserAgent())
	case "api_user_agent":
		return g.fake.APIUserAgent()
	case "city":
		return g.fake.City()
	case "country":
		return g.fake.Country()
	case "street":
		return g.fake.Street()
	case "zip":
		return g.fake.Zip()
	case "latitude":
		return fmt.Sprintf("%.6f", g.fake.Latitude())
	case "longitude":
		return fmt.Sprintf("%.6f", g.fake.Longitude())
	case "instance_id":
		return choice(g.rand, "i-"+strings.ToLower(randomHex(g.rand, 8)), "vm-"+strings.ToLower(randomHex(g.rand, 6)))
	case "app_name":
		return g.fake.AppName()
	case "app_version":
		return g.fake.AppVersion()
	case "programming_language":
		return g.fake.ProgrammingLanguage()
	case "lorem_sentence":
		return g.fake.LoremIpsumSentence(10)
	case "hacker_phrase":
		return g.fake.HackerPhrase()
	default:
		return tokenSafe(name)
	}
}

var timestampLayouts = map[string]string{
	"timestamp_date":                                   "2006-01-02",
	"timestamp_time":                                   "15:04:05",
	"syslog_timestamp":                                 "Jan 02 15:04:05",
	"timestamp_iso_8601_3_ms":                          "2006-01-02T15:04:05.000",
	"win_event_time":                                   "2006-01-02 15:04:05.000",
	"timestamp_format_mmm_dd_HH_MM_SS_fff":             "Jan 02 15:04:05.000",
	"timestamp_format_mmm_dd_YY_HH_MM_SS":              "Jan 02 06 15:04:05",
	"timestamp_format_mmm_dd_YY_HH_MM_SS_fff":          "Jan 02 06 15:04:05.000",
	"timestamp_format_mmm_dd_HH_YY_MM_SS_+ZZ_ZZ":       "Jan 02 15 06 04 05 -07:00",
	"timestamp_format_YYYY_mm_ddTHH_MM_SS_ffZ":         "2006-01-02T15:04:05.00Z",
	"timestamp_format_YYYY_mm_ddTHH_MM_SSZ":            "2006-01-02T15:04:05Z",
	"timestamp_format_YYYY_mm_dd_HH_MM_SS_fffZ":        "2006-01-02 15:04:05.000Z",
	"timestamp_format_YYYY_mm_dd_HH_MM_SS_fff_+ZZ_ZZ":  "2006-01-02 15:04:05.000 -07:00",
	"timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff":      "2006-01-02 15:04:05.000000",
	"timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff+ZZZZ": "2006-01-02 15:04:05.000000-0700",
	"timestamp_format_YYYY_mm_ddTHH_MM_SS+ZZZZ":        "2006-01-02T15:04:05-07:00",
	"timestamp_format_dd_mm_YY+HH_MM_SS":               "02.01.06+15:04:05",
	"timestamp_format_dd_mm_YY_HH_MM_SS":               "02.01.06 15:04:05",
	"england_time_format":                              "02/Jan/2006:15:04:05 -0700",
}

func splitTimestampOffset(name string) (string, time.Duration, bool) {
	separator := strings.LastIndexByte(name, ':')
	if separator < 0 {
		return name, 0, true
	}
	hours, err := strconv.ParseInt(name[separator+1:], 10, 64)
	const maxOffsetHours = int64((time.Duration(1<<63 - 1)) / time.Hour)
	if err != nil || hours > maxOffsetHours || hours < -maxOffsetHours {
		return "", 0, false
	}
	return name[:separator], time.Duration(hours) * time.Hour, true
}

func lookupTimestampLayout(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	switch name[0] {
	case 't', 's', 'w', 'e':
	default:
		return "", false
	}
	layout, ok := timestampLayouts[name]
	return layout, ok
}

func (g *Generator) appendValueLocked(dst []byte, name string) []byte {
	if value, ok := g.overrides.Value(name, g); ok {
		return append(dst, value...)
	}
	timeName, offset, ok := splitTimestampOffset(name)
	if ok {
		if layout, found := lookupTimestampLayout(timeName); found {
			return time.Now().UTC().Add(offset).AppendFormat(dst, layout)
		}
		switch timeName {
		case "timestamp_float":
			return strconv.AppendFloat(dst, float64(time.Now().Add(offset).UnixNano())/1e9, 'f', 3, 64)
		case "timestamp":
			return time.Now().UTC().Add(offset).AppendFormat(dst, time.RFC3339Nano)
		case "timestamp_ms":
			return time.Now().UTC().Add(offset).AppendFormat(dst, "2006-01-02T15:04:05.000Z")
		case "unix_ms":
			return strconv.AppendInt(dst, time.Now().Add(offset).UnixMilli(), 10)
		case "unix_s", "timestamp_int":
			return strconv.AppendInt(dst, time.Now().Add(offset).Unix(), 10)
		}
	}

	switch name {
	case "ip", "local_ip", "source_ip":
		return appendPrivateIPv4(dst, g.rand)
	case "public_ip":
		return appendPublicIPv4(dst, g.rand)
	case "destination_ip":
		return appendIPv4(dst, 10, g.rand.IntN(255), g.rand.IntN(255), g.rand.IntN(254)+1)
	case "mac":
		return appendRandomMAC(dst, g.rand, "-", true)
	case "dst_mac", "src_mac":
		return appendRandomMAC(dst, g.rand, ":", false)
	case "session_id":
		return appendHex8(dst, g.rand.Uint32())
	case "logon_id":
		dst = append(dst, '0', 'x')
		return strconv.AppendInt(dst, int64(g.rand.IntN(0xfffffff)), 16)
	case "sid":
		dst = append(dst, "S-1-5-21-"...)
		dst = strconv.AppendInt(dst, int64(g.rand.IntN(1<<31)), 10)
		dst = append(dst, '-')
		dst = strconv.AppendInt(dst, int64(g.rand.IntN(1<<31)), 10)
		dst = append(dst, '-')
		dst = strconv.AppendInt(dst, int64(g.rand.IntN(1<<31)), 10)
		dst = append(dst, '-')
		return strconv.AppendInt(dst, int64(g.rand.IntN(1000)+1000), 10)
	case "latitude":
		return strconv.AppendFloat(dst, g.fake.Latitude(), 'f', 6, 64)
	case "longitude":
		return strconv.AppendFloat(dst, g.fake.Longitude(), 'f', 6, 64)
	case "db_tag":
		return appendRandomHexLower(dst, g.rand, 16)
	case "md5", "imphash":
		return appendRandomHex(dst, g.rand, 16)
	case "sha1":
		return appendRandomHex(dst, g.rand, 20)
	case "sha256":
		return appendRandomHex(dst, g.rand, 32)
	case "pid", "parent_pid", "thread_id":
		return strconv.AppendInt(dst, int64(g.rand.IntN(60000)+100), 10)
	case "record_id", "id":
		return strconv.AppendInt(dst, int64(g.rand.IntN(900000)+100000), 10)
	case "port", "source_port", "destination_port":
		return strconv.AppendInt(dst, int64(g.rand.IntN(60000)+1024), 10)
	case "octet":
		return strconv.AppendInt(dst, int64(g.rand.IntN(254)+1), 10)
	case "bytes":
		return strconv.AppendInt(dst, int64(g.rand.IntN(8192)+64), 10)
	case "cpu_pct", "mem_pct":
		return strconv.AppendInt(dst, int64(g.rand.IntN(85)+5), 10)
	case "memory_pct":
		return strconv.AppendInt(dst, int64(g.rand.IntN(45)+55), 10)
	case "cpu_threshold":
		return strconv.AppendInt(dst, int64(g.rand.IntN(30)+70), 10)
	case "rate_count", "burst_rate", "average_rate":
		return strconv.AppendInt(dst, int64(g.rand.IntN(5000)+1), 10)
	case "packet_count":
		return strconv.AppendInt(dst, int64(g.rand.IntN(500000)+1), 10)
	case "byte_count":
		return strconv.AppendInt(dst, int64(g.rand.IntN(900000000)+1024), 10)
	case "interface_index":
		return strconv.AppendInt(dst, int64(g.rand.IntN(9000)+1), 10)
	case "vlan_id":
		return strconv.AppendInt(dst, int64(g.rand.IntN(4094)+1), 10)
	case "netflow_packets":
		return strconv.AppendInt(dst, int64(g.rand.IntN(2000)+1), 10)
	case "netflow_bytes":
		return strconv.AppendInt(dst, int64(g.rand.IntN(900000)+512), 10)
	default:
		return append(dst, g.valueLocked(name)...)
	}
}

func (g *Generator) fakerValueLocked(name string) string {
	switch strings.ToLower(strings.ReplaceAll(name, "-", "_")) {
	case "name":
		return g.fake.Name()
	case "first_name":
		return g.fake.FirstName()
	case "last_name":
		return g.fake.LastName()
	case "username":
		return g.fake.Username()
	case "email":
		return g.fake.Email()
	case "phone":
		return g.fake.Phone()
	case "password":
		return g.fake.Password(true, true, true, true, false, 16)
	case "company":
		return g.fake.Company()
	case "company_suffix":
		return g.fake.CompanySuffix()
	case "blurb":
		return g.fake.Blurb()
	case "buzz_word", "buzzword":
		return g.fake.BuzzWord()
	case "bs":
		return g.fake.BS()
	case "job_title":
		return g.fake.JobTitle()
	case "job_descriptor":
		return g.fake.JobDescriptor()
	case "job_level":
		return g.fake.JobLevel()
	case "slogan":
		return g.fake.Slogan()
	case "domain", "domain_name":
		return g.fake.DomainName()
	case "url":
		return g.fake.URL()
	case "url_slug", "slug":
		return g.fake.UrlSlug(3)
	case "ipv4":
		return g.fake.IPv4Address()
	case "ipv6":
		return g.fake.IPv6Address()
	case "mac":
		return strings.ToUpper(strings.ReplaceAll(g.fake.MacAddress(), ":", "-"))
	case "uuid":
		return g.fake.UUID()
	case "user_agent":
		return g.fake.UserAgent()
	case "chrome_user_agent":
		return g.fake.ChromeUserAgent()
	case "firefox_user_agent":
		return g.fake.FirefoxUserAgent()
	case "safari_user_agent":
		return g.fake.SafariUserAgent()
	case "api_user_agent":
		return g.fake.APIUserAgent()
	case "http_method":
		return g.fake.HTTPMethod()
	case "http_status_code":
		return strconv.Itoa(g.fake.HTTPStatusCode())
	case "http_status_code_simple":
		return strconv.Itoa(g.fake.HTTPStatusCodeSimple())
	case "city":
		return g.fake.City()
	case "state":
		return g.fake.State()
	case "state_abr":
		return g.fake.StateAbr()
	case "country":
		return g.fake.Country()
	case "country_abr":
		return g.fake.CountryAbr()
	case "street":
		return g.fake.Street()
	case "street_number":
		return g.fake.StreetNumber()
	case "street_prefix":
		return g.fake.StreetPrefix()
	case "street_name":
		return g.fake.StreetName()
	case "street_suffix":
		return g.fake.StreetSuffix()
	case "unit":
		return g.fake.Unit()
	case "zip":
		return g.fake.Zip()
	case "latitude":
		return fmt.Sprintf("%.6f", g.fake.Latitude())
	case "longitude":
		return fmt.Sprintf("%.6f", g.fake.Longitude())
	case "date":
		return g.fake.Date().UTC().Format(time.RFC3339)
	case "past_date":
		return g.fake.PastDate().UTC().Format(time.RFC3339)
	case "future_date":
		return g.fake.FutureDate().UTC().Format(time.RFC3339)
	case "weekday":
		return g.fake.WeekDay()
	case "month":
		return strconv.Itoa(g.fake.Month())
	case "month_string":
		return g.fake.MonthString()
	case "year":
		return strconv.Itoa(g.fake.Year())
	case "timezone":
		return g.fake.TimeZone()
	case "timezone_full":
		return g.fake.TimeZoneFull()
	case "timezone_region":
		return g.fake.TimeZoneRegion()
	case "timezone_abv":
		return g.fake.TimeZoneAbv()
	case "timezone_offset":
		return fmt.Sprintf("%.2f", g.fake.TimeZoneOffset())
	case "file_extension":
		return g.fake.FileExtension()
	case "file_mime_type":
		return g.fake.FileMimeType()
	case "app_name":
		return g.fake.AppName()
	case "app_version":
		return g.fake.AppVersion()
	case "app_author":
		return g.fake.AppAuthor()
	case "programming_language":
		return g.fake.ProgrammingLanguage()
	case "color":
		return g.fake.Color()
	case "safe_color":
		return g.fake.SafeColor()
	case "hex_color":
		return g.fake.HexColor()
	case "id":
		return g.fake.ID()
	case "cusip":
		return g.fake.Cusip()
	case "isin":
		return g.fake.Isin()
	case "word":
		return g.fake.Word()
	case "sentence":
		return g.fake.LoremIpsumSentence(10)
	case "paragraph":
		return g.fake.LoremIpsumParagraph(1, 3, 12, " ")
	case "hacker_phrase":
		return g.fake.HackerPhrase()
	case "hacker_abbreviation":
		return g.fake.HackerAbbreviation()
	case "hacker_adjective":
		return g.fake.HackerAdjective()
	case "hacker_noun":
		return g.fake.HackerNoun()
	case "hacker_verb":
		return g.fake.HackerVerb()
	case "hackering_verb":
		return g.fake.HackeringVerb()
	case "input_name":
		return g.fake.InputName()
	default:
		return tokenSafe("faker_" + name)
	}
}

func tokenSafe(name string) string {
	return strings.ReplaceAll(name, ".", "_")
}
