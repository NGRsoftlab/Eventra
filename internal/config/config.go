package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultShutdownTimeout       = 5 * time.Second
	DefaultSSHConnectTimeout     = 10 * time.Second
	DefaultSSHMaxSessionsPerUser = 10
	DefaultSSHIdleTimeout        = 30 * time.Minute
	DefaultSSHMaxUploadBytes     = 0
	ScriptShutdownTimeout        = 15 * time.Second

	DefaultGitLabRequestTimeout = 30 * time.Second
	GitLabShutdownTimeout       = 20 * time.Second

	DefaultGenerationRampUp = 3 * time.Second

	UDPOversizeAllow    = "allow"
	UDPOversizeError    = "error"
	UDPOversizeTruncate = "truncate"
	MaxUDPPayloadBytes  = 65507

	DefaultGeneratorGOGC = 400
)

type Config struct {
	API          APIConfig          `json:"api"`
	Generator    GeneratorConfig    `json:"generator"`
	ScriptRunner ScriptRunnerConfig `json:"script_runner"`
	ServicePKI   ServicePKIConfig   `json:"service_pki"`
	Uplink       UplinkConfig       `json:"agent"`
}

type UplinkConfig struct {
	BindAddr  string   `json:"bind_addr"`
	PublicURL string   `json:"public_url,omitempty"`
	Addresses []string `json:"addresses,omitempty"`

	GeneratorCertFile    string `json:"generator_cert_file,omitempty"`
	ScriptRunnerCertFile string `json:"script_runner_cert_file,omitempty"`
}

func (a UplinkConfig) Enabled() bool {
	return strings.TrimSpace(a.BindAddr) != ""
}

type GeneratorConfig struct {
	ConsoleURL     string           `json:"console_url,omitempty"`
	BinaryPath     string           `json:"binary_path"`
	GOGC           int              `json:"gogc,omitempty"`
	TLS            ServiceTLSConfig `json:"tls"`
	WireInterfaces []string         `json:"wire_interfaces,omitempty"`
}

type ScriptRunnerConfig struct {
	ConsoleURL string           `json:"console_url,omitempty"`
	BinaryPath string           `json:"binary_path"`
	TLS        ServiceTLSConfig `json:"tls"`
}

type ServiceTLSConfig struct {
	CAFile     string `json:"ca_file,omitempty"`
	CertFile   string `json:"cert_file,omitempty"`
	KeyFile    string `json:"key_file,omitempty"`
	ServerName string `json:"server_name,omitempty"`
}

func (c ServiceTLSConfig) Enabled() bool {
	return strings.TrimSpace(c.CAFile) != "" || strings.TrimSpace(c.CertFile) != "" ||
		strings.TrimSpace(c.KeyFile) != ""
}

func (c ServiceTLSConfig) Validate() error {
	if !c.Enabled() {
		return nil
	}
	if strings.TrimSpace(c.CAFile) == "" || strings.TrimSpace(c.CertFile) == "" ||
		strings.TrimSpace(c.KeyFile) == "" {
		return fmt.Errorf("service mTLS requires ca_file, cert_file and key_file")
	}
	return nil
}

type ServicePKIConfig struct {
	CACertFile string `json:"ca_cert_file"`
	CAKeyFile  string `json:"ca_key_file"`
}

func (c ServicePKIConfig) Enabled() bool {
	return strings.TrimSpace(c.CACertFile) != "" || strings.TrimSpace(c.CAKeyFile) != ""
}

func (c ServicePKIConfig) Validate() error {
	if !c.Enabled() {
		return nil
	}
	if strings.TrimSpace(c.CACertFile) == "" || strings.TrimSpace(c.CAKeyFile) == "" {
		return fmt.Errorf("service PKI requires ca_cert_file and ca_key_file")
	}
	return nil
}

type APIConfig struct {
	ListenAddr          string          `json:"listen_addr"`
	CORSAllowedOrigins  []string        `json:"cors_allowed_origins"`
	CORSAllowCredential bool            `json:"cors_allow_credentials"`
	Auth                AuthConfig      `json:"auth"`
	TLS                 ServerTLSConfig `json:"tls"`
	SSH                 SSHConfig       `json:"ssh"`
	GitLab              GitLabConfig    `json:"gitlab"`
	Update              UpdateConfig    `json:"update"`
}

type UpdateConfig struct {
	FeedURL       string        `json:"feed_url"`
	UpdaterSocket string        `json:"updater_socket"`
	CheckInterval time.Duration `json:"check_interval"`
}

type SSHConfig struct {
	ConnectTimeout     time.Duration `json:"connect_timeout"`
	MaxSessionsPerUser int           `json:"max_sessions_per_user"`
	IdleTimeout        time.Duration `json:"idle_timeout"`
	MaxUploadBytes     int64         `json:"max_upload_bytes"`
}

type GitLabConfig struct {
	RequestTimeout time.Duration `json:"request_timeout"`
}

type AuthConfig struct {
	CookieName          string        `json:"cookie_name"`
	SessionTTL          time.Duration `json:"session_ttl"`
	SystemAdminUsername string        `json:"system_admin_username"`
}

type ServerTLSConfig struct {
	Enabled  bool   `json:"enabled"`
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

type TargetConfig struct {
	Name        string         `json:"name"`
	Protocol    string         `json:"protocol"`
	Target      string         `json:"target"`
	Transport   string         `json:"transport"`
	SourcePort  int            `json:"source_port"`
	RatePerSec  int            `json:"rate_per_sec"`
	SendTimeout time.Duration  `json:"-"`
	Duration    Duration       `json:"duration" swaggertype:"string" example:"1m"`
	TLS         TLSConfig      `json:"tls"`
	NetFlow     NetFlowConfig  `json:"netflow"`
	UDP         UDPConfig      `json:"udp,omitempty"`
	Raw         RawConfig      `json:"raw,omitempty"`
	Syslog      SyslogConfig   `json:"syslog,omitempty"`
	JDBC        JDBCConfig     `json:"jdbc,omitempty"`
	HTTP        HTTPConfig     `json:"http,omitempty"`
	Kafka       KafkaConfig    `json:"kafka,omitempty"`
	SNMP        SNMPConfig     `json:"snmp,omitempty"`
	Beats       BeatsConfig    `json:"beats,omitempty"`
	Wire        WireConfig     `json:"wire,omitempty"`
	WireLoad    WireLoadConfig `json:"wire_load,omitempty"`
}

type TLSConfig struct {
	Enabled            bool   `json:"enabled"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
	ServerName         string `json:"server_name"`
	CACertPEM          string `json:"ca_cert_pem,omitempty"`
	ClientCertPEM      string `json:"client_cert_pem,omitempty"`
	ClientKeyPEM       string `json:"client_key_pem,omitempty"`
}

func (c TLSConfig) IsZero() bool {
	return !c.Enabled && !c.InsecureSkipVerify && c.ServerName == "" &&
		c.CACertPEM == "" && c.ClientCertPEM == "" && c.ClientKeyPEM == ""
}

func (c TLSConfig) HasClientCertificate() bool {
	return strings.TrimSpace(c.ClientCertPEM) != "" || strings.TrimSpace(c.ClientKeyPEM) != ""
}

func (c TLSConfig) HasMaterial() bool {
	return strings.TrimSpace(c.CACertPEM) != "" || c.HasClientCertificate()
}

type PlaceholderCacheConfig struct {
	Mode     string `json:"mode"`
	PoolSize int    `json:"pool_size"`
}

type NetFlowConfig struct {
	Version          int      `json:"version"`
	EngineType       uint8    `json:"engine_type"`
	EngineID         uint8    `json:"engine_id"`
	SamplingInterval uint16   `json:"sampling_interval"`
	TemplateID       uint16   `json:"template_id"`
	TemplateInterval int      `json:"template_interval"`
	SrcSubnets       []string `json:"src_subnets,omitempty"`
	DstSubnets       []string `json:"dst_subnets,omitempty"`
	DstPorts         []uint16 `json:"dst_ports,omitempty"`
	Protocols        []string `json:"protocols,omitempty"`
}

func (c NetFlowConfig) HasFlowFilters() bool {
	return len(c.SrcSubnets) > 0 || len(c.DstSubnets) > 0 || len(c.DstPorts) > 0 || len(c.Protocols) > 0
}

type UDPConfig struct {
	MaxPayloadBytes int    `json:"max_payload_bytes,omitempty"`
	OversizePolicy  string `json:"oversize_policy,omitempty"`
}

func (c UDPConfig) IsZero() bool {
	return c == UDPConfig{}
}

func NormalizeUDPConfig(udp *UDPConfig) error {
	if udp == nil {
		return nil
	}
	if udp.MaxPayloadBytes < 0 || udp.MaxPayloadBytes > MaxUDPPayloadBytes {
		return fmt.Errorf("udp max payload bytes must be between 1 and %d, or 0 to disable", MaxUDPPayloadBytes)
	}
	policy := strings.TrimSpace(strings.ToLower(udp.OversizePolicy))
	if udp.MaxPayloadBytes == 0 {
		if policy != "" && policy != UDPOversizeAllow {
			return fmt.Errorf("udp max payload bytes is required for %s policy", policy)
		}
		*udp = UDPConfig{}
		return nil
	}
	if policy == "" {
		policy = UDPOversizeError
	}
	switch policy {
	case UDPOversizeAllow, UDPOversizeError, UDPOversizeTruncate:
		udp.OversizePolicy = policy
		return nil
	default:
		return fmt.Errorf("udp oversize policy must be allow, error or truncate, got %q", udp.OversizePolicy)
	}
}

type RawConfig struct {
	Encoding string `json:"encoding,omitempty"`
	Codec    string `json:"codec,omitempty"`
}

type SyslogConfig struct {
	Framing string `json:"framing,omitempty"`
}

func (c SyslogConfig) IsZero() bool {
	return c.Framing == ""
}

type JDBCConfig struct {
	Driver       string `json:"driver,omitempty"`
	Host         string `json:"host,omitempty"`
	Port         int    `json:"port,omitempty"`
	Database     string `json:"database,omitempty"`
	Table        string `json:"table,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	SSLMode      string `json:"sslmode,omitempty"`
	MaxOpenConns int    `json:"max_open_conns,omitempty"`
	MaxIdleConns int    `json:"max_idle_conns,omitempty"`
}
type HTTPConfig struct {
	Scheme             string            `json:"scheme,omitempty"`
	Method             string            `json:"method,omitempty"`
	Path               string            `json:"path,omitempty"`
	Query              map[string]string `json:"query,omitempty"`
	Headers            map[string]string `json:"headers,omitempty"`
	FollowRedirects    bool              `json:"follow_redirects,omitempty"`
	InsecureSkipVerify bool              `json:"insecure_skip_verify,omitempty"`
	TimeoutMS          int               `json:"timeout_ms,omitempty"`
}

const (
	WireDialectHTTP   = "http"
	WireDialectRaw    = "raw"
	WireDialectSMTP   = "smtp"
	WireDialectDNS    = "dns"
	WireDialectTLS    = "tls"
	WireDialectSSH    = "ssh"
	WireDialectSNMP   = "snmp"
	WireDialectRADIUS = "radius"
	WireDialectDHCP   = "dhcp"
	WireDialectQUIC   = "quic"
	WireDialectMQTT   = "mqtt"
	WireDialectTFTP   = "tftp"
	WireDialectFTP    = "ftp"
	WireDialectIMAP   = "imap"
	WireDialectPOP3   = "pop3"
	WireDialectHTTP2  = "http2"
	WireDialectSIP    = "sip"
	WireDialectLDAP   = "ldap"
	WireDialectKRB5   = "krb5"
	WireDialectSMB2   = "smb2"
	WireDialectRDP    = "rdp"
	WireDialectDCERPC = "dcerpc"
	WireDialectNFS    = "nfs"
	WireDialectIKEv2  = "ikev2"
	WireDefaultPort   = 80
)

var wireDialectPorts = map[string]int{
	WireDialectHTTP:   WireDefaultPort,
	WireDialectRaw:    WireDefaultPort,
	WireDialectSMTP:   25,
	WireDialectDNS:    53,
	WireDialectTLS:    443,
	WireDialectSSH:    22,
	WireDialectSNMP:   161,
	WireDialectRADIUS: 1812,
	WireDialectDHCP:   67,
	WireDialectQUIC:   443,
	WireDialectMQTT:   1883,
	WireDialectTFTP:   69,
	WireDialectFTP:    21,
	WireDialectIMAP:   143,
	WireDialectPOP3:   110,
	WireDialectHTTP2:  80,
	WireDialectSIP:    5060,
	WireDialectLDAP:   389,
	WireDialectKRB5:   88,
	WireDialectSMB2:   445,
	WireDialectRDP:    3389,
	WireDialectDCERPC: 135,
	WireDialectNFS:    2049,
	WireDialectIKEv2:  500,
}

func IsWireDialect(dialect string) bool {
	_, ok := wireDialectPorts[dialect]
	return ok
}

func WireDialectPort(dialect string) int {
	if port, ok := wireDialectPorts[dialect]; ok {
		return port
	}
	return WireDefaultPort
}

type WireConfig struct {
	Interface     string   `json:"interface,omitempty"`
	Dialect       string   `json:"dialect,omitempty"`
	ClientSubnets []string `json:"client_subnets,omitempty"`
	GatewayMAC    string   `json:"gateway_mac,omitempty"`
	VLAN          uint16   `json:"vlan,omitempty"`
	MSS           int      `json:"mss,omitempty"`
}

func (c WireConfig) IsZero() bool {
	return c.Interface == "" && c.Dialect == "" && len(c.ClientSubnets) == 0 && c.GatewayMAC == "" && c.VLAN == 0 && c.MSS == 0
}

const (
	WireLoadProfileIMIX  = "imix"
	WireLoadProfileFixed = "fixed"
	WireLoadProfileSYN   = "syn"
	WireLoadProfileICMP  = "icmp"
)

type WireLoadConfig struct {
	Interface string `json:"interface,omitempty"`
	Profile   string `json:"profile,omitempty"`
	FrameSize int    `json:"frame_size,omitempty"`
	Flows     int    `json:"flows,omitempty"`
	SrcIP     string `json:"src_ip,omitempty"`
	DstIP     string `json:"dst_ip,omitempty"`
	DstMAC    string `json:"dst_mac,omitempty"`
	VLAN      uint16 `json:"vlan,omitempty"`
}

func (c WireLoadConfig) IsZero() bool {
	return c.Interface == "" && c.Profile == "" && c.FrameSize == 0 && c.Flows == 0 &&
		c.SrcIP == "" && c.DstIP == "" && c.DstMAC == "" && c.VLAN == 0
}

func IsWireLoadProfile(profile string) bool {
	switch profile {
	case WireLoadProfileIMIX, WireLoadProfileFixed, WireLoadProfileSYN, WireLoadProfileICMP:
		return true
	}
	return false
}

type KafkaConfig struct {
	Broker      string          `json:"broker,omitempty"`
	Topic       string          `json:"topic,omitempty"`
	ClientID    string          `json:"client_id,omitempty"`
	Compression string          `json:"compression,omitempty"`
	Acks        string          `json:"acks,omitempty"`
	BatchBytes  int             `json:"batch_bytes,omitempty"`
	BatchTimeMS int             `json:"batch_time_ms,omitempty"`
	TimeoutMS   int             `json:"timeout_ms,omitempty"`
	Auth        KafkaAuthConfig `json:"auth,omitempty"`
}

type KafkaAuthConfig struct {
	Mode     string `json:"mode,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type BeatsConfig struct {
	Beat      string `json:"beat,omitempty"`
	Version   string `json:"version,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Codec     string `json:"codec,omitempty"`
}

type SNMPConfig struct {
	Version       string `json:"version,omitempty"`
	Community     string `json:"community,omitempty"`
	TrapOID       string `json:"trap_oid,omitempty"`
	MessageOID    string `json:"message_oid,omitempty"`
	EnterpriseOID string `json:"enterprise_oid,omitempty"`
	AgentAddress  string `json:"agent_address,omitempty"`
	TimeoutMS     int    `json:"timeout_ms,omitempty"`
}

type Duration struct {
	time.Duration
}

func Default() *Config {
	cfg := &Config{
		API: APIConfig{
			ListenAddr: ":8080",
			CORSAllowedOrigins: []string{
				"http://localhost:5173",
				"http://localhost:3000",
			},
			Auth: AuthConfig{
				CookieName:          "epsgen_session",
				SessionTTL:          12 * time.Hour,
				SystemAdminUsername: "admin",
			},
			Update: UpdateConfig{
				FeedURL:       "https://api.github.com/repos/NGRsoftlab/Eventra/releases",
				UpdaterSocket: "/run/epsgen/updater.sock",
				CheckInterval: 6 * time.Hour,
			},
		},
	}
	_ = cfg.Validate()
	return cfg
}

func (c *Config) Validate() error {
	if c.API.Auth.CookieName == "" {
		c.API.Auth.CookieName = "epsgen_session"
	}
	if c.API.Auth.SessionTTL <= 0 {
		c.API.Auth.SessionTTL = 12 * time.Hour
	}
	if c.API.Auth.SystemAdminUsername == "" {
		c.API.Auth.SystemAdminUsername = "admin"
	}
	if c.API.SSH.ConnectTimeout <= 0 {
		c.API.SSH.ConnectTimeout = DefaultSSHConnectTimeout
	}
	if c.API.SSH.MaxSessionsPerUser <= 0 {
		c.API.SSH.MaxSessionsPerUser = DefaultSSHMaxSessionsPerUser
	}
	if c.API.SSH.IdleTimeout <= 0 {
		c.API.SSH.IdleTimeout = DefaultSSHIdleTimeout
	}
	if c.API.GitLab.RequestTimeout <= 0 {
		c.API.GitLab.RequestTimeout = DefaultGitLabRequestTimeout
	}
	if strings.TrimSpace(c.API.Update.FeedURL) == "" {
		c.API.Update.FeedURL = "https://api.github.com/repos/NGRsoftlab/Eventra/releases"
	}
	if strings.TrimSpace(c.API.Update.UpdaterSocket) == "" {
		c.API.Update.UpdaterSocket = "/run/epsgen/updater.sock"
	}
	if c.API.Update.CheckInterval <= 0 {
		c.API.Update.CheckInterval = 6 * time.Hour
	}
	if c.Generator.GOGC == 0 {
		c.Generator.GOGC = DefaultGeneratorGOGC
	}
	if err := c.Generator.TLS.Validate(); err != nil {
		return fmt.Errorf("generator: %w", err)
	}
	if strings.TrimSpace(c.ScriptRunner.BinaryPath) == "" {
		c.ScriptRunner.BinaryPath = "/usr/lib/epsgen/epsgen-script-runner"
	}
	if err := c.ScriptRunner.TLS.Validate(); err != nil {
		return fmt.Errorf("script runner: %w", err)
	}
	if err := c.ServicePKI.Validate(); err != nil {
		return err
	}
	if publicURL := strings.TrimSpace(c.Uplink.PublicURL); publicURL != "" {
		if err := ValidateConsoleURL(publicURL); err != nil {
			return fmt.Errorf("EPSGEN_AGENT_PUBLIC_URL: %w", err)
		}
	}
	return nil
}

func ValidateConsoleURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return fmt.Errorf("console url %q must look like https://host[:port]", rawURL)
	}
	return nil
}

func NormalizePlaceholderCache(cache PlaceholderCacheConfig) PlaceholderCacheConfig {
	cache.Mode = strings.TrimSpace(strings.ToLower(cache.Mode))
	switch cache.Mode {
	case "", "unique", "none", "off", "disabled":
		cache.Mode = "unique"
		cache.PoolSize = 0
	case "dynamic":
		cache.Mode = "dynamic"
		if cache.PoolSize <= 0 {
			cache.PoolSize = 50
		}
		if cache.PoolSize < 2 {
			cache.PoolSize = 2
		}
		if cache.PoolSize > 10000 {
			cache.PoolSize = 10000
		}
	default:
		cache.Mode = "unique"
		cache.PoolSize = 0
	}
	return cache
}

func PlaceholderCacheEnabled(cache PlaceholderCacheConfig) bool {
	return NormalizePlaceholderCache(cache).Mode == "dynamic"
}

func (d *Duration) UnmarshalJSON(raw []byte) error {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	value = strings.TrimSpace(strings.ToLower(value))
	switch value {
	case "", "0", "0s", "forever", "infinite", "never", "none":
		d.Duration = 0
		return nil
	}
	parsed, parseErr := time.ParseDuration(value)
	if parseErr != nil {
		return parseErr
	}
	d.Duration = parsed
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	if d.Duration == 0 {
		return json.Marshal("forever")
	}
	return json.Marshal(d.Duration.String())
}
