package loadjob

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/executor"
)

const (
	StateRunning = "running"
	StateStopped = "stopped"
)

const (
	RunRetention       = 30 * 24 * time.Hour
	RunErrorRetention  = 30 * 24 * time.Hour
	RunCleanupInterval = 24 * time.Hour
	DefaultRunLimit    = 50
	ErrorSummaryCap    = 12
	ErrorSampleCap     = 8
	PreviewDefault     = 3
	PreviewMax         = 10
	MaxEventLimit      = 1_000_000_000_000
)

var ErrNameRequired = domain.Invalid("name is required")

var ErrSourceNotFound = domain.New(domain.KindNotFound, "source_not_found", "источник не найден")

var ErrEventLimitTooLarge = domain.New(domain.KindInvalid, "event_limit_too_large",
	fmt.Sprintf("max_events must be at most %d", uint64(MaxEventLimit)))

func ValidateEventLimit(cfg executor.Config) error {
	if cfg.MaxEvents > MaxEventLimit {
		return ErrEventLimitTooLarge
	}
	return nil
}

type Job struct {
	ID              int64
	Name            string
	Config          json.RawMessage
	Enabled         bool
	State           string
	RuntimeJobID    string
	ExecutorHostID  int64
	ExecutorMode    string
	ExecutorHostIDs []int64
	FolderID        int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	StartedAt       *time.Time
	StoppedAt       *time.Time
}

func (j Job) Configuration() (executor.Config, error) {
	var cfg executor.Config
	if err := json.Unmarshal(j.Config, &cfg); err != nil {
		return executor.Config{}, domain.Invalid("%s", err.Error())
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = j.Name
	}
	return cfg, nil
}

type Run struct {
	ID             int64
	LoadJobID      int64
	RuntimeJobID   string
	PlannedRate    float64
	Generated      uint64
	Sent           uint64
	Dropped        uint64
	Errors         uint64
	LastError      string
	Verdict        json.RawMessage
	Hosts          []string
	StartedAt      time.Time
	StoppedAt      time.Time
	CreatedAt      time.Time
	ErrorBreakdown []RunError
}

type RunError struct {
	ID              int64
	RunID           int64
	SourceName      string
	SourceType      string
	ErrorType       string
	Count           uint64
	FirstSeen       time.Time
	LastSeen        time.Time
	MaxPayloadBytes int
	CreatedAt       time.Time
}

type ErrorStat struct {
	SourceName string
	SourceType string
	ErrorType  string
	Count      uint64
	Runs       int
	FirstSeen  time.Time
	LastSeen   time.Time
}

type ExecutorOption struct {
	ID             int64
	Name           string
	Available      bool
	WireInterfaces []string
}

type RunDelta struct {
	SentPct              float64
	ErrorsPct            float64
	DroppedPct           float64
	DurationPct          float64
	PreviousRuntimeJobID string
}

type View struct {
	ID               int64
	Name             string
	Config           executor.Config
	State            string
	RuntimeJobID     string
	ExecutorHostID   int64
	ExecutorHostName string
	ExecutorMode     string
	ExecutorHostIDs  []int64
	ExecutorHosts    []string
	FolderID         int64
	Running          bool
	Runtime          *executor.Status
	Target           string
	TargetDetails    []string
	PlannedRate      float64
	Sources          int
	Workers          int
	Generated        uint64
	Sent             uint64
	Dropped          uint64
	Errors           uint64
	LastError        string
	RuntimeHealth    string
	ErrorSamples     []executor.ErrorSample
	ErrorSummary     []executor.ErrorSummary
	Verdict          *executor.Verdict
	CreatedAt        string
	UpdatedAt        string
	StartedAt        string
	StoppedAt        string
}

type Summary struct {
	ID               int64
	Name             string
	State            string
	RuntimeJobID     string
	ExecutorHostID   int64
	ExecutorHostName string
	ExecutorMode     string
	ExecutorHostIDs  []int64
	ExecutorHosts    []string
	FolderID         int64
	Running          bool
	Target           string
	TargetDetails    []string
	PlannedRate      float64
	Sources          int
	Workers          int
	Generated        uint64
	Sent             uint64
	Dropped          uint64
	Errors           uint64
	LastError        string
	RuntimeHealth    string
	ErrorSamples     []executor.ErrorSample
	ErrorSummary     []executor.ErrorSummary
	Verdict          *executor.Verdict
	Duration         string
	MaxEvents        uint64
	Protocol         string
	Transport        string
	TemplateName     string
	CreatedAt        string
	UpdatedAt        string
	StartedAt        string
	StoppedAt        string
}

func (v View) Summarize() Summary {
	source := executor.SourceConfig{}
	if len(v.Config.Sources) > 0 {
		source = v.Config.Sources[0]
	}
	return Summary{
		ID:               v.ID,
		Name:             v.Name,
		State:            v.State,
		RuntimeJobID:     v.RuntimeJobID,
		ExecutorHostID:   v.ExecutorHostID,
		ExecutorHostName: v.ExecutorHostName,
		ExecutorMode:     v.ExecutorMode,
		ExecutorHostIDs:  v.ExecutorHostIDs,
		ExecutorHosts:    v.ExecutorHosts,
		FolderID:         v.FolderID,
		Running:          v.Running,
		Target:           v.Target,
		TargetDetails:    v.TargetDetails,
		PlannedRate:      v.PlannedRate,
		Sources:          v.Sources,
		Workers:          v.Workers,
		Generated:        v.Generated,
		Sent:             v.Sent,
		Dropped:          v.Dropped,
		Errors:           v.Errors,
		LastError:        v.LastError,
		RuntimeHealth:    v.RuntimeHealth,
		ErrorSamples:     TrimSamples(v.ErrorSamples),
		ErrorSummary:     TrimSummary(v.ErrorSummary),
		Verdict:          v.Verdict,
		Duration:         v.Config.Duration,
		MaxEvents:        v.Config.MaxEvents,
		Protocol:         source.Type,
		Transport:        source.Receiver.Transport,
		TemplateName: FirstNonEmpty(executor.SourceTemplateGroup(source),
			executor.SourceTemplateName(source), v.Config.TemplateName),
		CreatedAt: v.CreatedAt,
		UpdatedAt: v.UpdatedAt,
		StartedAt: v.StartedAt,
		StoppedAt: v.StoppedAt,
	}
}

func TrimSummary(items []executor.ErrorSummary) []executor.ErrorSummary {
	if len(items) > ErrorSummaryCap {
		return items[:ErrorSummaryCap]
	}
	return items
}

func TrimSamples(items []executor.ErrorSample) []executor.ErrorSample {
	if len(items) > ErrorSampleCap {
		return items[:ErrorSampleCap]
	}
	return items
}

func RuntimeViews(items []executor.Status) []View {
	result := make([]View, 0, len(items))
	for _, item := range items {
		status := item
		state := StateStopped
		if status.Running {
			state = StateRunning
		}
		result = append(result, View{
			Name:             status.Name,
			Config:           status.Config,
			State:            state,
			RuntimeJobID:     status.ID,
			ExecutorHostID:   status.ExecutorHostID,
			ExecutorHostName: status.ExecutorHostName,
			Running:          status.Running,
			Runtime:          &status,
			Target:           status.Target,
			PlannedRate:      status.PlannedRate,
			Sources:          status.Sources,
			Workers:          status.Workers,
			Generated:        status.Generated,
			Sent:             status.Sent,
			Errors:           status.Errors,
			LastError:        status.LastError,
			RuntimeHealth:    status.RuntimeHealth,
			ErrorSamples:     status.ErrorSamples,
			ErrorSummary:     status.ErrorSummary,
			StartedAt:        status.StartedAt.Format(time.RFC3339Nano),
			StoppedAt:        status.StoppedAt.Format(time.RFC3339Nano),
		})
	}
	return result
}

func Delta(current Run, previous Run) RunDelta {
	pct := func(now uint64, before uint64) float64 {
		if before == 0 {
			if now == 0 {
				return 0
			}
			return 100
		}
		return 100 * (float64(now) - float64(before)) / float64(before)
	}
	currentDuration := current.StoppedAt.Sub(current.StartedAt).Seconds()
	previousDuration := previous.StoppedAt.Sub(previous.StartedAt).Seconds()
	durationPct := 0.0
	if previousDuration > 0 {
		durationPct = 100 * (currentDuration - previousDuration) / previousDuration
	} else if currentDuration > 0 {
		durationPct = 100
	}
	return RunDelta{
		SentPct:              pct(current.Sent, previous.Sent),
		ErrorsPct:            pct(current.Errors, previous.Errors),
		DroppedPct:           pct(current.Dropped, previous.Dropped),
		DurationPct:          durationPct,
		PreviousRuntimeJobID: previous.RuntimeJobID,
	}
}

func RunErrors(summaries []executor.ErrorSummary) []RunError {
	if len(summaries) == 0 {
		return nil
	}
	result := make([]RunError, 0, len(summaries))
	for _, item := range summaries {
		if item.Count == 0 {
			continue
		}
		result = append(result, RunError{
			SourceName:      strings.TrimSpace(item.LastSource.Name),
			SourceType:      strings.TrimSpace(item.LastSource.Type),
			ErrorType:       item.Message,
			Count:           item.Count,
			FirstSeen:       item.FirstSeen,
			LastSeen:        item.LastSeen,
			MaxPayloadBytes: item.MaxPayloadBytes,
		})
	}
	return result
}

func Target(cfg executor.Config) string {
	targets := Targets(cfg)
	if len(targets) > 0 {
		return targets[0]
	}
	return ""
}

func Targets(cfg executor.Config) []string {
	return collectTargets(cfg, func(_ executor.SourceConfig, target string) string {
		return target
	})
}

func TargetDetails(cfg executor.Config) []string {
	return collectTargets(cfg, func(source executor.SourceConfig, target string) string {
		return sourceProtocolLabel(source) + " - " + target
	})
}

func collectTargets(cfg executor.Config, label func(executor.SourceConfig, string) string) []string {
	targets := map[string]struct{}{}
	for _, source := range cfg.Sources {
		if target := sourceTarget(source); target != "" {
			targets[label(source, target)] = struct{}{}
		}
	}
	result := make([]string, 0, len(targets))
	for target := range targets {
		result = append(result, target)
	}
	sort.Strings(result)
	return result
}

func sourceProtocolLabel(source executor.SourceConfig) string {
	protocol := strings.ToLower(strings.TrimSpace(source.Type))
	if protocol == "" {
		protocol = "syslog"
	}
	if protocol != "syslog" && protocol != "raw" {
		return protocol
	}
	transport := config.NormalizeTransport(source.Receiver.Transport)
	if transport == "" {
		transport = config.TransportUDP
	}
	return protocol + "/" + transport
}

func sourceTarget(source executor.SourceConfig) string {
	if strings.EqualFold(strings.TrimSpace(source.Type), "jdbc") {
		if jdbc, err := executor.NormalizeJDBC(source.JDBC); err == nil {
			return executor.JDBCTargetLabel(jdbc)
		}
	}
	if strings.EqualFold(strings.TrimSpace(source.Type), "kafka") {
		kafka := source.Kafka
		if err := executor.NormalizeKafka(&kafka); err == nil {
			return executor.KafkaTargetLabel(kafka)
		}
	}
	if strings.EqualFold(strings.TrimSpace(source.Type), "snmptrap") && strings.TrimSpace(source.Receiver.Host) != "" && source.Receiver.Port <= 0 {
		return net.JoinHostPort(source.Receiver.Host, "162")
	}
	if strings.EqualFold(strings.TrimSpace(source.Type), "http") {
		if httpCfg, err := executor.NormalizeHTTP(source.HTTP, source.Receiver.Transport); err == nil {
			if strings.TrimSpace(source.Receiver.Host) != "" && source.Receiver.Port > 0 {
				target := net.JoinHostPort(source.Receiver.Host, strconv.Itoa(source.Receiver.Port))
				return executor.HTTPTargetLabel(httpCfg, target)
			}
		}
	}
	if strings.TrimSpace(source.Receiver.Host) == "" || source.Receiver.Port <= 0 {
		return ""
	}
	return net.JoinHostPort(source.Receiver.Host, strconv.Itoa(source.Receiver.Port))
}

func RuntimePrefix(job Job) string {
	if job.ID > 0 {
		return "loadjob-" + strconv.FormatInt(job.ID, 10)
	}
	if strings.TrimSpace(job.Name) != "" {
		return "loadjob-" + strconv.FormatInt(int64(fnv32a(job.Name)), 36)
	}
	return ""
}

func NewRuntimeID(job Job, at time.Time) string {
	prefix := RuntimePrefix(job)
	if prefix == "" {
		return ""
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return prefix + "-run-" + RuntimeSuffix(at)
}

func NextRuntimeID(job Job, previous string, at time.Time) string {
	id := NewRuntimeID(job, at)
	if strings.TrimSpace(previous) == "" || id != previous {
		return id
	}
	for attempt := 1; attempt <= 8; attempt++ {
		candidate := NewRuntimeID(job, at.Add(time.Duration(attempt)*time.Nanosecond))
		if candidate != previous {
			return candidate
		}
	}
	return id + "-r"
}

func RuntimeSuffix(at time.Time) string {
	at = at.UTC()
	stamp := at.Format("2006-01-02-15-04-05")
	hash := fnv32a(strconv.FormatInt(at.UnixNano(), 10))
	return stamp + "-" + fmt.Sprintf("%04x", hash&0xFFFF)
}

func RuntimeGeneration(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if index := strings.LastIndex(id, "-run-"); index >= 0 {
		return id[index+len("-run-"):]
	}
	return id
}

func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func fnv32a(value string) uint32 {
	var hash uint32 = 2166136261
	for _, item := range []byte(value) {
		hash ^= uint32(item)
		hash *= 16777619
	}
	return hash
}
