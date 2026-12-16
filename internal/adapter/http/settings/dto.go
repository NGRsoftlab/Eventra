package settings

import (
	"time"

	"epsgen/internal/cleanup"
	domainsettings "epsgen/internal/domain/settings"
)

type PolicyView struct {
	TTLSeconds      int64 `json:"ttl_seconds"`
	IntervalSeconds int64 `json:"interval_seconds"`
}

type GenerationView struct {
	SmoothStart       bool  `json:"smooth_start"`
	RampUpSeconds     int64 `json:"ramp_up_seconds"`
	AdaptivePacing    bool  `json:"adaptive_pacing"`
	LeaseTTLSeconds   int64 `json:"lease_ttl_seconds"`
	LeaseRenewSeconds int64 `json:"lease_renew_seconds"`
}

type RetentionView struct {
	Audit             PolicyView `json:"audit"`
	ScriptRuns        PolicyView `json:"script_runs"`
	LoadJobRuns       PolicyView `json:"load_job_runs"`
	LoadJobRunErrors  PolicyView `json:"load_job_run_errors"`
	HTTPClientHistory PolicyView `json:"http_client_history"`
	GitLabRuns        PolicyView `json:"gitlab_runs"`
}

type SSHView struct {
	ConnectTimeoutSeconds int64 `json:"connect_timeout_seconds"`
	IdleTimeoutSeconds    int64 `json:"idle_timeout_seconds"`
	MaxSessionsPerUser    int   `json:"max_sessions_per_user"`
	MaxUploadBytes        int64 `json:"max_upload_bytes"`
}

type ChatView struct {
	MaxFileBytes             int64 `json:"max_file_bytes"`
	MaxAttachmentsPerMessage int   `json:"max_attachments_per_message"`
	UserQuotaBytes           int64 `json:"user_quota_bytes"`
	PendingTTLSeconds        int64 `json:"pending_ttl_seconds"`
}

type SettingsView struct {
	Generation GenerationView `json:"generation"`
	Retention  RetentionView  `json:"retention"`
	SSH        SSHView        `json:"ssh"`
	Chat       ChatView       `json:"chat"`
	UpdatedAt  string         `json:"updated_at,omitempty"`
	UpdatedBy  string         `json:"updated_by,omitempty"`
}

type SettingsResponse struct {
	Settings SettingsView `json:"settings"`
	Defaults SettingsView `json:"defaults"`
}

func settingsView(settings domainsettings.Settings) SettingsView {
	view := SettingsView{
		Generation: GenerationView{
			SmoothStart:       settings.Generation.SmoothStart,
			RampUpSeconds:     seconds(settings.Generation.RampUp),
			AdaptivePacing:    settings.Generation.AdaptivePacing,
			LeaseTTLSeconds:   seconds(settings.Generation.LeaseTTL),
			LeaseRenewSeconds: seconds(settings.Generation.LeaseRenew),
		},
		Retention: RetentionView{
			Audit:             policyView(settings.Retention.Audit),
			ScriptRuns:        policyView(settings.Retention.ScriptRuns),
			LoadJobRuns:       policyView(settings.Retention.LoadJobRuns),
			LoadJobRunErrors:  policyView(settings.Retention.LoadJobRunErrors),
			HTTPClientHistory: policyView(settings.Retention.HTTPClientHistory),
			GitLabRuns:        policyView(settings.Retention.GitLabRuns),
		},
		SSH: SSHView{
			ConnectTimeoutSeconds: seconds(settings.SSH.ConnectTimeout),
			IdleTimeoutSeconds:    seconds(settings.SSH.IdleTimeout),
			MaxSessionsPerUser:    settings.SSH.MaxSessionsPerUser,
			MaxUploadBytes:        settings.SSH.MaxUploadBytes,
		},
		Chat: ChatView{
			MaxFileBytes:             settings.Chat.MaxFileBytes,
			MaxAttachmentsPerMessage: settings.Chat.MaxPerMessage,
			UserQuotaBytes:           settings.Chat.UserQuotaBytes,
			PendingTTLSeconds:        seconds(settings.Chat.PendingTTL),
		},
		UpdatedBy: settings.UpdatedBy,
	}
	if !settings.UpdatedAt.IsZero() {
		view.UpdatedAt = settings.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return view
}

func policyView(policy cleanup.Policy) PolicyView {
	return PolicyView{
		TTLSeconds:      seconds(policy.TTL),
		IntervalSeconds: seconds(policy.Interval),
	}
}

func seconds(value time.Duration) int64 {
	return int64(value / time.Second)
}

func settingsFromView(view SettingsView) domainsettings.Settings {
	return domainsettings.Settings{
		Generation: domainsettings.Generation{
			SmoothStart:    view.Generation.SmoothStart,
			RampUp:         duration(view.Generation.RampUpSeconds),
			AdaptivePacing: view.Generation.AdaptivePacing,
			LeaseTTL:       duration(view.Generation.LeaseTTLSeconds),
			LeaseRenew:     duration(view.Generation.LeaseRenewSeconds),
		},
		Retention: domainsettings.Retention{
			Audit:             policyFromView(view.Retention.Audit),
			ScriptRuns:        policyFromView(view.Retention.ScriptRuns),
			LoadJobRuns:       policyFromView(view.Retention.LoadJobRuns),
			LoadJobRunErrors:  policyFromView(view.Retention.LoadJobRunErrors),
			HTTPClientHistory: policyFromView(view.Retention.HTTPClientHistory),
			GitLabRuns:        policyFromView(view.Retention.GitLabRuns),
		},
		SSH: domainsettings.SSH{
			ConnectTimeout:     duration(view.SSH.ConnectTimeoutSeconds),
			IdleTimeout:        duration(view.SSH.IdleTimeoutSeconds),
			MaxSessionsPerUser: view.SSH.MaxSessionsPerUser,
			MaxUploadBytes:     view.SSH.MaxUploadBytes,
		},
		Chat: domainsettings.Chat{
			MaxFileBytes:   view.Chat.MaxFileBytes,
			MaxPerMessage:  view.Chat.MaxAttachmentsPerMessage,
			UserQuotaBytes: view.Chat.UserQuotaBytes,
			PendingTTL:     duration(view.Chat.PendingTTLSeconds),
		},
	}
}

func policyFromView(view PolicyView) cleanup.Policy {
	return cleanup.Policy{
		TTL:      duration(view.TTLSeconds),
		Interval: duration(view.IntervalSeconds),
	}
}

func duration(value int64) time.Duration {
	return time.Duration(value) * time.Second
}
