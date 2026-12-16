package runner

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/node/scriptrun"
	"epsgen/internal/safego"
	"epsgen/internal/scriptrunner"
	"epsgen/internal/uplink"
)

const nodeScriptTimeout = 30 * time.Second

type logSub struct {
	mu     sync.Mutex
	closed bool
	lines  chan string
}

func (s *logSub) push(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.lines <- line:
	default:
	}
}

func (s *logSub) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.lines)
	}
}

type termSub struct {
	once   sync.Once
	mu     sync.Mutex
	closed bool
	output chan []byte
	done   chan struct{}
}

func (s *termSub) push(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.output <- data:
	default:
	}
}

func (s *termSub) close() {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.output)
		s.mu.Unlock()
		close(s.done)
	})
}

type NodeScript struct {
	label   string
	nextSub atomic.Uint64

	mu      sync.Mutex
	peer    *uplink.Peer
	enabled bool
	waiting map[string]func(domainscript.RunStatus)
	logs    map[string]*logSub
	terms   map[string]*termSub
}

func NewNodeScript(label string) *NodeScript {
	return &NodeScript{
		label:   label,
		waiting: map[string]func(domainscript.RunStatus){},
		logs:    map[string]*logSub{},
		terms:   map[string]*termSub{},
	}
}

func (n *NodeScript) Bind(link uplink.Link) func() {
	var state scriptrun.State
	if err := uplink.Decode(link.Hello.State, &state); err != nil {
		log.Printf("script runner node %s: decode hello state: %v", n.label, err)
	}
	peer := link.Peer
	peer.Handle(scriptrun.TypeRunFinished, n.onFinished)
	peer.Handle(scriptrun.TypeRunLog, n.onLog)
	peer.Handle(scriptrun.TypeRunLogEnd, n.onLogEnd)
	peer.Handle(scriptrun.TypeTermOutput, n.onTermOutput)
	peer.Handle(scriptrun.TypeTermEnd, n.onTermEnd)

	n.mu.Lock()
	previous := n.peer
	n.peer = peer
	n.enabled = state.Enabled
	n.mu.Unlock()
	if previous != nil && previous != peer {
		previous.Close("replaced by a new connection")
	}
	log.Printf("script runner node %s: connected session=%s docker=%t", n.label, link.Session, state.Enabled)
	safego.Go("script runner node recheck", func() { n.recheck(peer) })
	return func() { n.unbind(peer) }
}

func (n *NodeScript) unbind(peer *uplink.Peer) {
	n.mu.Lock()
	if n.peer != peer {
		n.mu.Unlock()
		return
	}
	n.peer = nil
	logs, terms := n.logs, n.terms
	n.logs, n.terms = map[string]*logSub{}, map[string]*termSub{}
	n.mu.Unlock()
	for _, sub := range logs {
		sub.close()
	}
	for _, sub := range terms {
		sub.close()
	}
	log.Printf("script runner node %s: disconnected: %v", n.label, peer.Err())
}

func (n *NodeScript) Close(reason string) {
	if peer := n.current(); peer != nil {
		peer.Close(reason)
	}
}

func (n *NodeScript) current() *uplink.Peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.peer
}

func (n *NodeScript) recheck(peer *uplink.Peer) {
	n.mu.Lock()
	ids := make([]string, 0, len(n.waiting))
	for id := range n.waiting {
		ids = append(ids, id)
	}
	n.mu.Unlock()
	for _, id := range ids {
		var status scriptrunner.RunStatus
		ctx, cancel := context.WithTimeout(context.Background(), nodeScriptTimeout)
		err := peer.Call(ctx, scriptrun.TypeRunStatus, scriptrun.RunRef{RunID: id}, &status)
		cancel()
		var remote *uplink.Error
		switch {
		case errors.As(err, &remote) && remote.Code == scriptrun.CodeRunNotFound:
			n.finish(id, domainscript.RunStatus{Status: domainscript.StatusFailed, Error: "запуск потерян раннером"})
		case err == nil && scriptrunner.IsTerminal(status.Status):
			n.finish(id, runStatus(status))
		}
	}
}

func (n *NodeScript) finish(runID string, status domainscript.RunStatus) {
	n.mu.Lock()
	finish := n.waiting[runID]
	delete(n.waiting, runID)
	n.mu.Unlock()
	if finish != nil {
		finish(status)
	}
}

func (n *NodeScript) onFinished(_ context.Context, payload json.RawMessage) (any, error) {
	var status scriptrunner.RunStatus
	if err := uplink.Decode(payload, &status); err != nil {
		return nil, err
	}
	safego.Go("script runner node finish "+status.RunID, func() { n.finish(status.RunID, runStatus(status)) })
	return nil, nil
}

func (n *NodeScript) onLog(_ context.Context, payload json.RawMessage) (any, error) {
	var line scriptrun.LogLine
	if err := uplink.Decode(payload, &line); err != nil {
		return nil, err
	}
	n.mu.Lock()
	sub := n.logs[line.Sub]
	n.mu.Unlock()
	if sub != nil {
		sub.push(line.Line)
	}
	return nil, nil
}

func (n *NodeScript) onLogEnd(_ context.Context, payload json.RawMessage) (any, error) {
	var ref scriptrun.SubRef
	if err := uplink.Decode(payload, &ref); err != nil {
		return nil, err
	}
	n.dropLog(ref.Sub)
	return nil, nil
}

func (n *NodeScript) onTermOutput(_ context.Context, payload json.RawMessage) (any, error) {
	var output scriptrun.TermOutput
	if err := uplink.Decode(payload, &output); err != nil {
		return nil, err
	}
	n.mu.Lock()
	sub := n.terms[output.Sub]
	n.mu.Unlock()
	if sub != nil {
		sub.push(output.Data)
	}
	return nil, nil
}

func (n *NodeScript) onTermEnd(_ context.Context, payload json.RawMessage) (any, error) {
	var end scriptrun.TermEnd
	if err := uplink.Decode(payload, &end); err != nil {
		return nil, err
	}
	n.dropTerm(end.Sub)
	return nil, nil
}

func (n *NodeScript) dropLog(id string) {
	n.mu.Lock()
	sub := n.logs[id]
	delete(n.logs, id)
	n.mu.Unlock()
	if sub != nil {
		sub.close()
	}
}

func (n *NodeScript) dropTerm(id string) {
	n.mu.Lock()
	sub := n.terms[id]
	delete(n.terms, id)
	n.mu.Unlock()
	if sub != nil {
		sub.close()
	}
}

func (n *NodeScript) call(typ string, payload any, out any) error {
	peer := n.current()
	if peer == nil {
		return domainscript.ErrRunnerOff
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeScriptTimeout)
	defer cancel()
	return peer.Call(ctx, typ, payload, out)
}

func (n *NodeScript) Enabled() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.peer != nil && n.enabled
}

func (n *NodeScript) Start(request domainscript.RunRequest) (domainscript.RunStatus, error) {
	if request.OnFinish != nil {
		n.mu.Lock()
		n.waiting[request.RunID] = request.OnFinish
		n.mu.Unlock()
	}
	var status scriptrunner.RunStatus
	if err := n.call(scriptrun.TypeRunStart, runnerRequest(request), &status); err != nil {
		n.mu.Lock()
		delete(n.waiting, request.RunID)
		n.mu.Unlock()
		return domainscript.RunStatus{}, err
	}
	return runStatus(status), nil
}

func (n *NodeScript) Stop(runID string) (domainscript.RunStatus, error) {
	var status scriptrunner.RunStatus
	err := n.call(scriptrun.TypeRunStop, scriptrun.RunRef{RunID: runID}, &status)
	return runStatus(status), err
}

func (n *NodeScript) Status(runID string) (domainscript.RunStatus, bool) {
	var status scriptrunner.RunStatus
	if err := n.call(scriptrun.TypeRunStatus, scriptrun.RunRef{RunID: runID}, &status); err != nil {
		return domainscript.RunStatus{}, false
	}
	return runStatus(status), true
}

func (n *NodeScript) newSub() string {
	return n.label + "-" + strconv.FormatUint(n.nextSub.Add(1), 10)
}

func (n *NodeScript) Subscribe(runID string, buffer int) domainscript.Subscription {
	if buffer <= 0 {
		buffer = 256
	}
	id := n.newSub()
	sub := &logSub{lines: make(chan string, buffer)}
	n.mu.Lock()
	n.logs[id] = sub
	n.mu.Unlock()
	var reply scriptrun.SubscribeReply
	err := n.call(scriptrun.TypeRunSubscribe, scriptrun.SubscribeRequest{RunID: runID, Sub: id}, &reply)
	if err != nil || !reply.Found || reply.Terminal {
		n.dropLog(id)
		return domainscript.Subscription{Tail: reply.Tail, Lines: sub.lines, Cancel: func() {}, Terminal: reply.Terminal, Found: err == nil && reply.Found}
	}
	return domainscript.Subscription{
		Tail:  reply.Tail,
		Lines: sub.lines,
		Cancel: func() {
			n.dropLog(id)
			n.release(scriptrun.TypeRunUnsubscribe, id)
		},
		Found: true,
	}
}

func (n *NodeScript) Attach(runID string, buffer int) domainscript.TerminalAttachment {
	if buffer <= 0 {
		buffer = 256
	}
	id := n.newSub()
	sub := &termSub{output: make(chan []byte, buffer), done: make(chan struct{})}
	n.mu.Lock()
	n.terms[id] = sub
	n.mu.Unlock()
	var reply scriptrun.AttachReply
	err := n.call(scriptrun.TypeRunAttach, scriptrun.SubscribeRequest{RunID: runID, Sub: id}, &reply)
	if err != nil || !reply.Found {
		n.dropTerm(id)
		return domainscript.TerminalAttachment{Cancel: func() {}}
	}
	return domainscript.TerminalAttachment{
		Scrollback: reply.Scrollback,
		Truncated:  reply.Truncated,
		Output:     sub.output,
		Done:       sub.done,
		Found:      true,
		Cancel: func() {
			n.dropTerm(id)
			n.release(scriptrun.TypeRunDetach, id)
		},
	}
}

func (n *NodeScript) release(typ string, id string) {
	peer := n.current()
	if peer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeScriptTimeout)
	defer cancel()
	_ = peer.Notify(ctx, typ, scriptrun.SubRef{Sub: id})
}

func (n *NodeScript) Write(runID string, data []byte) error {
	return n.call(scriptrun.TypeRunInput, scriptrun.InputRequest{RunID: runID, Data: data}, nil)
}

func (n *NodeScript) Resize(runID string, cols, rows int) error {
	return n.call(scriptrun.TypeRunResize, scriptrun.ResizeRequest{RunID: runID, Cols: cols, Rows: rows}, nil)
}

func (n *NodeScript) StopAll() {
	if err := n.call(scriptrun.TypeRunStopAll, nil, nil); err != nil && !errors.Is(err, domainscript.ErrRunnerOff) {
		log.Printf("script runner node %s: stop all: %v", n.label, err)
	}
}

func (n *NodeScript) CleanupOrphans(context.Context) {}

func (n *NodeScript) PruneVenvCache(context.Context, []domainscript.CacheKey) (int, error) {
	return 0, nil
}

func runnerRequest(request domainscript.RunRequest) scriptrunner.RunRequest {
	payload := scriptrunner.RunRequest{
		RunID:          request.RunID,
		ScriptName:     request.ScriptName,
		PythonVersion:  request.PythonVersion,
		CPUCores:       request.CPUCores,
		MemMB:          request.MemMB,
		TimeoutMinutes: request.TimeoutMinutes,
		Entrypoint:     request.Entrypoint,
		Requirements:   request.Requirements,
		Arguments:      request.Arguments,
	}
	for _, file := range request.Files {
		payload.Files = append(payload.Files, scriptrunner.ScriptFile{Name: file.Name, Content: file.Content})
	}
	for _, variable := range request.Environment {
		if variable.Enabled {
			payload.Environment = append(payload.Environment, scriptrunner.EnvironmentVariable{Name: variable.Name, Value: variable.Value})
		}
	}
	return payload
}
