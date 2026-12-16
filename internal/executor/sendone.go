package executor

import (
	"context"
	"fmt"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/genapi"
	"epsgen/internal/protocol"
)

const (
	SendOneTimeout = 10 * time.Second
	MaxSendBatch   = 20
)

func SendOne(ctx context.Context, cfg Config, sourceIndex int) error {
	_, err := SendBatch(ctx, cfg, sourceIndex, 1)
	return err
}

func SendBatch(ctx context.Context, cfg Config, sourceIndex int, count int) (int, error) {
	if count <= 0 {
		count = 1
	}
	if count > MaxSendBatch {
		return 0, &genapi.ConfigError{Err: fmt.Errorf("count must be at most %d", MaxSendBatch)}
	}
	if sourceIndex < 0 || sourceIndex >= len(cfg.Sources) {
		return 0, genapi.ErrSourceNotFound
	}
	source := cfg.Sources[sourceIndex]
	if SourceEPS(source) <= 0 {
		source = SetSourceEPS(source, 1)
	}
	single := cfg
	single.Sources = []SourceConfig{source}

	target, _, _, err := TargetFromConfig(single)
	if err != nil {
		return 0, &genapi.ConfigError{Err: err}
	}
	input := sendEngineInput(single, target)
	if err := ValidateTemplateInput(input); err != nil {
		return 0, &genapi.ConfigError{Err: err}
	}
	effective, err := EffectiveTarget(target, source)
	if err != nil {
		return 0, &genapi.ConfigError{Err: err}
	}
	if effective.SendTimeout <= 0 {
		effective.SendTimeout = SendOneTimeout
	}

	sender, err := newProtocolSender(effective)
	if err != nil {
		return 0, &genapi.SendError{Stage: genapi.SendStageConnect, Err: err}
	}
	defer func() { _ = sender.Close() }()

	if windowSender, ok := sender.(protocol.WindowSender); ok {
		return sendWindow(ctx, windowSender, target, input, source, count)
	}

	sent := 0
	for index := 0; index < count; index++ {
		payload := RenderPayload(target, input, startEngineOptions, source, time.Now().UnixNano())
		if err := sendPayloadOnce(ctx, sender, []byte(payload), source, effective.SourcePort); err != nil {
			return sent, &genapi.SendError{Stage: genapi.SendStageDeliver, Err: batchError(err, sent, count)}
		}
		sent++
	}
	return sent, nil
}

func sendWindow(ctx context.Context, sender protocol.WindowSender, target config.TargetConfig, input EngineInput, source SourceConfig, count int) (int, error) {
	seed := time.Now().UnixNano()
	payloads := make([][]byte, count)
	for index := range payloads {
		payloads[index] = []byte(RenderPayload(target, input, startEngineOptions, source, seed+int64(index)))
	}
	sendCtx, cancel := context.WithTimeout(ctx, SendOneTimeout)
	defer cancel()
	sent, err := sender.SendWindow(sendCtx, payloads)
	if err != nil {
		return sent, &genapi.SendError{Stage: genapi.SendStageDeliver, Err: batchError(err, sent, count)}
	}
	return sent, nil
}

func sendPayloadOnce(ctx context.Context, sender protocol.Sender, payload []byte, source SourceConfig, sourcePort int) error {
	sendCtx, cancel := context.WithTimeout(ctx, SendOneTimeout)
	defer cancel()
	return SendPayloadWithTimeout(sendCtx, SendOneTimeout, sender, payload, &source, sourcePort)
}

func batchError(err error, sent int, count int) error {
	if count <= 1 {
		return err
	}
	return fmt.Errorf("sent %d of %d: %w", sent, count, err)
}

func sendEngineInput(cfg Config, target config.TargetConfig) EngineInput {
	return EngineInput{
		TargetProtocol:  target.Protocol,
		TemplateBody:    cfg.TemplateBody,
		SourceTemplates: cfg.SourceTemplates,
		Sources:         cfg.Sources,
	}
}
