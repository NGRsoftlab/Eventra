package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"epsgen/internal/executor"
	"epsgen/internal/genapi"
	"epsgen/internal/safego"
)

type LeasePolicy struct {
	TTL   time.Duration
	Renew time.Duration
}

func DefaultLeasePolicy() LeasePolicy {
	return LeasePolicy{TTL: genapi.DefaultLeaseTTL, Renew: genapi.DefaultLeaseRenew}
}

func (p LeasePolicy) normalized() LeasePolicy {
	defaults := DefaultLeasePolicy()
	if p.TTL <= 0 {
		p.TTL = defaults.TTL
	}
	if p.Renew <= 0 {
		p.Renew = defaults.Renew
	}
	return p
}

func (p LeasePolicy) callTimeout() time.Duration {
	return p.TTL / 2
}

type leaseEntry struct {
	epoch     int64
	confirmed bool
}

type leaseBook struct {
	mu       sync.Mutex
	holder   string
	session  string
	seq      uint64
	ttl      time.Duration
	renew    time.Duration
	nonce    string
	nonceAt  time.Time
	entries  map[string]leaseEntry
	seeded   bool
	renewing atomic.Bool
}

type leaseRenewal struct {
	request   genapi.LeaseRequest
	confirmed map[string]bool
}

func newLeaseBook() *leaseBook {
	return &leaseBook{
		holder:  consoleHolder(),
		session: newLeaseSession(),
		ttl:     genapi.DefaultLeaseTTL,
		renew:   genapi.DefaultLeaseRenew,
		entries: map[string]leaseEntry{},
	}
}

func consoleHolder() string {
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		name = "unknown"
	}
	return "epsgen@" + name
}

func newLeaseSession() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "session-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func (b *leaseBook) leaseLocked() genapi.Lease {
	return genapi.Lease{
		Holder:  b.holder,
		Session: b.session,
		Seq:     b.seq,
		TTLMS:   b.ttl.Milliseconds(),
		RenewMS: b.renew.Milliseconds(),
		Nonce:   b.nonce,
	}
}

func (b *leaseBook) observeNonce(nonce string, at time.Time) {
	if strings.TrimSpace(nonce) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nonce = nonce
	if at.After(b.nonceAt) {
		b.nonceAt = at
	}
}

func (b *leaseBook) hasNonce() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.nonce != ""
}

func (b *leaseBook) anchor() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.nonceAt
}

func (b *leaseBook) grant(id string, epoch int64) *genapi.Lease {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries[id] = leaseEntry{epoch: epoch}
	lease := b.leaseLocked()
	return &lease
}

func (b *leaseBook) confirm(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry, ok := b.entries[id]; ok {
		entry.confirmed = true
		b.entries[id] = entry
	}
}

func (b *leaseBook) release(id string) {
	b.mu.Lock()
	delete(b.entries, id)
	b.mu.Unlock()
}

func (b *leaseBook) releaseAll() {
	b.mu.Lock()
	b.entries = map[string]leaseEntry{}
	b.mu.Unlock()
}

func (b *leaseBook) needsSeed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.seeded
}

func (b *leaseBook) seed(assignments []executor.AssignmentStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seeded {
		return
	}
	for _, assignment := range assignments {
		if !assignment.Running {
			continue
		}
		if _, known := b.entries[assignment.ID]; known {
			continue
		}
		b.entries[assignment.ID] = leaseEntry{epoch: assignment.Epoch, confirmed: true}
	}
	b.seeded = true
}

func (b *leaseBook) renewal(ttl time.Duration, renew time.Duration) leaseRenewal {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ttl = ttl
	b.renew = renew
	b.seq++
	request := genapi.LeaseRequest{Lease: b.leaseLocked(), Assignments: make([]genapi.LeasedAssignment, 0, len(b.entries))}
	confirmed := make(map[string]bool, len(b.entries))
	for id, entry := range b.entries {
		request.Assignments = append(request.Assignments, genapi.LeasedAssignment{ID: id, Epoch: entry.epoch})
		if entry.confirmed {
			confirmed[id] = true
		}
	}
	sort.Slice(request.Assignments, func(i, j int) bool { return request.Assignments[i].ID < request.Assignments[j].ID })
	return leaseRenewal{request: request, confirmed: confirmed}
}

func (b *leaseBook) settle(renewal leaseRenewal, response genapi.LeaseResponse) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range response.Unknown {
		if renewal.confirmed[id] {
			delete(b.entries, id)
		}
	}
	for _, id := range response.Stopped {
		delete(b.entries, id)
	}
}

func (b *leaseBook) ids() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.entries))
	for id := range b.entries {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func logLeaseResponse(where string, response genapi.LeaseResponse) {
	if len(response.Stopped) > 0 {
		log.Printf("runtime lease: %s stopped assignments the console no longer holds: %s", where, strings.Join(response.Stopped, ", "))
	}
}

func (p *Pool) SetLeasePolicy(policy LeasePolicy) {
	policy = policy.normalized()
	p.mu.Lock()
	p.lease = policy
	p.mu.Unlock()
	select {
	case p.leaseChanged <- struct{}{}:
	default:
	}
}

func (p *Pool) leasePolicy() LeasePolicy {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.lease
}

func (p *Pool) leaseLoop(ctx context.Context) {
	p.RenewLeases(ctx)
	timer := time.NewTimer(p.leasePolicy().Renew)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.leaseChanged:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
			p.RenewLeases(ctx)
		}
		timer.Reset(p.leasePolicy().Renew)
	}
}

func (p *Pool) RenewLeases(ctx context.Context) {
	policy := p.leasePolicy()
	for _, member := range p.allMembers() {
		member := member
		if !member.renewing.CompareAndSwap(false, true) {
			continue
		}
		safego.Go("runtime lease renew", func() {
			defer member.renewing.Store(false)
			callCtx, cancel := context.WithTimeout(ctx, policy.callTimeout())
			defer cancel()
			if err := member.runtime.RenewLease(callCtx, policy.TTL, policy.Renew); err != nil {
				member.leaseFailed(err)
				return
			}
			member.leaseRenewed()
		})
	}
}

func (m *poolMember) leaseFailed(err error) {
	if m.leaseFailing.CompareAndSwap(false, true) {
		log.Printf("runtime lease: renew on executor %q failed: %v", m.label(), err)
	}
}

func (m *poolMember) leaseRenewed() {
	if m.leaseFailing.CompareAndSwap(true, false) {
		log.Printf("runtime lease: renew on executor %q works again", m.label())
	}
}

func (m *poolMember) label() string {
	if m.target.Name != "" {
		return m.target.Name
	}
	return "built-in"
}
