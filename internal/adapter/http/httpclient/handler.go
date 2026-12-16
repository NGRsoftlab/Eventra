package httpclient

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	domainhttp "epsgen/internal/domain/httpclient"
	"epsgen/internal/httpclient"
	httpclientusecase "epsgen/internal/usecase/httpclient"
)

type Service interface {
	Profile(ctx context.Context) (domainhttp.Profile, error)
	SaveRequests(ctx context.Context, items []domainhttp.SavedRequest) (domainhttp.Profile, error)
	SaveVariables(ctx context.Context, items []domainhttp.Variable) (domainhttp.Profile, error)
	ShareTargets(ctx context.Context) ([]domainhttp.ShareTarget, error)
	Share(ctx context.Context, recipientID int64, clientIDs []string) (httpclientusecase.ShareResult, error)
	History(ctx context.Context) (domainhttp.HistoryPage, error)
	HistoryEntry(ctx context.Context, clientID string) (domainhttp.HistoryEntry, error)
	AppendHistory(ctx context.Context, entry domainhttp.HistoryEntry) (domainhttp.HistoryEntry, error)
	DeleteHistoryEntry(ctx context.Context, clientID string) error
	ClearHistory(ctx context.Context) (int64, error)
	StripResponses(ctx context.Context) (int64, error)
	Drafts(ctx context.Context) (domainhttp.Drafts, error)
	SaveDrafts(ctx context.Context, drafts domainhttp.Drafts) error
	DeleteDraftSlot(ctx context.Context, slotKey string) error
	Send(ctx context.Context, request httpclient.Request) (httpclientusecase.ExchangeResult, error)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/http/send", h.send)
	mux.HandleFunc("GET /api/http/profile", h.profile)
	mux.HandleFunc("PUT /api/http/profile/requests", h.saveRequests)
	mux.HandleFunc("PUT /api/http/profile/variables", h.saveVariables)
	mux.HandleFunc("POST /api/http/profile/share", h.share)
	mux.HandleFunc("GET /api/http/share-targets", h.shareTargets)
	mux.HandleFunc("GET /api/http/drafts", h.drafts)
	mux.HandleFunc("PUT /api/http/drafts", h.saveDrafts)
	mux.HandleFunc("DELETE /api/http/drafts/{slot_key}", h.deleteDraftSlot)
	mux.HandleFunc("GET /api/http/history", h.history)
	mux.HandleFunc("POST /api/http/history", h.appendHistory)
	mux.HandleFunc("DELETE /api/http/history", h.clearHistory)
	mux.HandleFunc("DELETE /api/http/history/responses", h.stripResponses)
	mux.HandleFunc("GET /api/http/history/{client_id}", h.historyEntry)
	mux.HandleFunc("DELETE /api/http/history/{client_id}", h.deleteHistoryEntry)
}

// @Summary Execute a single HTTP request and return the full response
// @Description Runs the request from the epsgen backend so the browser is not
// @Description subject to CORS and internal targets stay reachable. A target
// @Description that refuses the connection or times out is reported as ok=false
// @Description with 200 status: it is a result to display, not an API failure.
// @Tags http
// @Accept json
// @Produce json
// @Param request body ExchangeRequest true "Request to execute"
// @Success 200 {object} ExchangeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Router /api/http/send [post]
func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainhttp.MaxExchangeBytes)
	var req ExchangeRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	body, err := decodeBody(req.Body, req.BodyEncoding)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	result, err := h.service.Send(r.Context(), httpclient.Request{
		Method:             req.Method,
		URL:                req.URL,
		Headers:            req.Headers,
		Body:               body,
		Timeout:            time.Duration(req.TimeoutMS) * time.Millisecond,
		FollowRedirects:    req.FollowRedirects,
		InsecureSkipVerify: req.InsecureSkipVerify,
	})
	if err != nil {
		httpx.Write(w, err)
		return
	}
	response := ExchangeResponse{
		Sent:       ExchangeSent{Method: result.Method, URL: result.URL},
		Error:      result.Error,
		DurationMS: result.DurationMS,
	}
	if result.Response != nil {
		response.OK = true
		response.Response = exchangeResult(result.Response)
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

// @Summary Read the current user's HTTP client profile
// @Description Saved requests and variables belonging to the authenticated
// @Description user. Values are stored encrypted and decrypted here.
// @Tags http
// @Produce json
// @Success 200 {object} ProfileResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/profile [get]
func (h *Handler) profile(w http.ResponseWriter, r *http.Request) {
	profile, err := h.service.Profile(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profileResponse(profile))
}

// @Summary Replace the current user's saved requests
// @Tags http
// @Accept json
// @Produce json
// @Param payload body RequestsPayload true "Full collection"
// @Success 200 {object} ProfileResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/profile/requests [put]
func (h *Handler) saveRequests(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainhttp.MaxProfileBytes)
	var payload RequestsPayload
	if err := httpx.DecodeJSON(r, &payload); err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]domainhttp.SavedRequest, 0, len(payload.Items))
	for _, item := range payload.Items {
		items = append(items, domainhttp.SavedRequest{
			ClientID: item.ClientID,
			Name:     item.Name,
			Payload:  item.Payload,
		})
	}
	profile, err := h.service.SaveRequests(r.Context(), items)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profileResponse(profile))
}

// @Summary Replace the current user's HTTP client variables
// @Tags http
// @Accept json
// @Produce json
// @Param payload body VariablesPayload true "Full variable set"
// @Success 200 {object} ProfileResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/profile/variables [put]
func (h *Handler) saveVariables(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainhttp.MaxProfileBytes)
	var payload VariablesPayload
	if err := httpx.DecodeJSON(r, &payload); err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]domainhttp.Variable, 0, len(payload.Items))
	for _, item := range payload.Items {
		items = append(items, domainhttp.Variable{Name: item.Name, Value: item.Value, Enabled: item.Enabled})
	}
	profile, err := h.service.SaveVariables(r.Context(), items)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profileResponse(profile))
}

// @Summary List users a request can be shared with
// @Description Active users who can open the HTTP client, minus the caller.
// @Description Deliberately narrow: only id and username, because /api/users is
// @Description admin-only and sharing must work for an ordinary postman user.
// @Tags http
// @Produce json
// @Success 200 {object} ShareTargetsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/share-targets [get]
func (h *Handler) shareTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := h.service.ShareTargets(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]ShareTarget, 0, len(targets))
	for _, target := range targets {
		items = append(items, ShareTarget{ID: target.ID, Username: target.Username})
	}
	httpx.WriteJSON(w, http.StatusOK, ShareTargetsResponse{Items: items, Count: len(items)})
}

// @Summary Copy saved requests into another user's collection
// @Description The recipient gets an independent copy appended to their own
// @Description list. Variables are not shared: they hold the sender's tokens,
// @Description so the recipient supplies their own.
// @Tags http
// @Accept json
// @Produce json
// @Param payload body SharePayload true "Recipient and requests"
// @Success 200 {object} ShareResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/profile/share [post]
func (h *Handler) share(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var payload SharePayload
	if err := httpx.DecodeJSON(r, &payload); err != nil {
		httpx.Write(w, err)
		return
	}
	result, err := h.service.Share(r.Context(), payload.RecipientID, payload.ClientIDs)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ShareResponse{
		Shared:    result.Shared,
		Skipped:   result.Skipped,
		Recipient: result.Recipient,
	})
}

// @Summary Read the current user's unsent working state
// @Description The open tabs and whatever is typed into each of them.
// @Tags http
// @Produce json
// @Success 200 {object} DraftsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/drafts [get]
func (h *Handler) drafts(w http.ResponseWriter, r *http.Request) {
	drafts, err := h.service.Drafts(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	slots := make([]DraftSlot, 0, len(drafts.Slots))
	for _, slot := range drafts.Slots {
		slots = append(slots, DraftSlot{SlotKey: slot.SlotKey, Payload: slot.Payload})
	}
	httpx.WriteJSON(w, http.StatusOK, DraftsResponse{
		Workspace:     drafts.Workspace,
		Slots:         slots,
		Undecryptable: drafts.Undecryptable,
	})
}

// @Summary Replace the current user's unsent working state
// @Description Sent on a timer rather than per keystroke. Slots absent from the
// @Description body are closed tabs and are deleted.
// @Tags http
// @Accept json
// @Produce json
// @Param payload body DraftsPayload true "Working state"
// @Success 200 {object} httpx.StatusResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/drafts [put]
func (h *Handler) saveDrafts(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainhttp.MaxDraftsBytes)
	var payload DraftsPayload
	if err := httpx.DecodeJSON(r, &payload); err != nil {
		httpx.Write(w, err)
		return
	}
	slots := make([]domainhttp.DraftSlot, 0, len(payload.Slots))
	for _, slot := range payload.Slots {
		slots = append(slots, domainhttp.DraftSlot{SlotKey: slot.SlotKey, Payload: slot.Payload})
	}
	if err := h.service.SaveDrafts(r.Context(), domainhttp.Drafts{Workspace: payload.Workspace, Slots: slots}); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.StatusResponse{Status: "ok"})
}

// @Summary Discard one parked tab
// @Tags http
// @Produce json
// @Param slot_key path string true "Slot key"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/drafts/{slot_key} [delete]
func (h *Handler) deleteDraftSlot(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteDraftSlot(r.Context(), r.PathValue("slot_key")); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary List the current user's request history
// @Description Newest first, without payloads: the list shows summaries only.
// @Tags http
// @Produce json
// @Success 200 {object} HistoryListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history [get]
func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	page, err := h.service.History(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]HistoryItem, 0, len(page.Items))
	for _, entry := range page.Items {
		items = append(items, historyItem(entry))
	}
	httpx.WriteJSON(w, http.StatusOK, HistoryListResponse{
		Items:         items,
		Count:         len(items),
		Undecryptable: page.Undecryptable,
	})
}

// @Summary Read one history entry with its full request and response
// @Tags http
// @Produce json
// @Param client_id path string true "Client-side entry id"
// @Success 200 {object} HistoryItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history/{client_id} [get]
func (h *Handler) historyEntry(w http.ResponseWriter, r *http.Request) {
	entry, err := h.service.HistoryEntry(r.Context(), r.PathValue("client_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, HistoryItemResponse{Item: historyItem(entry)})
}

// @Summary Append an entry to the current user's history
// @Description The store trims the owner's history to its cap in the same
// @Description transaction, so the client never has to prune.
// @Tags http
// @Accept json
// @Produce json
// @Param entry body HistoryItem true "History entry"
// @Success 200 {object} HistoryItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history [post]
func (h *Handler) appendHistory(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainhttp.MaxHistoryBytes)
	var item HistoryItem
	if err := httpx.DecodeJSON(r, &item); err != nil {
		httpx.Write(w, err)
		return
	}
	saved, err := h.service.AppendHistory(r.Context(), domainhttp.HistoryEntry{
		ClientID:    item.ClientID,
		Summary:     item.Summary,
		Request:     item.Request,
		Response:    item.Response,
		BodyDropped: item.BodyDropped,
		SentAt:      item.SentAt,
	})
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, HistoryItemResponse{Item: historyItem(saved)})
}

// @Summary Delete one history entry
// @Tags http
// @Produce json
// @Param client_id path string true "Client-side entry id"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history/{client_id} [delete]
func (h *Handler) deleteHistoryEntry(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteHistoryEntry(r.Context(), r.PathValue("client_id")); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Clear the current user's history
// @Tags http
// @Produce json
// @Success 200 {object} HistoryClearResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history [delete]
func (h *Handler) clearHistory(w http.ResponseWriter, r *http.Request) {
	deleted, err := h.service.ClearHistory(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, HistoryClearResponse{Deleted: deleted})
}

// @Summary Drop stored responses, keeping the request snapshots
// @Description Backs the "store responses" switch: turning it off must free the
// @Description heavy half of the history without costing the user the entries
// @Description themselves, which stay replayable.
// @Tags http
// @Produce json
// @Success 200 {object} HistoryClearResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/http/history/responses [delete]
func (h *Handler) stripResponses(w http.ResponseWriter, r *http.Request) {
	stripped, err := h.service.StripResponses(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, HistoryClearResponse{Deleted: stripped})
}

func decodeBody(body string, encoding string) ([]byte, error) {
	if body == "" {
		return nil, nil
	}
	switch strings.TrimSpace(strings.ToLower(encoding)) {
	case "", domainhttp.BodyEncodingText:
		return []byte(body), nil
	case domainhttp.BodyEncodingBase64:
		decoded, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return nil, domain.Invalid("body_encoding is base64 but body is not valid base64")
		}
		return decoded, nil
	default:
		return nil, domain.Invalid("body_encoding must be text or base64")
	}
}
