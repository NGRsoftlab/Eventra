package remotehost

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/realtime"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/playbook"
)

type Service interface {
	List(ctx context.Context) ([]domainremotehost.Host, error)
	Get(ctx context.Context, id int64) (domainremotehost.Host, error)
	Create(ctx context.Context, host domainremotehost.Host) (domainremotehost.Host, error)
	Update(ctx context.Context, id int64, host domainremotehost.Host) (domainremotehost.Host, error)
	Delete(ctx context.Context, id int64, force bool) error
	Check(ctx context.Context, id int64) (domainremotehost.Preflight, error)
	Health(ctx context.Context, id int64) (domainremotehost.Health, error)
	HealthAll(ctx context.Context) ([]domainremotehost.Health, error)
	Metrics(ctx context.Context) ([]domainremotehost.Metrics, error)
	MetricsFor(ctx context.Context, id int64) (domainremotehost.Metrics, error)
	Launch(ctx context.Context, id int64, action string) (domainremotehost.Run, error)
	LaunchComponent(ctx context.Context, id int64, component string, action string) (domainremotehost.Run, error)
	Runs(ctx context.Context, limit int) ([]domainremotehost.Run, error)
	Run(ctx context.Context, runID string) (domainremotehost.Run, error)
	StopRun(ctx context.Context, runID string) (domainremotehost.Run, error)
	Subscribe(ctx context.Context, runID string, buffer int) (domainremotehost.Run, playbook.Subscription, error)
	BinaryAvailable() bool
	BinaryPath() string
	BinaryDigest() string
	ScriptRunnerBinaryAvailable() bool
	ScriptRunnerBinaryPath() string
	ScriptRunnerBinaryDigest() string
}

const healthRefreshInterval = 15 * time.Second

type Handler struct {
	service        Service
	originPatterns []string
	metrics        *realtime.Feed
	state          *realtime.Feed

	healthMu     sync.Mutex
	healthCache  HealthListResponse
	healthAt     time.Time
	healthActive string
	healthStale  bool
}

func NewHandler(service Service, originPatterns []string) *Handler {
	handler := &Handler{service: service, originPatterns: originPatterns}
	handler.metrics = realtime.NewFeed("executor-metrics", func(ctx context.Context) (any, error) {
		return handler.metricsSnapshot(ctx)
	})
	handler.state = realtime.NewFeed("executor-state", func(ctx context.Context) (any, error) {
		return handler.stateSnapshot(ctx)
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.metrics, h.state}
}

func (h *Handler) kickState() {
	h.healthMu.Lock()
	h.healthStale = true
	h.healthMu.Unlock()
	h.state.Kick()
}

func (h *Handler) hostList(ctx context.Context) (HostListResponse, error) {
	hosts, err := h.service.List(ctx)
	if err != nil {
		return HostListResponse{}, err
	}
	current := h.service.BinaryDigest()
	items := make([]HostResponse, 0, len(hosts))
	outdated := 0
	for _, host := range hosts {
		item := hostResponse(host, current, h.service.ScriptRunnerBinaryDigest())
		if item.Outdated {
			outdated++
		}
		items = append(items, item)
	}
	return HostListResponse{
		Items:                       items,
		Count:                       len(items),
		BinaryAvailable:             h.service.BinaryAvailable(),
		BinaryPath:                  h.service.BinaryPath(),
		BinarySHA256:                current,
		Outdated:                    outdated,
		ScriptRunnerBinaryAvailable: h.service.ScriptRunnerBinaryAvailable(),
		ScriptRunnerBinaryPath:      h.service.ScriptRunnerBinaryPath(),
		ScriptRunnerBinarySHA256:    h.service.ScriptRunnerBinaryDigest(),
	}, nil
}

func (h *Handler) healthList(ctx context.Context) (HealthListResponse, error) {
	results, err := h.service.HealthAll(ctx)
	if err != nil {
		return HealthListResponse{}, err
	}
	items := make([]HealthResponse, 0, len(results))
	for _, result := range results {
		items = append(items, healthResponse(result))
	}
	return HealthListResponse{Items: items, Count: len(items)}, nil
}

func runList(runs []domainremotehost.Run) RunListResponse {
	items := make([]RunResponse, 0, len(runs))
	for _, run := range runs {
		items = append(items, runResponse(run))
	}
	return RunListResponse{Items: items, Count: len(items)}
}

func (h *Handler) cachedHealth(ctx context.Context, active string) (HealthListResponse, error) {
	h.healthMu.Lock()
	defer h.healthMu.Unlock()
	if !h.healthStale && active == h.healthActive && !h.healthAt.IsZero() && time.Since(h.healthAt) < healthRefreshInterval {
		return h.healthCache, nil
	}
	health, err := h.healthList(ctx)
	if err != nil {
		return HealthListResponse{}, err
	}
	h.healthCache = health
	h.healthAt = time.Now()
	h.healthActive = active
	h.healthStale = false
	return health, nil
}

func (h *Handler) stateSnapshot(ctx context.Context) (StateResponse, error) {
	items, err := h.service.Runs(ctx, domainremotehost.RunsDefaultLimit)
	if err != nil {
		return StateResponse{}, err
	}
	active := make([]string, 0)
	for _, run := range items {
		if run.Active() {
			active = append(active, run.ID)
		}
	}
	sort.Strings(active)
	runs := runList(items)
	for index := range runs.Items {
		runs.Items[index].LogTail = ""
	}
	health, err := h.cachedHealth(ctx, strings.Join(active, ","))
	if err != nil {
		return StateResponse{}, err
	}
	hosts, err := h.hostList(ctx)
	if err != nil {
		return StateResponse{}, err
	}
	return StateResponse{Hosts: hosts, Health: health, Runs: runs}, nil
}

func (h *Handler) metricsSnapshot(ctx context.Context) (MetricsListResponse, error) {
	items, err := h.service.Metrics(ctx)
	if err != nil {
		return MetricsListResponse{}, err
	}
	views := make([]MetricsResponse, 0, len(items))
	for _, item := range items {
		views = append(views, metricsResponse(item))
	}
	return MetricsListResponse{Items: views, Count: len(views), UpdatedAt: time.Now().UTC()}, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/executors", h.list)
	mux.HandleFunc("POST /api/executors", h.create)
	mux.HandleFunc("GET /api/executors/health", h.healthAll)
	mux.HandleFunc("GET /api/executors/metrics", h.metricsList)
	mux.HandleFunc("GET /api/executors/metrics/stream", h.streamMetrics)
	mux.HandleFunc("GET /api/executors/state/stream", h.streamState)
	mux.HandleFunc("GET /api/executor-runs", h.listRuns)
	mux.HandleFunc("GET /api/executor-runs/{run_id}", h.getRun)
	mux.HandleFunc("POST /api/executor-runs/{run_id}/stop", h.stopRun)
	mux.HandleFunc("GET /api/executor-runs/{run_id}/stream", h.streamRun)
	mux.HandleFunc("GET /api/executors/{id}", h.get)
	mux.HandleFunc("PUT /api/executors/{id}", h.update)
	mux.HandleFunc("DELETE /api/executors/{id}", h.delete)
	mux.HandleFunc("POST /api/executors/{id}/check", h.check)
	mux.HandleFunc("GET /api/executors/{id}/health", h.health)
	mux.HandleFunc("GET /api/executors/{id}/metrics", h.hostMetrics)
	mux.HandleFunc("POST /api/executors/{id}/actions", h.action)
}

// @Summary List executor hosts (admin only)
// @Tags executors
// @Produce json
// @Success 200 {object} HostListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	response, err := h.hostList(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Register an executor host (admin only)
// @Description The SSH password is stored encrypted and never returned.
// @Tags executors
// @Accept json
// @Produce json
// @Param host body HostRequest true "Executor host"
// @Success 201 {object} HostResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	req, err := decodeHost(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := h.service.Create(r.Context(), req)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	h.kickState()
	httpx.WriteJSON(w, http.StatusCreated, hostResponse(created, h.service.BinaryDigest()))
}

// @Summary Read one executor host (admin only)
// @Tags executors
// @Produce json
// @Param id path int true "Host id"
// @Success 200 {object} HostResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executors/{id} [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	host, err := h.service.Get(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, hostResponse(host, h.service.BinaryDigest()))
}

// @Summary Update an executor host (admin only)
// @Description Leaving password out of the payload keeps the stored one.
// @Tags executors
// @Accept json
// @Produce json
// @Param id path int true "Host id"
// @Param host body HostRequest true "Executor host"
// @Success 200 {object} HostResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/executors/{id} [put]
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	req, err := decodeHost(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.Update(r.Context(), id, req)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	h.kickState()
	httpx.WriteJSON(w, http.StatusOK, hostResponse(updated, h.service.BinaryDigest()))
}

// @Summary Remove an executor host (admin only)
// @Description Refuses to drop a host that still carries an installed executor unless force=true.
// @Tags executors
// @Produce json
// @Param id path int true "Host id"
// @Param force query bool false "Drop the record even when the executor is still installed"
// @Success 200 {object} DeletedResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/executors/{id} [delete]
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), id, httpx.QueryBool(r, "force", false)); err != nil {
		httpx.Write(w, err)
		return
	}
	h.kickState()
	httpx.WriteJSON(w, http.StatusOK, DeletedResponse{Deleted: true})
}

// @Summary Probe an executor host over SSH (admin only)
// @Description Reports OS, architecture, systemd and privilege escalation without changing anything.
// @Tags executors
// @Produce json
// @Param id path int true "Host id"
// @Success 200 {object} PreflightResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors/{id}/check [post]
func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	info, err := h.service.Check(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, preflightResponse(info))
}

// @Summary Check whether one executor answers (admin only)
// @Tags executors
// @Produce json
// @Param id path int true "Host id"
// @Success 200 {object} HealthResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executors/{id}/health [get]
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	result, err := h.service.Health(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, healthResponse(result))
}

// @Summary Check every registered executor (admin only)
// @Tags executors
// @Produce json
// @Success 200 {object} HealthListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors/health [get]
func (h *Handler) healthAll(w http.ResponseWriter, r *http.Request) {
	response, err := h.healthList(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Read host load metrics for every executor (admin only)
// @Description CPU, memory, swap, disk and load average as reported by each executor, including the built-in one on the epsgen host.
// @Tags executors
// @Produce json
// @Success 200 {object} MetricsListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors/metrics [get]
func (h *Handler) metricsList(w http.ResponseWriter, r *http.Request) {
	snapshot, err := h.metricsSnapshot(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, snapshot)
}

// @Summary Stream host load metrics over WebSocket (admin only)
// @Description Each text frame carries a MetricsListResponse payload. Unchanged snapshots are suppressed and keep-alive pings are sent periodically.
// @Tags executors
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/executors/metrics/stream [get]
func (h *Handler) streamMetrics(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.metrics, h.originPatterns)
}

// @Summary Stream executor hosts, their connection state and deploy runs over WebSocket (admin only)
// @Description Each text frame carries a StateResponse: the host list as in GET /api/executors, connection checks as in GET /api/executors/health and the latest deploy runs without log_tail. Connection is rechecked every 15 seconds and whenever a deploy run starts or ends. Unchanged snapshots are suppressed.
// @Tags executors
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/executors/state/stream [get]
func (h *Handler) streamState(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.state, h.originPatterns)
}

// @Summary Read host load metrics for one executor (admin only)
// @Tags executors
// @Produce json
// @Param id path int true "Host id"
// @Success 200 {object} MetricsResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executors/{id}/metrics [get]
func (h *Handler) hostMetrics(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	metrics, err := h.service.MetricsFor(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, metricsResponse(metrics))
}

// @Summary Run a deploy action on an executor host (admin only)
// @Description Actions are install, upgrade, start, stop, restart and uninstall.
// @Tags executors
// @Accept json
// @Produce json
// @Param id path int true "Host id"
// @Param action body ActionRequest true "Action"
// @Success 202 {object} RunEnvelope
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executors/{id}/actions [post]
func (h *Handler) action(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainremotehost.MaxRequestBytes)
	var req ActionRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	component := strings.TrimSpace(req.Component)
	if component == "" {
		component = domainremotehost.ComponentGenerator
	}
	run, err := h.service.LaunchComponent(r.Context(), id, component, strings.TrimSpace(req.Action))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	h.kickState()
	httpx.WriteJSON(w, http.StatusAccepted, RunEnvelope{Run: runResponse(run)})
}

// @Summary List executor deploy runs (admin only)
// @Tags executors
// @Produce json
// @Param limit query int false "How many runs to return"
// @Success 200 {object} RunListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/executor-runs [get]
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.Runs(r.Context(), httpx.QueryInt(r, "limit", domainremotehost.RunsDefaultLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, runList(runs))
}

// @Summary Read one executor deploy run (admin only)
// @Tags executors
// @Produce json
// @Param run_id path string true "Run id"
// @Success 200 {object} RunEnvelope
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executor-runs/{run_id} [get]
func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Run(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunEnvelope{Run: runResponse(run)})
}

// @Summary Stop a running executor deploy (admin only)
// @Tags executors
// @Produce json
// @Param run_id path string true "Run id"
// @Success 200 {object} RunEnvelope
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executor-runs/{run_id}/stop [post]
func (h *Handler) stopRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.StopRun(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	h.kickState()
	httpx.WriteJSON(w, http.StatusOK, RunEnvelope{Run: runResponse(run)})
}

// @Summary Stream the log of an executor deploy run (admin only)
// @Description Server-sent events: tail, status, line and end.
// @Tags executors
// @Produce text/event-stream
// @Param run_id path string true "Run id"
// @Success 200 {string} string "event stream"
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/executor-runs/{run_id}/stream [get]
func (h *Handler) streamRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("run_id"))
	if runID == "" {
		httpx.Write(w, domainremotehost.ErrRunIDRequired)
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
		case line, open := <-subscription.Lines:
			if !open {
				finished, lookupErr := h.service.Run(context.WithoutCancel(ctx), runID)
				if lookupErr != nil {
					stream.Event("end", "finished")
					return
				}
				stream.Event("end", finished.Status)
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

func decodeHost(w http.ResponseWriter, r *http.Request) (domainremotehost.Host, error) {
	r.Body = http.MaxBytesReader(w, r.Body, domainremotehost.MaxRequestBytes)
	var req HostRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainremotehost.Host{}, err
	}
	host := domainremotehost.Host{
		Name:           req.Name,
		Host:           req.Host,
		SSHPort:        req.SSHPort,
		Username:       req.Username,
		Password:       req.Password,
		WireInterfaces: req.WireInterfaces,
	}
	return host, nil
}
