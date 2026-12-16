package protocol

import (
	"context"
	"fmt"
	"time"
)

const (
	wireLoadProgressInterval = 500 * time.Millisecond
	wireLoadMaxBurst         = 8192
	wireLoadIdleSleep        = 10 * time.Millisecond
)

type WireLoadSink interface {
	Name() string
	Send(frame []byte) error
	Flush() error
	Close() error
}

type WireLoadOptions struct {
	PPS        func() float64
	MaxFrames  uint64
	OnProgress func(frames, bytes uint64)
	OpenSink   func(plan *WireLoadPlan) (WireLoadSink, error)
}

type WireLoadResult struct {
	Engine   string
	Frames   uint64
	Bytes    uint64
	Duration time.Duration
}

func RunWireLoad(ctx context.Context, plan *WireLoadPlan, opts WireLoadOptions) (WireLoadResult, error) {
	if plan == nil || len(plan.Frames) == 0 {
		return WireLoadResult{}, fmt.Errorf("wire_load: plan has no frames")
	}
	open := opts.OpenSink
	if open == nil {
		open = func(plan *WireLoadPlan) (WireLoadSink, error) {
			return openWireLoadSink(plan.Interface, len(plan.Frames[0]))
		}
	}
	sink, err := open(plan)
	if err != nil {
		return WireLoadResult{}, err
	}
	defer func() {
		_ = sink.Flush()
		_ = sink.Close()
	}()

	started := time.Now()
	result := WireLoadResult{Engine: sink.Name()}
	last := started
	lastProgress := started
	tokens := 0.0
	index := 0
	report := func(force bool) {
		if opts.OnProgress == nil {
			return
		}
		if !force && time.Since(lastProgress) < wireLoadProgressInterval {
			return
		}
		lastProgress = time.Now()
		opts.OnProgress(result.Frames, result.Bytes)
	}
	for {
		if err := ctx.Err(); err != nil {
			result.Duration = time.Since(started)
			report(true)
			return result, nil
		}
		now := time.Now()
		rate := 0.0
		if opts.PPS != nil {
			rate = opts.PPS()
		}
		if rate < 0 {
			rate = 0
		}
		tokens += now.Sub(last).Seconds() * rate
		last = now
		if tokens > wireLoadMaxBurst {
			tokens = wireLoadMaxBurst
		}
		batch := int(tokens)
		if batch < 1 {
			report(false)
			sleep := wireLoadIdleSleep
			if rate > 0 {
				wait := time.Duration((1 - tokens) / rate * float64(time.Second))
				if wait < sleep {
					sleep = wait
				}
			}
			if sleep < 50*time.Microsecond {
				sleep = 50 * time.Microsecond
			}
			timer := time.NewTimer(sleep)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
			continue
		}
		for sent := 0; sent < batch; sent++ {
			if opts.MaxFrames > 0 && result.Frames >= opts.MaxFrames {
				break
			}
			frame := plan.Frames[index]
			index++
			if index >= len(plan.Frames) {
				index = 0
			}
			if err := sink.Send(frame); err != nil {
				result.Duration = time.Since(started)
				report(true)
				return result, err
			}
			result.Frames++
			result.Bytes += uint64(len(frame))
		}
		tokens -= float64(batch)
		if tokens < 0 {
			tokens = 0
		}
		report(false)
		if opts.MaxFrames > 0 && result.Frames >= opts.MaxFrames {
			result.Duration = time.Since(started)
			report(true)
			return result, nil
		}
	}
}
