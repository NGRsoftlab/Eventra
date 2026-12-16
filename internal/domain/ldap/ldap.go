package ldap

import (
	"net"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/domain"
)

const (
	MaxRequestBytes = 16 << 10

	DefaultPort              = 389
	DefaultTLSPort           = 636
	DefaultUsernameAttribute = "sAMAccountName"
	DefaultConnectTimeout    = 5 * time.Second

	MinConnectTimeout = time.Second
	MaxConnectTimeout = 30 * time.Second

	MaxServers     = 8
	MaxFieldLength = 512
	MaxPortNumber  = 65535
)

type TLSMode string

const (
	TLSNone     TLSMode = "none"
	TLSStartTLS TLSMode = "starttls"
	TLSLDAPS    TLSMode = "ldaps"
)

type Server struct {
	Host string
	Port int
}

func (s Server) Address() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
}

func (s Server) String() string {
	return s.Address()
}

type Settings struct {
	Enabled            bool
	Domain             string
	Servers            []Server
	BindDN             string
	BindPassword       string
	HasBindPassword    bool
	UserBase           string
	UsernameAttribute  string
	TLS                TLSMode
	InsecureSkipVerify bool
	ConnectTimeout     time.Duration
	UpdatedAt          time.Time
	UpdatedBy          string
	UpdatedByUserID    int64
}

type ProbeResult struct {
	Server  string
	Entries int
	Elapsed time.Duration
}

func Defaults() Settings {
	return Settings{
		Enabled:           false,
		UsernameAttribute: DefaultUsernameAttribute,
		TLS:               TLSNone,
		ConnectTimeout:    DefaultConnectTimeout,
	}
}

func (s Settings) Configured() bool {
	return s.Enabled && len(s.Servers) > 0 && s.UserBase != ""
}

func (s Settings) DefaultPort() int {
	if s.TLS == TLSLDAPS {
		return DefaultTLSPort
	}
	return DefaultPort
}

func (s Settings) UserPrincipal(username string) string {
	username = strings.TrimSpace(username)
	if username == "" || s.Domain == "" || strings.Contains(username, "@") {
		return username
	}
	return username + "@" + s.Domain
}

func (s Settings) Validated() (Settings, error) {
	s.Domain = strings.ToLower(strings.TrimSpace(s.Domain))
	s.BindDN = strings.TrimSpace(s.BindDN)
	s.UserBase = strings.TrimSpace(s.UserBase)
	s.UsernameAttribute = strings.TrimSpace(s.UsernameAttribute)
	s.TLS = TLSMode(strings.ToLower(strings.TrimSpace(string(s.TLS))))

	if s.UsernameAttribute == "" {
		s.UsernameAttribute = DefaultUsernameAttribute
	}
	if s.TLS == "" {
		s.TLS = TLSNone
	}
	if s.ConnectTimeout == 0 {
		s.ConnectTimeout = DefaultConnectTimeout
	}
	switch s.TLS {
	case TLSNone, TLSStartTLS, TLSLDAPS:
	default:
		return Settings{}, InvalidField("tls", "допустимы значения none, starttls, ldaps")
	}
	if s.ConnectTimeout < MinConnectTimeout || s.ConnectTimeout > MaxConnectTimeout {
		return Settings{}, InvalidDurationRange("connect_timeout", MinConnectTimeout, MaxConnectTimeout)
	}
	if len(s.Servers) > MaxServers {
		return Settings{}, InvalidField("servers", "не больше "+strconv.Itoa(MaxServers)+" серверов")
	}

	servers := make([]Server, 0, len(s.Servers))
	seen := map[string]struct{}{}
	for _, server := range s.Servers {
		server.Host = strings.ToLower(strings.TrimSpace(server.Host))
		if server.Host == "" {
			continue
		}
		if server.Port == 0 {
			server.Port = s.DefaultPort()
		}
		if server.Port < 1 || server.Port > MaxPortNumber {
			return Settings{}, InvalidField("servers", "порт сервера "+server.Host+" должен быть от 1 до "+strconv.Itoa(MaxPortNumber))
		}
		address := server.Address()
		if _, ok := seen[address]; ok {
			continue
		}
		seen[address] = struct{}{}
		servers = append(servers, server)
	}
	s.Servers = servers

	for field, value := range map[string]string{
		"domain":             s.Domain,
		"bind_dn":            s.BindDN,
		"user_base":          s.UserBase,
		"username_attribute": s.UsernameAttribute,
	} {
		if len(value) > MaxFieldLength {
			return Settings{}, InvalidField(field, "не длиннее "+strconv.Itoa(MaxFieldLength)+" символов")
		}
	}
	if !validAttribute(s.UsernameAttribute) {
		return Settings{}, InvalidField("username_attribute", "допустимы латинские буквы, цифры и дефис")
	}
	if !s.Enabled {
		return s, nil
	}
	if len(s.Servers) == 0 {
		return Settings{}, InvalidField("servers", "укажите хотя бы один сервер")
	}
	if s.BindDN == "" {
		return Settings{}, InvalidField("bind_dn", "обязательное поле")
	}
	if !s.HasBindPassword && s.BindPassword == "" {
		return Settings{}, InvalidField("bind_password", "обязательное поле")
	}
	if s.UserBase == "" {
		return Settings{}, InvalidField("user_base", "обязательное поле")
	}
	return s, nil
}

func ParseServer(raw string, defaultPort int) (Server, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "ldaps://"), "ldap://")
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" {
		return Server{}, InvalidField("servers", "пустой адрес сервера")
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return Server{Host: strings.ToLower(raw), Port: defaultPort}, nil
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > MaxPortNumber {
		return Server{}, InvalidField("servers", "порт в адресе "+raw+" указан неверно")
	}
	return Server{Host: strings.ToLower(host), Port: number}, nil
}

func validAttribute(value string) bool {
	if value == "" {
		return false
	}
	for index, symbol := range value {
		switch {
		case symbol >= 'a' && symbol <= 'z', symbol >= 'A' && symbol <= 'Z':
		case index > 0 && symbol >= '0' && symbol <= '9':
		case index > 0 && symbol == '-':
		default:
			return false
		}
	}
	return true
}

var (
	ErrNotConfigured = domain.New(domain.KindUnavailable, "ldap_not_configured",
		"вход через LDAP не настроен")
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"хранилище ключей недоступно, настройки LDAP отключены")
	ErrUserNotFound = domain.New(domain.KindNotFound, "ldap_user_not_found",
		"пользователь не найден в каталоге")
	ErrAmbiguousUser = domain.New(domain.KindConflict, "ldap_ambiguous_user",
		"по логину найдено несколько записей каталога")
	ErrInvalidCredentials = domain.New(domain.KindUnauthorized, "ldap_invalid_credentials",
		"каталог отклонил учётные данные")
	ErrEmptyPassword = domain.New(domain.KindUnauthorized, "ldap_empty_password",
		"пароль не может быть пустым")
	ErrUnreachable = domain.New(domain.KindUpstream, "ldap_unreachable",
		"ни один сервер LDAP не ответил")
	ErrBindDenied = domain.New(domain.KindUpstream, "ldap_bind_denied",
		"сервер отклонил сервисную учётную запись")
)

func InvalidField(field string, requirement string) *domain.Error {
	return domain.Invalid("%s: %s", field, requirement)
}

func InvalidDurationRange(field string, min time.Duration, max time.Duration) *domain.Error {
	return domain.Invalid("%s: допустимо значение от %s до %s", field, min, max)
}
