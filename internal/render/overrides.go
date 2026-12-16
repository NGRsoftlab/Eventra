package render

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type CompiledOverrides struct {
	rules map[string]overrideRule
}

type overrideRule interface {
	Value(g *Generator) string
}

type refAwareOverrideRule interface {
	overrideRule
	HasRef() bool
}

type literalRule string

func (r literalRule) Value(_ *Generator) string {
	return string(r)
}

type choiceRule struct {
	items  []overrideRule
	hasRef bool
}

func (r choiceRule) Value(g *Generator) string {
	if len(r.items) == 0 {
		return ""
	}
	rule := r.items[g.rand.IntN(len(r.items))]
	if rule == nil {
		return ""
	}
	return rule.Value(g)
}

func (r choiceRule) HasRef() bool {
	return r.hasRef
}

type templateRule struct {
	parts  []templateRulePart
	hasRef bool
}

type templateRulePart struct {
	literal  string
	token    templateRuleToken
	hasToken bool
}

type templateRuleToken struct {
	kind   tokenKind
	size   int
	min    int
	max    int
	ref    string
	offset time.Duration
}

type tokenKind uint8

const (
	_ tokenKind = iota
	tokenRandAlnum
	tokenRandHex
	tokenRandNum
	tokenRandAlpha
	tokenRandUpperAlnum
	tokenRandLowerAlnum
	tokenRandInt
	tokenRef
	tokenUUID
	tokenUUIDNoDash
	tokenTimestamp
	tokenTimestampMS
	tokenUnixS
	tokenUnixMS
)

func (r templateRule) Value(g *Generator) string {
	if len(r.parts) == 0 {
		return ""
	}
	if len(r.parts) == 1 && r.parts[0].hasToken {
		return resolveTemplateRuleToken(r.parts[0].token, g)
	}
	var b strings.Builder
	for _, part := range r.parts {
		if !part.hasToken {
			b.WriteString(part.literal)
			continue
		}
		b.WriteString(resolveTemplateRuleToken(part.token, g))
	}
	return b.String()
}

func (r templateRule) HasRef() bool {
	return r.hasRef
}

func resolveTemplateRuleToken(token templateRuleToken, g *Generator) string {
	switch token.kind {
	case tokenRandAlnum:
		return randomStringFromAlphabet(g.rand, token.size, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	case tokenRandHex:
		return randomStringFromAlphabet(g.rand, token.size, "0123456789abcdef")
	case tokenRandNum:
		return randomStringFromAlphabet(g.rand, token.size, "0123456789")
	case tokenRandAlpha:
		return randomStringFromAlphabet(g.rand, token.size, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	case tokenRandUpperAlnum:
		return randomStringFromAlphabet(g.rand, token.size, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	case tokenRandLowerAlnum:
		return randomStringFromAlphabet(g.rand, token.size, "abcdefghijklmnopqrstuvwxyz0123456789")
	case tokenRandInt:
		if token.max <= token.min {
			return strconv.Itoa(token.min)
		}
		return strconv.Itoa(token.min + g.rand.IntN(token.max-token.min+1))
	case tokenRef:
		return g.valueLocked(token.ref)
	case tokenUUID:
		return g.fake.UUID()
	case tokenUUIDNoDash:
		return strings.ReplaceAll(g.fake.UUID(), "-", "")
	case tokenTimestamp:
		return time.Now().UTC().Add(token.offset).Format(time.RFC3339Nano)
	case tokenTimestampMS:
		return time.Now().UTC().Add(token.offset).Truncate(time.Millisecond).Format(time.RFC3339Nano)
	case tokenUnixS:
		return strconv.FormatInt(time.Now().Add(token.offset).Unix(), 10)
	case tokenUnixMS:
		return strconv.FormatInt(time.Now().Add(token.offset).UnixMilli(), 10)
	default:
		return ""
	}
}

func CompileOverrides(raw map[string]any) CompiledOverrides {
	compiled, _ := compileOverrides(raw, false)
	return compiled
}

func ValidateOverrideRules(raw map[string]any) error {
	_, err := compileOverrides(raw, true)
	return err
}

func compileOverrides(raw map[string]any, strict bool) (CompiledOverrides, error) {
	compiled := CompiledOverrides{rules: map[string]overrideRule{}}
	var validationErrs []error
	for key, value := range raw {
		rule, err := compileOverrideRule(value, strict)
		if err != nil {
			validationErrs = append(validationErrs, fmt.Errorf("%s: %w", key, err))
			continue
		}
		if rule == nil {
			continue
		}
		compiled.rules[key] = rule
	}
	return compiled, errors.Join(validationErrs...)
}

func (o CompiledOverrides) Value(name string, g *Generator) (string, bool) {
	if len(o.rules) == 0 {
		return "", false
	}
	rule, ok := o.rules[name]
	if !ok || rule == nil {
		return "", false
	}
	refAware, hasRefs := rule.(refAwareOverrideRule)
	if !hasRefs || !refAware.HasRef() || g.overrideEvalDepth <= 0 {
		return rule.Value(g), true
	}
	if value, ok := lookupCachedValue(g.overrideEvalCache, nil, name); ok {
		return value, true
	}
	for _, current := range g.overrideEvalStack {
		if current == name {
			return "", false
		}
	}
	g.overrideEvalStack = append(g.overrideEvalStack, name)
	defer func() {
		g.overrideEvalStack = g.overrideEvalStack[:len(g.overrideEvalStack)-1]
	}()
	value := rule.Value(g)
	g.overrideEvalCache = append(g.overrideEvalCache, cachedValue{name: name, value: value})
	return value, true
}

func compileOverrideRule(value any, strict bool) (overrideRule, error) {
	switch typed := value.(type) {
	case string:
		return literalRule(typed), nil
	case []string:
		items := make([]any, len(typed))
		for index := range typed {
			items[index] = typed[index]
		}
		return compileChoiceRule(items, strict)
	case []any:
		return compileChoiceRule(typed, strict)
	case map[string]any:
		return compileStructuredRule(typed, strict)
	default:
		return literalRule(fmt.Sprint(typed)), nil
	}
}

func compileChoiceRule(values []any, strict bool) (overrideRule, error) {
	if len(values) == 0 {
		return literalRule(""), nil
	}
	items := make([]overrideRule, 0, len(values))
	hasRef := false
	for _, item := range values {
		rule, err := compileTemplateRule(fmt.Sprint(item), strict)
		if err != nil {
			return nil, err
		}
		if template, ok := rule.(templateRule); ok && template.hasRef {
			hasRef = true
		}
		items = append(items, rule)
	}
	return choiceRule{items: items, hasRef: hasRef}, nil
}

func compileStructuredRule(rule map[string]any, strict bool) (overrideRule, error) {
	ruleType := strings.ToLower(strings.TrimSpace(fmt.Sprint(rule["type"])))
	switch ruleType {
	case "choice":
		values, ok := rule["values"]
		if !ok {
			values = rule["value"]
		}
		return compileOverrideRule(values, strict)
	case "template":
		raw := fmt.Sprint(rule["value"])
		return compileTemplateRule(raw, strict)
	default:
		if strict {
			return nil, fmt.Errorf("unknown rule type %q; allowed: choice, template", ruleType)
		}
		return literalRule(fmt.Sprint(rule)), nil
	}
}

func compileTemplateRule(raw string, strict bool) (overrideRule, error) {
	parts := make([]templateRulePart, 0, 8)
	last := 0
	seenToken := false
	hasRef := false
	for index := 0; index < len(raw); index++ {
		if raw[index] != '{' {
			continue
		}
		end := strings.IndexByte(raw[index+1:], '}')
		if end < 0 {
			continue
		}
		end += index + 1
		tokenText := strings.TrimSpace(raw[index+1 : end])
		token, ok := parseTemplateRuleToken(tokenText)
		if !ok {
			if strict {
				return nil, fmt.Errorf("unsupported template token %q", tokenText)
			}
			continue
		}
		seenToken = true
		if token.kind == tokenRef {
			hasRef = true
		}
		if last < index {
			parts = append(parts, templateRulePart{literal: raw[last:index]})
		}
		parts = append(parts, templateRulePart{hasToken: true, token: token})
		index = end
		last = end + 1
	}
	if len(parts) == 0 {
		if strict && strings.Contains(raw, "{") && strings.Contains(raw, "}") && !seenToken {
			return nil, fmt.Errorf("template contains tokens but none are supported")
		}
		return literalRule(raw), nil
	}
	if last < len(raw) {
		parts = append(parts, templateRulePart{literal: raw[last:]})
	}
	return templateRule{parts: parts, hasRef: hasRef}, nil
}

func parseTemplateRuleToken(value string) (templateRuleToken, bool) {
	switch value {
	case "uuid":
		return templateRuleToken{kind: tokenUUID}, true
	case "uuid_nodash":
		return templateRuleToken{kind: tokenUUIDNoDash}, true
	case "timestamp":
		return templateRuleToken{kind: tokenTimestamp}, true
	case "timestamp_ms":
		return templateRuleToken{kind: tokenTimestampMS}, true
	case "unix_s":
		return templateRuleToken{kind: tokenUnixS}, true
	case "unix_ms":
		return templateRuleToken{kind: tokenUnixMS}, true
	}
	if name, offset, ok := splitTimestampOffset(value); ok {
		switch name {
		case "timestamp":
			return templateRuleToken{kind: tokenTimestamp, offset: offset}, true
		case "timestamp_ms":
			return templateRuleToken{kind: tokenTimestampMS, offset: offset}, true
		case "unix_s":
			return templateRuleToken{kind: tokenUnixS, offset: offset}, true
		case "unix_ms":
			return templateRuleToken{kind: tokenUnixMS, offset: offset}, true
		}
	}
	if raw, ok := strings.CutPrefix(value, "rand.alnum:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandAlnum, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.hex:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandHex, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.num:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandNum, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.alpha:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandAlpha, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.upper_alnum:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandUpperAlnum, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.lower_alnum:"); ok {
		size, ok := parseRuleSize(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandLowerAlnum, size: size}, true
	}
	if raw, ok := strings.CutPrefix(value, "rand.int:"); ok {
		min, max, ok := parseRuleRange(raw)
		if !ok {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRandInt, min: min, max: max}, true
	}
	if raw, ok := strings.CutPrefix(value, "ref:"); ok {
		name := strings.TrimSpace(raw)
		if !isTemplateRuleRefName(name) {
			return templateRuleToken{}, false
		}
		return templateRuleToken{kind: tokenRef, ref: name}, true
	}
	return templateRuleToken{}, false
}

func parseRuleSize(raw string) (int, bool) {
	size, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || size <= 0 {
		return 0, false
	}
	if size > 1024 {
		size = 1024
	}
	return size, true
}

func parseRuleRange(raw string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	minValue, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, false
	}
	maxValue, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, false
	}
	if maxValue < minValue {
		minValue, maxValue = maxValue, minValue
	}
	return minValue, maxValue, true
}

func isTemplateRuleRefName(name string) bool {
	if name == "" {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		if char >= 'a' && char <= 'z' {
			continue
		}
		if char >= 'A' && char <= 'Z' {
			continue
		}
		if char >= '0' && char <= '9' {
			continue
		}
		if char == '_' || char == '.' || char == '-' || char == '+' {
			continue
		}
		return false
	}
	return true
}

func randomStringFromAlphabet(rng randSource, size int, alphabet string) string {
	if size <= 0 || len(alphabet) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(size)
	for i := 0; i < size; i++ {
		b.WriteByte(alphabet[rng.IntN(len(alphabet))])
	}
	return b.String()
}

type randSource interface {
	IntN(n int) int
}
