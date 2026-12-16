package gitlab

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"epsgen/internal/domain"
)

const (
	MaxRequestBytes  = 128 << 10
	MaxNameLength    = 200
	MaxSteps         = 50
	MaxGroupItems    = 100
	RunsMaxLimit     = 200
	RunsDefaultLimit = 50
	DefaultBranch    = "master"

	RunRetention       = 14 * 24 * time.Hour
	RunCleanupInterval = time.Hour
	RunMemoryRetention = time.Hour
)

var (
	ErrNotConfigured = domain.New(domain.KindUnavailable, "gitlab_not_configured",
		"GitLab не настроен: администратор должен задать адрес на вкладке GitLab")
	ErrTokenNotSet = domain.New(domain.KindInvalid, "gitlab_token_not_set",
		"личный токен GitLab не задан: сохраните его на вкладке GitLab")
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"encryption keyring is not configured, GitLab token storage is disabled")
	ErrTokenUnreadable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"encryption keyring is not configured, GitLab token cannot be read")
	ErrRunnerUnavailable = domain.New(domain.KindUnavailable, "gitlab_runner_unavailable",
		"GitLab runner is not initialised")
	ErrRunIDRequired     = domain.Invalid("run_id is required")
	ErrProjectIDRequired = domain.Invalid("project_id is required")
	ErrEmptyGroup        = domain.Invalid("в группе нет проектов")
	ErrTokenEmpty        = domain.Invalid("token must not be empty")
	ErrBaseURLNeeded     = domain.Invalid("base_url is required")
	ErrBaseURLInvalid    = domain.Invalid("base_url must be an absolute http(s) URL, e.g. https://gitlab.example.com")
)

func NameConflict(kind string, name string) *domain.Error {
	return domain.New(domain.KindConflict, "name_conflict", kind+" с названием "+name+" уже есть")
}

func RunInProgress(name string, runID string) *domain.Error {
	return domain.New(domain.KindConflict, "run_in_progress",
		fmt.Sprintf("запуск %q уже идёт (%s)", name, runID))
}

type Settings struct {
	BaseURL           string
	SourceBranch      string
	UpdatedByUserID   int64
	UpdatedByUsername string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type UserToken struct {
	HasToken  bool
	UpdatedAt time.Time
}

type Project struct {
	ID           int64
	Name         string
	ProjectID    string
	SourceBranch string
	Steps        []string
	Artifact     bool
	SortOrder    int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type GroupItem struct {
	ProjectID        int64
	ProjectName      string
	SortOrder        int
	BranchOverride   string
	StepsOverride    []string
	ArtifactOverride *bool
	DependsOn        []int64
}

type Group struct {
	ID          int64
	Name        string
	Description string
	Sequential  bool
	SortOrder   int
	Items       []GroupItem
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Connection struct {
	BaseURL  string
	Version  string
	Username string
}

type ProjectCheck struct {
	Name              string
	PathWithNamespace string
	WebURL            string
	DefaultBranch     string
	SourceBranch      string
	SourceBranchFound bool
}

type Run struct {
	ID                string
	Kind              string
	TargetID          int64
	TargetName        string
	Status            string
	Error             string
	LogTail           string
	Targets           json.RawMessage
	Events            json.RawMessage
	StartedByUsername string
	StartedAt         *time.Time
	FinishedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func EffectiveBranch(override string, fallback string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(fallback); trimmed != "" {
		return trimmed
	}
	return DefaultBranch
}

func NewProject(name string, projectID string, sourceBranch string, steps []string, artifact bool) (Project, error) {
	name = strings.TrimSpace(name)
	projectID = strings.TrimSpace(projectID)
	sourceBranch = strings.TrimSpace(sourceBranch)
	if name == "" {
		return Project{}, domain.Invalid("name is required")
	}
	if len(name) > MaxNameLength {
		return Project{}, domain.Invalid("name is too long")
	}
	if projectID == "" {
		return Project{}, domain.Invalid("project_id is required")
	}
	if strings.ContainsAny(projectID, " \t\n") {
		return Project{}, domain.Invalid("project_id must not contain spaces")
	}
	normalized, err := NormalizeSteps(steps)
	if err != nil {
		return Project{}, err
	}
	return Project{
		Name:         name,
		ProjectID:    projectID,
		SourceBranch: sourceBranch,
		Steps:        normalized,
		Artifact:     artifact,
	}, nil
}

func NewGroup(name string, description string, sequential bool, items []GroupItem) (Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Group{}, domain.Invalid("name is required")
	}
	if len(name) > MaxNameLength {
		return Group{}, domain.Invalid("name is too long")
	}
	if len(items) > MaxGroupItems {
		return Group{}, domain.Invalid("в группе не больше %d проектов", MaxGroupItems)
	}
	members := make(map[int64]struct{}, len(items))
	for index, item := range items {
		if item.ProjectID <= 0 {
			return Group{}, domain.Invalid("проект #%d: project_id обязателен", index+1)
		}
		if _, duplicate := members[item.ProjectID]; duplicate {
			return Group{}, domain.Invalid("проект #%d встречается в группе дважды", index+1)
		}
		members[item.ProjectID] = struct{}{}
	}

	normalized := make([]GroupItem, 0, len(items))
	for index, item := range items {
		item.SortOrder = index
		item.BranchOverride = strings.TrimSpace(item.BranchOverride)
		if len(item.BranchOverride) > MaxNameLength {
			return Group{}, domain.Invalid("проект #%d: название ветки слишком длинное", index+1)
		}
		if strings.ContainsAny(item.BranchOverride, " \t\n") {
			return Group{}, domain.Invalid("проект #%d: название ветки не должно содержать пробелов", index+1)
		}
		if item.StepsOverride != nil {
			steps, err := NormalizeSteps(item.StepsOverride)
			if err != nil {
				return Group{}, err
			}
			item.StepsOverride = steps
		}
		dependencies := make([]int64, 0, len(item.DependsOn))
		seenDependencies := make(map[int64]struct{}, len(item.DependsOn))
		for _, dependency := range item.DependsOn {
			if dependency == item.ProjectID {
				return Group{}, domain.Invalid("проект #%d не может зависеть от самого себя", index+1)
			}
			if _, ok := members[dependency]; !ok {
				return Group{}, domain.Invalid("проект #%d зависит от проекта, которого нет в группе", index+1)
			}
			if _, duplicate := seenDependencies[dependency]; duplicate {
				continue
			}
			seenDependencies[dependency] = struct{}{}
			dependencies = append(dependencies, dependency)
		}
		item.DependsOn = dependencies
		normalized = append(normalized, item)
	}
	if err := validateDependencyCycles(normalized); err != nil {
		return Group{}, err
	}
	return Group{
		Name:        name,
		Description: strings.TrimSpace(description),
		Sequential:  sequential,
		Items:       normalized,
	}, nil
}

func validateDependencyCycles(items []GroupItem) error {
	dependencies := make(map[int64][]int64, len(items))
	for _, item := range items {
		dependencies[item.ProjectID] = item.DependsOn
	}
	state := make(map[int64]int, len(items))
	var visit func(int64) error
	visit = func(projectID int64) error {
		switch state[projectID] {
		case 1:
			return domain.Invalid("зависимости проектов образуют цикл")
		case 2:
			return nil
		}
		state[projectID] = 1
		for _, dependency := range dependencies[projectID] {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		state[projectID] = 2
		return nil
	}
	for _, item := range items {
		if err := visit(item.ProjectID); err != nil {
			return err
		}
	}
	return nil
}

func NormalizeSteps(steps []string) ([]string, error) {
	if len(steps) > MaxSteps {
		return nil, domain.Invalid("не больше %d шагов", MaxSteps)
	}
	result := make([]string, 0, len(steps))
	seen := map[string]struct{}{}
	for _, step := range steps {
		step = strings.TrimSpace(step)
		if step == "" {
			continue
		}
		if len(step) > MaxNameLength {
			return nil, domain.Invalid("название задачи %q слишком длинное", step)
		}
		if _, duplicate := seen[step]; duplicate {
			return nil, domain.Invalid("задача %q указана дважды", step)
		}
		seen[step] = struct{}{}
		result = append(result, step)
	}
	return result, nil
}
