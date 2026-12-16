package loadjob

import (
	"math/rand"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/executor"
	"epsgen/internal/protocol"
)

var previewEngineOptions = executor.EngineOptions{IncludeWinHostOverride: true}

type PreviewPayload struct {
	Payload   string
	WireBytes int
}

func Preview(cfg executor.Config, count int) ([]PreviewPayload, error) {
	target, _, _, err := executor.TargetFromConfig(cfg)
	if err != nil {
		return nil, domain.Invalid("%s", err.Error())
	}
	if err := executor.ValidateSources(target, cfg.Sources); err != nil {
		return nil, domain.Invalid("%s", err.Error())
	}
	if count <= 0 {
		count = PreviewDefault
	}
	if count > PreviewMax {
		count = PreviewMax
	}
	seedOffset := time.Now().UnixNano()
	items, err := previewTemplateVariants(cfg, target, seedOffset)
	if err != nil || len(items) > 0 {
		return items, err
	}
	items = make([]PreviewPayload, 0, count)
	picker := newSourcePicker(executor.PreviewSources(cfg.Sources))
	for index := 0; index < count; index++ {
		source := picker.pick()
		item, err := buildPreviewPayload(cfg, target, source, seedOffset+int64(index))
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func previewTemplateVariants(cfg executor.Config, target config.TargetConfig, seedOffset int64) ([]PreviewPayload, error) {
	sources := executor.PreviewSources(cfg.Sources)
	items := []PreviewPayload{}
	if strings.TrimSpace(cfg.TemplateBody) != "" {
		for index, source := range sources {
			item, err := buildPreviewPayload(cfg, target, source, seedOffset+int64(index))
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return items, nil
	}
	for _, source := range sources {
		if strings.TrimSpace(executor.SourceTemplateBody(source)) != "" {
			item, err := buildPreviewPayload(cfg, target, source, seedOffset)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			continue
		}
		group := executor.SourceTemplateGroup(source)
		bodies := cfg.SourceTemplates[group]
		if group == "" || len(bodies) == 0 {
			continue
		}
		for index := range bodies {
			item, err := buildPreviewPayload(cfg, target, source, seedOffset+int64(index))
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
	}
	return items, nil
}

func buildPreviewPayload(cfg executor.Config, target config.TargetConfig, source executor.SourceConfig, seed int64) (PreviewPayload, error) {
	rendered := executor.RenderPayload(target, engineInput(cfg, target), previewEngineOptions, source, seed)
	effective, err := executor.EffectiveTarget(target, source)
	if err != nil {
		return PreviewPayload{}, domain.Invalid("%s", err.Error())
	}
	if effective.Protocol != "netflow" {
		return PreviewPayload{Payload: rendered}, nil
	}
	payload, wireBytes, err := protocol.PreviewNetFlow(effective, []byte(rendered))
	if err != nil {
		return PreviewPayload{}, domain.Invalid("%s", err.Error())
	}
	return PreviewPayload{Payload: payload, WireBytes: wireBytes}, nil
}

func engineInput(cfg executor.Config, target config.TargetConfig) executor.EngineInput {
	return executor.EngineInput{
		TargetProtocol:  target.Protocol,
		TemplateBody:    cfg.TemplateBody,
		SourceTemplates: cfg.SourceTemplates,
		Sources:         cfg.Sources,
	}
}

type sourcePicker struct {
	sources []executor.SourceConfig
	total   int
	rand    *rand.Rand
}

func newSourcePicker(sources []executor.SourceConfig) *sourcePicker {
	return &sourcePicker{sources: sources, total: len(sources), rand: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

func (p *sourcePicker) pick() executor.SourceConfig {
	if len(p.sources) == 0 || p.total <= 0 {
		return executor.SourceConfig{}
	}
	return p.sources[p.rand.Intn(p.total)]
}

func AdmissionRequest(cfg executor.Config) (kind string, id string, name string, rate float64, sources int) {
	return "generator", cfg.Name, cfg.Name, executor.PlannedRate(cfg), len(cfg.Sources)
}
