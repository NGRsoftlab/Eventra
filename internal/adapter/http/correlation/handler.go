package correlation

import (
	"context"
	"net/http"
	"sync"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/realtime"
	domaincorrelation "epsgen/internal/domain/correlation"
)

type Service interface {
	List(ctx context.Context) ([]domaincorrelation.Overview, error)
	Get(ctx context.Context, id int64) (domaincorrelation.Scenario, error)
	Create(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error)
	Update(ctx context.Context, id int64, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error)
	Delete(ctx context.Context, id int64) error
	Preview(ctx context.Context, item domaincorrelation.Scenario) (domaincorrelation.Preview, error)
	PCAP(ctx context.Context, item domaincorrelation.Scenario) ([]byte, error)
	Start(ctx context.Context, id int64) (domaincorrelation.Run, error)
	Cancel(ctx context.Context, runID string) (domaincorrelation.Run, error)
	GetRun(ctx context.Context, runID string) (domaincorrelation.Run, error)
	ListRuns(ctx context.Context, scenarioID int64, limit int) ([]domaincorrelation.Run, error)
	SetVerdict(ctx context.Context, runID string, verdict string, comment string) (domaincorrelation.Run, error)
}

type Handler struct {
	service        Service
	originPatterns []string
	scenarios      *realtime.Feed

	mu       sync.Mutex
	runFeeds map[*realtime.Feed]struct{}
}

func NewHandler(service Service, originPatterns []string) *Handler {
	handler := &Handler{service: service, originPatterns: originPatterns, runFeeds: map[*realtime.Feed]struct{}{}}
	handler.scenarios = realtime.NewFeed("correlation-scenarios", func(ctx context.Context) (any, error) {
		return handler.scenariosSnapshot(ctx)
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.scenarios}
}

func (h *Handler) Kick() {
	h.scenarios.Kick()
	h.mu.Lock()
	defer h.mu.Unlock()
	for feed := range h.runFeeds {
		feed.Kick()
	}
}

func (h *Handler) scenariosSnapshot(ctx context.Context) (ListResponse, error) {
	items, err := h.service.List(ctx)
	if err != nil {
		return ListResponse{}, err
	}
	views := summaryViews(items)
	return ListResponse{Items: views, Count: len(views)}, nil
}

func (h *Handler) runSnapshot(ctx context.Context, runID string) (RunResponse, error) {
	run, err := h.service.GetRun(ctx, runID)
	if err != nil {
		return RunResponse{}, err
	}
	return RunResponse{Run: runView(run)}, nil
}

func (h *Handler) trackRunFeed(feed *realtime.Feed) func() {
	h.mu.Lock()
	h.runFeeds[feed] = struct{}{}
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.runFeeds, feed)
		h.mu.Unlock()
	}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/correlation/scenarios", h.list)
	mux.HandleFunc("GET /api/correlation/scenarios/stream", h.streamScenarios)
	mux.HandleFunc("POST /api/correlation/scenarios", h.create)
	mux.HandleFunc("POST /api/correlation/scenarios/draft/preview", h.preview)
	mux.HandleFunc("POST /api/correlation/scenarios/draft/pcap", h.pcap)
	mux.HandleFunc("GET /api/correlation/scenarios/{id}", h.get)
	mux.HandleFunc("PUT /api/correlation/scenarios/{id}", h.save)
	mux.HandleFunc("DELETE /api/correlation/scenarios/{id}", h.delete)
	mux.HandleFunc("GET /api/correlation/scenarios/{id}/runs", h.listRuns)
	mux.HandleFunc("POST /api/correlation/scenarios/{id}/runs", h.start)
	mux.HandleFunc("GET /api/correlation/runs/{run_id}", h.getRun)
	mux.HandleFunc("GET /api/correlation/runs/{run_id}/stream", h.streamRun)
	mux.HandleFunc("POST /api/correlation/runs/{run_id}/cancel", h.cancel)
	mux.HandleFunc("PUT /api/correlation/runs/{run_id}/verdict", h.verdict)
}

// @Summary List correlation scenarios with their latest run
// @Description Traffic scenarios (kind=traffic) back the Traffic page and share storage, runs and verdicts with SIEM correlation scenarios.
// @Tags correlation
// @Produce json
// @Param kind query string false "Only scenarios of this kind" Enums(siem, traffic)
// @Success 200 {object} ListResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	response, err := h.scenariosSnapshot(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if raw := r.URL.Query().Get("kind"); raw != "" {
		kind, err := domaincorrelation.NormalizeKind(raw)
		if err != nil {
			httpx.Write(w, err)
			return
		}
		items := make([]ScenarioSummaryView, 0, len(response.Items))
		for _, item := range response.Items {
			if item.Kind == kind {
				items = append(items, item)
			}
		}
		response = ListResponse{Items: items, Count: len(items)}
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Stream correlation scenarios with their latest run over WebSocket
// @Description Each text frame carries a full ListResponse payload. Unchanged snapshots are suppressed; starting, progressing, finishing or cancelling a run and editing a scenario push a fresh frame at once.
// @Tags correlation
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/stream [get]
func (h *Handler) streamScenarios(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.scenarios, h.originPatterns)
}

// @Summary Create a correlation scenario
// @Tags correlation
// @Accept json
// @Produce json
// @Param scenario body ScenarioRequest true "Scenario"
// @Success 201 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	item, err := readScenario(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := h.service.Create(r.Context(), item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ItemResponse{Item: scenarioView(created)})
}

// @Summary Render the first iteration of a draft scenario without sending it
// @Tags correlation
// @Accept json
// @Produce json
// @Param scenario body ScenarioRequest true "Draft scenario"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/draft/preview [post]
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	item, err := readScenario(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	preview, err := h.service.Preview(r.Context(), item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, previewResponse(preview))
}

// @Summary Build the first iteration of a draft traffic scenario as a PCAP file without sending it
// @Tags correlation
// @Accept json
// @Produce application/vnd.tcpdump.pcap
// @Param scenario body ScenarioRequest true "Draft traffic scenario"
// @Success 200 {file} file
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/draft/pcap [post]
func (h *Handler) pcap(w http.ResponseWriter, r *http.Request) {
	item, err := readScenario(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	data, err := h.service.PCAP(r.Context(), item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="traffic.pcap"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// @Summary Get a correlation scenario
// @Tags correlation
// @Produce json
// @Param id path int true "Scenario ID"
// @Success 200 {object} ItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/{id} [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := h.service.Get(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scenarioView(item)})
}

// @Summary Update a correlation scenario
// @Tags correlation
// @Accept json
// @Produce json
// @Param id path int true "Scenario ID"
// @Param scenario body ScenarioRequest true "Scenario"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/{id} [put]
func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := readScenario(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.Update(r.Context(), id, item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scenarioView(updated)})
}

// @Summary Delete a correlation scenario with its runs
// @Tags correlation
// @Produce json
// @Param id path int true "Scenario ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/{id} [delete]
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

// @Summary List runs of a correlation scenario
// @Tags correlation
// @Produce json
// @Param id path int true "Scenario ID"
// @Param limit query int false "Maximum number of runs"
// @Success 200 {object} RunListResponse
// @Router /api/correlation/scenarios/{id}/runs [get]
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	runs, err := h.service.ListRuns(r.Context(), id, httpx.QueryInt(r, "limit", domaincorrelation.DefaultRunLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := runViews(runs)
	httpx.WriteJSON(w, http.StatusOK, RunListResponse{Items: views, Count: len(views)})
}

// @Summary Start a correlation scenario run
// @Tags correlation
// @Produce json
// @Param id path int true "Scenario ID"
// @Success 202 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/correlation/scenarios/{id}/runs [post]
func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	run, err := h.service.Start(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, RunResponse{Run: runView(run)})
}

// @Summary Get a correlation run with sent events
// @Tags correlation
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/correlation/runs/{run_id} [get]
func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	response, err := h.runSnapshot(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Stream a correlation run with sent events over WebSocket
// @Description Each text frame carries a full RunResponse payload. Unchanged snapshots are suppressed, every sent event and the end of the run push a fresh frame at once. The socket stays open after the run ends; the client closes it.
// @Tags correlation
// @Param run_id path string true "Run ID"
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/correlation/runs/{run_id}/stream [get]
func (h *Handler) streamRun(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")
	if _, err := h.service.GetRun(r.Context(), runID); err != nil {
		httpx.Write(w, err)
		return
	}
	feed := realtime.NewFeed("correlation-run", func(ctx context.Context) (any, error) {
		return h.runSnapshot(ctx, runID)
	})
	feed.SetBaseContext(r.Context())
	defer h.trackRunFeed(feed)()
	realtime.ServeFeed(w, r, feed, h.originPatterns)
}

// @Summary Cancel a running correlation run
// @Tags correlation
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/correlation/runs/{run_id}/cancel [post]
func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Cancel(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runView(run)})
}

// @Summary Record whether the SIEM correlation rule fired for a run
// @Tags correlation
// @Accept json
// @Produce json
// @Param run_id path string true "Run ID"
// @Param verdict body VerdictRequest true "Verdict"
// @Success 200 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/correlation/runs/{run_id}/verdict [put]
func (h *Handler) verdict(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domaincorrelation.MaxRequestBytes)
	var req VerdictRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	run, err := h.service.SetVerdict(r.Context(), r.PathValue("run_id"), req.Verdict, req.Comment)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runView(run)})
}
