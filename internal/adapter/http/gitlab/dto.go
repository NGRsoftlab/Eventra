package gitlab

import (
	"encoding/json"
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domaingitlab "epsgen/internal/domain/gitlab"
)

type SettingsRequest struct {
	BaseURL      string `json:"base_url"`
	SourceBranch string `json:"source_branch"`
}

type SettingsResponse struct {
	BaseURL           string `json:"base_url"`
	SourceBranch      string `json:"source_branch"`
	UpdatedByUsername string `json:"updated_by_username,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

type TokenRequest struct {
	Token string `json:"token"`
}

type TokenResponse struct {
	Configured bool   `json:"configured"`
	BaseURL    string `json:"base_url"`
	HasToken   bool   `json:"has_token"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type ConnectionTestResponse struct {
	OK       bool   `json:"ok"`
	BaseURL  string `json:"base_url"`
	Version  string `json:"version,omitempty"`
	Username string `json:"username,omitempty"`
}

type BranchesResponse struct {
	Items []string `json:"items"`
	Count int      `json:"count"`
}

type JobsResponse struct {
	Items []string `json:"items"`
	Count int      `json:"count"`
}

type ProjectRequest struct {
	Name         string   `json:"name"`
	ProjectID    string   `json:"project_id"`
	SourceBranch string   `json:"source_branch"`
	Steps        []string `json:"steps"`
	Artifact     bool     `json:"artifact"`
}

type ProjectResponse struct {
	ID                    int64     `json:"id"`
	Name                  string    `json:"name"`
	ProjectID             string    `json:"project_id"`
	SourceBranch          string    `json:"source_branch"`
	Steps                 []string  `json:"steps"`
	Artifact              bool      `json:"artifact"`
	SortOrder             int       `json:"sort_order"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
	EffectiveSourceBranch string    `json:"effective_source_branch"`
}

type ProjectsResponse struct {
	Items []ProjectResponse `json:"items"`
	Count int               `json:"count"`
}

type ProjectCheckResponse struct {
	OK                bool   `json:"ok"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
	SourceBranchFound bool   `json:"source_branch_found"`
	SourceBranch      string `json:"source_branch"`
}

type GroupItemRequest struct {
	ProjectID        int64    `json:"project_id"`
	BranchOverride   string   `json:"branch_override"`
	StepsOverride    []string `json:"steps_override"`
	ArtifactOverride *bool    `json:"artifact_override"`
	DependsOn        []int64  `json:"depends_on"`
}

type GroupRequest struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Sequential  bool               `json:"sequential"`
	Items       []GroupItemRequest `json:"items"`
}

type GroupItemView struct {
	ProjectID        int64    `json:"project_id"`
	ProjectName      string   `json:"project_name,omitempty"`
	SortOrder        int      `json:"sort_order"`
	BranchOverride   string   `json:"branch_override,omitempty"`
	StepsOverride    []string `json:"steps_override,omitempty"`
	ArtifactOverride *bool    `json:"artifact_override,omitempty"`
	DependsOn        []int64  `json:"depends_on,omitempty"`
}

type GroupResponse struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Sequential  bool            `json:"sequential"`
	SortOrder   int             `json:"sort_order"`
	Items       []GroupItemView `json:"items"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type GroupsResponse struct {
	Items []GroupResponse `json:"items"`
	Count int             `json:"count"`
}

type RunView struct {
	ID                string          `json:"id"`
	Kind              string          `json:"kind"`
	TargetID          int64           `json:"target_id,omitempty"`
	TargetName        string          `json:"target_name"`
	Status            string          `json:"status"`
	Error             string          `json:"error,omitempty"`
	LogTail           string          `json:"log_tail,omitempty"`
	Targets           json.RawMessage `json:"targets" swaggertype:"array,object"`
	Events            json.RawMessage `json:"events" swaggertype:"array,object"`
	StartedByUsername string          `json:"started_by_username,omitempty"`
	StartedAt         *time.Time      `json:"started_at,omitempty"`
	FinishedAt        *time.Time      `json:"finished_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type RunsResponse struct {
	Items []RunView `json:"items"`
	Count int       `json:"count"`
}

type RunResponse struct {
	Run RunView `json:"run"`
}

func settingsResponse(settings domaingitlab.Settings) SettingsResponse {
	return SettingsResponse{
		BaseURL:           settings.BaseURL,
		SourceBranch:      settings.SourceBranch,
		UpdatedByUsername: settings.UpdatedByUsername,
		UpdatedAt:         formatTime(settings.UpdatedAt),
	}
}

func tokenResponse(token domaingitlab.UserToken, settings domaingitlab.Settings) TokenResponse {
	return TokenResponse{
		Configured: settings.BaseURL != "",
		BaseURL:    settings.BaseURL,
		HasToken:   token.HasToken,
		UpdatedAt:  formatTime(token.UpdatedAt),
	}
}

func projectResponse(project domaingitlab.Project, fallbackBranch string) ProjectResponse {
	steps := project.Steps
	if steps == nil {
		steps = []string{}
	}
	return ProjectResponse{
		ID:                    project.ID,
		Name:                  project.Name,
		ProjectID:             project.ProjectID,
		SourceBranch:          project.SourceBranch,
		Steps:                 steps,
		Artifact:              project.Artifact,
		SortOrder:             project.SortOrder,
		CreatedAt:             project.CreatedAt,
		UpdatedAt:             project.UpdatedAt,
		EffectiveSourceBranch: domaingitlab.EffectiveBranch(project.SourceBranch, fallbackBranch),
	}
}

func groupResponse(group domaingitlab.Group) GroupResponse {
	items := make([]GroupItemView, 0, len(group.Items))
	for _, item := range group.Items {
		items = append(items, GroupItemView{
			ProjectID:        item.ProjectID,
			ProjectName:      item.ProjectName,
			SortOrder:        item.SortOrder,
			BranchOverride:   item.BranchOverride,
			StepsOverride:    item.StepsOverride,
			ArtifactOverride: item.ArtifactOverride,
			DependsOn:        item.DependsOn,
		})
	}
	return GroupResponse{
		ID:          group.ID,
		Name:        group.Name,
		Description: group.Description,
		Sequential:  group.Sequential,
		SortOrder:   group.SortOrder,
		Items:       items,
		CreatedAt:   group.CreatedAt,
		UpdatedAt:   group.UpdatedAt,
	}
}

func runResponse(run domaingitlab.Run) RunView {
	return RunView{
		ID:                run.ID,
		Kind:              run.Kind,
		TargetID:          run.TargetID,
		TargetName:        run.TargetName,
		Status:            run.Status,
		Error:             run.Error,
		LogTail:           run.LogTail,
		Targets:           run.Targets,
		Events:            run.Events,
		StartedByUsername: run.StartedByUsername,
		StartedAt:         run.StartedAt,
		FinishedAt:        run.FinishedAt,
		CreatedAt:         run.CreatedAt,
		UpdatedAt:         run.UpdatedAt,
	}
}

func readProject(w http.ResponseWriter, r *http.Request) (domaingitlab.Project, error) {
	r.Body = http.MaxBytesReader(w, r.Body, domaingitlab.MaxRequestBytes)
	var req ProjectRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domaingitlab.Project{}, err
	}
	return domaingitlab.NewProject(req.Name, req.ProjectID, req.SourceBranch, req.Steps, req.Artifact)
}

func readGroup(w http.ResponseWriter, r *http.Request) (domaingitlab.Group, error) {
	r.Body = http.MaxBytesReader(w, r.Body, domaingitlab.MaxRequestBytes)
	var req GroupRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domaingitlab.Group{}, err
	}
	items := make([]domaingitlab.GroupItem, 0, len(req.Items))
	for _, item := range req.Items {
		items = append(items, domaingitlab.GroupItem{
			ProjectID:        item.ProjectID,
			BranchOverride:   item.BranchOverride,
			StepsOverride:    item.StepsOverride,
			ArtifactOverride: item.ArtifactOverride,
			DependsOn:        item.DependsOn,
		})
	}
	return domaingitlab.NewGroup(req.Name, req.Description, req.Sequential, items)
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}
