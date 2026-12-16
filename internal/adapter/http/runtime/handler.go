package runtime

import (
	"context"
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/http/loadjob"
	"epsgen/internal/adapter/realtime"
	"epsgen/internal/domain/audit"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
	loadjobusecase "epsgen/internal/usecase/loadjob"
)

type Service interface {
	State(ctx context.Context) (loadjobusecase.State, error)
	Overview(ctx context.Context) (loadjobusecase.Overview, error)
	OrchestrationStatus() orchestrator.Status
}

type StateResponse struct {
	Status        string                `json:"status"`
	UpdatedAt     string                `json:"updated_at"`
	LoadJobs      []loadjob.SummaryView `json:"load_jobs"`
	Orchestration orchestrator.Status   `json:"orchestration"`
	Generator     GeneratorView         `json:"generator"`
}

type GeneratorView struct {
	Available bool `json:"available"`
}

type OverviewRuntime struct {
	PlannedRate float64 `json:"planned_rate"`
	ActualEPS   int     `json:"actual_eps"`
	Workers     int     `json:"workers"`
}

type OverviewTotals struct {
	Generated   uint64 `json:"generated"`
	Sent        uint64 `json:"sent"`
	Dropped     uint64 `json:"dropped"`
	Errors      uint64 `json:"errors"`
	TotalJobs   int    `json:"total_jobs"`
	RunningJobs int    `json:"running_jobs"`
	Sources     int    `json:"sources"`
}

type OverviewErrorRow struct {
	JobID         int64                   `json:"job_id"`
	JobName       string                  `json:"job_name"`
	State         string                  `json:"state"`
	Target        string                  `json:"target"`
	TargetDetails []string                `json:"target_details,omitempty"`
	TotalErrors   uint64                  `json:"total_errors"`
	LastError     string                  `json:"last_error,omitempty"`
	UpdatedAt     string                  `json:"updated_at,omitempty"`
	ErrorSummary  []executor.ErrorSummary `json:"error_summary,omitempty"`
}

type OverviewResponse struct {
	Status    string             `json:"status"`
	UpdatedAt string             `json:"updated_at"`
	Runtime   OverviewRuntime    `json:"runtime"`
	Totals    OverviewTotals     `json:"totals"`
	Errors    []OverviewErrorRow `json:"errors,omitempty"`
	Generator GeneratorView      `json:"generator"`
}

type Handler struct {
	service        Service
	audit          audit.Recorder
	originPatterns []string
	overview       *realtime.Feed
	monitor        *realtime.Feed
}

func NewHandler(service Service, recorder audit.Recorder, originPatterns []string) *Handler {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	handler := &Handler{service: service, audit: recorder, originPatterns: originPatterns}
	handler.overview = realtime.NewFeed("overview", func(ctx context.Context) (any, error) {
		return handler.overviewResponse(ctx)
	})
	handler.monitor = realtime.NewFeed("monitor", func(ctx context.Context) (any, error) {
		return handler.stateResponse(ctx)
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.overview, h.monitor}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/orchestration/status", h.orchestrationStatus)
	mux.HandleFunc("GET /api/runtime/state", h.state)
	mux.HandleFunc("GET /api/runtime/stream", h.streamOverview)
	mux.HandleFunc("GET /api/runtime/monitor/stream", h.streamMonitor)
}

// @Summary Current runtime snapshot
// @Tags runtime
// @Produce json
// @Success 200 {object} StateResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/runtime/state [get]
func (h *Handler) state(w http.ResponseWriter, r *http.Request) {
	state, err := h.stateResponse(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, state)
}

// @Summary Stream overview snapshots over WebSocket
// @Description Each text frame carries a slim OverviewResponse payload (pre-aggregated totals and compact error rows) for the dashboard overview. Unchanged snapshots are suppressed and keep-alive pings are sent periodically. Use /api/runtime/monitor/stream for the detailed per-job view.
// @Tags runtime
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/runtime/stream [get]
func (h *Handler) streamOverview(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.overview, h.originPatterns)
}

// @Summary Stream detailed monitoring snapshots over WebSocket
// @Description Each text frame carries a full StateResponse payload (reservations, per-job runtime status/metrics/errors) for the load jobs and overview pages. Unchanged snapshots are suppressed and keep-alive pings are sent periodically.
// @Tags runtime
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/runtime/monitor/stream [get]
func (h *Handler) streamMonitor(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.monitor, h.originPatterns)
}

// @Summary Runtime orchestration status
// @Tags orchestration
// @Produce json
// @Success 200 {object} orchestrator.Status
// @Router /api/orchestration/status [get]
func (h *Handler) orchestrationStatus(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, h.service.OrchestrationStatus())
}

func (h *Handler) stateResponse(ctx context.Context) (StateResponse, error) {
	state, err := h.service.State(ctx)
	if err != nil {
		return StateResponse{}, err
	}
	return StateResponse{
		Status:        "ok",
		UpdatedAt:     state.UpdatedAt.Format(time.RFC3339Nano),
		LoadJobs:      loadjob.SummaryViews(state.Jobs),
		Orchestration: state.Orchestration,
		Generator:     GeneratorView{Available: state.GeneratorAvailable},
	}, nil
}

func (h *Handler) overviewResponse(ctx context.Context) (OverviewResponse, error) {
	overview, err := h.service.Overview(ctx)
	if err != nil {
		return OverviewResponse{}, err
	}
	rows := make([]OverviewErrorRow, 0, len(overview.Errors))
	for _, row := range overview.Errors {
		rows = append(rows, OverviewErrorRow{
			JobID:         row.JobID,
			JobName:       row.JobName,
			State:         row.State,
			Target:        row.Target,
			TargetDetails: row.TargetDetails,
			TotalErrors:   row.TotalErrors,
			LastError:     row.LastError,
			UpdatedAt:     row.UpdatedAt,
			ErrorSummary:  row.ErrorSummary,
		})
	}
	return OverviewResponse{
		Status:    "ok",
		UpdatedAt: overview.UpdatedAt.Format(time.RFC3339Nano),
		Runtime: OverviewRuntime{
			PlannedRate: overview.PlannedRate,
			ActualEPS:   overview.ActualEPS,
			Workers:     overview.Workers,
		},
		Totals: OverviewTotals{
			Generated:   overview.Totals.Generated,
			Sent:        overview.Totals.Sent,
			Dropped:     overview.Totals.Dropped,
			Errors:      overview.Totals.Errors,
			TotalJobs:   overview.Totals.TotalJobs,
			RunningJobs: overview.Totals.RunningJobs,
			Sources:     overview.Totals.Sources,
		},
		Errors:    rows,
		Generator: GeneratorView{Available: overview.GeneratorAvailable},
	}, nil
}
