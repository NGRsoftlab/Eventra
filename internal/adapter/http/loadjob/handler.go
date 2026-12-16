package loadjob

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/realtime"
	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	loadjobusecase "epsgen/internal/usecase/loadjob"
)

type Service interface {
	Summaries(ctx context.Context) ([]domainloadjob.Summary, error)
	Get(ctx context.Context, id int64) (domainloadjob.View, error)
	Create(ctx context.Context, job domainloadjob.Job) (domainloadjob.View, error)
	Save(ctx context.Context, id int64, job domainloadjob.Job, stopRunning bool) (domainloadjob.View, error)
	Delete(ctx context.Context, id int64) error
	Start(ctx context.Context, id int64) (domainloadjob.View, error)
	Restart(ctx context.Context, id int64) (domainloadjob.View, error)
	Stop(ctx context.Context, id int64) (domainloadjob.View, error)
	StopAll(ctx context.Context) (int, []string)
	Preview(ctx context.Context, cfg executor.Config, count int) ([]domainloadjob.PreviewPayload, error)
	PreviewSaved(ctx context.Context, id int64, count int) ([]domainloadjob.PreviewPayload, error)
	SendOne(ctx context.Context, cfg executor.Config, sourceIndex int, executorHostID int64) error
	SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, executorHostID int64) (int, error)
	Executors() []domainloadjob.ExecutorOption
	Runs(ctx context.Context, jobID int64, limit int) ([]loadjobusecase.RunView, error)
	RunErrors(ctx context.Context, runID int64) ([]domainloadjob.RunError, error)
	ErrorStats(ctx context.Context, jobID int64, days int) ([]domainloadjob.ErrorStat, error)
	Placement(ctx context.Context, jobID int64) (domainloadjob.PlacementOverview, error)
	ExecutorLabel(hostID int64) string
	PlacementAlerts(ctx context.Context) domainloadjob.PlacementAlerts
	SetNodeDraining(ctx context.Context, hostID int64, draining bool) error
	Folders(ctx context.Context) ([]domainloadjob.Folder, error)
	CreateFolder(ctx context.Context, name string) (domainloadjob.Folder, error)
	RenameFolder(ctx context.Context, id int64, name string) (domainloadjob.Folder, error)
	DeleteFolder(ctx context.Context, id int64) error
	MoveJobs(ctx context.Context, folderID int64, jobIDs []int64) (int64, error)
}

type Handler struct {
	service        Service
	originPatterns []string
	placementFeed  *realtime.Feed
	alertsFeed     *realtime.Feed
}

func NewHandler(service Service, originPatterns []string) *Handler {
	handler := &Handler{service: service, originPatterns: originPatterns}
	handler.placementFeed = realtime.NewFeed("placement", func(ctx context.Context) (any, error) {
		return handler.placementSnapshot(ctx, 0)
	})
	handler.alertsFeed = realtime.NewFeed("placement-alerts", func(ctx context.Context) (any, error) {
		return placementAlertsResponse(service.PlacementAlerts(ctx)), nil
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.placementFeed, h.alertsFeed}
}

func (h *Handler) placementSnapshot(ctx context.Context, jobID int64) (PlacementResponse, error) {
	overview, err := h.service.Placement(ctx, jobID)
	if err != nil {
		return PlacementResponse{}, err
	}
	return placementResponse(overview, h.service.ExecutorLabel), nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/load-jobs/list", h.list)
	mux.HandleFunc("POST /api/load-jobs", h.create)
	mux.HandleFunc("POST /api/load-jobs/draft/preview", h.preview)
	mux.HandleFunc("POST /api/load-jobs/draft/send-one", h.sendOne)
	mux.HandleFunc("POST /api/load-jobs/draft/send-batch", h.sendBatch)
	mux.HandleFunc("POST /api/load-jobs/stop-all", h.stopAll)
	mux.HandleFunc("GET /api/load-jobs/executors", h.executors)
	mux.HandleFunc("GET /api/placement", h.placement)
	mux.HandleFunc("GET /api/placement/stream", h.streamPlacement)
	mux.HandleFunc("GET /api/placement/alerts/stream", h.streamPlacementAlerts)
	mux.HandleFunc("PUT /api/placement/nodes/{id}/drain", h.drain)
	mux.HandleFunc("GET /api/load-jobs/{id}", h.get)
	mux.HandleFunc("PUT /api/load-jobs/{id}", h.save)
	mux.HandleFunc("DELETE /api/load-jobs/{id}", h.delete)
	mux.HandleFunc("POST /api/load-jobs/{id}/preview", h.previewSaved)
	mux.HandleFunc("POST /api/load-jobs/{id}/start", h.start)
	mux.HandleFunc("POST /api/load-jobs/{id}/restart", h.restart)
	mux.HandleFunc("POST /api/load-jobs/{id}/stop", h.stop)
	mux.HandleFunc("GET /api/load-jobs/{id}/runs", h.runs)
	mux.HandleFunc("GET /api/load-jobs/{id}/runs/{run_id}/errors", h.runErrors)
	mux.HandleFunc("GET /api/load-jobs/{id}/error-stats", h.errorStats)
	mux.HandleFunc("GET /api/load-job-folders", h.folders)
	mux.HandleFunc("POST /api/load-job-folders", h.createFolder)
	mux.HandleFunc("PUT /api/load-job-folders/{id}", h.renameFolder)
	mux.HandleFunc("DELETE /api/load-job-folders/{id}", h.deleteFolder)
	mux.HandleFunc("PUT /api/load-job-folders/{id}/jobs", h.moveJobs)
}

// @Summary List active lightweight generator jobs
// @Tags generator
// @Produce json
// @Success 200 {object} ListResponse
// @Router /api/load-jobs/list [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	summaries, err := h.service.Summaries(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := SummaryViews(summaries)
	httpx.WriteJSON(w, http.StatusOK, ListResponse{Items: items, Count: len(items)})
}

// @Summary List executors a load job can be pinned to
// @Description Empty list means every job runs on the built-in generator.
// @Tags generator
// @Produce json
// @Success 200 {object} ExecutorListResponse
// @Router /api/load-jobs/executors [get]
func (h *Handler) executors(w http.ResponseWriter, _ *http.Request) {
	items := ExecutorOptionViews(h.service.Executors())
	httpx.WriteJSON(w, http.StatusOK, ExecutorListResponse{Items: items, Count: len(items)})
}

// @Summary Placement of running load jobs across generators
// @Description Nodes with health, lease and quarantine, slices of running jobs and the placement journal. Admin only.
// @Tags generator
// @Produce json
// @Param job_id query int false "Only the journal of this job"
// @Success 200 {object} PlacementResponse
// @Router /api/placement [get]
func (h *Handler) placement(w http.ResponseWriter, r *http.Request) {
	response, err := h.placementSnapshot(r.Context(), httpx.QueryInt64(r, "job_id", 0))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Stream placement snapshots over WebSocket
// @Description Each text frame carries a full PlacementResponse payload: nodes, slices of running jobs and the whole placement journal. Unchanged snapshots are suppressed, a drain toggle pushes a fresh frame at once. Admin only.
// @Tags generator
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/placement/stream [get]
func (h *Handler) streamPlacement(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.placementFeed, h.originPatterns)
}

// @Summary Stream generator alerts over WebSocket
// @Description Each text frame carries a PlacementAlertsResponse: how many generators there are, how many can take new slices and which ones are offline or quarantined. Drained generators are not alerts. A frame is sent only when the summary changes, a drain toggle pushes one at once. Admin only.
// @Tags generator
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/placement/alerts/stream [get]
func (h *Handler) streamPlacementAlerts(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.alertsFeed, h.originPatterns)
}

// @Summary Take a generator out of rotation or bring it back
// @Description A drained generator gets no new slices and the slices of spread jobs move off it. 0 is the built-in generator. Admin only.
// @Tags generator
// @Accept json
// @Param id path int true "Executor host id, 0 for the built-in generator"
// @Param body body DrainRequest true "Drain flag"
// @Success 204
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/placement/nodes/{id}/drain [put]
func (h *Handler) drain(w http.ResponseWriter, r *http.Request) {
	hostID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || hostID < 0 {
		httpx.Write(w, domain.Invalid("id must be a non-negative integer"))
		return
	}
	var req DrainRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.SetNodeDraining(r.Context(), hostID, req.Draining); err != nil {
		httpx.Write(w, err)
		return
	}
	h.placementFeed.Kick()
	h.alertsFeed.Kick()
	w.WriteHeader(http.StatusNoContent)
}

// @Summary Get saved lightweight generator job by id
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Success 200 {object} ItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id} [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	view, err := h.service.Get(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: JobViewOf(view)})
}

// @Summary Create saved lightweight generator job
// @Tags generator
// @Accept json
// @Produce json
// @Param config body Request true "Saved generator job"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	job, err := readJob(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	view, err := h.service.Create(r.Context(), job)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: JobViewOf(view)})
}

// @Summary Save lightweight generator job
// @Tags generator
// @Accept json
// @Produce json
// @Param id path int true "Generator job ID"
// @Param config body Request true "Saved generator job"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id} [put]
func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	job, err := readJob(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	id := int64(0)
	if raw := strings.TrimSpace(r.PathValue("id")); raw != "" {
		parsed, err := httpx.PathInt64(r, "id")
		if err != nil {
			httpx.Write(w, err)
			return
		}
		id = parsed
	}
	view, err := h.service.Save(r.Context(), id, job, httpx.QueryBool(r, "stop_running", false))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: JobViewOf(view)})
}

// @Summary Delete saved lightweight generator job by id
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id} [delete]
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Start saved lightweight generator job by id
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Success 200 {object} ActionResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id}/start [post]
func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	h.action(w, r, "start", h.service.Start)
}

// @Summary Restart saved lightweight generator job by id
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Success 200 {object} ActionResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id}/restart [post]
func (h *Handler) restart(w http.ResponseWriter, r *http.Request) {
	h.action(w, r, "restart", h.service.Restart)
}

// @Summary Stop saved lightweight generator job by id
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Success 200 {object} ActionResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id}/stop [post]
func (h *Handler) stop(w http.ResponseWriter, r *http.Request) {
	h.action(w, r, "stop", h.service.Stop)
}

func (h *Handler) action(w http.ResponseWriter, r *http.Request, action string,
	run func(context.Context, int64) (domainloadjob.View, error)) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	view, err := run(r.Context(), id)
	if err != nil {
		writeStartError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ActionResponseOf(action, view))
}

// @Summary Stop every running generator
// @Tags generator
// @Produce json
// @Success 200 {object} StopAllResponse
// @Router /api/load-jobs/stop-all [post]
func (h *Handler) stopAll(w http.ResponseWriter, r *http.Request) {
	stopped, errs := h.service.StopAll(r.Context())
	httpx.WriteJSON(w, http.StatusOK, StopAllResponse{Status: "ok", Stopped: stopped, Errors: errs})
}

// @Summary Preview lightweight generator payloads
// @Tags generator
// @Accept json
// @Produce json
// @Param preview body PreviewRequest true "Generator preview request"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs/draft/preview [post]
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	var req PreviewRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	payloads, err := h.service.Preview(r.Context(), req.Config, req.Count)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponseOf(payloads))
}

// @Summary Send a single generated event from one draft source
// @Tags generator
// @Accept json
// @Produce json
// @Param send body SendOneRequest true "Single event request"
// @Success 200 {object} SendOneResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/load-jobs/draft/send-one [post]
func (h *Handler) sendOne(w http.ResponseWriter, r *http.Request) {
	var req SendOneRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		req.Config.Name = name
	}
	if err := h.service.SendOne(r.Context(), req.Config, req.SourceIndex, req.ExecutorHostID); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SendOneResponse{Status: "ok", Sent: true})
}

// @Summary Send several generated events from one draft source
// @Tags generator
// @Accept json
// @Produce json
// @Param send body SendBatchRequest true "Batch of single events"
// @Success 200 {object} SendBatchResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/load-jobs/draft/send-batch [post]
func (h *Handler) sendBatch(w http.ResponseWriter, r *http.Request) {
	var req SendBatchRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		req.Config.Name = name
	}
	sent, err := h.service.SendBatch(r.Context(), req.Config, req.SourceIndex, req.Count, req.ExecutorHostID)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SendBatchResponse{Status: "ok", Sent: sent})
}

// @Summary Preview saved lightweight generator payloads by id
// @Tags generator
// @Accept json
// @Produce json
// @Param id path int true "Generator job ID"
// @Param preview body PreviewSavedRequest true "Generator preview options"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/load-jobs/{id}/preview [post]
func (h *Handler) previewSaved(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	var req PreviewSavedRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	payloads, err := h.service.PreviewSaved(r.Context(), id, req.Count)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponseOf(payloads))
}

// @Summary List finished runs of a load job
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Param limit query int false "Maximum number of runs"
// @Success 200 {object} RunListResponse
// @Router /api/load-jobs/{id}/runs [get]
func (h *Handler) runs(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	runs, err := h.service.Runs(r.Context(), id, httpx.QueryInt(r, "limit", domainloadjob.DefaultRunLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := RunViews(runs)
	httpx.WriteJSON(w, http.StatusOK, RunListResponse{Items: items, Count: len(items)})
}

// @Summary List error breakdown of a finished run
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Param run_id path int true "Run ID"
// @Success 200 {object} RunErrorListResponse
// @Router /api/load-jobs/{id}/runs/{run_id}/errors [get]
func (h *Handler) runErrors(w http.ResponseWriter, r *http.Request) {
	runID, err := httpx.PathInt64(r, "run_id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items, err := h.service.RunErrors(r.Context(), runID)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := runErrorViews(items)
	httpx.WriteJSON(w, http.StatusOK, RunErrorListResponse{Items: views, Count: len(views)})
}

// @Summary Aggregated error statistics of a load job
// @Tags generator
// @Produce json
// @Param id path int true "Generator job ID"
// @Param days query int false "Look back window in days"
// @Success 200 {object} ErrorStatsResponse
// @Router /api/load-jobs/{id}/error-stats [get]
func (h *Handler) errorStats(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items, err := h.service.ErrorStats(r.Context(), id, httpx.QueryInt(r, "days", 0))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := errorStatViews(items)
	httpx.WriteJSON(w, http.StatusOK, ErrorStatsResponse{Items: views, Count: len(views)})
}

func readJob(r *http.Request) (domainloadjob.Job, error) {
	var req Request
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainloadjob.Job{}, err
	}
	return JobFromRequest(req)
}

func JobFromRequest(req Request) (domainloadjob.Job, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.Config.Name)
	}
	if name == "" {
		return domainloadjob.Job{}, domainloadjob.ErrNameRequired
	}
	req.Config.Name = name
	if _, _, _, err := executor.TargetFromConfig(req.Config); err != nil {
		return domainloadjob.Job{}, domain.Invalid("%s", err.Error())
	}
	if err := domainloadjob.ValidateEventLimit(req.Config); err != nil {
		return domainloadjob.Job{}, err
	}
	raw, err := json.Marshal(req.Config)
	if err != nil {
		return domainloadjob.Job{}, domain.Invalid("%s", err.Error())
	}
	mode, executorHostID, executorHostIDs, err := domainloadjob.NormalizeExecutorSelection(
		req.ExecutorMode, req.ExecutorHostID, req.ExecutorHostIDs)
	if err != nil {
		return domainloadjob.Job{}, err
	}
	return domainloadjob.Job{
		Name:            name,
		Config:          raw,
		Enabled:         true,
		State:           domainloadjob.StateStopped,
		ExecutorHostID:  executorHostID,
		ExecutorMode:    mode,
		ExecutorHostIDs: executorHostIDs,
	}, nil
}

func writeStartError(w http.ResponseWriter, err error) {
	if _, ok := domain.AsError(err); ok {
		httpx.Write(w, err)
		return
	}
	httpx.WriteBadRequest(w, err.Error())
}
