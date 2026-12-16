package script

import (
	"bytes"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
)

const (
	MaxFileBytes      = 16 * 1024 * 1024
	MaxFilePathBytes  = 1024
	MaxPathPartBytes  = 255
	MaxTotalBytes     = 64 * 1024 * 1024
	MaxUploadBytes    = 128 * 1024 * 1024
	MaxEditBytes      = 2 * 1024 * 1024
	MaxRequirements   = 64 * 1024
	MaxArguments      = 16 * 1024
	MaxEnvironment    = 64
	MaxEnvNameBytes   = 128
	MaxEnvValueBytes  = 8 * 1024
	MaxEnvTotalBytes  = 64 * 1024
	MaxLogTailBytes   = 1024 * 1024
	TerminalBuffer    = 256
	TerminalFrame     = 1 << 20
	TerminalPing      = 30 * time.Second
	TerminalTimeout   = 10 * time.Second
	DefaultRunLimit   = 50
	RunRetention      = 7 * 24 * time.Hour
	RunCleanupPeriod  = time.Hour
	VenvPrunePeriod   = time.Hour
	DefaultPython     = "3.12"
	DefaultEntrypoint = "main.py"
	DefaultCPUCores   = 1
	DefaultMemMB      = 256
	MaxCPUCores       = 32
	MaxMemMB          = 32768
)

const (
	StatusQueued    = "queued"
	StatusPreparing = "preparing"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusTimeout   = "timeout"
	StatusCancelled = "cancelled"
)

func IsTerminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusTimeout, StatusCancelled:
		return true
	}
	return false
}

var (
	nameRe          = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)
	pythonVerRe     = regexp.MustCompile(`^3\.(11|12|13|14)$`)
	environmentRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	ErrRunnerOff    = domain.New(domain.KindUnavailable, "script_runner_unavailable", "script runner is unavailable on the selected host")
	ErrRunnerGone   = domain.New(domain.KindUnavailable, "script_runner_unavailable", "script runner is not initialised")
	ErrTerminalGone = domain.New(domain.KindUnavailable, "script_terminal_unavailable", "script terminal is no longer available")
	ErrRunRequired  = domain.Invalid("run_id is required")
)

func TerminalUnavailable(err error) error {
	return domain.Wrap(err, domain.KindUnavailable, "script_terminal_unavailable", "script terminal is unavailable")
}

func InvalidUpload(err error) error {
	if err == nil {
		return domain.Invalid("invalid file upload")
	}
	return domain.Invalid("invalid file upload: %v", err)
}

type File struct {
	Name    string
	Content []byte
}

type EnvironmentVariable struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

func (f File) Size() int64 {
	return int64(len(f.Content))
}

func (f File) Editable() bool {
	return len(f.Content) <= MaxEditBytes && f.Text()
}

func (f File) Text() bool {
	return utf8.Valid(f.Content) && !bytes.ContainsRune(f.Content, 0)
}

func (f File) Info() FileInfo {
	return FileInfo{Name: f.Name, Size: f.Size(), Editable: f.Editable()}
}

type FileInfo struct {
	Name     string
	Size     int64
	Editable bool
}

type Script struct {
	ID             int64
	Name           string
	Description    string
	PythonVersion  string
	CPUCores       float64
	MemMB          int
	TimeoutMinutes int
	Entrypoint     string
	Files          []File
	Listing        []FileInfo
	Requirements   string
	Environment    []EnvironmentVariable
	Arguments      string
	RunnerHostID   int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (s Script) FileInfos() []FileInfo {
	if s.Listing != nil {
		return s.Listing
	}
	result := make([]FileInfo, 0, len(s.Files))
	for _, file := range s.Files {
		result = append(result, file.Info())
	}
	return result
}

type Run struct {
	ID             string
	ScriptID       int64
	ScriptName     string
	RunnerHostID   int64
	RunnerHostName string
	Status         string
	ExitCode       *int
	Error          string
	LogTail        string
	StartedAt      *time.Time
	FinishedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type RunStatus struct {
	Status     string
	ExitCode   *int
	Error      string
	LogTail    string
	StartedAt  *time.Time
	FinishedAt *time.Time
}

type CacheKey struct {
	PythonVersion string
	Requirements  string
}

func (r Run) Apply(status RunStatus) Run {
	if status.Status != "" {
		r.Status = status.Status
	}
	if status.ExitCode != nil {
		r.ExitCode = status.ExitCode
	}
	if status.Error != "" {
		r.Error = status.Error
	}
	if status.LogTail != "" {
		r.LogTail = TruncateLogTail(status.LogTail, MaxLogTailBytes)
	}
	if status.StartedAt != nil {
		r.StartedAt = status.StartedAt
	}
	if status.FinishedAt != nil {
		r.FinishedAt = status.FinishedAt
	}
	return r
}

func TruncateLogTail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}

func New(item Script) (Script, error) {
	item, err := NewMetadata(item)
	if err != nil {
		return Script{}, err
	}
	files, err := NormalizeFiles(item.Files)
	if err != nil {
		return Script{}, err
	}
	item.Files = files
	if item.Entrypoint == "" {
		item.Entrypoint = DefaultEntrypoint
	}
	if len(files) == 0 {
		item.Entrypoint = ""
		return item, nil
	}
	entrypoint, ok := findFile(files, item.Entrypoint)
	if !ok {
		return Script{}, domain.Invalid("entrypoint %q is not among the files", item.Entrypoint)
	}
	if !entrypoint.Text() {
		return Script{}, domain.Invalid("entrypoint %q must be a UTF-8 text file", item.Entrypoint)
	}
	return item, nil
}

func PickEntrypoint(files []File) string {
	candidates := make([]string, 0, len(files))
	for _, file := range files {
		if !file.Text() || !strings.HasSuffix(strings.ToLower(file.Name), ".py") {
			continue
		}
		candidates = append(candidates, file.Name)
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Strings(candidates)
	for _, name := range candidates {
		if name == DefaultEntrypoint {
			return name
		}
	}
	for _, name := range candidates {
		if path.Base(name) == DefaultEntrypoint {
			return name
		}
	}
	return candidates[0]
}

func NewMetadata(item Script) (Script, error) {
	item.Name = strings.TrimSpace(item.Name)
	item.PythonVersion = strings.TrimSpace(item.PythonVersion)
	item.Entrypoint = strings.TrimSpace(item.Entrypoint)
	if item.Name == "" {
		return Script{}, domain.Invalid("name is required")
	}
	if !nameRe.MatchString(item.Name) {
		return Script{}, domain.Invalid("name must contain only letters, digits, '.', '-', '_'")
	}
	if item.PythonVersion == "" {
		item.PythonVersion = DefaultPython
	}
	if !pythonVerRe.MatchString(item.PythonVersion) {
		return Script{}, domain.Invalid("unsupported python_version %q", item.PythonVersion)
	}
	if item.CPUCores <= 0 {
		item.CPUCores = DefaultCPUCores
	}
	if item.CPUCores > MaxCPUCores {
		return Script{}, domain.Invalid("cpu_cores must be ≤ %d", MaxCPUCores)
	}
	if item.MemMB <= 0 {
		item.MemMB = DefaultMemMB
	}
	if item.MemMB > MaxMemMB {
		return Script{}, domain.Invalid("mem_mb must be ≤ %d", MaxMemMB)
	}
	if item.TimeoutMinutes < 0 {
		return Script{}, domain.Invalid("timeout_minutes must be ≥ 0")
	}
	if item.Entrypoint != "" {
		if err := ValidateFileName(item.Entrypoint); err != nil || !strings.HasSuffix(strings.ToLower(item.Entrypoint), ".py") {
			return Script{}, domain.Invalid("entrypoint must be a *.py filename")
		}
	}
	if len(item.Requirements) > MaxRequirements {
		return Script{}, domain.Invalid("requirements exceed %d bytes", MaxRequirements)
	}
	environment, err := NormalizeEnvironment(item.Environment)
	if err != nil {
		return Script{}, err
	}
	item.Environment = environment
	item.Arguments = strings.TrimSpace(item.Arguments)
	if len(item.Arguments) > MaxArguments {
		return Script{}, domain.Invalid("arguments exceed %d bytes", MaxArguments)
	}
	if _, err := ParseArguments(item.Arguments); err != nil {
		return Script{}, err
	}
	return item, nil
}

func NormalizeEnvironment(variables []EnvironmentVariable) ([]EnvironmentVariable, error) {
	if len(variables) > MaxEnvironment {
		return nil, domain.Invalid("environment exceeds %d variables", MaxEnvironment)
	}
	seen := make(map[string]struct{}, len(variables))
	result := make([]EnvironmentVariable, 0, len(variables))
	total := 0
	for _, variable := range variables {
		name := strings.TrimSpace(variable.Name)
		if name == "" && variable.Value == "" {
			continue
		}
		if !environmentRe.MatchString(name) || len(name) > MaxEnvNameBytes {
			return nil, domain.Invalid("invalid environment variable name %q", name)
		}
		if name == "PYTHONUNBUFFERED" || name == "TERM" {
			return nil, domain.Invalid("environment variable %q is managed by the runner", name)
		}
		if _, ok := seen[name]; ok {
			return nil, domain.Invalid("environment variable %q is duplicated", name)
		}
		if len(variable.Value) > MaxEnvValueBytes {
			return nil, domain.Invalid("environment variable %q exceeds %d bytes", name, MaxEnvValueBytes)
		}
		total += len(name) + len(variable.Value)
		if total > MaxEnvTotalBytes {
			return nil, domain.Invalid("environment exceeds %d bytes", MaxEnvTotalBytes)
		}
		seen[name] = struct{}{}
		result = append(result, EnvironmentVariable{Enabled: variable.Enabled, Name: name, Value: variable.Value})
	}
	return result, nil
}

func ParseArguments(value string) ([]string, error) {
	result := []string{}
	var current strings.Builder
	var quote rune
	escaped := false
	started := false
	flush := func() {
		result = append(result, current.String())
		current.Reset()
		started = false
	}
	for _, char := range value {
		if escaped {
			current.WriteRune(char)
			escaped = false
			started = true
			continue
		}
		if quote == '\'' {
			if char == quote {
				quote = 0
			} else {
				current.WriteRune(char)
			}
			started = true
			continue
		}
		if quote == '"' {
			switch char {
			case quote:
				quote = 0
			case '\\':
				escaped = true
			default:
				current.WriteRune(char)
			}
			started = true
			continue
		}
		switch char {
		case '\'', '"':
			quote = char
			started = true
		case '\\':
			escaped = true
			started = true
		case ' ', '\t', '\r', '\n':
			if started {
				flush()
			}
		default:
			current.WriteRune(char)
			started = true
		}
	}
	if escaped || quote != 0 {
		return nil, domain.Invalid("arguments contain an unclosed quote or escape")
	}
	if started {
		flush()
	}
	return result, nil
}

func NormalizeFiles(files []File) ([]File, error) {
	seen := map[string]struct{}{}
	total := 0
	result := make([]File, 0, len(files))
	for index, file := range files {
		name := strings.TrimSpace(file.Name)
		if name == "" {
			return nil, domain.Invalid("file #%d: name is required", index+1)
		}
		if err := ValidateFileName(name); err != nil {
			return nil, err
		}
		if _, ok := seen[name]; ok {
			return nil, domain.Invalid("file %q is duplicated", name)
		}
		seen[name] = struct{}{}
		if len(file.Content) > MaxFileBytes {
			return nil, domain.Invalid("file %q exceeds %d bytes", name, MaxFileBytes)
		}
		total += len(file.Content)
		if total > MaxTotalBytes {
			return nil, domain.Invalid("total file size exceeds %d bytes", MaxTotalBytes)
		}
		result = append(result, File{Name: name, Content: append([]byte{}, file.Content...)})
	}
	for name := range seen {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if _, ok := seen[parent]; ok {
				return nil, domain.Invalid("file %q conflicts with nested path %q", parent, name)
			}
		}
	}
	return result, nil
}

func ValidateFileName(name string) error {
	return validateRelativePath(name, "file")
}

func ValidateDirectoryPath(name string) error {
	return validateRelativePath(name, "directory")
}

func PathInDirectory(name, directory string) bool {
	return strings.HasPrefix(name, directory+"/")
}

func MoveDirectoryPath(name, oldPath, newPath string) string {
	if !PathInDirectory(name, oldPath) {
		return name
	}
	return newPath + strings.TrimPrefix(name, oldPath)
}

func validateRelativePath(name, kind string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.Invalid("%s path is required", kind)
	}
	if !utf8.ValidString(name) || len(name) > MaxFilePathBytes {
		return domain.Invalid("invalid %s path %q", kind, name)
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) || path.Clean(name) != name {
		return domain.Invalid("invalid %s path %q", kind, name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || len(part) > MaxPathPartBytes {
			return domain.Invalid("invalid %s path %q", kind, name)
		}
		for _, value := range part {
			if value < 32 || value == 127 {
				return domain.Invalid("invalid %s path %q", kind, name)
			}
		}
	}
	return nil
}

func TotalFileBytes(files []File) int64 {
	var total int64
	for _, file := range files {
		total += int64(len(file.Content))
	}
	return total
}

func findFile(files []File, name string) (File, bool) {
	for _, file := range files {
		if file.Name == name {
			return file, true
		}
	}
	return File{}, false
}

func AuditDetails(item Script) map[string]any {
	return map[string]any{
		"python_version":  item.PythonVersion,
		"cpu_cores":       item.CPUCores,
		"mem_mb":          item.MemMB,
		"timeout_minutes": item.TimeoutMinutes,
		"files":           len(item.Files),
		"environment":     len(item.Environment),
		"has_arguments":   item.Arguments != "",
	}
}
