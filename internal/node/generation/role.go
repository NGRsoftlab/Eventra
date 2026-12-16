package generation

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/genapi"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/uplink"
)

const (
	DefaultTelemetryInterval = time.Second
	Version                  = uplink.ProtocolVersion
)

type ResizeRequest struct {
	ID string `json:"id"`
	genapi.ResizeRequest
}

type Role struct {
	service  *executor.Service
	host     *hostmetrics.Collector
	interval time.Duration
}

func NewRole(service *executor.Service) *Role {
	return &Role{service: service, host: hostmetrics.NewCollector(), interval: DefaultTelemetryInterval}
}

func (r *Role) Hello() (uplink.Hello, error) {
	state, err := json.Marshal(r.service.Status())
	if err != nil {
		return uplink.Hello{}, err
	}
	return uplink.Hello{
		Role:       uplink.RoleGenerator,
		Version:    Version,
		InstanceID: r.service.InstanceID(),
		State:      state,
	}, nil
}

func (r *Role) Attach(peer *uplink.Peer, _ uplink.Welcome) {
	peer.Handle(uplink.TypeStart, r.start)
	peer.Handle(uplink.TypeLease, r.lease)
	peer.Handle(uplink.TypeResize, r.resize)
	peer.Handle(uplink.TypeStatus, r.status)
	peer.HandleConcurrent(uplink.TypeStop, r.stop)
	peer.HandleConcurrent(uplink.TypeStopAll, r.stopAll)
	peer.HandleConcurrent(uplink.TypeSendOne, r.sendOne)
	peer.HandleConcurrent(uplink.TypeSendBatch, r.sendBatch)
}

func (r *Role) Serve(ctx context.Context, peer *uplink.Peer, welcome uplink.Welcome) {
	interval := r.interval
	if welcome.TelemetryMS > 0 {
		interval = time.Duration(welcome.TelemetryMS) * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := peer.NotifyStream(ctx, uplink.TypeTelemetry, r.telemetry()); err != nil {
			if ctx.Err() == nil {
				log.Printf("epsgen-generator: send telemetry: %v", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-peer.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Role) telemetry() genapi.Telemetry {
	return genapi.Telemetry{
		Worker: r.service.Status(),
		Stats:  r.service.GenerationStats(),
		Host:   r.host.Collect(),
	}
}

func (r *Role) start(_ context.Context, payload json.RawMessage) (any, error) {
	var request genapi.StartRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	status, err := r.service.Start(context.Background(), request)
	if err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	return status, nil
}

func (r *Role) lease(_ context.Context, payload json.RawMessage) (any, error) {
	var request genapi.LeaseRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	response, err := r.service.Renew(request)
	if err != nil {
		return nil, remote(err)
	}
	return response, nil
}

func (r *Role) resize(_ context.Context, payload json.RawMessage) (any, error) {
	var request ResizeRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	status, err := r.service.Resize(request.ID, request.ResizeRequest)
	if err != nil {
		return nil, remote(err)
	}
	return status, nil
}

func (r *Role) status(context.Context, json.RawMessage) (any, error) {
	return r.service.Status(), nil
}

func (r *Role) stop(ctx context.Context, payload json.RawMessage) (any, error) {
	var request uplink.StopRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	status, err := r.service.Stop(ctx, request.ID)
	if err != nil {
		return nil, remote(err)
	}
	return status, nil
}

func (r *Role) stopAll(context.Context, json.RawMessage) (any, error) {
	r.service.StopAll()
	return nil, nil
}

func (r *Role) sendOne(ctx context.Context, payload json.RawMessage) (any, error) {
	var request genapi.SendOneRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	if err := r.service.SendOne(ctx, request.Config, request.SourceIndex); err != nil {
		return nil, remote(err)
	}
	return nil, nil
}

func (r *Role) sendBatch(ctx context.Context, payload json.RawMessage) (any, error) {
	var request genapi.SendBatchRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, remote(&genapi.ConfigError{Err: err})
	}
	sent, err := r.service.SendBatch(ctx, request.Config, request.SourceIndex, request.Count)
	if err != nil {
		return nil, remote(err)
	}
	return genapi.SendBatchResponse{Sent: sent}, nil
}

func remote(err error) error {
	body := genapi.ErrorResponseFrom(err)
	return &uplink.Error{Code: body.Code, Message: body.Message, Stage: string(body.Stage)}
}

func RemoteErr(err error) error {
	var failure *uplink.Error
	if !errors.As(err, &failure) {
		return err
	}
	return genapi.ErrorResponse{Code: failure.Code, Message: failure.Message, Stage: genapi.SendStage(failure.Stage)}.Err()
}
