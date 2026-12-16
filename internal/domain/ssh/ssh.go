package ssh

import (
	"strings"
	"time"

	"epsgen/internal/domain"
)

const (
	DefaultPort     = 22
	MaxNameLength   = 200
	MaxHostBytes    = 64 << 10
	MaxFilesBytes   = 16 << 10
	MaxOpenBytes    = 4 << 10
	MaxEditBytes    = 2 << 20
	MonitorTimeout  = 8 * time.Second
	ReapInterval    = time.Minute
	TerminalBuffer  = 256
	TerminalFrame   = 1 << 20
	TerminalPing    = 30 * time.Second
	TerminalTimeout = 10 * time.Second
)

type Host struct {
	ID        int64
	OwnerID   int64
	Name      string
	Host      string
	Port      int
	Username  string
	Password  *string
	HasSecret bool
	SortOrder int
	CreatedAt time.Time
	UpdatedAt time.Time
}

type KnownHost struct {
	ID          int64
	OwnerID     int64
	Host        string
	Port        int
	KeyType     string
	Fingerprint string
	CreatedAt   time.Time
}

var (
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"encryption keyring is not configured, SSH host storage is disabled")
	ErrProfileUnavailable = domain.New(domain.KindUnavailable, "profile_unavailable",
		"per-user SSH host storage requires authentication and a configured database")
	ErrPasswordMissing = domain.New(domain.KindInvalid, "ssh_password_missing",
		"this host has no stored password")
	ErrPasswordUndecryptable = domain.New(domain.KindUnavailable, "ssh_password_undecryptable",
		"the stored password cannot be decrypted with the current key, save it again")
	ErrAuthFailed = domain.New(domain.KindForbidden, "ssh_auth_failed",
		"the server rejected the stored credentials")
	ErrSessionNotFound = domain.New(domain.KindNotFound, "not_found", "session not found")
	ErrFileNotText     = domain.New(domain.KindInvalid, "ssh_file_not_text",
		"the file is not UTF-8 text and cannot be opened in the editor")
	ErrFileChanged = domain.New(domain.KindConflict, "ssh_file_changed",
		"the file changed on the remote host since it was opened")
)

func NameConflict(name string) *domain.Error {
	return domain.New(domain.KindConflict, "name_conflict", "an SSH host named "+name+" already exists")
}

func New(host Host) (Host, error) {
	host.Name = strings.TrimSpace(host.Name)
	host.Host = strings.TrimSpace(host.Host)
	host.Username = strings.TrimSpace(host.Username)
	if host.Name == "" {
		return Host{}, domain.Invalid("name is required")
	}
	if len(host.Name) > MaxNameLength {
		return Host{}, domain.Invalid("name is too long")
	}
	if host.Host == "" {
		return Host{}, domain.Invalid("host is required")
	}
	if host.Username == "" {
		return Host{}, domain.Invalid("username is required")
	}
	if host.Port == 0 {
		host.Port = DefaultPort
	}
	if host.Port < 1 || host.Port > 65535 {
		return Host{}, domain.Invalid("port must be between 1 and 65535")
	}
	return host, nil
}
