package render

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestValidateOverrideRulesAcceptsTemplateAndChoice(t *testing.T) {
	err := ValidateOverrideRules(map[string]any{
		"autotest_string": map[string]any{
			"type":  "template",
			"value": "AUTOTEST_{rand.alnum:8}&FA&F",
		},
		"severity": map[string]any{
			"type":   "choice",
			"values": []any{"low", "medium", "high"},
		},
	})
	if err != nil {
		t.Fatalf("ValidateOverrideRules() error = %v", err)
	}
}

func TestValidateOverrideRulesAcceptsChoiceTemplateTokens(t *testing.T) {
	err := ValidateOverrideRules(map[string]any{
		"hostname": "mail-gw-01",
		"endpoint": map[string]any{
			"type": "choice",
			"values": []any{
				"MAIL/10.10.60.60{ref:hostname}",
				"APP/10.10.50.50",
			},
		},
	})
	if err != nil {
		t.Fatalf("ValidateOverrideRules() error = %v", err)
	}
}

func TestValidateOverrideRulesRejectsUnknownType(t *testing.T) {
	err := ValidateOverrideRules(map[string]any{
		"broken": map[string]any{
			"type":  "script",
			"value": "return 1",
		},
	})
	if err == nil {
		t.Fatal("ValidateOverrideRules() expected error, got nil")
	}
}

func TestValidateOverrideRulesRejectsInvalidTemplateToken(t *testing.T) {
	err := ValidateOverrideRules(map[string]any{
		"broken": map[string]any{
			"type":  "template",
			"value": "A_{rand.unknown:4}",
		},
	})
	if err == nil {
		t.Fatal("ValidateOverrideRules() expected error, got nil")
	}
}

func TestValidateOverrideRulesAcceptsExtendedTemplateTokens(t *testing.T) {
	err := ValidateOverrideRules(map[string]any{
		"extended": map[string]any{
			"type":  "template",
			"value": "{rand.num:6}|{rand.alpha:6}|{rand.upper_alnum:8}|{rand.lower_alnum:8}|{uuid_nodash}|{unix_s}|{unix_ms}|{rand.int:10:20}|{ref:source_ip}",
		},
	})
	if err != nil {
		t.Fatalf("ValidateOverrideRules() error = %v", err)
	}
}

func TestExtendedTemplateTokensRuntime(t *testing.T) {
	gen := New(101, map[string]any{
		"extended": map[string]any{
			"type":  "template",
			"value": "{rand.num:6}|{rand.alpha:6}|{rand.upper_alnum:8}|{rand.lower_alnum:8}|{uuid_nodash}|{unix_s}|{unix_ms}|{rand.int:10:20}|{ref:source_ip}",
		},
	})
	got := gen.Value("extended")
	parts := strings.Split(got, "|")
	if len(parts) != 9 {
		t.Fatalf("unexpected token parts count: got=%d value=%q", len(parts), got)
	}
	if !regexp.MustCompile(`^\d{6}$`).MatchString(parts[0]) {
		t.Fatalf("rand.num mismatch: %q", parts[0])
	}
	if !regexp.MustCompile(`^[A-Za-z]{6}$`).MatchString(parts[1]) {
		t.Fatalf("rand.alpha mismatch: %q", parts[1])
	}
	if !regexp.MustCompile(`^[A-Z0-9]{8}$`).MatchString(parts[2]) {
		t.Fatalf("rand.upper_alnum mismatch: %q", parts[2])
	}
	if !regexp.MustCompile(`^[a-z0-9]{8}$`).MatchString(parts[3]) {
		t.Fatalf("rand.lower_alnum mismatch: %q", parts[3])
	}
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(parts[4]) {
		t.Fatalf("uuid_nodash mismatch: %q", parts[4])
	}
	if !regexp.MustCompile(`^\d{10}$`).MatchString(parts[5]) {
		t.Fatalf("unix_s mismatch: %q", parts[5])
	}
	if !regexp.MustCompile(`^\d{13}$`).MatchString(parts[6]) {
		t.Fatalf("unix_ms mismatch: %q", parts[6])
	}
	if !regexp.MustCompile(`^(1[0-9]|20)$`).MatchString(parts[7]) {
		t.Fatalf("rand.int mismatch: %q", parts[7])
	}
	if !regexp.MustCompile(`^\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}$`).MatchString(parts[8]) {
		t.Fatalf("ref:source_ip mismatch: %q", parts[8])
	}
}

func TestTemplateRuleTimestampOffsets(t *testing.T) {
	for _, value := range []string{"timestamp:-3", "timestamp_ms:+2", "unix_s:-1", "unix_ms:+4"} {
		if _, ok := parseTemplateRuleToken(value); !ok {
			t.Fatalf("token %q was rejected", value)
		}
	}
	token, ok := parseTemplateRuleToken("timestamp:-3")
	if !ok || token.offset != -3*time.Hour {
		t.Fatalf("timestamp offset = %#v, %v", token, ok)
	}
	before := time.Now().UTC().Add(-3 * time.Hour)
	got := resolveTemplateRuleToken(token, New(7, nil))
	after := time.Now().UTC().Add(-3 * time.Hour)
	parsed, err := time.Parse(time.RFC3339Nano, got)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Before(before) || parsed.After(after) {
		t.Fatalf("shifted timestamp %q is outside [%s, %s]", got, before, after)
	}
}

func TestTemplateRefSupportsSystemPlaceholder(t *testing.T) {
	gen := New(102, map[string]any{
		"ref_demo": map[string]any{
			"type":  "template",
			"value": "IP={ref:source_ip}",
		},
	})
	got := gen.Value("ref_demo")
	if !strings.HasPrefix(got, "IP=") {
		t.Fatalf("ref_demo = %q", got)
	}
	if strings.TrimPrefix(got, "IP=") == "" {
		t.Fatalf("ref_demo has empty ref value: %q", got)
	}
}

func TestTemplateRefCycleDoesNotRecurseForever(t *testing.T) {
	gen := New(103, map[string]any{
		"a": map[string]any{"type": "template", "value": "{ref:b}"},
		"b": map[string]any{"type": "template", "value": "{ref:a}"},
	})
	got := gen.Value("a")
	if got == "" {
		t.Fatal("cyclic ref produced empty value")
	}
}
