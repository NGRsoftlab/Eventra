package placeholder

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"epsgen/internal/adapter/http/httpx"
	domainplaceholder "epsgen/internal/domain/placeholder"
)

type Service interface {
	List(ctx context.Context, category string) ([]domainplaceholder.Placeholder, error)
	Preview(ctx context.Context, rule domainplaceholder.Rule) (string, error)
	Create(ctx context.Context, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error)
	Update(ctx context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error)
	Delete(ctx context.Context, id int64) error
}

type Record struct {
	ID          int64           `json:"id,omitempty"`
	Name        string          `json:"name"`
	Token       string          `json:"token"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Example     string          `json:"example"`
	Local       bool            `json:"local"`
	Rule        json.RawMessage `json:"rule,omitempty" swaggertype:"object"`
}

type ListResponse struct {
	Items []Record `json:"items"`
	Count int      `json:"count"`
}

type PreviewResponse struct {
	Example string `json:"example"`
}

type RuleRequest struct {
	Name        string          `json:"name"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Rule        json.RawMessage `json:"rule" swaggertype:"object"`
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/placeholders", h.list)
	mux.HandleFunc("POST /api/placeholders", h.create)
	mux.HandleFunc("POST /api/placeholders/preview", h.preview)
	mux.HandleFunc("PUT /api/placeholders/{id}", h.update)
	mux.HandleFunc("DELETE /api/placeholders/{id}", h.delete)
}

// @Summary List available template placeholders
// @Tags templates
// @Produce json
// @Success 200 {object} ListResponse
// @Router /api/placeholders [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.List(r.Context(), r.URL.Query().Get("category"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	records := records(items)
	httpx.WriteJSON(w, http.StatusOK, ListResponse{Items: records, Count: len(records)})
}

// @Summary Create a placeholder override rule
// @Tags placeholders
// @Accept json
// @Produce json
// @Param rule body RuleRequest true "Placeholder rule"
// @Success 201 {object} Record
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/placeholders [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	rule, err := readRule(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := h.service.Create(r.Context(), rule)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, record(item))
}

// @Summary Preview a placeholder rule without persisting
// @Tags placeholders
// @Accept json
// @Produce json
// @Param rule body RuleRequest true "Placeholder rule"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/placeholders/preview [post]
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	rule, err := readRule(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	example, err := h.service.Preview(r.Context(), rule)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponse{Example: example})
}

// @Summary Update a placeholder rule
// @Tags placeholders
// @Accept json
// @Produce json
// @Param id path int true "Placeholder rule ID"
// @Param rule body RuleRequest true "Placeholder rule"
// @Success 200 {object} Record
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/placeholders/{id} [put]
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	rule, err := readRule(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := h.service.Update(r.Context(), id, rule)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, record(item))
}

// @Summary Delete a placeholder rule
// @Tags placeholders
// @Produce json
// @Param id path int true "Placeholder rule ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/placeholders/{id} [delete]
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

func readRule(r *http.Request) (domainplaceholder.Rule, error) {
	var req RuleRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainplaceholder.Rule{}, err
	}
	return RuleFromRequest(req)
}

func RuleFromRequest(req RuleRequest) (domainplaceholder.Rule, error) {
	rule, err := domainplaceholder.Validate(req.Name, req.Rule)
	if err != nil {
		return domainplaceholder.Rule{}, err
	}
	rule.Category = strings.TrimSpace(req.Category)
	if rule.Category == "" {
		rule.Category = domainplaceholder.DefaultCategory
	}
	rule.Description = strings.TrimSpace(req.Description)
	return rule, nil
}

func record(item domainplaceholder.Placeholder) Record {
	return Record{
		ID:          item.ID,
		Name:        item.Name,
		Token:       item.Token,
		Category:    item.Category,
		Description: item.Description,
		Example:     item.Example,
		Local:       item.Local,
		Rule:        item.Rule,
	}
}

func records(items []domainplaceholder.Placeholder) []Record {
	result := make([]Record, 0, len(items))
	for _, item := range items {
		result = append(result, record(item))
	}
	return result
}
