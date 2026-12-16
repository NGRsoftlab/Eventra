package gitlab

import (
	"context"
	"net/http"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domaingitlab "epsgen/internal/domain/gitlab"
	"epsgen/internal/gitlab"
)

type Service interface {
	Settings(ctx context.Context) (domaingitlab.Settings, error)
	SaveSettings(ctx context.Context, baseURL string, sourceBranch string) (domaingitlab.Settings, error)
	Token(ctx context.Context) (domaingitlab.UserToken, domaingitlab.Settings, error)
	SaveToken(ctx context.Context, token string) (domaingitlab.UserToken, error)
	DeleteToken(ctx context.Context) error
	TestToken(ctx context.Context) (domaingitlab.Connection, error)
	Branches(ctx context.Context, projectID string, search string) ([]string, error)
	Jobs(ctx context.Context, projectID string, branch string) ([]string, error)
	Projects(ctx context.Context) ([]domaingitlab.Project, string, error)
	CreateProject(ctx context.Context, project domaingitlab.Project) (domaingitlab.Project, string, error)
	UpdateProject(ctx context.Context, id int64, project domaingitlab.Project) (domaingitlab.Project, string, error)
	DeleteProject(ctx context.Context, id int64) error
	CheckProject(ctx context.Context, id int64) (domaingitlab.ProjectCheck, error)
	Groups(ctx context.Context) ([]domaingitlab.Group, error)
	CreateGroup(ctx context.Context, group domaingitlab.Group) (domaingitlab.Group, error)
	UpdateGroup(ctx context.Context, id int64, group domaingitlab.Group) (domaingitlab.Group, error)
	DeleteGroup(ctx context.Context, id int64) error
	RunProject(ctx context.Context, id int64) (domaingitlab.Run, error)
	RunGroup(ctx context.Context, id int64) (domaingitlab.Run, error)
	Runs(ctx context.Context, limit int) ([]domaingitlab.Run, error)
	Run(ctx context.Context, runID string) (domaingitlab.Run, error)
	StopRun(ctx context.Context, runID string) (domaingitlab.Run, error)
	RetryRun(ctx context.Context, runID string) (domaingitlab.Run, error)
	Subscribe(ctx context.Context, runID string, buffer int) (domaingitlab.Run, gitlab.Subscription, error)
	RunnerStatus(runID string) (gitlab.RunStatus, bool)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gitlab/settings", h.getSettings)
	mux.HandleFunc("PUT /api/gitlab/settings", h.saveSettings)
	mux.HandleFunc("GET /api/gitlab/token", h.getToken)
	mux.HandleFunc("PUT /api/gitlab/token", h.saveToken)
	mux.HandleFunc("DELETE /api/gitlab/token", h.deleteToken)
	mux.HandleFunc("POST /api/gitlab/token/test", h.testToken)
	mux.HandleFunc("GET /api/gitlab/branches", h.listBranches)
	mux.HandleFunc("GET /api/gitlab/jobs", h.listJobs)
	mux.HandleFunc("GET /api/gitlab/projects", h.listProjects)
	mux.HandleFunc("POST /api/gitlab/projects", h.createProject)
	mux.HandleFunc("PUT /api/gitlab/projects/{id}", h.saveProject)
	mux.HandleFunc("DELETE /api/gitlab/projects/{id}", h.deleteProject)
	mux.HandleFunc("POST /api/gitlab/projects/{id}/check", h.checkProject)
	mux.HandleFunc("POST /api/gitlab/projects/{id}/run", h.runProject)
	mux.HandleFunc("GET /api/gitlab/groups", h.listGroups)
	mux.HandleFunc("POST /api/gitlab/groups", h.createGroup)
	mux.HandleFunc("PUT /api/gitlab/groups/{id}", h.saveGroup)
	mux.HandleFunc("DELETE /api/gitlab/groups/{id}", h.deleteGroup)
	mux.HandleFunc("POST /api/gitlab/groups/{id}/run", h.runGroup)
	mux.HandleFunc("GET /api/gitlab/runs", h.listRuns)
	mux.HandleFunc("GET /api/gitlab/runs/{run_id}", h.getRun)
	mux.HandleFunc("POST /api/gitlab/runs/{run_id}/stop", h.stopRun)
	mux.HandleFunc("POST /api/gitlab/runs/{run_id}/retry", h.retryRun)
	mux.HandleFunc("GET /api/gitlab/runs/{run_id}/stream", h.streamRun)
}

// @Summary Read GitLab connection settings (admin only)
// @Tags gitlab
// @Produce json
// @Success 200 {object} SettingsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/settings [get]
func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.service.Settings(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settingsResponse(settings))
}

// @Summary Save GitLab connection settings (admin only)
// @Tags gitlab
// @Accept json
// @Produce json
// @Param settings body SettingsRequest true "Connection payload"
// @Success 200 {object} SettingsResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/settings [put]
func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domaingitlab.MaxRequestBytes)
	var req SettingsRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	saved, err := h.service.SaveSettings(r.Context(), req.BaseURL, req.SourceBranch)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settingsResponse(saved))
}

// @Summary Read the state of the caller's personal GitLab token
// @Description The token is stored encrypted and is never returned, only has_token.
// @Tags gitlab
// @Produce json
// @Success 200 {object} TokenResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/token [get]
func (h *Handler) getToken(w http.ResponseWriter, r *http.Request) {
	token, settings, err := h.service.Token(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, tokenResponse(token, settings))
}

// @Summary Save the caller's personal GitLab token
// @Description Runs and GitLab requests of this user are made with this token.
// @Tags gitlab
// @Accept json
// @Produce json
// @Param token body TokenRequest true "Personal access token"
// @Success 200 {object} TokenResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/token [put]
func (h *Handler) saveToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domaingitlab.MaxRequestBytes)
	var req TokenRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	token, err := h.service.SaveToken(r.Context(), req.Token)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	_, settings, err := h.service.Token(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, tokenResponse(token, settings))
}

// @Summary Delete the caller's personal GitLab token
// @Tags gitlab
// @Success 204
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/token [delete]
func (h *Handler) deleteToken(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteToken(r.Context()); err != nil {
		httpx.Write(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// @Summary Check the caller's personal GitLab token against the configured GitLab
// @Tags gitlab
// @Produce json
// @Success 200 {object} ConnectionTestResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/token/test [post]
func (h *Handler) testToken(w http.ResponseWriter, r *http.Request) {
	identity, err := h.service.TestToken(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ConnectionTestResponse{
		OK:       true,
		BaseURL:  identity.BaseURL,
		Version:  identity.Version,
		Username: identity.Username,
	})
}

// @Summary List branches of a GitLab project (admin or gitlab role)
// @Description Reads the branches straight from GitLab, so the project does not have to be saved in epsgen yet.
// @Tags gitlab
// @Produce json
// @Param project_id query string true "Project ID or path with namespace in GitLab"
// @Param search query string false "Substring filter passed to GitLab"
// @Success 200 {object} BranchesResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/branches [get]
func (h *Handler) listBranches(w http.ResponseWriter, r *http.Request) {
	branches, err := h.service.Branches(r.Context(), r.URL.Query().Get("project_id"), r.URL.Query().Get("search"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := branches
	if items == nil {
		items = []string{}
	}
	httpx.WriteJSON(w, http.StatusOK, BranchesResponse{Items: items, Count: len(items)})
}

// @Summary List job names of a GitLab project (admin or gitlab role)
// @Description Job names come from the latest pipeline of the branch, so a branch without pipelines returns an empty list.
// @Tags gitlab
// @Produce json
// @Param project_id query string true "Project ID or path with namespace in GitLab"
// @Param branch query string false "Branch to read the pipeline from; defaults to the configured source branch"
// @Success 200 {object} JobsResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/jobs [get]
func (h *Handler) listJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := h.service.Jobs(r.Context(), r.URL.Query().Get("project_id"), r.URL.Query().Get("branch"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := jobs
	if items == nil {
		items = []string{}
	}
	httpx.WriteJSON(w, http.StatusOK, JobsResponse{Items: items, Count: len(items)})
}

// @Summary List configured GitLab projects (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Success 200 {object} ProjectsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects [get]
func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, fallback, err := h.service.Projects(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]ProjectResponse, 0, len(projects))
	for _, project := range projects {
		items = append(items, projectResponse(project, fallback))
	}
	httpx.WriteJSON(w, http.StatusOK, ProjectsResponse{Items: items, Count: len(items)})
}

// @Summary Create a GitLab project entry (admin or gitlab role)
// @Tags gitlab
// @Accept json
// @Produce json
// @Param project body ProjectRequest true "Project payload"
// @Success 200 {object} ProjectResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects [post]
func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	project, err := readProject(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, fallback, err := h.service.CreateProject(r.Context(), project)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, projectResponse(created, fallback))
}

// @Summary Update a GitLab project entry (admin or gitlab role)
// @Tags gitlab
// @Accept json
// @Produce json
// @Param id path int true "Project row ID"
// @Param project body ProjectRequest true "Project payload"
// @Success 200 {object} ProjectResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects/{id} [put]
func (h *Handler) saveProject(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	project, err := readProject(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, fallback, err := h.service.UpdateProject(r.Context(), id, project)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, projectResponse(updated, fallback))
}

// @Summary Delete a GitLab project entry (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param id path int true "Project row ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects/{id} [delete]
func (h *Handler) deleteProject(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.DeleteProject(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Verify that a project entry resolves in GitLab (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param id path int true "Project row ID"
// @Success 200 {object} ProjectCheckResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects/{id}/check [post]
func (h *Handler) checkProject(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	check, err := h.service.CheckProject(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ProjectCheckResponse{
		OK:                check.SourceBranchFound,
		Name:              check.Name,
		PathWithNamespace: check.PathWithNamespace,
		WebURL:            check.WebURL,
		DefaultBranch:     check.DefaultBranch,
		SourceBranchFound: check.SourceBranchFound,
		SourceBranch:      check.SourceBranch,
	})
}

// @Summary List GitLab project groups (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Success 200 {object} GroupsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/groups [get]
func (h *Handler) listGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := h.service.Groups(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]GroupResponse, 0, len(groups))
	for _, group := range groups {
		items = append(items, groupResponse(group))
	}
	httpx.WriteJSON(w, http.StatusOK, GroupsResponse{Items: items, Count: len(items)})
}

// @Summary Create a GitLab project group (admin or gitlab role)
// @Tags gitlab
// @Accept json
// @Produce json
// @Param group body GroupRequest true "Group payload"
// @Success 200 {object} GroupResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/groups [post]
func (h *Handler) createGroup(w http.ResponseWriter, r *http.Request) {
	group, err := readGroup(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := h.service.CreateGroup(r.Context(), group)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, groupResponse(created))
}

// @Summary Update a GitLab project group (admin or gitlab role)
// @Tags gitlab
// @Accept json
// @Produce json
// @Param id path int true "Group ID"
// @Param group body GroupRequest true "Group payload"
// @Success 200 {object} GroupResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/groups/{id} [put]
func (h *Handler) saveGroup(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	group, err := readGroup(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.UpdateGroup(r.Context(), id, group)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, groupResponse(updated))
}

// @Summary Delete a GitLab project group (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param id path int true "Group ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/gitlab/groups/{id} [delete]
func (h *Handler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.DeleteGroup(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Run the pipeline sequence for a single project (admin or gitlab role)
// @Description Creates a temporary branch from the source branch, plays the configured manual jobs in order, then deletes the branch.
// @Tags gitlab
// @Produce json
// @Param id path int true "Project row ID"
// @Success 202 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/projects/{id}/run [post]
func (h *Handler) runProject(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, h.service.RunProject)
}

// @Summary Run the pipeline sequence for every project in a group (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param id path int true "Group ID"
// @Success 202 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/groups/{id}/run [post]
func (h *Handler) runGroup(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, h.service.RunGroup)
}

func (h *Handler) run(w http.ResponseWriter, r *http.Request, start func(context.Context, int64) (domaingitlab.Run, error)) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	run, err := start(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, RunResponse{Run: runResponse(run)})
}

// @Summary List recent GitLab runs (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param limit query int false "Page size (default 50, max 200)"
// @Success 200 {object} RunsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/gitlab/runs [get]
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.Runs(r.Context(), httpx.QueryInt(r, "limit", domaingitlab.RunsDefaultLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]RunView, 0, len(runs))
	for _, run := range runs {
		items = append(items, runResponse(run))
	}
	httpx.WriteJSON(w, http.StatusOK, RunsResponse{Items: items, Count: len(items)})
}

// @Summary Read a single GitLab run (admin or gitlab role)
// @Tags gitlab
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/gitlab/runs/{run_id} [get]
func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Run(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runResponse(run)})
}

// @Summary Stop a running GitLab run (admin or gitlab role)
// @Description Already-started GitLab jobs keep running; epsgen stops waiting and removes the temporary branches.
// @Tags gitlab
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/gitlab/runs/{run_id}/stop [post]
func (h *Handler) stopRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.StopRun(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runResponse(run)})
}

// @Summary Retry a finished GitLab run (admin or gitlab role)
// @Description Starts a new run with the current project or group configuration and the caller's token.
// @Tags gitlab
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 202 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/gitlab/runs/{run_id}/retry [post]
func (h *Handler) retryRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.RetryRun(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, RunResponse{Run: runResponse(run)})
}

// @Summary Stream the live log of a GitLab run (admin or gitlab role)
// @Description Server-sent events. Emits a tail event with the buffered log, then one event per new line, and end when the run finishes.
// @Tags gitlab
// @Produce plain
// @Param run_id path string true "Run ID"
// @Success 200 {string} string "text/event-stream"
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/gitlab/runs/{run_id}/stream [get]
func (h *Handler) streamRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("run_id"))
	if runID == "" {
		httpx.Write(w, domaingitlab.ErrRunIDRequired)
		return
	}
	run, subscription, err := h.service.Subscribe(r.Context(), runID, 512)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if subscription.Cancel != nil {
		defer subscription.Cancel()
	}

	stream, ok := httpx.NewStream(w)
	if !ok {
		return
	}

	if subscription.Lines == nil || !subscription.Found {
		if run.LogTail != "" {
			stream.Event("tail", run.LogTail)
		}
		stream.Event("end", run.Status)
		return
	}
	if subscription.Tail != "" {
		stream.Event("tail", subscription.Tail)
	}
	stream.Event("status", run.Status)
	if subscription.Terminal {
		stream.Event("end", run.Status)
		return
	}

	ctx := r.Context()
	ticker := time.NewTicker(httpx.StreamPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-subscription.Lines:
			if !ok {
				if status, found := h.service.RunnerStatus(runID); found {
					stream.Event("end", status.Status)
				} else {
					stream.Event("end", "finished")
				}
				return
			}
			if !stream.Line(line) {
				return
			}
		case <-ticker.C:
			if !stream.Ping() {
				return
			}
		}
	}
}
