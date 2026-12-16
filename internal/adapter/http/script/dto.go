package script

import (
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domainscript "epsgen/internal/domain/script"
)

type FileView struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Editable bool   `json:"editable"`
}

type FileRequest struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type EnvironmentVariable struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

type View struct {
	ID             int64                 `json:"id"`
	Name           string                `json:"name"`
	Description    string                `json:"description"`
	PythonVersion  string                `json:"python_version"`
	CPUCores       float64               `json:"cpu_cores"`
	MemMB          int                   `json:"mem_mb"`
	TimeoutMinutes int                   `json:"timeout_minutes"`
	Entrypoint     string                `json:"entrypoint"`
	Files          []FileView            `json:"files"`
	Requirements   string                `json:"requirements"`
	Environment    []EnvironmentVariable `json:"environment"`
	Arguments      string                `json:"arguments"`
	RunnerHostID   int64                 `json:"runner_host_id"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
}

type RunView struct {
	ID             string     `json:"id"`
	ScriptID       int64      `json:"script_id"`
	ScriptName     string     `json:"script_name"`
	RunnerHostID   int64      `json:"runner_host_id"`
	RunnerHostName string     `json:"runner_host_name"`
	Status         string     `json:"status"`
	ExitCode       *int       `json:"exit_code,omitempty"`
	Error          string     `json:"error,omitempty"`
	LogTail        string     `json:"log_tail,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type ListResponse struct {
	Items []View `json:"items"`
	Count int    `json:"count"`
	Total int    `json:"total"`
}

type ItemResponse struct {
	Item View `json:"item"`
}

type RunListResponse struct {
	Items []RunView `json:"items"`
	Count int       `json:"count"`
}

type RunResponse struct {
	Run RunView `json:"run"`
}

type RunnerView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Local bool   `json:"local"`
}

type RunnerListResponse struct {
	Items []RunnerView `json:"items"`
	Count int          `json:"count"`
}

type DirectoryRequest struct {
	Path string `json:"path"`
}

type RenameFileRequest struct {
	Name string `json:"name"`
}

type RenameDirectoryRequest struct {
	Path    string `json:"path"`
	NewPath string `json:"new_path"`
}

type Request struct {
	Name           string                `json:"name"`
	Description    string                `json:"description"`
	PythonVersion  string                `json:"python_version"`
	CPUCores       float64               `json:"cpu_cores"`
	MemMB          int                   `json:"mem_mb"`
	TimeoutMinutes int                   `json:"timeout_minutes"`
	Entrypoint     string                `json:"entrypoint"`
	Files          []FileRequest         `json:"files"`
	Requirements   string                `json:"requirements"`
	Environment    []EnvironmentVariable `json:"environment"`
	Arguments      string                `json:"arguments"`
	RunnerHostID   int64                 `json:"runner_host_id"`
}

func environmentVariables(items []EnvironmentVariable) []domainscript.EnvironmentVariable {
	result := make([]domainscript.EnvironmentVariable, 0, len(items))
	for _, item := range items {
		result = append(result, domainscript.EnvironmentVariable{Enabled: item.Enabled, Name: item.Name, Value: item.Value})
	}
	return result
}

func readScript(r *http.Request) (domainscript.Script, error) {
	var req Request
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainscript.Script{}, err
	}
	files := make([]domainscript.File, 0, len(req.Files))
	for _, file := range req.Files {
		files = append(files, domainscript.File{Name: file.Name, Content: []byte(file.Content)})
	}
	return domainscript.New(domainscript.Script{
		Name:           req.Name,
		Description:    req.Description,
		PythonVersion:  req.PythonVersion,
		CPUCores:       req.CPUCores,
		MemMB:          req.MemMB,
		TimeoutMinutes: req.TimeoutMinutes,
		Entrypoint:     req.Entrypoint,
		Files:          files,
		Requirements:   req.Requirements,
		Environment:    environmentVariables(req.Environment),
		Arguments:      req.Arguments,
		RunnerHostID:   req.RunnerHostID,
	})
}

func readScriptMetadata(r *http.Request) (domainscript.Script, error) {
	var req Request
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainscript.Script{}, err
	}
	return domainscript.NewMetadata(domainscript.Script{
		Name:           req.Name,
		Description:    req.Description,
		PythonVersion:  req.PythonVersion,
		CPUCores:       req.CPUCores,
		MemMB:          req.MemMB,
		TimeoutMinutes: req.TimeoutMinutes,
		Entrypoint:     req.Entrypoint,
		Requirements:   req.Requirements,
		Environment:    environmentVariables(req.Environment),
		Arguments:      req.Arguments,
		RunnerHostID:   req.RunnerHostID,
	})
}

func scriptView(item domainscript.Script) View {
	infos := item.FileInfos()
	files := make([]FileView, 0, len(infos))
	for _, info := range infos {
		files = append(files, FileView{Name: info.Name, Size: info.Size, Editable: info.Editable})
	}
	environment := make([]EnvironmentVariable, 0, len(item.Environment))
	for _, variable := range item.Environment {
		environment = append(environment, EnvironmentVariable{Enabled: variable.Enabled, Name: variable.Name, Value: variable.Value})
	}
	return View{
		ID:             item.ID,
		Name:           item.Name,
		Description:    item.Description,
		PythonVersion:  item.PythonVersion,
		CPUCores:       item.CPUCores,
		MemMB:          item.MemMB,
		TimeoutMinutes: item.TimeoutMinutes,
		Entrypoint:     item.Entrypoint,
		Files:          files,
		Requirements:   item.Requirements,
		Environment:    environment,
		Arguments:      item.Arguments,
		RunnerHostID:   item.RunnerHostID,
		CreatedAt:      item.CreatedAt,
		UpdatedAt:      item.UpdatedAt,
	}
}

func scriptViews(items []domainscript.Script) []View {
	result := make([]View, 0, len(items))
	for _, item := range items {
		result = append(result, scriptView(item))
	}
	return result
}

func runView(run domainscript.Run) RunView {
	return RunView{
		ID:             run.ID,
		ScriptID:       run.ScriptID,
		ScriptName:     run.ScriptName,
		RunnerHostID:   run.RunnerHostID,
		RunnerHostName: run.RunnerHostName,
		Status:         run.Status,
		ExitCode:       run.ExitCode,
		Error:          run.Error,
		LogTail:        run.LogTail,
		StartedAt:      run.StartedAt,
		FinishedAt:     run.FinishedAt,
		CreatedAt:      run.CreatedAt,
		UpdatedAt:      run.UpdatedAt,
	}
}

func runViews(runs []domainscript.Run) []RunView {
	result := make([]RunView, 0, len(runs))
	for _, run := range runs {
		result = append(result, runView(run))
	}
	return result
}
