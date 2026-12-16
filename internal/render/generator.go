package render

import (
	randv2 "math/rand/v2"
	"sync"

	"github.com/brianvoe/gofakeit/v7"
)

type Placeholder struct {
	Name        string `json:"name"`
	Token       string `json:"token"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Example     string `json:"example"`
	Local       bool   `json:"local"`
}

type Generator struct {
	mu        sync.Mutex
	rand      *randv2.Rand
	fake      *gofakeit.Faker
	overrides CompiledOverrides

	overrideEvalDepth int
	overrideEvalStack []string
	overrideEvalCache []cachedValue

	renderBuf []byte
	slots     []slotValue
}

type slotValue struct {
	buf []byte
	set bool
}

func (g *Generator) ensureSlots(n int) []slotValue {
	if cap(g.slots) < n {
		g.slots = make([]slotValue, n)
	}
	slots := g.slots[:n]
	for i := range slots {
		slots[i].set = false
	}
	g.slots = slots
	return slots
}

type cachedValue struct {
	name  string
	value string
}

type Template struct {
	raw       string
	parts     []templatePart
	slotCount int
}

type templatePart struct {
	value       string
	placeholder bool
	slot        int
}

func New(seed int64, overrides map[string]any) *Generator {
	return NewWithOverrides(seed, CompileOverrides(overrides))
}

func NewWithOverrides(seed int64, overrides CompiledOverrides) *Generator {
	pcgSeed := uint64(seed)
	return &Generator{
		rand:      randv2.New(randv2.NewPCG(pcgSeed, pcgSeed^0x9e3779b97f4a7c15)),
		fake:      gofakeit.New(uint64(seed)),
		overrides: overrides,
	}
}

func (g *Generator) SetOverrides(overrides CompiledOverrides) {
	g.overrides = overrides
}

func (g *Generator) Render(template string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.renderLocked(template, false)
}

func (g *Generator) RenderJSON(template string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.renderLocked(template, true)
}

func (g *Generator) Value(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.beginOverrideEvalSession()
	defer g.endOverrideEvalSession()
	return g.valueLocked(name)
}

func (g *Generator) beginOverrideEvalSession() {
	g.overrideEvalDepth++
	if g.overrideEvalDepth == 1 {
		g.overrideEvalStack = g.overrideEvalStack[:0]
		g.overrideEvalCache = g.overrideEvalCache[:0]
	}
}

func (g *Generator) endOverrideEvalSession() {
	if g.overrideEvalDepth <= 0 {
		return
	}
	g.overrideEvalDepth--
	if g.overrideEvalDepth == 0 {
		g.overrideEvalStack = g.overrideEvalStack[:0]
		g.overrideEvalCache = g.overrideEvalCache[:0]
	}
}

func placeholderEnd(template string, start int) (int, bool) {
	if start >= len(template) {
		return 0, false
	}
	for index := start; index < len(template); index++ {
		char := template[index]
		if char == '}' {
			return index, index > start
		}
		if !isPlaceholderChar(char) {
			return 0, false
		}
	}
	return 0, false
}

func isPlaceholderChar(char byte) bool {
	return char >= 'a' && char <= 'z' ||
		char >= 'A' && char <= 'Z' ||
		char >= '0' && char <= '9' ||
		char == '_' || char == '.' || char == '-' || char == '+' || char == ':'
}
