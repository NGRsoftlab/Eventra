package executor

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"epsgen/internal/genapi"
	"epsgen/internal/safego"
)

const (
	leaseWatchInterval     = 500 * time.Millisecond
	stoppedLeaseExpiredTTL = 24 * time.Hour
)

type leaseNonce struct {
	value    string
	issuedAt time.Time
}

type nonceState struct {
	current  leaseNonce
	previous leaseNonce
	rotation time.Duration
}

func (n *nonceState) issue(now time.Time) string {
	rotation := genapi.NonceRotation(n.rotation)
	if n.current.value == "" || now.Sub(n.current.issuedAt) >= rotation {
		n.previous = n.current
		n.current = leaseNonce{value: newInstanceID(), issuedAt: now}
	}
	return n.current.value
}

func (n *nonceState) accepts(value string, now time.Time) bool {
	if value == "" {
		return false
	}
	window := genapi.NonceWindow(n.rotation)
	for _, candidate := range []leaseNonce{n.current, n.previous} {
		if candidate.value == value && now.Sub(candidate.issuedAt) < window {
			return true
		}
	}
	return false
}

type leaseState struct {
	holder  string
	session string
	seq     uint64
	ttl     time.Duration
	until   time.Time
	expired bool
}

func (l leaseState) granted() bool {
	return l.session != ""
}

func (l leaseState) liveAt(now time.Time) bool {
	return l.granted() && !l.expired && now.Before(l.until)
}

func validLease(lease *Lease) error {
	if lease == nil {
		return ErrLeaseRequired
	}
	if strings.TrimSpace(lease.Holder) == "" || strings.TrimSpace(lease.Session) == "" {
		return ErrLeaseRequired
	}
	if ttl := lease.TTL(); ttl <= 0 || ttl > genapi.MaxLeaseTTL {
		return fmt.Errorf("lease ttl_ms must be between 1 and %d: %w", genapi.MaxLeaseTTL.Milliseconds(), ErrLeaseRequired)
	}
	if strings.TrimSpace(lease.Nonce) == "" {
		return ErrLeaseStale
	}
	return nil
}

func (s *Service) LeaseNonce() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nonces.issue(s.now())
}

func (s *Service) checkNonceLocked(lease Lease, now time.Time) error {
	if !s.nonces.accepts(lease.Nonce, now) {
		return ErrLeaseStale
	}
	s.nonces.rotation = lease.Renew()
	return nil
}

func (s *Service) applyLeaseLocked(lease Lease, now time.Time) bool {
	current := s.lease
	if current.session == lease.Session && lease.Seq < current.seq {
		return false
	}
	if current.liveAt(now) && current.session != lease.Session {
		log.Printf("executor: lease taken over holder=%q session=%s previous_holder=%q previous_session=%s",
			lease.Holder, lease.Session, current.holder, current.session)
	}
	if !current.liveAt(now) {
		log.Printf("executor: lease granted holder=%q session=%s ttl=%s", lease.Holder, lease.Session, lease.TTL())
	}
	s.lease = leaseState{
		holder:  lease.Holder,
		session: lease.Session,
		seq:     lease.Seq,
		ttl:     lease.TTL(),
		until:   now.Add(lease.TTL()),
	}
	return true
}

func (s *Service) Renew(req LeaseRequest) (LeaseResponse, error) {
	if err := validLease(&req.Lease); err != nil {
		return LeaseResponse{}, err
	}
	now := s.now()
	listed := make(map[string]int64, len(req.Assignments))
	for _, item := range req.Assignments {
		listed[item.ID] = item.Epoch
	}

	s.mu.Lock()
	if err := s.checkNonceLocked(req.Lease, now); err != nil {
		s.mu.Unlock()
		return LeaseResponse{}, err
	}
	applied := s.applyLeaseLocked(req.Lease, now)
	var revoked []*Assignment
	if applied {
		for id, assignment := range s.assignments {
			if !assignment.active() {
				continue
			}
			if epoch, ok := listed[id]; ok {
				if epoch == assignment.request.Epoch {
					continue
				}
			} else if !assignment.leasedBefore(req.Lease) {
				continue
			}
			revoked = append(revoked, assignment)
		}
	}
	unknown := []string{}
	for id := range listed {
		if assignment, ok := s.assignments[id]; !ok || !assignment.running() {
			unknown = append(unknown, id)
		}
	}
	response := LeaseResponse{Holder: s.lease.holder, TTLMS: s.lease.ttl.Milliseconds(), Stale: !applied, Nonce: s.nonces.issue(now)}
	s.mu.Unlock()

	for _, assignment := range revoked {
		response.Stopped = append(response.Stopped, assignment.id)
		log.Printf("executor: assignment is not in the lease, stopping id=%s name=%q epoch=%d", assignment.id, assignment.name, assignment.request.Epoch)
		assignment.halt(genapi.StopReasonLeaseRevoked)
	}
	sort.Strings(response.Stopped)
	sort.Strings(unknown)
	if len(unknown) > 0 {
		response.Unknown = unknown
	}
	return response, nil
}

func (a *Assignment) leasedBefore(lease Lease) bool {
	granted := a.request.Lease
	if granted == nil || granted.Session != lease.Session {
		return true
	}
	return lease.Seq > granted.Seq
}

func (s *Service) WatchLease(ctx context.Context) {
	safego.Go("executor lease watchdog", func() {
		ticker := time.NewTicker(leaseWatchInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.expireLease(s.now())
			}
		}
	})
}

func (s *Service) expireLease(now time.Time) {
	s.mu.Lock()
	if !s.lease.granted() || s.lease.expired || now.Before(s.lease.until) {
		s.mu.Unlock()
		return
	}
	s.lease.expired = true
	lease := s.lease
	running := make([]*Assignment, 0, len(s.assignments))
	for _, assignment := range s.assignments {
		if assignment.active() {
			running = append(running, assignment)
		}
	}
	s.mu.Unlock()

	log.Printf("executor: lease expired holder=%q session=%s ttl=%s, stopping assignments count=%d",
		lease.holder, lease.session, lease.ttl, len(running))
	for _, assignment := range running {
		assignment.halt(genapi.StopReasonLeaseExpired)
	}
}

func (s *Service) leaseStatusLocked(now time.Time) *LeaseStatus {
	if !s.lease.granted() {
		return nil
	}
	remaining := s.lease.until.Sub(now)
	if remaining < 0 || s.lease.expired {
		remaining = 0
	}
	return &LeaseStatus{
		Holder:      s.lease.holder,
		Session:     s.lease.session,
		TTLMS:       s.lease.ttl.Milliseconds(),
		RemainingMS: remaining.Milliseconds(),
		Expired:     !s.lease.liveAt(now),
	}
}

func (a *Assignment) halt(reason string) {
	a.markStopReason(reason)
	safego.Go("executor halt assignment "+a.id, func() {
		a.stop(context.Background())
	})
}

func (a *Assignment) markStopReason(reason string) {
	a.mu.Lock()
	if a.stopReason == "" {
		a.stopReason = reason
	}
	a.mu.Unlock()
}

func (a *Assignment) running() bool {
	return a.stoppedAtSnapshot().IsZero()
}

func (a *Assignment) active() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stoppedAt.IsZero() && a.stopReason == ""
}

func (a *Assignment) retention() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopReason == genapi.StopReasonLeaseExpired {
		return stoppedLeaseExpiredTTL
	}
	return stoppedAssignmentTTL
}
