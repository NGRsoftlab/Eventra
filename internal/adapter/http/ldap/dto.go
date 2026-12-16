package ldap

import (
	"time"

	domainldap "epsgen/internal/domain/ldap"
)

type SettingsView struct {
	Enabled               bool     `json:"enabled"`
	Domain                string   `json:"domain"`
	Servers               []string `json:"servers"`
	BindDN                string   `json:"bind_dn"`
	HasBindPassword       bool     `json:"has_bind_password"`
	UserBase              string   `json:"user_base"`
	UsernameAttribute     string   `json:"username_attribute"`
	TLS                   string   `json:"tls"`
	InsecureSkipVerify    bool     `json:"insecure_skip_verify"`
	ConnectTimeoutSeconds int64    `json:"connect_timeout_seconds"`
	UpdatedAt             string   `json:"updated_at,omitempty"`
	UpdatedBy             string   `json:"updated_by,omitempty"`
}

type SettingsRequest struct {
	Enabled               bool     `json:"enabled"`
	Domain                string   `json:"domain"`
	Servers               []string `json:"servers"`
	BindDN                string   `json:"bind_dn"`
	BindPassword          string   `json:"bind_password,omitempty"`
	UserBase              string   `json:"user_base"`
	UsernameAttribute     string   `json:"username_attribute"`
	TLS                   string   `json:"tls"`
	InsecureSkipVerify    bool     `json:"insecure_skip_verify"`
	ConnectTimeoutSeconds int64    `json:"connect_timeout_seconds"`
}

type SettingsResponse struct {
	Settings SettingsView `json:"settings"`
	Defaults SettingsView `json:"defaults"`
}

type ProbeResponse struct {
	Server    string `json:"server"`
	Entries   int    `json:"entries"`
	ElapsedMs int64  `json:"elapsed_ms"`
}

func settingsView(settings domainldap.Settings) SettingsView {
	view := SettingsView{
		Enabled:               settings.Enabled,
		Domain:                settings.Domain,
		Servers:               serverList(settings),
		BindDN:                settings.BindDN,
		HasBindPassword:       settings.HasBindPassword,
		UserBase:              settings.UserBase,
		UsernameAttribute:     settings.UsernameAttribute,
		TLS:                   string(settings.TLS),
		InsecureSkipVerify:    settings.InsecureSkipVerify,
		ConnectTimeoutSeconds: int64(settings.ConnectTimeout / time.Second),
		UpdatedBy:             settings.UpdatedBy,
	}
	if !settings.UpdatedAt.IsZero() {
		view.UpdatedAt = settings.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return view
}

func settingsRequest(settings domainldap.Settings) SettingsRequest {
	return SettingsRequest{
		Enabled:               settings.Enabled,
		Domain:                settings.Domain,
		Servers:               serverList(settings),
		BindDN:                settings.BindDN,
		UserBase:              settings.UserBase,
		UsernameAttribute:     settings.UsernameAttribute,
		TLS:                   string(settings.TLS),
		InsecureSkipVerify:    settings.InsecureSkipVerify,
		ConnectTimeoutSeconds: int64(settings.ConnectTimeout / time.Second),
	}
}

func settingsFromRequest(request SettingsRequest) (domainldap.Settings, error) {
	settings := domainldap.Settings{
		Enabled:            request.Enabled,
		Domain:             request.Domain,
		BindDN:             request.BindDN,
		BindPassword:       request.BindPassword,
		UserBase:           request.UserBase,
		UsernameAttribute:  request.UsernameAttribute,
		TLS:                domainldap.TLSMode(request.TLS),
		InsecureSkipVerify: request.InsecureSkipVerify,
		ConnectTimeout:     time.Duration(request.ConnectTimeoutSeconds) * time.Second,
	}
	servers := make([]domainldap.Server, 0, len(request.Servers))
	for _, raw := range request.Servers {
		if raw == "" {
			continue
		}
		server, err := domainldap.ParseServer(raw, settings.DefaultPort())
		if err != nil {
			return domainldap.Settings{}, err
		}
		servers = append(servers, server)
	}
	settings.Servers = servers
	return settings, nil
}

func probeResponse(result domainldap.ProbeResult) ProbeResponse {
	return ProbeResponse{
		Server:    result.Server,
		Entries:   result.Entries,
		ElapsedMs: result.Elapsed.Milliseconds(),
	}
}

func serverList(settings domainldap.Settings) []string {
	servers := make([]string, 0, len(settings.Servers))
	for _, server := range settings.Servers {
		servers = append(servers, server.Address())
	}
	return servers
}
