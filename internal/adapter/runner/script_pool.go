package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"

	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/uplink"
)

type ScriptTarget struct {
	HostID     int64
	Name       string
	Installed  bool
	CertSerial string
}

type ScriptTargetSource func(context.Context) ([]ScriptTarget, error)

type ScriptPool struct {
	mu     sync.RWMutex
	source ScriptTargetSource
	runs   map[string]domainscript.Runner
	nodes  map[int64]*NodeScript
}

func NewScriptPool() *ScriptPool {
	return &ScriptPool{
		runs:  map[string]domainscript.Runner{},
		nodes: map[int64]*NodeScript{},
	}
}

func (p *ScriptPool) SetSource(source ScriptTargetSource) {
	p.mu.Lock()
	p.source = source
	p.mu.Unlock()
}

func (p *ScriptPool) targetSource() ScriptTargetSource {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.source
}

func (p *ScriptPool) Enabled() bool {
	if p == nil {
		return false
	}
	if node := p.node(0); node != nil && node.Enabled() {
		return true
	}
	return p.targetSource() != nil
}

func (p *ScriptPool) node(hostID int64) *NodeScript {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.nodes[hostID]
}

func (p *ScriptPool) Connected(hostID int64) bool {
	node := p.node(hostID)
	return node != nil && node.current() != nil
}

func (p *ScriptPool) target(ctx context.Context, hostID int64) (ScriptTarget, error) {
	source := p.targetSource()
	if source == nil {
		return ScriptTarget{}, domainscript.ErrRunnerOff
	}
	targets, err := source(ctx)
	if err != nil {
		return ScriptTarget{}, err
	}
	for _, target := range targets {
		if target.HostID == hostID && target.Installed {
			return target, nil
		}
	}
	return ScriptTarget{}, domainscript.ErrRunnerOff
}

func (p *ScriptPool) AttachUplink(ctx context.Context, hostID int64, link uplink.Link) (func(), error) {
	name := "built-in"
	if hostID > 0 {
		target, err := p.target(ctx, hostID)
		if err != nil {
			return nil, fmt.Errorf("script runner host %d is not installed", hostID)
		}
		if target.CertSerial != "" && !strings.EqualFold(target.CertSerial, link.Serial) {
			return nil, fmt.Errorf("script runner host %d presented certificate %s, the console issued %s",
				hostID, link.Serial, target.CertSerial)
		}
		name = target.Name
	}
	p.mu.Lock()
	node := p.nodes[hostID]
	if node == nil {
		node = NewNodeScript(name)
		p.nodes[hostID] = node
	}
	p.mu.Unlock()
	return node.Bind(link), nil
}

func (p *ScriptPool) Start(request domainscript.RunRequest) (domainscript.RunStatus, error) {
	target, err := p.runnerFor(context.Background(), request.RunnerHostID)
	if err != nil {
		return domainscript.RunStatus{}, err
	}
	originalFinish := request.OnFinish
	request.OnFinish = func(status domainscript.RunStatus) {
		if originalFinish != nil {
			originalFinish(status)
		}
		p.mu.Lock()
		delete(p.runs, request.RunID)
		p.mu.Unlock()
	}
	p.mu.Lock()
	p.runs[request.RunID] = target
	p.mu.Unlock()
	status, err := target.Start(request)
	if err != nil {
		p.mu.Lock()
		delete(p.runs, request.RunID)
		p.mu.Unlock()
	}
	return status, err
}

func (p *ScriptPool) RunnerName(ctx context.Context, hostID int64) (string, error) {
	if hostID <= 0 {
		return "epsgen", nil
	}
	target, err := p.target(ctx, hostID)
	if err != nil {
		return "", err
	}
	return target.Name, nil
}

func (p *ScriptPool) runnerFor(ctx context.Context, hostID int64) (domainscript.Runner, error) {
	if hostID < 0 {
		hostID = 0
	}
	if hostID > 0 {
		if _, err := p.target(ctx, hostID); err != nil {
			return nil, err
		}
	}
	node := p.node(hostID)
	if node == nil || !node.Enabled() {
		return nil, domainscript.ErrRunnerOff
	}
	return node, nil
}

func (p *ScriptPool) run(runID string) domainscript.Runner {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.runs[runID]
}

func (p *ScriptPool) Stop(runID string) (domainscript.RunStatus, error) {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.RunStatus{}, domainscript.ErrRunnerGone
	}
	return runner.Stop(runID)
}

func (p *ScriptPool) Status(runID string) (domainscript.RunStatus, bool) {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.RunStatus{}, false
	}
	return runner.Status(runID)
}

func (p *ScriptPool) Subscribe(runID string, buffer int) domainscript.Subscription {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.Subscription{Cancel: func() {}}
	}
	return runner.Subscribe(runID, buffer)
}

func (p *ScriptPool) Attach(runID string, buffer int) domainscript.TerminalAttachment {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.TerminalAttachment{Cancel: func() {}}
	}
	return runner.Attach(runID, buffer)
}

func (p *ScriptPool) Write(runID string, data []byte) error {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.ErrRunnerGone
	}
	return runner.Write(runID, data)
}

func (p *ScriptPool) Resize(runID string, cols, rows int) error {
	runner := p.run(runID)
	if runner == nil {
		return domainscript.ErrRunnerGone
	}
	return runner.Resize(runID, cols, rows)
}

func (p *ScriptPool) StopAll() {
	p.mu.RLock()
	nodes := make([]*NodeScript, 0, len(p.nodes))
	for _, node := range p.nodes {
		nodes = append(nodes, node)
	}
	p.mu.RUnlock()
	for _, node := range nodes {
		node.StopAll()
	}
}

func (p *ScriptPool) CleanupOrphans(context.Context) {}

func (p *ScriptPool) PruneVenvCache(context.Context, []domainscript.CacheKey) (int, error) {
	return 0, nil
}
