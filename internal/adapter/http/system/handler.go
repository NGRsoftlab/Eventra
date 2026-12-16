package system

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"time"

	httpSwagger "github.com/swaggo/http-swagger"

	"epsgen/internal/adapter/http/httpx"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/executor"
	"epsgen/internal/orchestrator"
)

const (
	metricsContentType = "text/plain; version=0.0.4; charset=utf-8"
	metricsCacheTTL    = time.Second
)

type Runtime interface {
	OrchestrationStatus() orchestrator.Status
	RuntimeStatuses() []executor.Status
}

type Generation interface {
	GenerationStats() []executor.GenerationStats
}

type Hosts interface {
	Metrics(ctx context.Context) ([]domainremotehost.Metrics, error)
}

type Handler struct {
	runtime    Runtime
	generation Generation
	hosts      Hosts

	metricsMu    sync.Mutex
	metricsCache []byte
	metricsAt    time.Time
}

func NewHandler(runtime Runtime, generation Generation, hosts Hosts) *Handler {
	return &Handler{runtime: runtime, generation: generation, hosts: hosts}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /metrics", h.metrics)
	mux.HandleFunc("GET /swagger/", httpSwagger.WrapHandler)
}

// @Summary Health check
// @Tags system
// @Produce json
// @Success 200 {object} httpx.StatusResponse
// @Router /healthz [get]
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, httpx.StatusResponse{Status: "ok"})
}

// @Summary Prometheus metrics
// @Tags metrics
// @Produce plain
// @Success 200 {string} string "Prometheus text exposition format"
// @Router /metrics [get]
func (h *Handler) metrics(w http.ResponseWriter, r *http.Request) {
	h.metricsMu.Lock()
	defer h.metricsMu.Unlock()
	w.Header().Set("Content-Type", metricsContentType)
	w.WriteHeader(http.StatusOK)
	if !h.metricsAt.IsZero() && time.Since(h.metricsAt) < metricsCacheTTL {
		_, _ = w.Write(h.metricsCache)
		return
	}

	jobs := h.runtime.RuntimeStatuses()
	status := h.runtime.OrchestrationStatus()

	var generation []executor.GenerationStats
	if h.generation != nil {
		generation = h.generation.GenerationStats()
	}

	var hosts []domainremotehost.Metrics
	if h.hosts != nil {
		hosts, _ = h.hosts.Metrics(r.Context())
	}

	var body bytes.Buffer
	writePrometheusMetrics(&body, status, jobs, generation, hosts)
	h.metricsCache = body.Bytes()
	h.metricsAt = time.Now()
	_, _ = w.Write(h.metricsCache)
}
