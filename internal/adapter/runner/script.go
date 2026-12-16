package runner

import (
	"context"

	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/scriptrunner"
)

type Script struct {
	runner *scriptrunner.Runner
}

func NewScript(runner *scriptrunner.Runner) *Script {
	return &Script{runner: runner}
}

func (s *Script) Enabled() bool {
	return s.runner != nil && s.runner.Enabled()
}

func (s *Script) Start(request domainscript.RunRequest) (domainscript.RunStatus, error) {
	files := make([]scriptrunner.ScriptFile, 0, len(request.Files))
	for _, file := range request.Files {
		files = append(files, scriptrunner.ScriptFile{Name: file.Name, Content: file.Content})
	}
	environment := make([]scriptrunner.EnvironmentVariable, 0, len(request.Environment))
	for _, variable := range request.Environment {
		if variable.Enabled {
			environment = append(environment, scriptrunner.EnvironmentVariable{Name: variable.Name, Value: variable.Value})
		}
	}
	status, err := s.runner.Start(scriptrunner.RunRequest{
		RunID:          request.RunID,
		ScriptName:     request.ScriptName,
		PythonVersion:  request.PythonVersion,
		CPUCores:       request.CPUCores,
		MemMB:          request.MemMB,
		TimeoutMinutes: request.TimeoutMinutes,
		Entrypoint:     request.Entrypoint,
		Files:          files,
		Requirements:   request.Requirements,
		Environment:    environment,
		Arguments:      request.Arguments,
		OnFinish:       finishHandler(request.OnFinish),
	})
	return runStatus(status), err
}

func (s *Script) Stop(runID string) (domainscript.RunStatus, error) {
	status, err := s.runner.Stop(runID)
	return runStatus(status), err
}

func (s *Script) Status(runID string) (domainscript.RunStatus, bool) {
	status, ok := s.runner.Status(runID)
	if !ok {
		return domainscript.RunStatus{}, false
	}
	return runStatus(status), true
}

func (s *Script) Subscribe(runID string, buffer int) domainscript.Subscription {
	tail, lines, cancel, terminal, found := s.runner.Subscribe(runID, buffer)
	return domainscript.Subscription{
		Tail:     tail,
		Lines:    lines,
		Cancel:   cancel,
		Terminal: terminal,
		Found:    found,
	}
}

func (s *Script) Attach(runID string, buffer int) domainscript.TerminalAttachment {
	attachment := s.runner.Attach(runID, buffer)
	return domainscript.TerminalAttachment{
		Scrollback: attachment.Scrollback,
		Truncated:  attachment.Truncated,
		Output:     attachment.Output,
		Done:       attachment.Done,
		Cancel:     attachment.Cancel,
		Found:      attachment.Found,
	}
}

func (s *Script) Write(runID string, data []byte) error {
	return s.runner.Write(runID, data)
}

func (s *Script) Resize(runID string, cols, rows int) error {
	return s.runner.Resize(runID, cols, rows)
}

func (s *Script) StopAll() {
	s.runner.StopAll()
}

func (s *Script) CleanupOrphans(ctx context.Context) {
	s.runner.CleanupOrphans(ctx)
}

func (s *Script) PruneVenvCache(ctx context.Context, keep []domainscript.CacheKey) (int, error) {
	keys := make([]scriptrunner.CacheKey, 0, len(keep))
	for _, key := range keep {
		keys = append(keys, scriptrunner.CacheKey{PythonVersion: key.PythonVersion, Requirements: key.Requirements})
	}
	return s.runner.PruneVenvCache(ctx, keys)
}

func finishHandler(handler func(domainscript.RunStatus)) func(scriptrunner.RunStatus) {
	if handler == nil {
		return nil
	}
	return func(status scriptrunner.RunStatus) {
		handler(runStatus(status))
	}
}

func runStatus(status scriptrunner.RunStatus) domainscript.RunStatus {
	return domainscript.RunStatus{
		Status:     status.Status,
		ExitCode:   status.ExitCode,
		Error:      status.Error,
		LogTail:    status.LogTail,
		StartedAt:  status.StartedAt,
		FinishedAt: status.FinishedAt,
	}
}
