package audit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domainaudit "epsgen/internal/domain/audit"
)

type Service interface {
	List(ctx context.Context, filter domainaudit.Filter) (domainaudit.Page, error)
	Summary(ctx context.Context, filter domainaudit.Filter) (domainaudit.Summary, error)
}

type EventView struct {
	ID            int64           `json:"id"`
	ActorUserID   int64           `json:"actor_user_id,omitempty"`
	ActorUsername string          `json:"actor_username,omitempty"`
	Action        string          `json:"action"`
	EntityType    string          `json:"entity_type"`
	EntityID      string          `json:"entity_id,omitempty"`
	EntityName    string          `json:"entity_name,omitempty"`
	RemoteAddr    string          `json:"remote_addr,omitempty"`
	UserAgent     string          `json:"user_agent,omitempty"`
	Details       json.RawMessage `json:"details,omitempty" swaggertype:"object"`
	CreatedAt     time.Time       `json:"created_at"`
}

type EventsResponse struct {
	Items     []EventView `json:"items"`
	Count     int         `json:"count"`
	NextID    int64       `json:"next_id,omitempty"`
	HasMore   bool        `json:"has_more"`
	Retention string      `json:"retention,omitempty"`
}

type SummaryView struct {
	Total   int64 `json:"total"`
	Last24h int64 `json:"last_24h"`
	Failed  int64 `json:"failed"`
	Actors  int64 `json:"actors"`
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/audit-events", h.list)
	mux.HandleFunc("GET /api/audit-events/summary", h.summary)
}

// @Summary List audit events (admin only)
// @Description Newest first. Supports keyset pagination via before_id, a case-insensitive substring search across actor, action, entity, address, user agent and details, plus filters by actor, action, entity type/id, and a created_at time window. Events older than the retention window (7 days by default, see /api/settings) are purged automatically.
// @Tags audit
// @Produce json
// @Param limit query int false "Page size (default 200, max 2000)"
// @Param before_id query int false "Return events with id strictly less than this value (cursor)"
// @Param search query string false "Case-insensitive substring match across the event text"
// @Param actor_user_id query int false "Filter by actor user id"
// @Param action query string false "Exact action match, e.g. user.create"
// @Param entity_type query string false "Filter by entity type, e.g. user / load_job"
// @Param entity_id query string false "Filter by entity id"
// @Param since query string false "RFC3339 lower bound on created_at (inclusive)"
// @Param until query string false "RFC3339 upper bound on created_at (exclusive)"
// @Success 200 {object} EventsResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/audit-events [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := h.service.List(r.Context(), readFilter(r))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]EventView, 0, len(page.Items))
	for _, record := range page.Items {
		items = append(items, EventView{
			ID:            record.ID,
			ActorUserID:   record.ActorUserID,
			ActorUsername: record.ActorUsername,
			Action:        record.Action,
			EntityType:    record.EntityType,
			EntityID:      record.EntityID,
			EntityName:    record.EntityName,
			RemoteAddr:    record.RemoteAddr,
			UserAgent:     record.UserAgent,
			Details:       record.Details,
			CreatedAt:     record.CreatedAt,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, EventsResponse{
		Items:     items,
		Count:     len(items),
		NextID:    page.NextID,
		HasMore:   page.HasMore,
		Retention: domainaudit.Retention.String(),
	})
}

// @Summary Audit events summary (admin only)
// @Description Totals over the whole retention window with the same filters as the list endpoint: total events, events of the last 24 hours, failed actions and distinct actors.
// @Tags audit
// @Produce json
// @Param search query string false "Case-insensitive substring match across the event text"
// @Param actor_user_id query int false "Filter by actor user id"
// @Param action query string false "Exact action match, e.g. user.create"
// @Param entity_type query string false "Filter by entity type, e.g. user / load_job"
// @Param entity_id query string false "Filter by entity id"
// @Param since query string false "RFC3339 lower bound on created_at (inclusive)"
// @Param until query string false "RFC3339 upper bound on created_at (exclusive)"
// @Success 200 {object} SummaryView
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/audit-events/summary [get]
func (h *Handler) summary(w http.ResponseWriter, r *http.Request) {
	summary, err := h.service.Summary(r.Context(), readFilter(r))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SummaryView{
		Total:   summary.Total,
		Last24h: summary.Last24h,
		Failed:  summary.Failed,
		Actors:  summary.Actors,
	})
}

func readFilter(r *http.Request) domainaudit.Filter {
	filter := domainaudit.Filter{
		Limit:      httpx.QueryInt(r, "limit", 0),
		BeforeID:   httpx.QueryInt64(r, "before_id", 0),
		Action:     strings.TrimSpace(r.URL.Query().Get("action")),
		EntityType: strings.TrimSpace(r.URL.Query().Get("entity_type")),
		EntityID:   strings.TrimSpace(r.URL.Query().Get("entity_id")),
		Search:     strings.TrimSpace(r.URL.Query().Get("search")),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("actor_user_id")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			filter.ActorUserID = parsed
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			filter.Since = &parsed
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("until")); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			filter.Until = &parsed
		}
	}
	return filter
}
