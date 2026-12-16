package genapi

import "errors"

var ErrSourceNotFound = errors.New("source not found")

type SendStage string

const (
	SendStageConnect SendStage = "connect"
	SendStageDeliver SendStage = "deliver"
)

type SendError struct {
	Stage SendStage
	Err   error
}

func (e *SendError) Error() string {
	return string(e.Stage) + ": " + e.Err.Error()
}

func (e *SendError) Unwrap() error {
	return e.Err
}

type ConfigError struct {
	Err error
}

func (e *ConfigError) Error() string {
	return e.Err.Error()
}

func (e *ConfigError) Unwrap() error {
	return e.Err
}
