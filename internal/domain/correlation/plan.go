package correlation

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/executor"
	"epsgen/internal/render"
)

type Slot struct {
	Iteration int
	Step      int
	Index     int
	Wait      time.Duration
}

type TemplateRef struct {
	Name  string
	Group string
	Body  string
}

type Plan struct {
	scenario Scenario
	target   config.TargetConfig
	base     map[string]any
	pools    [][]TemplateRef
}

type PlannedEvent struct {
	Slot
	StepName string
	Template string
	Body     string
	Offset   time.Duration
}

var renderOptions = executor.EngineOptions{UseTargetProtocolFallback: true}

func (s Scenario) Schedule() []Slot {
	slots := make([]Slot, 0, s.TotalEvents())
	var wait time.Duration
	for iteration := 1; iteration <= max(s.Iterations, 1); iteration++ {
		if iteration > 1 {
			wait += s.IterationPause
		}
		for stepIndex, step := range s.Steps {
			for index := 0; index < step.Count; index++ {
				if index > 0 {
					wait = step.Interval
				}
				slots = append(slots, Slot{Iteration: iteration, Step: stepIndex, Index: index, Wait: wait})
				wait = 0
			}
			wait = step.DelayAfter
		}
	}
	return slots
}

func NewPlan(scenario Scenario, base map[string]any, pools [][]TemplateRef) (Plan, error) {
	if len(pools) != len(scenario.Steps) {
		return Plan{}, domain.Internal(fmt.Errorf("plan has %d template pools for %d steps", len(pools), len(scenario.Steps)))
	}
	target, _, _, err := executor.TargetFromConfig(scenario.Config())
	if err != nil {
		return Plan{}, domain.Invalid("target: %s", err.Error())
	}
	for index, step := range scenario.Steps {
		if step.Event.Kind() == EventBody {
			pools[index] = []TemplateRef{{Body: step.Event.Body}}
		}
		if len(pools[index]) == 0 {
			return Plan{}, domain.Invalid("steps[%d]: no templates to send", index)
		}
	}
	return Plan{scenario: scenario, target: target, base: base, pools: pools}, nil
}

func (p Plan) Scenario() Scenario {
	return p.scenario
}

func (p Plan) Variables(runID string, iteration int, rng *rand.Rand) IterationValues {
	overrides := p.systemOverrides(runID, iteration)
	values := make([]VariableValue, 0, len(p.scenario.Variables))
	for _, variable := range p.scenario.Variables {
		raw := variable.Values[rng.IntN(len(variable.Values))]
		value := render.New(rng.Int64(), overrides).Render(raw)
		overrides[variable.Name] = value
		values = append(values, VariableValue{Name: variable.Name, Value: value})
	}
	return IterationValues{Iteration: iteration, Values: values}
}

func (p Plan) StepOverrides(runID string, values IterationValues, stepIndex int) map[string]any {
	overrides := p.systemOverrides(runID, values.Iteration)
	for _, item := range values.Values {
		overrides[item.Name] = item.Value
	}
	for name, rule := range p.scenario.Steps[stepIndex].Overrides {
		overrides[name] = rule
	}
	return overrides
}

func (p Plan) Render(stepIndex int, overrides map[string]any, rng *rand.Rand) (TemplateRef, string, error) {
	pool := p.pools[stepIndex]
	ref := pool[rng.IntN(len(pool))]
	source := p.scenario.Target
	source.Generation = executor.GenerationConfig{
		EPS:            1,
		Template:       executor.TemplateConfig{Name: ref.Name, Group: ref.Group, Body: ref.Body},
		FieldOverrides: overrides,
	}
	input := executor.EngineInput{TargetProtocol: p.target.Protocol, Sources: []executor.SourceConfig{source}}
	payload := executor.RenderPayload(p.target, input, renderOptions, source, rng.Int64())
	if strings.TrimSpace(payload) == "" {
		return ref, "", domain.Invalid("steps[%d]: event renders to an empty body", stepIndex)
	}
	if p.scenario.Kind == KindTraffic {
		payload = p.scenario.Steps[stepIndex].Session.envelope(overrides, rng) + payload
	}
	return ref, payload, nil
}

func (p Plan) Preview(runID string, rng *rand.Rand) (IterationValues, []PlannedEvent, error) {
	slots := p.scenario.Schedule()
	values := p.Variables(runID, 1, rng)
	events := make([]PlannedEvent, 0, len(slots))
	var offset time.Duration
	stepOverrides := map[int]map[string]any{}
	for _, slot := range slots {
		if slot.Iteration > 1 {
			break
		}
		offset += slot.Wait
		overrides, ok := stepOverrides[slot.Step]
		if !ok {
			overrides = p.StepOverrides(runID, values, slot.Step)
			stepOverrides[slot.Step] = overrides
		}
		ref, payload, err := p.Render(slot.Step, overrides, rng)
		if err != nil {
			return IterationValues{}, nil, err
		}
		events = append(events, PlannedEvent{
			Slot:     slot,
			StepName: p.scenario.Steps[slot.Step].Name,
			Template: ref.Name,
			Body:     payload,
			Offset:   offset,
		})
	}
	return values, events, nil
}

func (p Plan) SendConfig(stepIndex int, payload string) executor.Config {
	cfg := p.scenario.Config()
	source := cfg.Sources[0]
	source.Generation.Template = executor.TemplateConfig{Body: payload}
	if names := render.CompileTemplate(payload).Names(); len(names) > 0 {
		literal := make(map[string]any, len(names))
		for _, name := range names {
			literal[name] = "{" + name + "}"
		}
		source.Generation.FieldOverrides = literal
	}
	cfg.Sources[0] = source
	return cfg
}

func (p Plan) WireTarget(stepIndex int) (config.TargetConfig, error) {
	cfg := p.SendConfig(stepIndex, "")
	base, _, _, err := executor.TargetFromConfig(cfg)
	if err != nil {
		return config.TargetConfig{}, domain.Invalid("target: %s", err.Error())
	}
	target, err := executor.EffectiveTarget(base, cfg.Sources[0])
	if err != nil {
		return config.TargetConfig{}, domain.Invalid("steps[%d]: %s", stepIndex, err.Error())
	}
	return target, nil
}

func (p Plan) systemOverrides(runID string, iteration int) map[string]any {
	overrides := make(map[string]any, len(p.base)+len(p.scenario.Variables)+2)
	for name, rule := range p.base {
		overrides[name] = rule
	}
	overrides[VariableRunID] = runID
	overrides[VariableIteration] = strconv.Itoa(iteration)
	return overrides
}
