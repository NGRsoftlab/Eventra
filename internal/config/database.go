package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

func DatabaseURLFromEnv() string {
	return strings.TrimSpace(os.Getenv("EPSGEN_DATABASE_URL"))
}

func ApplyEnv(cfg *Config) {
	if cfg == nil {
		return
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_LISTEN_ADDR")); value != "" {
		cfg.API.ListenAddr = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SYSTEM_ADMIN_USER")); value != "" {
		cfg.API.Auth.SystemAdminUsername = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_AUTH_SESSION_TTL")); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			cfg.API.Auth.SessionTTL = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_UPDATE_FEED_URL")); value != "" {
		cfg.API.Update.FeedURL = strings.TrimRight(value, "/")
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_UPDATER_SOCKET")); value != "" {
		cfg.API.Update.UpdaterSocket = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_UPDATE_CHECK_INTERVAL")); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil && parsed > 0 {
			cfg.API.Update.CheckInterval = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SSH_CONNECT_TIMEOUT")); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			cfg.API.SSH.ConnectTimeout = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SSH_IDLE_TIMEOUT")); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			cfg.API.SSH.IdleTimeout = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SSH_MAX_SESSIONS_PER_USER")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			cfg.API.SSH.MaxSessionsPerUser = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SSH_MAX_UPLOAD_BYTES")); value != "" {
		if parsed, err := strconv.ParseInt(value, 10, 64); err == nil && parsed >= 0 {
			cfg.API.SSH.MaxUploadBytes = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_CORS_ALLOWED_ORIGINS")); value != "" {
		origins := make([]string, 0)
		for _, origin := range strings.Split(value, ",") {
			if trimmed := strings.TrimSpace(origin); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
		if len(origins) > 0 {
			cfg.API.CORSAllowedOrigins = origins
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_GENERATOR_CONSOLE_URL")); value != "" {
		cfg.Generator.ConsoleURL = strings.TrimRight(value, "/")
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_AGENT_BIND")); value != "" {
		cfg.Uplink.BindAddr = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_AGENT_PUBLIC_URL")); value != "" {
		cfg.Uplink.PublicURL = strings.TrimRight(value, "/")
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_AGENT_ADDRESSES")); value != "" {
		cfg.Uplink.Addresses = cfg.Uplink.Addresses[:0]
		for _, address := range strings.Split(value, ",") {
			if trimmed := strings.TrimSpace(address); trimmed != "" {
				cfg.Uplink.Addresses = append(cfg.Uplink.Addresses, trimmed)
			}
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_MTLS_GENERATOR_CERT_FILE")); value != "" {
		cfg.Uplink.GeneratorCertFile = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_MTLS_SCRIPT_RUNNER_CERT_FILE")); value != "" {
		cfg.Uplink.ScriptRunnerCertFile = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_GENERATOR_BINARY")); value != "" {
		cfg.Generator.BinaryPath = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_GENERATOR_GOGC")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed != 0 {
			cfg.Generator.GOGC = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SCRIPT_RUNNER_CONSOLE_URL")); value != "" {
		cfg.ScriptRunner.ConsoleURL = strings.TrimRight(value, "/")
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_SCRIPT_RUNNER_BINARY")); value != "" {
		cfg.ScriptRunner.BinaryPath = value
	}
	applyServiceTLSEnv(&cfg.Generator.TLS, "EPSGEN_GENERATOR_TLS_")
	applyServiceTLSEnv(&cfg.ScriptRunner.TLS, "EPSGEN_SCRIPT_RUNNER_TLS_")
	cfg.ServicePKI.CACertFile = strings.TrimSpace(os.Getenv("EPSGEN_MTLS_CA_FILE"))
	cfg.ServicePKI.CAKeyFile = strings.TrimSpace(os.Getenv("EPSGEN_MTLS_CA_KEY_FILE"))
	if value := strings.TrimSpace(os.Getenv("EPSGEN_TLS_CERT_FILE")); value != "" {
		cfg.API.TLS.CertFile = value
	}
	if value := strings.TrimSpace(os.Getenv("EPSGEN_TLS_KEY_FILE")); value != "" {
		cfg.API.TLS.KeyFile = value
	}
	if cfg.API.TLS.CertFile != "" && cfg.API.TLS.KeyFile != "" {
		cfg.API.TLS.Enabled = true
	}
}

func applyServiceTLSEnv(cfg *ServiceTLSConfig, prefix string) {
	if value := strings.TrimSpace(os.Getenv(prefix + "CA_FILE")); value != "" {
		cfg.CAFile = value
	}
	if value := strings.TrimSpace(os.Getenv(prefix + "CERT_FILE")); value != "" {
		cfg.CertFile = value
	}
	if value := strings.TrimSpace(os.Getenv(prefix + "KEY_FILE")); value != "" {
		cfg.KeyFile = value
	}
	if value := strings.TrimSpace(os.Getenv(prefix + "SERVER_NAME")); value != "" {
		cfg.ServerName = value
	}
}
