package executor

import (
	"context"
	"fmt"

	"epsgen/internal/protocol"
)

func (a *Assignment) runWireLoad(ctx context.Context) error {
	plan, err := protocol.BuildWireLoadPlan(a.request.Target.WireLoad)
	if err != nil {
		return err
	}
	base := plannedRate(a.request)
	var last uint64
	_, err = protocol.RunWireLoad(ctx, plan, protocol.WireLoadOptions{
		PPS:       func() float64 { return base * a.scale() },
		MaxFrames: a.request.MaxEvents,
		OnProgress: func(frames, bytes uint64) {
			if frames <= last {
				return
			}
			delta := frames - last
			last = frames
			a.generated.Add(delta)
			a.sent.Add(delta)
		},
	})
	if err != nil {
		return fmt.Errorf("wire_load: %w", err)
	}
	return nil
}

func wireLoadSource(sources []SourceConfig) SourceConfig {
	for _, source := range sources {
		if isWireLoadProtocol(source.Type) {
			return source
		}
	}
	if len(sources) > 0 {
		return sources[0]
	}
	return SourceConfig{}
}
