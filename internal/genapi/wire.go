package genapi

import (
	"errors"
	"fmt"
)

const (
	ErrCodeSourceNotFound     = "source_not_found"
	ErrCodeInvalidConfig      = "invalid_config"
	ErrCodeSendFailed         = "send_failed"
	ErrCodeAssignmentNotFound = "assignment_not_found"
	ErrCodeLeaseRequired      = "lease_required"
	ErrCodeLeaseStale         = "lease_stale"
	ErrCodeEpochMismatch      = "epoch_mismatch"
	ErrCodeInternal           = "internal"
)

type SendOneRequest struct {
	Config      Config `json:"config"`
	SourceIndex int    `json:"source_index"`
}

type SendBatchRequest struct {
	Config      Config `json:"config"`
	SourceIndex int    `json:"source_index"`
	Count       int    `json:"count"`
}

type SendBatchResponse struct {
	Sent int `json:"sent"`
}

type ErrorResponse struct {
	Code    string    `json:"code"`
	Message string    `json:"message"`
	Stage   SendStage `json:"stage,omitempty"`
}

func ErrorResponseFrom(err error) ErrorResponse {
	if err == nil {
		return ErrorResponse{}
	}
	switch {
	case errors.Is(err, ErrSourceNotFound):
		return ErrorResponse{Code: ErrCodeSourceNotFound, Message: err.Error()}
	case errors.Is(err, ErrAssignmentNotFound):
		return ErrorResponse{Code: ErrCodeAssignmentNotFound, Message: err.Error()}
	case errors.Is(err, ErrEpochMismatch):
		return ErrorResponse{Code: ErrCodeEpochMismatch, Message: err.Error()}
	case errors.Is(err, ErrLeaseStale):
		return ErrorResponse{Code: ErrCodeLeaseStale, Message: err.Error()}
	case errors.Is(err, ErrLeaseRequired):
		return ErrorResponse{Code: ErrCodeLeaseRequired, Message: err.Error()}
	}
	var configErr *ConfigError
	if errors.As(err, &configErr) {
		return ErrorResponse{Code: ErrCodeInvalidConfig, Message: configErr.Err.Error()}
	}
	var sendErr *SendError
	if errors.As(err, &sendErr) {
		return ErrorResponse{Code: ErrCodeSendFailed, Message: sendErr.Err.Error(), Stage: sendErr.Stage}
	}
	return ErrorResponse{Code: ErrCodeInternal, Message: err.Error()}
}

func (e ErrorResponse) Err() error {
	switch e.Code {
	case "":
		return nil
	case ErrCodeSourceNotFound:
		return ErrSourceNotFound
	case ErrCodeAssignmentNotFound:
		return ErrAssignmentNotFound
	case ErrCodeLeaseRequired:
		return ErrLeaseRequired
	case ErrCodeLeaseStale:
		return ErrLeaseStale
	case ErrCodeEpochMismatch:
		return ErrEpochMismatch
	case ErrCodeInvalidConfig:
		return &ConfigError{Err: errors.New(e.Message)}
	case ErrCodeSendFailed:
		stage := e.Stage
		if stage == "" {
			stage = SendStageDeliver
		}
		return &SendError{Stage: stage, Err: errors.New(e.Message)}
	default:
		return fmt.Errorf("generator: %s", e.Message)
	}
}
