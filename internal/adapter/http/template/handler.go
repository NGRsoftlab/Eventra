package template

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/protocol"
	templateusecase "epsgen/internal/usecase/template"
)

type Service interface {
	List(ctx context.Context, kind string, group string, limit int, offset int) (templateusecase.Page, error)
	Get(ctx context.Context, id int64) (domaintemplate.Template, error)
	Create(ctx context.Context, item domaintemplate.Template) (domaintemplate.Template, error)
	Update(ctx context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error)
	Delete(ctx context.Context, id int64) error
	Preview(ctx context.Context, body string, asJSON bool) (string, error)
	PreviewSaved(ctx context.Context, id int64, asJSON bool) (string, error)
	PCAP(ctx context.Context, body string) ([]byte, error)
	ImportPCAP(ctx context.Context, data []byte) (protocol.WireImport, error)
}

type View struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Group       string    `json:"group"`
	Kind        string    `json:"kind"`
	Description string    `json:"description"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SummaryView struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Group       string    `json:"group"`
	Kind        string    `json:"kind"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ListResponse struct {
	Items  []SummaryView `json:"items"`
	Count  int           `json:"count"`
	Limit  int           `json:"limit"`
	Offset int           `json:"offset"`
	Total  int           `json:"total"`
}

type ItemResponse struct {
	Item View `json:"item"`
}

type Request struct {
	Name        string `json:"name"`
	Group       string `json:"group"`
	Kind        string `json:"kind,omitempty" enums:"event,traffic"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

type PreviewRequest struct {
	Body string `json:"body"`
	JSON bool   `json:"json"`
}

type PCAPRequest struct {
	Body string `json:"body"`
}

type PCAPImportResponse struct {
	Flows   []PCAPFlowView  `json:"flows"`
	Packets int             `json:"packets"`
	Skipped PCAPSkippedView `json:"skipped"`
}

type PCAPFlowView struct {
	Proto     string     `json:"proto" enums:"tcp,udp"`
	Client    string     `json:"client"`
	Server    string     `json:"server"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	Packets   int        `json:"packets"`
	Bytes     int        `json:"bytes"`
	Turns     int        `json:"turns"`
	Gaps      bool       `json:"gaps"`
	Body      string     `json:"body"`
}

type PCAPSkippedView struct {
	NonIPv4        int `json:"non_ipv4"`
	Fragments      int `json:"fragments"`
	OtherProtocols int `json:"other_protocols"`
	Malformed      int `json:"malformed"`
	EmptyFlows     int `json:"empty_flows"`
	LargeFlows     int `json:"large_flows"`
	OmittedFlows   int `json:"omitted_flows"`
}

type PreviewSavedRequest struct {
	JSON bool `json:"json"`
}

type PreviewResponse struct {
	Rendered string `json:"rendered"`
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/templates/list", h.list)
	mux.HandleFunc("POST /api/templates", h.create)
	mux.HandleFunc("POST /api/templates/draft/preview", h.preview)
	mux.HandleFunc("POST /api/templates/draft/pcap", h.pcap)
	mux.HandleFunc("POST /api/templates/import/pcap", h.importPCAP)
	mux.HandleFunc("GET /api/templates/{id}", h.get)
	mux.HandleFunc("PUT /api/templates/{id}", h.save)
	mux.HandleFunc("DELETE /api/templates/{id}", h.delete)
	mux.HandleFunc("POST /api/templates/{id}/preview", h.previewSaved)
}

// @Summary List templates
// @Tags templates
// @Produce json
// @Param kind query string false "Template kind filter: event or traffic, empty for all"
// @Param group query string false "Template group filter"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} ListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/templates/list [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	limit, offset := httpx.QueryPage(r, 100)
	page, err := h.service.List(r.Context(), r.URL.Query().Get("kind"), r.URL.Query().Get("group"), limit, offset)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ListResponse{
		Items:  summaryViews(page.Items),
		Count:  page.Count,
		Limit:  page.Limit,
		Offset: page.Offset,
		Total:  page.Total,
	})
}

// @Summary Create a template
// @Tags templates
// @Accept json
// @Produce json
// @Param template body Request true "Template payload"
// @Success 201 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/templates [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	item, err := readTemplate(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	saved, err := h.service.Create(r.Context(), item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ItemResponse{Item: view(saved)})
}

// @Summary Get template by id
// @Tags templates
// @Produce json
// @Param id path int true "Template ID"
// @Success 200 {object} ItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/templates/{id} [get]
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
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: view(item)})
}

// @Summary Save template by id
// @Tags templates
// @Accept json
// @Produce json
// @Param id path int true "Template ID"
// @Param template body Request true "Template payload"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/templates/{id} [put]
func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := readTemplate(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	saved, err := h.service.Update(r.Context(), id, item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: view(saved)})
}

// @Summary Delete template by id
// @Tags templates
// @Produce json
// @Param id path int true "Template ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/templates/{id} [delete]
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

// @Summary Render a template preview with generated placeholder values
// @Tags templates
// @Accept json
// @Produce json
// @Param preview body PreviewRequest true "Template preview payload"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/templates/draft/preview [post]
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	var req PreviewRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	rendered, err := h.service.Preview(r.Context(), req.Body, req.JSON)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponse{Rendered: rendered})
}

// @Summary Render a traffic template once and build its session as a PCAP file
// @Tags templates
// @Accept json
// @Produce application/vnd.tcpdump.pcap
// @Param template body PCAPRequest true "Template body"
// @Success 200 {file} file
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/templates/draft/pcap [post]
func (h *Handler) pcap(w http.ResponseWriter, r *http.Request) {
	var req PCAPRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	data, err := h.service.PCAP(r.Context(), req.Body)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="template.pcap"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// @Summary Split a pcap or pcapng capture into traffic template bodies, one per TCP or UDP session
// @Tags templates
// @Accept application/vnd.tcpdump.pcap
// @Produce json
// @Param capture body string true "Raw pcap or pcapng file"
// @Success 200 {object} PCAPImportResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/templates/import/pcap [post]
func (h *Handler) importPCAP(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, domaintemplate.MaxPCAPBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Write(w, domaintemplate.ErrPCAPTooLarge)
			return
		}
		httpx.Write(w, domain.Invalid("cannot read the pcap file"))
		return
	}
	result, err := h.service.ImportPCAP(r.Context(), data)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pcapImportResponse(result))
}

// @Summary Render a saved template preview by id
// @Tags templates
// @Accept json
// @Produce json
// @Param id path int true "Template ID"
// @Param preview body PreviewSavedRequest true "Template preview options"
// @Success 200 {object} PreviewResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/templates/{id}/preview [post]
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
	rendered, err := h.service.PreviewSaved(r.Context(), id, req.JSON)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponse{Rendered: rendered})
}

func readTemplate(r *http.Request) (domaintemplate.Template, error) {
	var req Request
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domaintemplate.Template{}, err
	}
	return domaintemplate.New(req.Name, req.Group, req.Kind, req.Description, req.Body)
}

func view(item domaintemplate.Template) View {
	return View{
		ID:          item.ID,
		Name:        item.Name,
		Group:       item.Group,
		Kind:        item.Kind,
		Description: item.Description,
		Body:        item.Body,
		CreatedAt:   item.CreatedAt,
		UpdatedAt:   item.UpdatedAt,
	}
}

func pcapImportResponse(result protocol.WireImport) PCAPImportResponse {
	flows := make([]PCAPFlowView, 0, len(result.Flows))
	for _, flow := range result.Flows {
		item := PCAPFlowView{
			Proto:   flow.Proto,
			Client:  flow.Client,
			Server:  flow.Server,
			Packets: flow.Packets,
			Bytes:   flow.Bytes,
			Turns:   flow.Turns,
			Gaps:    flow.Gaps,
			Body:    flow.Template,
		}
		if !flow.StartedAt.IsZero() {
			started := flow.StartedAt.UTC()
			item.StartedAt = &started
		}
		flows = append(flows, item)
	}
	return PCAPImportResponse{
		Flows:   flows,
		Packets: result.Packets,
		Skipped: PCAPSkippedView{
			NonIPv4:        result.NonIPv4,
			Fragments:      result.Fragments,
			OtherProtocols: result.OtherProtocols,
			Malformed:      result.Malformed,
			EmptyFlows:     result.EmptyFlows,
			LargeFlows:     result.LargeFlows,
			OmittedFlows:   result.OmittedFlows,
		},
	}
}

func summaryViews(items []domaintemplate.Summary) []SummaryView {
	result := make([]SummaryView, 0, len(items))
	for _, item := range items {
		result = append(result, SummaryView{
			ID:          item.ID,
			Name:        item.Name,
			Group:       item.Group,
			Kind:        item.Kind,
			Description: item.Description,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}
	return result
}
