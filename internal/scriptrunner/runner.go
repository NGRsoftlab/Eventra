package scriptrunner

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"epsgen/internal/logbuf"
	"epsgen/internal/safego"
)

const (
	maxLogBytes    = 1024 * 1024
	logTailBytes   = 256 * 1024
	terminalBytes  = 256 * 1024
	finishedRunTTL = 30 * time.Minute
)

type Runner struct {
	mu      sync.Mutex
	runs    map[string]*runState
	docker  string
	enabled bool
}

type runState struct {
	mu            sync.Mutex
	req           RunRequest
	status        string
	exitCode      *int
	errMessage    string
	startedAt     *time.Time
	finishedAt    *time.Time
	updatedAt     time.Time
	cancel        context.CancelFunc
	done          chan struct{}
	containerName string
	logBuf        *logbuf.Buffer
	stdin         io.WriteCloser
	pendingInput  []byte
	cols          int
	rows          int
	started       bool
	terminal      []byte
	truncated     bool
	subscribers   map[uint64]chan []byte
	nextSub       uint64
}

const dockerNetwork = "host"

func NewRunner() *Runner {
	docker, err := exec.LookPath("docker")
	r := &Runner{runs: map[string]*runState{}}
	if err == nil {
		r.docker = docker
		r.enabled = true
		log.Printf("scriptrunner: enabled docker=%s network=%s", docker, dockerNetwork)
	} else {
		log.Printf("scriptrunner: docker binary not found (%v), script runs are disabled", err)
	}
	return r
}

func (r *Runner) Enabled() bool {
	if r == nil {
		return false
	}
	return r.enabled
}

func (r *Runner) Start(req RunRequest) (RunStatus, error) {
	if r == nil || !r.enabled {
		return RunStatus{}, errors.New("docker is not available on this executor")
	}
	if strings.TrimSpace(req.RunID) == "" {
		return RunStatus{}, errors.New("run_id is required")
	}
	if strings.TrimSpace(req.Entrypoint) == "" {
		return RunStatus{}, errors.New("entrypoint is required")
	}
	if len(req.Files) == 0 {
		return RunStatus{}, errors.New("files are required")
	}

	r.mu.Lock()
	if existing, ok := r.runs[req.RunID]; ok {
		r.mu.Unlock()
		return existing.snapshot(), nil
	}
	r.pruneLocked(time.Now())

	state := &runState{
		req:           req,
		status:        StatusQueued,
		updatedAt:     time.Now().UTC(),
		done:          make(chan struct{}),
		containerName: containerNameForRun(req.RunID),
		logBuf:        logbuf.New(maxLogBytes),
		subscribers:   map[uint64]chan []byte{},
	}
	parent := context.Background()
	ctx, cancel := context.WithCancel(parent)
	if req.TimeoutMinutes > 0 {
		ctx, cancel = context.WithTimeout(parent, time.Duration(req.TimeoutMinutes)*time.Minute)
	}
	state.cancel = cancel
	r.runs[req.RunID] = state
	r.mu.Unlock()

	log.Printf(
		"scriptrunner: run accepted run_id=%s script=%q container=%s image=%s entrypoint=%q cpus=%.2f mem_mb=%d timeout_min=%d files=%d requirements=%t",
		req.RunID, req.ScriptName, state.containerName, dockerImage(req.PythonVersion), req.Entrypoint,
		req.CPUCores, req.MemMB, req.TimeoutMinutes, len(req.Files),
		strings.TrimSpace(req.Requirements) != "",
	)
	safego.Go("scriptrunner run "+req.RunID, func() { r.execute(ctx, state) })
	return state.snapshot(), nil
}

func (r *Runner) Stop(runID string) (RunStatus, error) {
	if r == nil {
		return RunStatus{}, errors.New("runner unavailable")
	}
	r.mu.Lock()
	state, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, errors.New("run not found")
	}
	state.mu.Lock()
	if !IsTerminal(state.status) {
		state.status = StatusCancelled
		state.touchLocked()
	}
	cancel := state.cancel
	state.mu.Unlock()
	log.Printf("scriptrunner: run stop requested run_id=%s script=%q container=%s", runID, state.req.ScriptName, state.containerName)
	if cancel != nil {
		cancel()
	}
	r.killContainer(state.containerName)
	select {
	case <-state.done:
	case <-time.After(10 * time.Second):
	}
	return state.snapshot(), nil
}

func (r *Runner) StopAll() {
	if r == nil {
		return
	}
	r.mu.Lock()
	active := make([]string, 0, len(r.runs))
	for id, state := range r.runs {
		state.mu.Lock()
		terminal := IsTerminal(state.status)
		state.mu.Unlock()
		if !terminal {
			active = append(active, id)
		}
	}
	r.mu.Unlock()

	if len(active) == 0 {
		return
	}
	log.Printf("scriptrunner: stopping %d active run(s)", len(active))

	var wg sync.WaitGroup
	for _, id := range active {
		safego.GoWait(&wg, "scriptrunner stop "+id, func() {
			if _, err := r.Stop(id); err != nil {
				log.Printf("scriptrunner: stop run %s: %v", id, err)
			}
		})
	}
	wg.Wait()
}

func (r *Runner) Status(runID string) (RunStatus, bool) {
	if r == nil {
		return RunStatus{}, false
	}
	r.mu.Lock()
	state, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, false
	}
	return state.snapshot(), true
}

func (r *Runner) Subscribe(runID string, bufferSize int) (tail string, lines <-chan string, cancel func(), terminal bool, ok bool) {
	if r == nil {
		return "", nil, func() {}, false, false
	}
	r.mu.Lock()
	state, exists := r.runs[runID]
	r.mu.Unlock()
	if !exists {
		return "", nil, func() {}, false, false
	}
	state.mu.Lock()
	tail = state.logBuf.Tail(logTailBytes)
	isTerminal := IsTerminal(state.status)
	state.mu.Unlock()
	if isTerminal {
		closed := make(chan string)
		close(closed)
		return tail, closed, func() {}, true, true
	}
	sub, unsubscribe := state.logBuf.Subscribe(bufferSize)
	return tail, sub, unsubscribe, false, true
}

func (r *Runner) Attach(runID string, bufferSize int) TerminalAttachment {
	if r == nil {
		return TerminalAttachment{Cancel: func() {}}
	}
	r.mu.Lock()
	state, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return TerminalAttachment{Cancel: func() {}}
	}
	if bufferSize <= 0 {
		bufferSize = 256
	}
	state.mu.Lock()
	id := state.nextSub
	state.nextSub++
	output := make(chan []byte, bufferSize)
	state.subscribers[id] = output
	attachment := TerminalAttachment{
		Scrollback: append([]byte(nil), state.terminal...),
		Truncated:  state.truncated,
		Output:     output,
		Done:       state.done,
		Found:      true,
	}
	state.mu.Unlock()
	attachment.Cancel = func() {
		state.mu.Lock()
		defer state.mu.Unlock()
		if existing, exists := state.subscribers[id]; exists {
			delete(state.subscribers, id)
			close(existing)
		}
	}
	return attachment
}

func (r *Runner) Write(runID string, data []byte) error {
	if r == nil {
		return errors.New("runner unavailable")
	}
	r.mu.Lock()
	state, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return errors.New("run not found")
	}
	state.mu.Lock()
	stdin := state.stdin
	terminal := IsTerminal(state.status)
	if !terminal && stdin == nil {
		if len(state.pendingInput)+len(data) > 1024*1024 {
			state.mu.Unlock()
			return errors.New("terminal input buffer is full")
		}
		state.pendingInput = append(state.pendingInput, data...)
		state.mu.Unlock()
		return nil
	}
	state.mu.Unlock()
	if terminal {
		return errors.New("terminal is closed")
	}
	_, err := stdin.Write(data)
	return err
}

func (r *Runner) Resize(runID string, cols, rows int) error {
	if r == nil || !r.enabled {
		return errors.New("runner unavailable")
	}
	if cols <= 0 || rows <= 0 {
		return nil
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 300 {
		rows = 300
	}
	r.mu.Lock()
	state, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return errors.New("run not found")
	}
	state.mu.Lock()
	state.cols = cols
	state.rows = rows
	started := state.started
	state.mu.Unlock()
	if !started {
		return nil
	}
	return r.resizeContainer(state.containerName, cols, rows)
}

func (r *Runner) resizeContainer(containerName string, cols, rows int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, r.docker, "container", "resize", "--width", strconv.Itoa(cols), "--height", strconv.Itoa(rows), containerName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker resize: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (r *Runner) pruneLocked(now time.Time) {
	for id, st := range r.runs {
		st.mu.Lock()
		finished := st.finishedAt
		st.mu.Unlock()
		if finished != nil && now.Sub(*finished) > finishedRunTTL {
			delete(r.runs, id)
		}
	}
}

func (r *Runner) execute(ctx context.Context, state *runState) {
	defer func() {
		state.logBuf.CloseSubscribers()
		state.closeTerminal()
		close(state.done)
		if state.req.OnFinish != nil {
			state.req.OnFinish(state.snapshot())
		}
	}()
	state.transition(StatusPreparing, "")

	state.mu.Lock()
	now := time.Now().UTC()
	state.startedAt = &now
	state.status = StatusRunning
	state.touchLocked()
	state.mu.Unlock()

	exitCode, runErr := r.runDocker(ctx, state)
	state.finishWith(ctx, exitCode, runErr)
}

func (r *Runner) runDocker(ctx context.Context, state *runState) (int, error) {
	req := state.req
	createArgs := containerCreateArgs(req, state.containerName)

	createOut, createErr := exec.CommandContext(ctx, r.docker, createArgs...).CombinedOutput()
	if createErr != nil {
		return 0, fmt.Errorf("docker create: %w (%s)", createErr, strings.TrimSpace(string(createOut)))
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(rmCtx, r.docker, "rm", "-f", state.containerName).Run()
	}()

	tarball, err := buildWorkdirTar(req)
	if err != nil {
		return 0, fmt.Errorf("build tar: %w", err)
	}
	cpCmd := exec.CommandContext(ctx, r.docker, "cp", "-", state.containerName+":/")
	cpCmd.Stdin = tarball
	if out, err := cpCmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("docker cp: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	startCmd := exec.CommandContext(ctx, r.docker, "start", "--attach", "--interactive", state.containerName)
	stdin, err := startCmd.StdinPipe()
	if err != nil {
		return 0, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := startCmd.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := startCmd.StderrPipe()
	if err != nil {
		return 0, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := startCmd.Start(); err != nil {
		return 0, fmt.Errorf("docker start: %w", err)
	}
	state.mu.Lock()
	state.stdin = stdin
	state.started = true
	pendingInput := append([]byte(nil), state.pendingInput...)
	state.pendingInput = nil
	cols, rows := state.cols, state.rows
	state.mu.Unlock()
	if cols > 0 && rows > 0 {
		_ = r.resizeContainer(state.containerName, cols, rows)
	}
	if len(pendingInput) > 0 {
		if _, err := stdin.Write(pendingInput); err != nil {
			return 0, fmt.Errorf("terminal input: %w", err)
		}
	}
	defer func() {
		state.mu.Lock()
		state.stdin = nil
		state.started = false
		state.mu.Unlock()
		_ = stdin.Close()
	}()

	var wg sync.WaitGroup
	safego.GoWait(&wg, "scriptrunner stdout pump", func() { pumpOutput(stdout, state) })
	safego.GoWait(&wg, "scriptrunner stderr pump", func() { pumpOutput(stderr, state) })

	waitErr := startCmd.Wait()
	wg.Wait()

	exitCode := 0
	if startCmd.ProcessState != nil {
		exitCode = startCmd.ProcessState.ExitCode()
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return exitCode, nil
		}
		return exitCode, waitErr
	}
	return exitCode, nil
}

func containerCreateArgs(req RunRequest, containerName string) []string {
	image := dockerImage(req.PythonVersion)
	cpus := strconv.FormatFloat(req.CPUCores, 'f', -1, 64)
	memory := strconv.Itoa(req.MemMB) + "m"

	createArgs := []string{
		"create",
		"--interactive",
		"--tty",
		"--name", containerName,
		"--network", dockerNetwork,
		"--cpus", cpus,
		"--memory", memory,
		"--pids-limit", "256",
		"-w", "/work",
		"-e", "PYTHONUNBUFFERED=1",
		"-e", "TERM=xterm-256color",
	}
	for _, variable := range req.Environment {
		createArgs = append(createArgs, "-e", variable.Name+"="+variable.Value)
	}

	hasReqs := strings.TrimSpace(req.Requirements) != ""
	var command string
	if hasReqs {
		volumeName := venvVolumeName(req.PythonVersion, req.Requirements)
		createArgs = append(createArgs, "-v", volumeName+":/opt/venv")
		command = "if [ ! -f /opt/venv/.ready ]; then " +
			"python -m venv /opt/venv && " +
			"/opt/venv/bin/pip install --quiet --disable-pip-version-check -r requirements.txt && " +
			"touch /opt/venv/.ready; " +
			"fi; exec /opt/venv/bin/python \"$@\""
	} else {
		command = "exec python \"$@\""
	}
	createArgs = append(createArgs, image, "sh", "-c", command, "epsgen-script", req.Entrypoint)
	createArgs = append(createArgs, req.Arguments...)
	return createArgs
}

func buildWorkdirTar(req RunRequest) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "work/",
		Typeflag: tar.TypeDir,
		Mode:     0o755,
	}); err != nil {
		return nil, err
	}
	directories := map[string]struct{}{}
	hasRequirementsFile := false
	for _, file := range req.Files {
		clean := path.Clean(file.Name)
		if clean != file.Name || clean == "." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("invalid script file path %q", file.Name)
		}
		for directory := path.Dir(clean); directory != "."; directory = path.Dir(directory) {
			directories[directory] = struct{}{}
		}
		if clean == "requirements.txt" {
			hasRequirementsFile = true
		}
	}
	orderedDirectories := make([]string, 0, len(directories))
	for directory := range directories {
		orderedDirectories = append(orderedDirectories, directory)
	}
	sort.Strings(orderedDirectories)
	for _, directory := range orderedDirectories {
		if err := tw.WriteHeader(&tar.Header{
			Name:     "work/" + directory + "/",
			Typeflag: tar.TypeDir,
			Mode:     0o755,
		}); err != nil {
			return nil, err
		}
	}
	for _, f := range req.Files {
		body := f.Content
		if err := tw.WriteHeader(&tar.Header{
			Name:     "work/" + f.Name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(body)),
		}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(body); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(req.Requirements) != "" && !hasRequirementsFile {
		body := []byte(req.Requirements)
		if err := tw.WriteHeader(&tar.Header{
			Name:     "work/requirements.txt",
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(body)),
		}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(body); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

const containerNamePrefix = "script-"

func (r *Runner) CleanupOrphans(ctx context.Context) {
	if r == nil || !r.enabled {
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(listCtx, r.docker, "ps", "-aq", "--filter", "name="+containerNamePrefix).Output()
	if err != nil {
		log.Printf("scriptrunner: list orphan containers: %v", err)
		return
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return
	}
	rmCtx, cancelRm := context.WithTimeout(ctx, 10*time.Second)
	defer cancelRm()
	args := append([]string{"rm", "-f"}, ids...)
	if err := exec.CommandContext(rmCtx, r.docker, args...).Run(); err != nil {
		log.Printf("scriptrunner: remove %d orphan container(s): %v", len(ids), err)
		return
	}
	log.Printf("scriptrunner: removed %d orphan container(s) left over from a previous run", len(ids))
}

func (r *Runner) killContainer(name string) {
	if r == nil || !r.enabled || name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.docker, "kill", name)
	_ = cmd.Run()
}

const venvVolumePrefix = "script-venv-"

func venvVolumeName(pythonVersion, requirements string) string {
	h := sha256.New()
	h.Write([]byte(strings.TrimSpace(pythonVersion)))
	h.Write([]byte{0})
	h.Write([]byte(requirements))
	return venvVolumePrefix + hex.EncodeToString(h.Sum(nil))[:16]
}

func (r *Runner) PruneVenvCache(ctx context.Context, keep []CacheKey) (int, error) {
	if r == nil || !r.enabled {
		return 0, nil
	}
	keepSet := map[string]struct{}{}
	for _, k := range keep {
		if strings.TrimSpace(k.Requirements) == "" {
			continue
		}
		keepSet[venvVolumeName(k.PythonVersion, k.Requirements)] = struct{}{}
	}

	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(listCtx, r.docker, "volume", "ls", "--format", "{{.Name}}", "--filter", "name="+venvVolumePrefix).Output()
	if err != nil {
		return 0, err
	}

	removed := 0
	for _, name := range strings.Fields(string(out)) {
		if _, ok := keepSet[name]; ok {
			continue
		}
		rmCtx, cancelRm := context.WithTimeout(ctx, 5*time.Second)
		err := exec.CommandContext(rmCtx, r.docker, "volume", "rm", name).Run()
		cancelRm()
		if err == nil {
			removed++
		}
	}
	return removed, nil
}

func dockerImage(pythonVersion string) string {
	v := strings.TrimSpace(pythonVersion)
	if v == "" {
		v = "3.12"
	}
	return "python:" + v + "-slim"
}

func containerNameForRun(runID string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '_'
	}, runID)
	return containerNamePrefix + clean
}

func pumpOutput(reader io.Reader, state *runState) {
	buffer := make([]byte, 32*1024)
	for {
		read, err := reader.Read(buffer)
		if read > 0 {
			state.writeOutput(buffer[:read])
		}
		if err != nil {
			return
		}
	}
}

func (s *runState) snapshot() RunStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := RunStatus{
		RunID:      s.req.RunID,
		ScriptName: s.req.ScriptName,
		Status:     s.status,
		ExitCode:   s.exitCode,
		Error:      s.errMessage,
		StartedAt:  s.startedAt,
		FinishedAt: s.finishedAt,
		UpdatedAt:  s.updatedAt,
	}
	if s.logBuf != nil {
		st.LogTail = s.logBuf.Tail(logTailBytes)
	}
	return st
}

func (s *runState) transition(status, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if IsTerminal(s.status) {
		return
	}
	s.status = status
	if errMsg != "" {
		s.errMessage = errMsg
	}
	s.touchLocked()
}

func (s *runState) fail(err error) {
	s.mu.Lock()
	now := time.Now().UTC()
	s.status = StatusFailed
	if err != nil {
		s.errMessage = err.Error()
	}
	if s.startedAt == nil {
		s.startedAt = &now
	}
	s.finishedAt = &now
	s.touchLocked()
	s.mu.Unlock()
}

func (s *runState) finishWith(ctx context.Context, exitCode int, runErr error) {
	s.mu.Lock()
	now := time.Now().UTC()
	if s.startedAt == nil {
		s.startedAt = &now
	}
	s.finishedAt = &now

	ctxErr := ctx.Err()
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		s.status = StatusTimeout
		s.errMessage = "timeout exceeded"
	case s.status == StatusCancelled || errors.Is(ctxErr, context.Canceled):
		s.status = StatusCancelled
	case runErr != nil:
		s.status = StatusFailed
		s.errMessage = runErr.Error()
	case exitCode == 0:
		s.status = StatusSucceeded
	default:
		s.status = StatusFailed
		if s.errMessage == "" {
			s.errMessage = fmt.Sprintf("exit code %d", exitCode)
		}
	}
	ec := exitCode
	s.exitCode = &ec
	status := s.status
	errMessage := s.errMessage
	elapsed := now.Sub(*s.startedAt).Truncate(time.Millisecond)
	s.touchLocked()
	s.mu.Unlock()

	log.Printf("scriptrunner: run finished run_id=%s script=%q status=%s exit_code=%d duration=%s error=%q",
		s.req.RunID, s.req.ScriptName, status, exitCode, elapsed, errMessage)
}

func (s *runState) touchLocked() {
	s.updatedAt = time.Now().UTC()
}

func (s *runState) writeOutput(chunk []byte) {
	s.logBuf.WriteChunk(chunk)
	s.mu.Lock()
	s.terminal = append(s.terminal, chunk...)
	if len(s.terminal) > terminalBytes {
		s.terminal = append(s.terminal[:0], s.terminal[len(s.terminal)-terminalBytes:]...)
		s.truncated = true
	}
	for id, subscriber := range s.subscribers {
		select {
		case subscriber <- append([]byte(nil), chunk...):
		default:
			delete(s.subscribers, id)
			close(subscriber)
		}
	}
	s.mu.Unlock()
}

func (s *runState) closeTerminal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, subscriber := range s.subscribers {
		close(subscriber)
		delete(s.subscribers, id)
	}
}
