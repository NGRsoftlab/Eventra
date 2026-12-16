package executor

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/render"
)

type EngineInput struct {
	TargetProtocol  string
	TemplateBody    string
	SourceTemplates map[string][]string
	Sources         []SourceConfig
}

type EngineOptions struct {
	UseTargetProtocolFallback bool
	IncludeWinHostOverride    bool
}

type CompiledTemplates struct {
	templateBody    render.Template
	hasTemplateBody bool
	sourceBodies    map[string]render.Template
	sourceTemplates map[string][]render.Template
	sourceOverrides map[string]render.CompiledOverrides
}

func normalizeEngineOptions(opts EngineOptions) EngineOptions {
	return opts
}

func CompileTemplates(input EngineInput, opts EngineOptions) CompiledTemplates {
	opts = normalizeEngineOptions(opts)
	compiled := CompiledTemplates{
		sourceBodies:    map[string]render.Template{},
		sourceTemplates: map[string][]render.Template{},
		sourceOverrides: map[string]render.CompiledOverrides{},
	}
	if strings.TrimSpace(input.TemplateBody) != "" {
		compiled.templateBody = render.CompileTemplate(input.TemplateBody)
		compiled.hasTemplateBody = true
	}
	for _, source := range input.Sources {
		sourceKey := sourceOverrideKey(input, opts, source)
		compiled.sourceOverrides[sourceKey] = render.CompileOverrides(mergeOverrides(source, opts.IncludeWinHostOverride))
		if body := strings.TrimSpace(SourceTemplateBody(source)); body != "" {
			compiled.sourceBodies[sourceBodyKey(input, opts, source)] = render.CompileTemplate(body)
		}
	}
	for group, bodies := range input.SourceTemplates {
		if len(bodies) == 0 {
			continue
		}
		items := make([]render.Template, 0, len(bodies))
		for _, body := range bodies {
			items = append(items, render.CompileTemplate(body))
		}
		compiled.sourceTemplates[group] = items
	}
	return compiled
}

func RenderPayload(target config.TargetConfig, input EngineInput, opts EngineOptions, source SourceConfig, seed int64) string {
	opts = normalizeEngineOptions(opts)
	if effective, err := EffectiveTarget(target, source); err == nil {
		target = effective
	}
	gen := render.New(seed, mergeOverrides(source, opts.IncludeWinHostOverride))
	body := templateBody(input, opts, source, seed)
	if isJSONProtocol(target.Protocol, body) {
		return gen.RenderJSON(body)
	}
	return gen.Render(body)
}

func RenderCompiledPayload(target config.TargetConfig, input EngineInput, templates CompiledTemplates, opts EngineOptions, source SourceConfig, seed int64) string {
	opts = normalizeEngineOptions(opts)
	if effective, err := EffectiveTarget(target, source); err == nil {
		target = effective
	}
	gen := acquireGenerator()
	defer releaseGenerator(gen)
	gen.SetOverrides(compiledSourceOverrides(input, templates, opts, source))
	body := compiledTemplateBody(input, templates, opts, source, seed)
	if isJSONProtocol(target.Protocol, body.Raw()) {
		return body.RenderJSON(gen)
	}
	return body.Render(gen)
}

var generatorPool = sync.Pool{
	New: func() any {
		return render.NewWithOverrides(newGeneratorSeed(), render.CompiledOverrides{})
	},
}

func acquireGenerator() *render.Generator {
	return generatorPool.Get().(*render.Generator)
}

func releaseGenerator(gen *render.Generator) {
	generatorPool.Put(gen)
}

var generatorSeedCounter atomic.Int64

func newGeneratorSeed() int64 {
	mixed := uint64(generatorSeedCounter.Add(1)) * 0x9e3779b97f4a7c15
	return time.Now().UnixNano() ^ int64(mixed)
}

type RenderPlan struct {
	overrides render.CompiledOverrides
	bodies    []render.Template
	isJSON    []bool
}

func BuildRenderPlan(target config.TargetConfig, input EngineInput, templates CompiledTemplates, opts EngineOptions, source SourceConfig) RenderPlan {
	opts = normalizeEngineOptions(opts)
	effective := target
	if eff, err := EffectiveTarget(target, source); err == nil {
		effective = eff
	}

	var bodies []render.Template
	if bodyText := strings.TrimSpace(SourceTemplateBody(source)); bodyText != "" {
		if body, ok := templates.sourceBodies[sourceBodyKey(input, opts, source)]; ok {
			bodies = []render.Template{body}
		} else {
			bodies = []render.Template{render.CompileTemplate(bodyText)}
		}
	} else if templates.hasTemplateBody {
		bodies = []render.Template{templates.templateBody}
	} else if group := templates.sourceTemplates[SourceTemplateGroup(source)]; len(group) > 0 {
		bodies = group
	} else {
		bodies = []render.Template{render.CompileTemplate("")}
	}

	isJSON := make([]bool, len(bodies))
	for i := range bodies {
		isJSON[i] = isJSONProtocol(effective.Protocol, bodies[i].Raw())
	}

	return RenderPlan{
		overrides: compiledSourceOverrides(input, templates, opts, source),
		bodies:    bodies,
		isJSON:    isJSON,
	}
}

func (p RenderPlan) Render(seed int64) string {
	index := 0
	if len(p.bodies) > 1 {
		index = seedIndex(seed, len(p.bodies))
	}
	gen := acquireGenerator()
	defer releaseGenerator(gen)
	gen.SetOverrides(p.overrides)
	if p.isJSON[index] {
		return p.bodies[index].RenderJSON(gen)
	}
	return p.bodies[index].Render(gen)
}

func (p RenderPlan) Append(dst []byte, gen *render.Generator, seed int64) []byte {
	index := 0
	if len(p.bodies) > 1 {
		index = seedIndex(seed, len(p.bodies))
	}
	if gen == nil {
		return append(dst, p.bodies[index].Raw()...)
	}
	gen.SetOverrides(p.overrides)
	if p.isJSON[index] {
		return p.bodies[index].AppendJSONOwned(dst, gen)
	}
	return p.bodies[index].AppendOwned(dst, gen)
}

func NewRenderGenerator() *render.Generator {
	return render.NewWithOverrides(newGeneratorSeed(), render.CompiledOverrides{})
}

func RenderCacheKey(input EngineInput, opts EngineOptions, source SourceConfig) string {
	opts = normalizeEngineOptions(opts)
	return strings.Join([]string{
		sourceProtocol(input, opts, source),
		source.Receiver.Host,
		strconv.Itoa(source.Receiver.Port),
		source.Name,
		source.Sender.SourceIP,
		SourceKind(source),
		SourceTemplateGroup(source),
		source.SourceGroup,
		source.Sender.Hostname,
		SourceTemplateName(source),
		mapIdentityKeyAny(source.Generation.FieldOverrides),
		source.Receiver.Transport,
		strconv.Itoa(source.Sender.SourcePort),
		source.JDBC.Driver,
		source.JDBC.Host,
		strconv.Itoa(source.JDBC.Port),
		source.JDBC.Database,
		source.JDBC.Table,
		source.JDBC.Username,
		source.JDBC.SSLMode,
		source.HTTP.Scheme,
		source.HTTP.Method,
		source.HTTP.Path,
		strconv.FormatBool(source.HTTP.FollowRedirects),
		strconv.FormatBool(source.HTTP.InsecureSkipVerify),
		strconv.Itoa(source.HTTP.TimeoutMS),
		mapIdentityKeyString(source.HTTP.Headers),
		mapIdentityKeyString(source.HTTP.Query),
	}, "|")
}

func sourceProtocol(input EngineInput, opts EngineOptions, source SourceConfig) string {
	if protocolName := strings.TrimSpace(source.Type); protocolName != "" {
		return protocolName
	}
	if opts.UseTargetProtocolFallback {
		if protocolName := strings.TrimSpace(input.TargetProtocol); protocolName != "" {
			return protocolName
		}
	}
	return "syslog"
}

func sourceBodyKey(input EngineInput, opts EngineOptions, source SourceConfig) string {
	return RenderCacheKey(input, opts, source) + "|" + SourceTemplateBody(source)
}

func sourceOverrideKey(input EngineInput, opts EngineOptions, source SourceConfig) string {
	return RenderCacheKey(input, opts, source)
}

func templateBody(input EngineInput, opts EngineOptions, source SourceConfig, seed int64) string {
	if body := strings.TrimSpace(SourceTemplateBody(source)); body != "" {
		return body
	}
	if strings.TrimSpace(input.TemplateBody) != "" {
		return input.TemplateBody
	}
	if bodies := input.SourceTemplates[SourceTemplateGroup(source)]; len(bodies) > 0 {
		index := 0
		if len(bodies) > 1 {
			index = seedIndex(seed, len(bodies))
		}
		return bodies[index]
	}
	return ""
}

func compiledTemplateBody(input EngineInput, templates CompiledTemplates, opts EngineOptions, source SourceConfig, seed int64) render.Template {
	if bodyText := strings.TrimSpace(SourceTemplateBody(source)); bodyText != "" {
		if body, ok := templates.sourceBodies[sourceBodyKey(input, opts, source)]; ok {
			return body
		}
		return render.CompileTemplate(bodyText)
	}
	if templates.hasTemplateBody {
		return templates.templateBody
	}
	if bodies := templates.sourceTemplates[SourceTemplateGroup(source)]; len(bodies) > 0 {
		index := 0
		if len(bodies) > 1 {
			index = seedIndex(seed, len(bodies))
		}
		return bodies[index]
	}
	return render.CompileTemplate("")
}

func compiledSourceOverrides(input EngineInput, templates CompiledTemplates, opts EngineOptions, source SourceConfig) render.CompiledOverrides {
	if overrides, ok := templates.sourceOverrides[sourceOverrideKey(input, opts, source)]; ok {
		return overrides
	}
	return render.CompileOverrides(mergeOverrides(source, opts.IncludeWinHostOverride))
}

func mergeOverrides(source SourceConfig, includeWinHost bool) map[string]any {
	result := map[string]any{}
	for key, value := range source.Generation.FieldOverrides {
		result[key] = value
	}
	if source.Sender.SourceIP != "" {
		result["source_ip"] = source.Sender.SourceIP
		result["src_ip"] = source.Sender.SourceIP
		result["host_ip"] = source.Sender.SourceIP
	}
	if kind := SourceKind(source); kind != "" {
		result["src_type"] = kind
		result["source_type"] = kind
	}
	if group := SourceTemplateGroup(source); group != "" {
		result["template_group"] = group
	}
	if source.SourceGroup != "" {
		result["source_group"] = source.SourceGroup
	}
	if source.Sender.Hostname != "" {
		result["hostname"] = source.Sender.Hostname
		if includeWinHost {
			result["win_host"] = source.Sender.Hostname
		}
		parts := strings.Split(source.Sender.Hostname, ".")
		result["agent_name"] = parts[0]
	}
	return result
}

func mapIdentityKeyAny(value map[string]any) string {
	if value == nil {
		return ""
	}
	return strconv.FormatUint(uint64(reflect.ValueOf(value).Pointer()), 16) + ":" + strconv.Itoa(len(value))
}

func seedIndex(seed int64, size int) int {
	if size <= 1 {
		return 0
	}
	if seed < 0 {
		seed = -seed
	}
	return int(seed % int64(size))
}

func ValidateTemplateInput(input EngineInput) error {
	if strings.TrimSpace(input.TemplateBody) != "" {
		return nil
	}
	requiresTemplate := false
	for _, source := range input.Sources {
		if strings.EqualFold(SourceProtocol(source), "netflow") || isWireLoadProtocol(source.Type) {
			continue
		}
		requiresTemplate = true
		if strings.TrimSpace(SourceTemplateBody(source)) != "" {
			return nil
		}
		group := SourceTemplateGroup(source)
		if len(input.SourceTemplates[group]) > 0 {
			return nil
		}
	}
	if !requiresTemplate {
		return nil
	}
	return fmt.Errorf("template is required: set source template body, config template body, or source template group templates")
}

func isJSONProtocol(protocolName string, body string) bool {
	switch strings.ToLower(protocolName) {
	case "beats", "kafka":
		return true
	default:
		body = strings.TrimSpace(body)
		return strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[")
	}
}

func mapIdentityKeyString(value map[string]string) string {
	if value == nil {
		return ""
	}
	return strconv.FormatUint(uint64(reflect.ValueOf(value).Pointer()), 16) + ":" + strconv.Itoa(len(value))
}
