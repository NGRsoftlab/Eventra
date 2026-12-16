package render

func CompileTemplate(template string) Template {
	compiled := Template{raw: template}
	slotByName := map[string]int{}
	last := 0
	for index := 0; index < len(template); index++ {
		if template[index] != '{' {
			continue
		}
		end, ok := placeholderEnd(template, index+1)
		if !ok {
			continue
		}
		if last < index {
			compiled.parts = append(compiled.parts, templatePart{value: template[last:index]})
		}
		name := template[index+1 : end]
		slot, ok := slotByName[name]
		if !ok {
			slot = len(slotByName)
			slotByName[name] = slot
		}
		compiled.parts = append(compiled.parts, templatePart{value: name, placeholder: true, slot: slot})
		index = end
		last = end + 1
	}
	if len(compiled.parts) == 0 {
		return compiled
	}
	if last < len(template) {
		compiled.parts = append(compiled.parts, templatePart{value: template[last:]})
	}
	compiled.slotCount = len(slotByName)
	return compiled
}

func (t Template) Render(g *Generator) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.renderCompiledLocked(t, false)
}

func (t Template) RenderJSON(g *Generator) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.renderCompiledLocked(t, true)
}

func (t Template) Append(dst []byte, g *Generator) []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.appendCompiledLocked(dst, t, false)
}

func (t Template) AppendJSON(dst []byte, g *Generator) []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.appendCompiledLocked(dst, t, true)
}

func (t Template) AppendOwned(dst []byte, g *Generator) []byte {
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.appendCompiledLocked(dst, t, false)
}

func (t Template) AppendJSONOwned(dst []byte, g *Generator) []byte {
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.appendCompiledLocked(dst, t, true)
}

func (t Template) Raw() string {
	return t.raw
}

func (t Template) Names() []string {
	names := make([]string, 0, t.slotCount)
	seen := make(map[string]struct{}, t.slotCount)
	for _, part := range t.parts {
		if !part.placeholder {
			continue
		}
		if _, ok := seen[part.value]; ok {
			continue
		}
		seen[part.value] = struct{}{}
		names = append(names, part.value)
	}
	return names
}
