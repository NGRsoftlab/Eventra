package remotehost

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/hostmetrics"
)

const (
	MaxRequestBytes = 64 << 10
	MaxNameLength   = 200

	DefaultSSHPort = 22

	RunsDefaultLimit = 50
	RunsMaxLimit     = 200

	RunRetention       = 14 * 24 * time.Hour
	RunCleanupInterval = time.Hour
	RunMemoryRetention = time.Hour
)

const (
	LocalID   int64 = 0
	LocalName       = "epsgen"
)

const (
	StateNew        = "new"
	StateInstalling = "installing"
	StateInstalled  = "installed"
	StateFailed     = "failed"
)

const (
	ComponentGenerator    = "generator"
	ComponentScriptRunner = "script_runner"

	ActionInstall   = "install"
	ActionUpgrade   = "upgrade"
	ActionStart     = "start"
	ActionStop      = "stop"
	ActionRestart   = "restart"
	ActionUninstall = "uninstall"
)

const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusSkipped   = "skipped"
)

var (
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"ключ шифрования не настроен, хранение executor-хостов отключено")
	ErrStorageUnavailable = domain.New(domain.KindUnavailable, "executor_storage_unavailable",
		"хранение executor-хостов требует настроенной базы данных")
	ErrBinaryUnavailable = domain.New(domain.KindUnavailable, "executor_binary_unavailable",
		"бинарь epsgen-generator недоступен на этом сервере: задайте EPSGEN_GENERATOR_BINARY")
	ErrScriptRunnerBinaryUnavailable = domain.New(domain.KindUnavailable, "script_runner_binary_unavailable",
		"бинарь epsgen-script-runner недоступен на этом сервере: задайте EPSGEN_SCRIPT_RUNNER_BINARY")
	ErrDeployerUnavailable = domain.New(domain.KindUnavailable, "executor_deployer_unavailable",
		"установщик executor'ов не инициализирован")
	ErrPasswordMissing = domain.New(domain.KindInvalid, "executor_password_missing",
		"у этого хоста не сохранён пароль")
	ErrPasswordUndecryptable = domain.New(domain.KindUnavailable, "executor_password_undecryptable",
		"сохранённый пароль не расшифровывается текущим ключом, сохраните его заново")
	ErrIssuerUnavailable = domain.New(domain.KindUnavailable, "executor_issuer_unavailable",
		"внутренний CA не настроен: сертификат для сервиса выпустить нечем")
	ErrConsoleURLMissing = domain.New(domain.KindUnavailable, "executor_console_url_missing",
		"не задан EPSGEN_AGENT_PUBLIC_URL: сервису на хосте некуда подключаться")
	ErrNotInstalled = domain.New(domain.KindConflict, "executor_not_installed",
		"executor ещё не установлен на этот хост")
	ErrLocalImmutable = domain.New(domain.KindForbidden, "executor_local_immutable",
		"это хост самого epsgen со встроенным executor'ом: его нельзя менять, ставить и удалять")
	ErrPasswordRequired = domain.Invalid("пароль обязателен при создании хоста")
	ErrRunIDRequired    = domain.Invalid("run_id обязателен")
)

func NameConflict(name string) *domain.Error {
	return domain.New(domain.KindConflict, "name_conflict", "executor с названием "+name+" уже есть")
}

func RunInProgress(name string, component string, runID string) *domain.Error {
	subject := "операция"
	switch component {
	case ComponentGenerator:
		subject = "операция с генератором"
	case ComponentScriptRunner:
		subject = "операция с раннером"
	}
	message := fmt.Sprintf("на хосте %q уже идёт %s", name, subject)
	if runID != "" {
		message += " (" + runID + ")"
	}
	return domain.New(domain.KindConflict, "run_in_progress", message)
}

func UnknownAction(action string) *domain.Error {
	return domain.Invalid("неизвестное действие %q", action)
}

type Host struct {
	ID                       int64
	Local                    bool
	Name                     string
	Host                     string
	SSHPort                  int
	Username                 string
	Password                 *string
	HasSecret                bool
	State                    string
	BinarySHA256             string
	CertSerial               string
	LastError                string
	LastSeenAt               *time.Time
	ScriptRunnerState        string
	ScriptRunnerBinarySHA256 string
	ScriptRunnerCertSerial   string
	ScriptRunnerLastError    string
	ScriptRunnerLastSeenAt   *time.Time
	WireInterfaces           []string
	SortOrder                int
	CreatedByUserID          int64
	CreatedByUsername        string
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

func (h Host) Installed() bool {
	return h.State == StateInstalled
}

func (h Host) ScriptRunnerInstalled() bool {
	return h.ScriptRunnerState == StateInstalled
}

func (h Host) Accepts(component string) bool {
	state := h.State
	if component == ComponentScriptRunner {
		state = h.ScriptRunnerState
	}
	return state == StateInstalled || state == StateInstalling
}

func (h Host) Serial(component string) string {
	if component == ComponentScriptRunner {
		return h.ScriptRunnerCertSerial
	}
	return h.CertSerial
}

func (h Host) Outdated(currentSHA256 string) bool {
	if !h.Installed() || h.BinarySHA256 == "" || currentSHA256 == "" {
		return false
	}
	return h.BinarySHA256 != currentSHA256
}

type Step struct {
	Name       string
	Title      string
	Status     string
	Error      string
	StartedAt  *time.Time
	FinishedAt *time.Time
}

type Run struct {
	ID                string
	HostID            int64
	HostName          string
	Action            string
	Component         string
	Status            string
	Error             string
	LogTail           string
	Steps             []Step
	StartedByUserID   int64
	StartedByUsername string
	StartedAt         *time.Time
	FinishedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (r Run) Active() bool {
	return r.Status == StatusQueued || r.Status == StatusRunning
}

type Endpoint struct {
	HostID     int64
	Name       string
	Accepting  bool
	CertSerial string
}

type Metrics struct {
	HostID    int64
	Name      string
	Local     bool
	Available bool
	Snapshot  hostmetrics.Snapshot
}

type Health struct {
	HostID    int64
	Reachable bool
	Error     string
	LatencyMS int64
	CheckedAt time.Time
}

type Preflight struct {
	Reachable   bool
	OS          string
	Arch        string
	Systemd     bool
	Root        bool
	Sudo        bool
	Fingerprint string
	Error       string
}

func Local() Host {
	return Host{
		ID:                LocalID,
		Local:             true,
		Name:              LocalName,
		Host:              "localhost",
		Username:          "-",
		State:             StateInstalled,
		ScriptRunnerState: StateInstalled,
	}
}

func ValidAction(action string) bool {
	switch action {
	case ActionInstall, ActionUpgrade, ActionStart, ActionStop, ActionRestart, ActionUninstall:
		return true
	}
	return false
}

func New(host Host) (Host, error) {
	host.Name = strings.TrimSpace(host.Name)
	host.Host = strings.TrimSpace(host.Host)
	host.Username = strings.TrimSpace(host.Username)
	if host.Name == "" {
		return Host{}, domain.Invalid("название обязательно")
	}
	if len(host.Name) > MaxNameLength {
		return Host{}, domain.Invalid("название слишком длинное")
	}
	if host.Host == "" {
		return Host{}, domain.Invalid("адрес обязателен")
	}
	if strings.ContainsAny(host.Host, " \t\n") {
		return Host{}, domain.Invalid("адрес не должен содержать пробелов")
	}
	if host.Username == "" {
		return Host{}, domain.Invalid("логин обязателен")
	}
	if host.SSHPort == 0 {
		host.SSHPort = DefaultSSHPort
	}
	if host.SSHPort < 1 || host.SSHPort > 65535 {
		return Host{}, domain.Invalid("SSH-порт должен быть от 1 до 65535")
	}
	interfaces, err := normalizeWireInterfaces(host.WireInterfaces)
	if err != nil {
		return Host{}, err
	}
	host.WireInterfaces = interfaces
	if host.State == "" {
		host.State = StateNew
	}
	if host.ScriptRunnerState == "" {
		host.ScriptRunnerState = StateNew
	}
	return host, nil
}

func normalizeWireInterfaces(values []string) ([]string, error) {
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || slices.Contains(result, value) {
			continue
		}
		if !config.ValidWireInterface(value) {
			return nil, domain.Invalid("недопустимое имя сетевого интерфейса %q", value)
		}
		result = append(result, value)
	}
	if len(result) > config.MaxWireInterfaces {
		return nil, domain.Invalid("интерфейсов для зеркала не больше %d", config.MaxWireInterfaces)
	}
	return result, nil
}

func CertificateName(component string, hostID int64) string {
	return "epsgen-" + strings.ReplaceAll(component, "_", "-") + "-" + strconv.FormatInt(hostID, 10)
}

func ValidComponent(component string) bool {
	return component == ComponentGenerator || component == ComponentScriptRunner
}

func NormalizeRunsLimit(limit int) int {
	if limit <= 0 {
		return RunsDefaultLimit
	}
	if limit > RunsMaxLimit {
		return RunsMaxLimit
	}
	return limit
}
