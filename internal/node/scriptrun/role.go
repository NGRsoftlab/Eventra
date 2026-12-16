package scriptrun

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"epsgen/internal/safego"
	"epsgen/internal/scriptrunner"
	"epsgen/internal/uplink"
)

const (
	Version         = uplink.ProtocolVersion
	logBuffer       = 512
	terminalBuffer  = 256
	notifyTimeout   = 10 * time.Second
	CodeRunNotFound = "run_not_found"
	CodeRunFailed   = "run_failed"
)

const (
	TypeRunStart       = "run_start"
	TypeRunStop        = "run_stop"
	TypeRunStatus      = "run_status"
	TypeRunStopAll     = "run_stop_all"
	TypeRunSubscribe   = "run_subscribe"
	TypeRunUnsubscribe = "run_unsubscribe"
	TypeRunLog         = "run_log"
	TypeRunLogEnd      = "run_log_end"
	TypeRunAttach      = "run_attach"
	TypeRunDetach      = "run_detach"
	TypeRunInput       = "run_input"
	TypeRunResize      = "run_resize"
	TypeTermOutput     = "term_output"
	TypeTermEnd        = "term_end"
	TypeRunFinished    = "run_finished"
)

type State struct {
	Enabled bool `json:"enabled"`
}

type RunRef struct {
	RunID string `json:"run_id"`
}

type SubscribeRequest struct {
	RunID string `json:"run_id"`
	Sub   string `json:"sub"`
}

type SubscribeReply struct {
	Tail     string `json:"tail,omitempty"`
	Terminal bool   `json:"terminal,omitempty"`
	Found    bool   `json:"found"`
}

type AttachReply struct {
	Scrollback []byte `json:"scrollback,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Found      bool   `json:"found"`
}

type SubRef struct {
	Sub string `json:"sub"`
}

type LogLine struct {
	Sub  string `json:"sub"`
	Line string `json:"line"`
}

type TermOutput struct {
	Sub  string `json:"sub"`
	Data []byte `json:"data"`
}

type TermEnd struct {
	Sub    string `json:"sub"`
	Status string `json:"status,omitempty"`
}

type InputRequest struct {
	RunID string `json:"run_id"`
	Data  []byte `json:"data"`
}

type ResizeRequest struct {
	RunID string `json:"run_id"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

type Runner interface {
	Enabled() bool
	Start(req scriptrunner.RunRequest) (scriptrunner.RunStatus, error)
	Stop(runID string) (scriptrunner.RunStatus, error)
	StopAll()
	Status(runID string) (scriptrunner.RunStatus, bool)
	Subscribe(runID string, bufferSize int) (string, <-chan string, func(), bool, bool)
	Attach(runID string, bufferSize int) scriptrunner.TerminalAttachment
	Write(runID string, data []byte) error
	Resize(runID string, cols, rows int) error
}

type Role struct {
	runner Runner

	mu   sync.Mutex
	peer *uplink.Peer
	subs map[string]func()
}

func NewRole(runner Runner) *Role {
	return &Role{runner: runner, subs: map[string]func(){}}
}

func (r *Role) Hello() (uplink.Hello, error) {
	state, err := json.Marshal(State{Enabled: r.runner.Enabled()})
	if err != nil {
		return uplink.Hello{}, err
	}
	return uplink.Hello{Role: uplink.RoleScriptRunner, Version: Version, InstanceID: "", State: state}, nil
}

func (r *Role) Attach(peer *uplink.Peer, _ uplink.Welcome) {
	r.mu.Lock()
	r.peer = peer
	r.mu.Unlock()
	peer.Handle(TypeRunStart, r.start)
	peer.Handle(TypeRunSubscribe, r.subscribe)
	peer.Handle(TypeRunUnsubscribe, r.release)
	peer.Handle(TypeRunAttach, r.attach)
	peer.Handle(TypeRunDetach, r.release)
	peer.Handle(TypeRunInput, r.input)
	peer.Handle(TypeRunResize, r.resize)
	peer.Handle(TypeRunStatus, r.status)
	peer.HandleConcurrent(TypeRunStop, r.stop)
	peer.HandleConcurrent(TypeRunStopAll, r.stopAll)
}

func (r *Role) Serve(ctx context.Context, peer *uplink.Peer, _ uplink.Welcome) {
	select {
	case <-ctx.Done():
	case <-peer.Done():
	}
	r.mu.Lock()
	subs := r.subs
	r.subs = map[string]func(){}
	r.mu.Unlock()
	for _, cancel := range subs {
		cancel()
	}
}

func (r *Role) notify(typ string, payload any) {
	r.mu.Lock()
	peer := r.peer
	r.mu.Unlock()
	if peer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	notify := peer.Notify
	if typ == TypeRunLog || typ == TypeTermOutput {
		notify = peer.NotifyStream
	}
	if err := notify(ctx, typ, payload); err != nil {
		log.Printf("epsgen-script-runner: send %s: %v", typ, err)
	}
}

func (r *Role) start(_ context.Context, payload json.RawMessage) (any, error) {
	var request scriptrunner.RunRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, failed(err)
	}
	request.OnFinish = func(status scriptrunner.RunStatus) {
		r.notify(TypeRunFinished, status)
	}
	status, err := r.runner.Start(request)
	if err != nil {
		return nil, failed(err)
	}
	return status, nil
}

func (r *Role) status(_ context.Context, payload json.RawMessage) (any, error) {
	var ref RunRef
	if err := uplink.Decode(payload, &ref); err != nil {
		return nil, failed(err)
	}
	status, ok := r.runner.Status(ref.RunID)
	if !ok {
		return nil, &uplink.Error{Code: CodeRunNotFound, Message: "run not found"}
	}
	return status, nil
}

func (r *Role) stop(_ context.Context, payload json.RawMessage) (any, error) {
	var ref RunRef
	if err := uplink.Decode(payload, &ref); err != nil {
		return nil, failed(err)
	}
	status, err := r.runner.Stop(ref.RunID)
	if err != nil {
		return nil, &uplink.Error{Code: CodeRunNotFound, Message: err.Error()}
	}
	return status, nil
}

func (r *Role) stopAll(context.Context, json.RawMessage) (any, error) {
	r.runner.StopAll()
	return nil, nil
}

func (r *Role) subscribe(_ context.Context, payload json.RawMessage) (any, error) {
	var request SubscribeRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, failed(err)
	}
	tail, lines, cancel, terminal, found := r.runner.Subscribe(request.RunID, logBuffer)
	if !found || terminal {
		cancel()
		return SubscribeReply{Tail: tail, Terminal: terminal, Found: found}, nil
	}
	r.track(request.Sub, cancel)
	safego.Go("script node log "+request.RunID, func() {
		for line := range lines {
			r.notify(TypeRunLog, LogLine{Sub: request.Sub, Line: line})
		}
		r.untrack(request.Sub)
		r.notify(TypeRunLogEnd, SubRef{Sub: request.Sub})
	})
	return SubscribeReply{Tail: tail, Found: true}, nil
}

func (r *Role) attach(_ context.Context, payload json.RawMessage) (any, error) {
	var request SubscribeRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, failed(err)
	}
	attachment := r.runner.Attach(request.RunID, terminalBuffer)
	if !attachment.Found {
		return AttachReply{}, nil
	}
	r.track(request.Sub, attachment.Cancel)
	safego.Go("script node terminal "+request.RunID, func() {
		defer func() {
			r.untrack(request.Sub)
			attachment.Cancel()
			status, _ := r.runner.Status(request.RunID)
			r.notify(TypeTermEnd, TermEnd{Sub: request.Sub, Status: status.Status})
		}()
		for {
			select {
			case <-attachment.Done:
				for {
					select {
					case chunk, ok := <-attachment.Output:
						if !ok {
							return
						}
						r.notify(TypeTermOutput, TermOutput{Sub: request.Sub, Data: chunk})
					default:
						return
					}
				}
			case chunk, ok := <-attachment.Output:
				if !ok {
					return
				}
				r.notify(TypeTermOutput, TermOutput{Sub: request.Sub, Data: chunk})
			}
		}
	})
	return AttachReply{Scrollback: attachment.Scrollback, Truncated: attachment.Truncated, Found: true}, nil
}

func (r *Role) release(_ context.Context, payload json.RawMessage) (any, error) {
	var ref SubRef
	if err := uplink.Decode(payload, &ref); err != nil {
		return nil, failed(err)
	}
	r.mu.Lock()
	cancel := r.subs[ref.Sub]
	delete(r.subs, ref.Sub)
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil, nil
}

func (r *Role) input(_ context.Context, payload json.RawMessage) (any, error) {
	var request InputRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, failed(err)
	}
	if err := r.runner.Write(request.RunID, request.Data); err != nil {
		return nil, failed(err)
	}
	return nil, nil
}

func (r *Role) resize(_ context.Context, payload json.RawMessage) (any, error) {
	var request ResizeRequest
	if err := uplink.Decode(payload, &request); err != nil {
		return nil, failed(err)
	}
	if err := r.runner.Resize(request.RunID, request.Cols, request.Rows); err != nil {
		return nil, failed(err)
	}
	return nil, nil
}

func (r *Role) track(sub string, cancel func()) {
	r.mu.Lock()
	r.subs[sub] = cancel
	r.mu.Unlock()
}

func (r *Role) untrack(sub string) {
	r.mu.Lock()
	delete(r.subs, sub)
	r.mu.Unlock()
}

func failed(err error) error {
	return &uplink.Error{Code: CodeRunFailed, Message: err.Error()}
}
