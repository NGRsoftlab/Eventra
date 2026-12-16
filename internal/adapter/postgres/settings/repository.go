package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/domain"
	domainsettings "epsgen/internal/domain/settings"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Load(ctx context.Context) (domainsettings.Settings, error) {
	if err := r.ready(); err != nil {
		return domainsettings.Settings{}, err
	}
	var (
		payload   []byte
		updatedBy string
		updatedAt time.Time
	)
	row := r.db.QueryRowContext(ctx, `
SELECT payload, updated_by_username, updated_at
FROM platform_settings
WHERE id = 1`)
	if err := row.Scan(&payload, &updatedBy, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domainsettings.Settings{}, domain.ErrNotFound
		}
		return domainsettings.Settings{}, domain.Internal(err)
	}
	settings, err := decode(payload)
	if err != nil {
		return domainsettings.Settings{}, err
	}
	settings.UpdatedBy = updatedBy
	settings.UpdatedAt = updatedAt.UTC()
	return settings, nil
}

func (r *Repository) Save(ctx context.Context, settings domainsettings.Settings) (domainsettings.Settings, error) {
	if err := r.ready(); err != nil {
		return domainsettings.Settings{}, err
	}
	payload, err := json.Marshal(newDocument(settings))
	if err != nil {
		return domainsettings.Settings{}, domain.Internal(err)
	}
	var (
		updatedBy string
		updatedAt time.Time
	)
	row := r.db.QueryRowContext(ctx, `
INSERT INTO platform_settings (id, payload, updated_by_user_id, updated_by_username)
VALUES (1, $1, $2, $3)
ON CONFLICT (id) DO UPDATE
SET payload = EXCLUDED.payload,
    updated_by_user_id = EXCLUDED.updated_by_user_id,
    updated_by_username = EXCLUDED.updated_by_username
RETURNING updated_by_username, updated_at`, payload, nullInt64(settings.UpdatedByUserID), settings.UpdatedBy)
	if err := row.Scan(&updatedBy, &updatedAt); err != nil {
		return domainsettings.Settings{}, domain.Internal(err)
	}
	settings.UpdatedBy = updatedBy
	settings.UpdatedAt = updatedAt.UTC()
	return settings, nil
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

func nullInt64(value int64) sql.NullInt64 {
	if value == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value, Valid: true}
}

type document struct {
	Generation generationDocument `json:"generation"`
	Retention  retentionDocument  `json:"retention"`
	SSH        sshDocument        `json:"ssh"`
	Chat       chatDocument       `json:"chat"`
}

type generationDocument struct {
	SmoothStart       bool  `json:"smooth_start"`
	RampUpSeconds     int64 `json:"ramp_up_seconds"`
	AdaptivePacing    bool  `json:"adaptive_pacing"`
	LeaseTTLSeconds   int64 `json:"lease_ttl_seconds"`
	LeaseRenewSeconds int64 `json:"lease_renew_seconds"`
}

type policyDocument struct {
	TTLSeconds      int64 `json:"ttl_seconds"`
	IntervalSeconds int64 `json:"interval_seconds"`
}

type retentionDocument struct {
	Audit             policyDocument `json:"audit"`
	ScriptRuns        policyDocument `json:"script_runs"`
	LoadJobRuns       policyDocument `json:"load_job_runs"`
	LoadJobRunErrors  policyDocument `json:"load_job_run_errors"`
	HTTPClientHistory policyDocument `json:"http_client_history"`
	GitLabRuns        policyDocument `json:"gitlab_runs"`
}

type sshDocument struct {
	ConnectTimeoutSeconds int64 `json:"connect_timeout_seconds"`
	IdleTimeoutSeconds    int64 `json:"idle_timeout_seconds"`
	MaxSessionsPerUser    int   `json:"max_sessions_per_user"`
	MaxUploadBytes        int64 `json:"max_upload_bytes"`
}

type chatDocument struct {
	MaxFileBytes             int64 `json:"max_file_bytes"`
	MaxAttachmentsPerMessage int   `json:"max_attachments_per_message"`
	UserQuotaBytes           int64 `json:"user_quota_bytes"`
	PendingTTLSeconds        int64 `json:"pending_ttl_seconds"`
}

func newDocument(settings domainsettings.Settings) document {
	return document{
		Generation: generationDocument{
			SmoothStart:       settings.Generation.SmoothStart,
			RampUpSeconds:     int64(settings.Generation.RampUp / time.Second),
			AdaptivePacing:    settings.Generation.AdaptivePacing,
			LeaseTTLSeconds:   int64(settings.Generation.LeaseTTL / time.Second),
			LeaseRenewSeconds: int64(settings.Generation.LeaseRenew / time.Second),
		},
		Retention: retentionDocument{
			Audit:             newPolicyDocument(settings.Retention.Audit),
			ScriptRuns:        newPolicyDocument(settings.Retention.ScriptRuns),
			LoadJobRuns:       newPolicyDocument(settings.Retention.LoadJobRuns),
			LoadJobRunErrors:  newPolicyDocument(settings.Retention.LoadJobRunErrors),
			HTTPClientHistory: newPolicyDocument(settings.Retention.HTTPClientHistory),
			GitLabRuns:        newPolicyDocument(settings.Retention.GitLabRuns),
		},
		SSH: sshDocument{
			ConnectTimeoutSeconds: int64(settings.SSH.ConnectTimeout / time.Second),
			IdleTimeoutSeconds:    int64(settings.SSH.IdleTimeout / time.Second),
			MaxSessionsPerUser:    settings.SSH.MaxSessionsPerUser,
			MaxUploadBytes:        settings.SSH.MaxUploadBytes,
		},
		Chat: chatDocument{
			MaxFileBytes:             settings.Chat.MaxFileBytes,
			MaxAttachmentsPerMessage: settings.Chat.MaxPerMessage,
			UserQuotaBytes:           settings.Chat.UserQuotaBytes,
			PendingTTLSeconds:        int64(settings.Chat.PendingTTL / time.Second),
		},
	}
}

func newPolicyDocument(policy cleanup.Policy) policyDocument {
	return policyDocument{
		TTLSeconds:      int64(policy.TTL / time.Second),
		IntervalSeconds: int64(policy.Interval / time.Second),
	}
}

func decodePolicy(doc policyDocument) cleanup.Policy {
	return cleanup.Policy{
		TTL:      time.Duration(doc.TTLSeconds) * time.Second,
		Interval: time.Duration(doc.IntervalSeconds) * time.Second,
	}
}

func decode(payload []byte) (domainsettings.Settings, error) {
	doc := newDocument(domainsettings.Defaults())
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &doc); err != nil {
			return domainsettings.Settings{}, domain.Internal(err)
		}
	}
	return domainsettings.Settings{
		Generation: domainsettings.Generation{
			SmoothStart:    doc.Generation.SmoothStart,
			RampUp:         time.Duration(doc.Generation.RampUpSeconds) * time.Second,
			AdaptivePacing: doc.Generation.AdaptivePacing,
			LeaseTTL:       time.Duration(doc.Generation.LeaseTTLSeconds) * time.Second,
			LeaseRenew:     time.Duration(doc.Generation.LeaseRenewSeconds) * time.Second,
		},
		Retention: domainsettings.Retention{
			Audit:             decodePolicy(doc.Retention.Audit),
			ScriptRuns:        decodePolicy(doc.Retention.ScriptRuns),
			LoadJobRuns:       decodePolicy(doc.Retention.LoadJobRuns),
			LoadJobRunErrors:  decodePolicy(doc.Retention.LoadJobRunErrors),
			HTTPClientHistory: decodePolicy(doc.Retention.HTTPClientHistory),
			GitLabRuns:        decodePolicy(doc.Retention.GitLabRuns),
		},
		SSH: domainsettings.SSH{
			ConnectTimeout:     time.Duration(doc.SSH.ConnectTimeoutSeconds) * time.Second,
			IdleTimeout:        time.Duration(doc.SSH.IdleTimeoutSeconds) * time.Second,
			MaxSessionsPerUser: doc.SSH.MaxSessionsPerUser,
			MaxUploadBytes:     doc.SSH.MaxUploadBytes,
		},
		Chat: domainsettings.Chat{
			MaxFileBytes:   doc.Chat.MaxFileBytes,
			MaxPerMessage:  doc.Chat.MaxAttachmentsPerMessage,
			UserQuotaBytes: doc.Chat.UserQuotaBytes,
			PendingTTL:     time.Duration(doc.Chat.PendingTTLSeconds) * time.Second,
		},
	}, nil
}
