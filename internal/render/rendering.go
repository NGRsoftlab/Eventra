package render

import "strings"

func (g *Generator) renderLocked(template string, escapeJSON bool) string {
	var builder strings.Builder
	var cache [16]cachedValue
	var overflow map[string]string
	cacheLen := 0
	last := 0
	for index := 0; index < len(template); index++ {
		if template[index] != '{' {
			continue
		}
		end, ok := placeholderEnd(template, index+1)
		if !ok {
			continue
		}
		if builder.Cap() == 0 {
			builder.Grow(len(template) + 32)
		}
		builder.WriteString(template[last:index])
		name := template[index+1 : end]
		value, ok := lookupCachedValue(cache[:cacheLen], overflow, name)
		if !ok {
			value = g.valueLocked(name)
			if cacheLen < len(cache) {
				cache[cacheLen] = cachedValue{name: name, value: value}
				cacheLen++
			} else {
				if overflow == nil {
					overflow = make(map[string]string, 8)
				}
				overflow[name] = value
			}
		}
		if escapeJSON {
			writeEscapedJSONString(&builder, value)
		} else {
			builder.WriteString(value)
		}
		index = end
		last = end + 1
	}
	if builder.Cap() == 0 {
		return template
	}
	builder.WriteString(template[last:])
	return builder.String()
}

func (g *Generator) renderCompiledLocked(template Template, escapeJSON bool) string {
	if len(template.parts) == 0 {
		return template.raw
	}
	dst := g.appendCompiledLocked(g.renderBuf[:0], template, escapeJSON)
	g.renderBuf = dst
	return string(dst)
}

func (g *Generator) appendCompiledLocked(dst []byte, template Template, escapeJSON bool) []byte {
	if len(template.parts) == 0 {
		return append(dst, template.raw...)
	}
	slots := g.ensureSlots(template.slotCount)
	for _, part := range template.parts {
		if !part.placeholder {
			dst = append(dst, part.value...)
			continue
		}
		slot := &slots[part.slot]
		if !slot.set {
			slot.buf = g.appendValueLocked(slot.buf[:0], part.value)
			slot.set = true
		}
		if escapeJSON {
			dst = appendEscapedJSON(dst, slot.buf)
		} else {
			dst = append(dst, slot.buf...)
		}
	}
	return dst
}

func lookupCachedValue(cache []cachedValue, overflow map[string]string, name string) (string, bool) {
	for _, item := range cache {
		if item.name == name {
			return item.value, true
		}
	}
	if overflow != nil {
		value, ok := overflow[name]
		return value, ok
	}
	return "", false
}

func appendEscapedJSON(dst, value []byte) []byte {
	start := 0
	const hex = "0123456789abcdef"
	for index := 0; index < len(value); index++ {
		char := value[index]
		if char >= 0x20 && char != '"' && char != '\\' {
			continue
		}
		if start < index {
			dst = append(dst, value[start:index]...)
		}
		switch char {
		case '\\', '"':
			dst = append(dst, '\\', char)
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', hex[char>>4], hex[char&0x0f])
		}
		start = index + 1
	}
	if start < len(value) {
		dst = append(dst, value[start:]...)
	}
	return dst
}

func writeEscapedJSONString(builder *strings.Builder, value string) {
	start := 0
	const hex = "0123456789abcdef"
	for index := 0; index < len(value); index++ {
		char := value[index]
		if char >= 0x20 && char != '"' && char != '\\' {
			continue
		}
		if start < index {
			builder.WriteString(value[start:index])
		}
		switch char {
		case '\\', '"':
			builder.WriteByte('\\')
			builder.WriteByte(char)
		case '\b':
			builder.WriteString(`\b`)
		case '\f':
			builder.WriteString(`\f`)
		case '\n':
			builder.WriteString(`\n`)
		case '\r':
			builder.WriteString(`\r`)
		case '\t':
			builder.WriteString(`\t`)
		default:
			builder.WriteString(`\u00`)
			builder.WriteByte(hex[char>>4])
			builder.WriteByte(hex[char&0x0f])
		}
		start = index + 1
	}
	if start < len(value) {
		builder.WriteString(value[start:])
	}
}
