package settings

import (
	"time"

	"epsgen/internal/cleanup"
	"epsgen/internal/config"
	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	domainchat "epsgen/internal/domain/chat"
	domaingitlab "epsgen/internal/domain/gitlab"
	domainhttpclient "epsgen/internal/domain/httpclient"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/executor"
)

const MaxRequestBytes = 32 << 10

const (
	MinRetentionTTL    = time.Hour
	MaxRetentionTTL    = 365 * 24 * time.Hour
	MinCleanupInterval = time.Minute
	MaxCleanupInterval = 24 * time.Hour

	MinSSHConnectTimeout  = time.Second
	MaxSSHConnectTimeout  = 5 * time.Minute
	MinSSHIdleTimeout     = time.Minute
	MaxSSHIdleTimeout     = 24 * time.Hour
	MinSSHSessionsPerUser = 1
	MaxSSHSessionsPerUser = 1000
	MaxSSHUploadBytes     = 1 << 40

	MinChatMaxFileBytes   = 1 << 10
	MaxChatMaxFileBytes   = 1 << 30
	MinChatMaxPerMessage  = 1
	MaxChatMaxPerMessage  = 20
	MinChatUserQuotaBytes = 1 << 20
	MaxChatUserQuotaBytes = 1 << 40

	MinGenerationRampUp = time.Second
	MaxGenerationRampUp = time.Hour

	MinLeaseTTL      = executor.MinLeaseTTL
	MaxLeaseTTL      = executor.MaxLeaseTTL
	MinLeaseRenew    = executor.MinLeaseRenew
	MaxLeaseRenew    = executor.MaxLeaseRenew
	MinLeaseRenewals = 3
)

type Settings struct {
	Generation      Generation
	Retention       Retention
	SSH             SSH
	Chat            Chat
	UpdatedAt       time.Time
	UpdatedBy       string
	UpdatedByUserID int64
}

type Generation struct {
	SmoothStart    bool
	RampUp         time.Duration
	AdaptivePacing bool
	LeaseTTL       time.Duration
	LeaseRenew     time.Duration
}

type Retention struct {
	Audit             cleanup.Policy
	ScriptRuns        cleanup.Policy
	LoadJobRuns       cleanup.Policy
	LoadJobRunErrors  cleanup.Policy
	HTTPClientHistory cleanup.Policy
	GitLabRuns        cleanup.Policy
}

type SSH struct {
	ConnectTimeout     time.Duration
	IdleTimeout        time.Duration
	MaxSessionsPerUser int
	MaxUploadBytes     int64
}

type Chat struct {
	MaxFileBytes   int64
	MaxPerMessage  int
	UserQuotaBytes int64
	PendingTTL     time.Duration
}

func (c Chat) Limits() domainchat.Limits {
	return domainchat.Limits{
		MaxFileBytes:   c.MaxFileBytes,
		MaxPerMessage:  c.MaxPerMessage,
		UserQuotaBytes: c.UserQuotaBytes,
		PendingTTL:     c.PendingTTL,
	}
}

func Defaults() Settings {
	return Settings{
		Generation: Generation{
			SmoothStart:    true,
			RampUp:         config.DefaultGenerationRampUp,
			AdaptivePacing: true,
			LeaseTTL:       executor.DefaultLeaseTTL,
			LeaseRenew:     executor.DefaultLeaseRenew,
		},
		Retention: Retention{
			Audit: cleanup.Policy{
				TTL:      domainaudit.Retention,
				Interval: domainaudit.CleanupInterval,
			},
			ScriptRuns: cleanup.Policy{
				TTL:      domainscript.RunRetention,
				Interval: domainscript.RunCleanupPeriod,
			},
			LoadJobRuns: cleanup.Policy{
				TTL:      domainloadjob.RunRetention,
				Interval: domainloadjob.RunCleanupInterval,
			},
			LoadJobRunErrors: cleanup.Policy{
				TTL:      domainloadjob.RunErrorRetention,
				Interval: domainloadjob.RunCleanupInterval,
			},
			HTTPClientHistory: cleanup.Policy{
				TTL:      domainhttpclient.HistoryRetention,
				Interval: domainhttpclient.HistoryCleanup,
			},
			GitLabRuns: cleanup.Policy{
				TTL:      domaingitlab.RunRetention,
				Interval: domaingitlab.RunCleanupInterval,
			},
		},
		SSH: SSH{
			ConnectTimeout:     config.DefaultSSHConnectTimeout,
			IdleTimeout:        config.DefaultSSHIdleTimeout,
			MaxSessionsPerUser: config.DefaultSSHMaxSessionsPerUser,
			MaxUploadBytes:     config.DefaultSSHMaxUploadBytes,
		},
		Chat: Chat{
			MaxFileBytes:   domainchat.DefaultMaxFileBytes,
			MaxPerMessage:  domainchat.DefaultMaxPerMessage,
			UserQuotaBytes: domainchat.DefaultUserQuotaBytes,
			PendingTTL:     domainchat.DefaultPendingTTL,
		},
	}
}

func (s Settings) Policies() []NamedPolicy {
	return []NamedPolicy{
		{Name: "audit", Policy: s.Retention.Audit},
		{Name: "script_runs", Policy: s.Retention.ScriptRuns},
		{Name: "load_job_runs", Policy: s.Retention.LoadJobRuns},
		{Name: "load_job_run_errors", Policy: s.Retention.LoadJobRunErrors},
		{Name: "http_client_history", Policy: s.Retention.HTTPClientHistory},
		{Name: "gitlab_runs", Policy: s.Retention.GitLabRuns},
	}
}

type NamedPolicy struct {
	Name   string
	Policy cleanup.Policy
}

func (s Settings) Validated() (Settings, error) {
	if s.Generation.RampUp < MinGenerationRampUp || s.Generation.RampUp > MaxGenerationRampUp {
		return Settings{}, InvalidDurationRange("generation.ramp_up", MinGenerationRampUp, MaxGenerationRampUp)
	}
	if s.Generation.LeaseTTL < MinLeaseTTL || s.Generation.LeaseTTL > MaxLeaseTTL {
		return Settings{}, InvalidDurationRange("generation.lease_ttl", MinLeaseTTL, MaxLeaseTTL)
	}
	if s.Generation.LeaseRenew < MinLeaseRenew || s.Generation.LeaseRenew > MaxLeaseRenew {
		return Settings{}, InvalidDurationRange("generation.lease_renew", MinLeaseRenew, MaxLeaseRenew)
	}
	if s.Generation.LeaseTTL < MinLeaseRenewals*s.Generation.LeaseRenew {
		return Settings{}, domain.Invalid("generation.lease_ttl: аренда должна вмещать хотя бы %d продления, то есть быть не короче %s",
			MinLeaseRenewals, MinLeaseRenewals*s.Generation.LeaseRenew)
	}
	for _, item := range s.Policies() {
		if err := validatePolicy(item); err != nil {
			return Settings{}, err
		}
	}
	if s.SSH.ConnectTimeout < MinSSHConnectTimeout || s.SSH.ConnectTimeout > MaxSSHConnectTimeout {
		return Settings{}, InvalidDurationRange("ssh.connect_timeout", MinSSHConnectTimeout, MaxSSHConnectTimeout)
	}
	if s.SSH.IdleTimeout < MinSSHIdleTimeout || s.SSH.IdleTimeout > MaxSSHIdleTimeout {
		return Settings{}, InvalidDurationRange("ssh.idle_timeout", MinSSHIdleTimeout, MaxSSHIdleTimeout)
	}
	if s.SSH.MaxSessionsPerUser < MinSSHSessionsPerUser || s.SSH.MaxSessionsPerUser > MaxSSHSessionsPerUser {
		return Settings{}, InvalidRange("ssh.max_sessions_per_user", MinSSHSessionsPerUser, MaxSSHSessionsPerUser)
	}
	if s.SSH.MaxUploadBytes < 0 || s.SSH.MaxUploadBytes > MaxSSHUploadBytes {
		return Settings{}, InvalidRange("ssh.max_upload_bytes", 0, MaxSSHUploadBytes)
	}
	if s.Chat.MaxFileBytes < MinChatMaxFileBytes || s.Chat.MaxFileBytes > MaxChatMaxFileBytes {
		return Settings{}, InvalidRange("chat.max_file_bytes", MinChatMaxFileBytes, MaxChatMaxFileBytes)
	}
	if s.Chat.MaxPerMessage < MinChatMaxPerMessage || s.Chat.MaxPerMessage > MaxChatMaxPerMessage {
		return Settings{}, InvalidRange("chat.max_attachments_per_message", MinChatMaxPerMessage, MaxChatMaxPerMessage)
	}
	if s.Chat.UserQuotaBytes < MinChatUserQuotaBytes || s.Chat.UserQuotaBytes > MaxChatUserQuotaBytes {
		return Settings{}, InvalidRange("chat.user_quota_bytes", MinChatUserQuotaBytes, MaxChatUserQuotaBytes)
	}
	if s.Chat.PendingTTL < domainchat.MinPendingTTL || s.Chat.PendingTTL > domainchat.MaxPendingTTL {
		return Settings{}, InvalidDurationRange("chat.pending_ttl", domainchat.MinPendingTTL, domainchat.MaxPendingTTL)
	}
	return s, nil
}

func (s Settings) EffectiveRampUp() time.Duration {
	if !s.Generation.SmoothStart {
		return 0
	}
	return s.Generation.RampUp
}

func validatePolicy(item NamedPolicy) error {
	if item.Policy.TTL < MinRetentionTTL || item.Policy.TTL > MaxRetentionTTL {
		return InvalidDurationRange("retention."+item.Name+".ttl", MinRetentionTTL, MaxRetentionTTL)
	}
	if item.Policy.Interval < MinCleanupInterval || item.Policy.Interval > MaxCleanupInterval {
		return InvalidDurationRange("retention."+item.Name+".interval", MinCleanupInterval, MaxCleanupInterval)
	}
	return nil
}

func InvalidRange(field string, min int64, max int64) error {
	return domain.Invalid("%s: допустимо значение от %d до %d", field, min, max)
}

func InvalidDurationRange(field string, min time.Duration, max time.Duration) error {
	return domain.Invalid("%s: допустимо значение от %s до %s", field, min, max)
}
