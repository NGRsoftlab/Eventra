package render

import (
	"strings"
	"testing"
)

func TestPlaceholdersIncludeWindowsHostSamples(t *testing.T) {
	items := Placeholders()
	byName := map[string]Placeholder{}
	for _, item := range items {
		byName[item.Name] = item
	}
	for _, name := range []string{"source_ip", "destination_ip", "local_ip", "public_ip", "ip", "interface_name", "session_id", "timestamp", "process_guid", "sha256"} {
		item, ok := byName[name]
		if !ok {
			t.Fatalf("missing placeholder %q", name)
		}
		if item.Token == "" || item.Example == "" || item.Category == "" {
			t.Fatalf("placeholder %q has incomplete metadata: %#v", name, item)
		}
	}
}

func TestPlaceholdersHideLegacyAliases(t *testing.T) {
	items := Placeholders()
	byName := map[string]Placeholder{}
	for _, item := range items {
		byName[item.Name] = item
	}
	for _, name := range []string{
		"src_ip",
		"client_ip",
		"origin_ip",
		"remote_ip_address",
		"remote_ip",
		"dst_ip",
		"dest_ip",
		"ipv4",
		"src_port",
		"dst_port",
		"remote_port",
		"process_bare_name",
		"parent_process_bare_name",
		"username",
	} {
		if _, ok := byName[name]; ok {
			t.Fatalf("legacy alias %q should not be exposed in placeholder catalog", name)
		}
	}
}

func TestPlaceholdersMetadataIsPresent(t *testing.T) {
	items := Placeholders()
	for _, item := range items {
		if strings.TrimSpace(item.Category) == "" {
			t.Fatalf("placeholder %q category is empty", item.Name)
		}
		if strings.TrimSpace(item.Description) == "" {
			t.Fatalf("placeholder %q description is empty", item.Name)
		}
	}
}

func TestGeneratorExpandedValues(t *testing.T) {
	gen := New(1, nil)
	if got := gen.Value("source_ip"); got == "" || got == "source_ip" {
		t.Fatalf("source_ip = %q", got)
	}
	if got := gen.Value("uuid"); got == "" || got == "uuid" {
		t.Fatalf("uuid = %q", got)
	}
}

func TestGeneratorSeedPlaceholdersExpand(t *testing.T) {
	gen := New(11, nil)
	for _, name := range []string{
		"unix_ms",
		"timestamp_iso_8601_3_ms",
		"timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff+ZZZZ",
		"bracketed_upper_uuid",
		"hostname_in_domain",
		"src_mac_not_splited",
		"timestamp_format_mmm_dd_YY_HH_MM_SS",
		"timestamp_format_YYYY_mm_dd_HH_MM_SS_fff_+ZZ_ZZ",
		"gateway",
		"local_ip",
		"public_ip",
		"ip",
		"interface_name",
		"vlan_id",
		"session_id",
	} {
		if got := gen.Value(name); got == "" || got == name || strings.Contains(got, "{"+name+"}") {
			t.Fatalf("%s = %q", name, got)
		}
	}
}

func TestRuleBackedPlaceholdersAreNotBuiltins(t *testing.T) {
	gen := New(12, nil)
	for _, name := range []string{
		"hostname",
		"win_host",
		"win_fqdn",
		"linux_host",
		"container_name",
		"agent_name",
		"agent_id",
		"win_computer_name",
		"windows_domain",
		"dns_domain",
		"domain",
		"top_level_domain",
		"user",
		"win_username",
		"domain_user",
		"slash_domain_user",
		"app",
		"cisco_ise_acct_reply_status",
		"cisco_ise_author_reply_status",
		"cisco_ise_query_result_passed",
		"fortigate_app",
		"fortigate_appcat",
		"fortigate_service",
		"illusive_id",
		"illusive_note",
		"illusive_raw_data",
		"illusive_role_and_ip",
		"iw_audit_operation",
		"iw_entity_type",
		"iw_audit_property_changes",
		"iw_event_monitorcode",
		"iw_event_protocol",
		"iw_event_violation_level",
		"iw_event_verdict",
		"iw_event_violation_type",
		"iw_event_user_decision",
		"iw_perimeter",
		"iw_tag",
		"iw_category",
		"iw_policy",
		"iw_fingerprint",
		"iw_attachment",
		"kaspersky_security_center_cs7",
		"ms_scep_schema_version",
		"ms_scep_target_source",
		"ms_scep_classification_type",
		"ms_scep_classification_category",
		"ms_scep_product_version",
		"ms_scep_protection_version",
		"ms_scep_signature_version",
		"ms_scep_detection",
		"ms_scep_classification_severity",
		"ms_scep_remediation_type",
		"ms_scep_remediation_result",
		"ms_scep_pending_action",
		"ms_scep_active_malware",
		"netflow_protocol",
		"protocol",
		"pt_waf_error",
		"pt_waf_geo_info",
		"pt_waf_post_response",
		"pt_waf_success",
		"pt_waf_token",
		"event_action",
		"event_kind",
		"event_category",
		"event_type",
		"event_outcome",
		"message",
		"url_path",
		"session_state",
		"network_status",
		"network_reason",
		"network_action",
		"drop_reason",
		"device_role",
		"route_protocol",
		"service_name",
		"process_name",
		"parent_process_name",
		"process_image",
		"parent_process_image",
		"current_directory",
		"file_path",
		"process_command_line",
		"parent_process_command_line",
		"integrity_level",
		"winlog_channel",
		"winlog_provider",
		"winlog_event_id",
		"winlog_task",
		"syslog_priority",
		"syslog_app",
		"syslog_msgid",
		"scom_event_id",
		"scom_category",
		"scom_sequence_no",
		"scom_s_f",
		"squid_bad_result_code",
		"cloud_provider",
		"cloud_region",
		"symantec_network_protocol",
		"symantec_traffic_direction",
		"symantec_repetition",
		"symantec_blocked",
		"symantec_packet_event_type",
		"symantec_packet_rule_name",
		"symantec_security_event_id",
		"symantec_security_severity",
		"symantec_security_event_desc",
		"symantec_system_severity",
		"symantec_system_event_source",
		"symantec_system_event_desc",
		"symantec_system_traffic_event_id",
		"symantec_traffic_severity",
		"symantec_agent_version",
		"symantec_profile_serial_no",
		"symantec_cids_sign_id",
		"symantec_intrusion_url",
		"symantec_intrusion_payload_url",
		"symantec_ip_addr1",
		"usergate_fail_login",
		"usergate_login",
		"usergate_other_error",
	} {
		if got := gen.Value(name); got != name {
			t.Fatalf("placeholder %q unexpectedly resolved to %q", name, got)
		}
	}
}

func TestLegacyAliasesAreNotExpanded(t *testing.T) {
	gen := New(13, nil)
	for _, name := range []string{
		"src_ip",
		"client_ip",
		"origin_ip",
		"remote_ip_address",
		"remote_ip",
		"dst_ip",
		"dest_ip",
		"ipv4",
		"src_port",
		"dst_port",
		"remote_port",
		"process_bare_name",
		"parent_process_bare_name",
		"username",
		"domain_suffix",
		"person_name",
		"timestamp_iso_8601",
		"timestamp_13_digits",
		"timestamp_float_3_ms",
		"timestamp_format_YYYY_mm_dd",
		"timestamp_format_HH_MM_SS",
		"timestamp_format_mmm_dd_HH_MM_SS",
		"timestamp_format_YYYY_mm_ddTHH_MM_SS_fffZ",
	} {
		if got := gen.Value(name); got != name {
			t.Fatalf("legacy alias %q expanded to %q", name, got)
		}
	}
}

func TestSystemNetworkPlaceholdersAreDiverse(t *testing.T) {
	for _, name := range []string{
		"interface_name",
		"gateway",
	} {
		seen := map[string]struct{}{}
		for seed := int64(1); seed <= 120; seed++ {
			seen[New(seed, nil).Value(name)] = struct{}{}
		}
		if len(seen) < 15 {
			t.Fatalf("%s generated %d unique values, want at least 15: %v", name, len(seen), seen)
		}
	}
}

func TestGeneratorFakerValues(t *testing.T) {
	gen := New(7, nil)
	for _, name := range []string{"email", "company", "user_agent", "faker.email", "faker.url", "faker.username", "faker.ipv4", "faker.uuid", "faker.hex_color", "faker.hacker_noun"} {
		if got := gen.Value(name); got == "" || got == name {
			t.Fatalf("%s = %q", name, got)
		}
	}
}

func TestRenderPreservesInvalidPlaceholders(t *testing.T) {
	gen := New(1, map[string]any{"hostname": "host-01"})
	got := gen.Render(`before {bad token} {{hostname}} {}`)
	want := `before {bad token} {host-01} {}`
	if got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestRenderJSONEscapesPlaceholderValues(t *testing.T) {
	gen := New(1, map[string]any{"message": `a "quoted" value`})
	got := gen.RenderJSON(`{"message":"{message}"}`)
	want := `{"message":"a \"quoted\" value"}`
	if got != want {
		t.Fatalf("RenderJSON() = %q, want %q", got, want)
	}
}

func TestRenderKeepsRepeatedPlaceholderConsistent(t *testing.T) {
	gen := New(3, nil)
	got := gen.Render(`src={source_ip} again={source_ip}`)
	parts := strings.Fields(got)
	if len(parts) != 2 {
		t.Fatalf("Render() = %q", got)
	}
	first := strings.TrimPrefix(parts[0], "src=")
	second := strings.TrimPrefix(parts[1], "again=")
	if first == "" || first != second {
		t.Fatalf("repeated source_ip values differ: %q", got)
	}
}

func TestCompiledTemplateMatchesRender(t *testing.T) {
	template := `before {bad token} {{hostname}} src={source_ip} again={source_ip} msg="{message}"`
	compiled := CompileTemplate(template)
	got := compiled.Render(New(3, nil))
	want := New(3, nil).Render(template)
	if got != want {
		t.Fatalf("compiled Render() = %q, want %q", got, want)
	}
}

func TestRenderAcceptsLegacyPlusPlaceholderNames(t *testing.T) {
	gen := New(5, nil)
	got := gen.Render(`ts={timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff+ZZZZ}`)
	if strings.Contains(got, "{timestamp_format_YYYY_mm_dd_HH_MM_SS_ffffff+ZZZZ}") {
		t.Fatalf("legacy plus placeholder was not expanded: %q", got)
	}
}

func TestCustomTemplateOverrideRule(t *testing.T) {
	gen := New(21, map[string]any{
		"autotest_string": map[string]any{
			"type":  "template",
			"value": "AUTOTEST_{rand.alnum:8}&FA&F",
		},
	})
	got := gen.Render("{autotest_string}")
	if !strings.HasPrefix(got, "AUTOTEST_") || !strings.HasSuffix(got, "&FA&F") {
		t.Fatalf("autotest_string = %q", got)
	}
	if len(got) != len("AUTOTEST_")+8+len("&FA&F") {
		t.Fatalf("autotest_string length = %d, value=%q", len(got), got)
	}
}

func TestCustomChoiceOverrideRule(t *testing.T) {
	gen := New(22, map[string]any{
		"severity": map[string]any{
			"type":   "choice",
			"values": []any{"low", "medium", "high"},
		},
	})
	got := gen.Render("sev={severity}")
	if got != "sev=low" && got != "sev=medium" && got != "sev=high" {
		t.Fatalf("severity = %q", got)
	}
}

func TestCustomChoiceOverrideRuleSupportsTemplateTokens(t *testing.T) {
	gen := New(23, map[string]any{
		"hostname": "mail-gw-01",
		"endpoint": map[string]any{
			"type": "choice",
			"values": []any{
				"MAIL/10.10.60.60{ref:hostname}",
			},
		},
	})
	got := gen.Render("{endpoint}")
	if got != "MAIL/10.10.60.60mail-gw-01" {
		t.Fatalf("endpoint = %q", got)
	}
}
