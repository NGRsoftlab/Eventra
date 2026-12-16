package genapi

import (
	"errors"
	"time"
)

const (
	FeatureLease      = "lease"
	FeatureRateUpdate = "rate_update"
	FeatureEventLimit = "event_limit"

	DefaultLeaseTTL   = 30 * time.Second
	DefaultLeaseRenew = 5 * time.Second
	MinLeaseTTL       = 10 * time.Second
	MaxLeaseTTL       = 10 * time.Minute
	MinLeaseRenew     = time.Second
	MaxLeaseRenew     = time.Minute

	StopReasonRequested    = "stopped"
	StopReasonCompleted    = "completed"
	StopReasonLeaseExpired = "lease_expired"
	StopReasonLeaseRevoked = "lease_revoked"
)

var ErrLeaseRequired = errors.New("assignment needs a console lease: holder, session and ttl_ms are required")

var ErrLeaseStale = errors.New("lease nonce is stale: fetch a fresh one from the generator and retry")

var ErrEpochMismatch = errors.New("assignment runs another epoch")

type ResizeRequest struct {
	PlannedTotalEPS float64 `json:"planned_total_eps"`
	Epoch           int64   `json:"epoch,omitempty"`
}

type Lease struct {
	Holder  string `json:"holder"`
	Session string `json:"session"`
	Seq     uint64 `json:"seq"`
	TTLMS   int64  `json:"ttl_ms"`
	RenewMS int64  `json:"renew_ms"`
	Nonce   string `json:"nonce"`
}

func (l Lease) TTL() time.Duration {
	return time.Duration(l.TTLMS) * time.Millisecond
}

func (l Lease) Renew() time.Duration {
	return NonceRotation(time.Duration(l.RenewMS) * time.Millisecond)
}

func NonceRotation(renew time.Duration) time.Duration {
	if renew < MinLeaseRenew {
		return DefaultLeaseRenew
	}
	if renew > MaxLeaseRenew {
		return MaxLeaseRenew
	}
	return renew
}

func NonceWindow(renew time.Duration) time.Duration {
	return 2 * NonceRotation(renew)
}

type LeasedAssignment struct {
	ID    string `json:"id"`
	Epoch int64  `json:"epoch,omitempty"`
}

type LeaseRequest struct {
	Lease
	Assignments []LeasedAssignment `json:"assignments"`
}

type LeaseResponse struct {
	Holder  string   `json:"holder"`
	TTLMS   int64    `json:"ttl_ms"`
	Nonce   string   `json:"nonce"`
	Stale   bool     `json:"stale,omitempty"`
	Stopped []string `json:"stopped,omitempty"`
	Unknown []string `json:"unknown,omitempty"`
}

type LeaseStatus struct {
	Holder      string `json:"holder"`
	Session     string `json:"session"`
	TTLMS       int64  `json:"ttl_ms"`
	RemainingMS int64  `json:"remaining_ms"`
	Expired     bool   `json:"expired"`
}
