package httpclient

import (
	"encoding/base64"
	"encoding/json"
	"time"
	"unicode/utf8"

	domainhttp "epsgen/internal/domain/httpclient"
	"epsgen/internal/httpclient"
)

type RequestItem struct {
	ClientID string          `json:"client_id"`
	Name     string          `json:"name"`
	Payload  json.RawMessage `json:"payload" swaggertype:"object"`
}

type VariableItem struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
}

type ProfileResponse struct {
	Requests  []RequestItem  `json:"requests"`
	Variables []VariableItem `json:"variables"`
	// Records the current encryption key could not open.
	Undecryptable int `json:"undecryptable,omitempty"`
}

type RequestsPayload struct {
	Items []RequestItem `json:"items"`
}

type VariablesPayload struct {
	Items []VariableItem `json:"items"`
}

type ShareTarget struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type ShareTargetsResponse struct {
	Items []ShareTarget `json:"items"`
	Count int           `json:"count"`
}

type SharePayload struct {
	RecipientID int64    `json:"recipient_id"`
	ClientIDs   []string `json:"client_ids"`
}

type ShareResponse struct {
	Shared    int    `json:"shared"`
	Skipped   int    `json:"skipped"`
	Recipient string `json:"recipient"`
}

type HistoryItem struct {
	ClientID    string          `json:"client_id"`
	Summary     json.RawMessage `json:"summary" swaggertype:"object"`
	Request     json.RawMessage `json:"request,omitempty" swaggertype:"object"`
	Response    json.RawMessage `json:"response,omitempty" swaggertype:"object"`
	HasResponse bool            `json:"has_response"`
	BodyDropped bool            `json:"body_dropped"`
	SentAt      time.Time       `json:"sent_at"`
}

type HistoryListResponse struct {
	Items []HistoryItem `json:"items"`
	Count int           `json:"count"`
	// Records the current encryption key could not open.
	Undecryptable int `json:"undecryptable,omitempty"`
}

type HistoryItemResponse struct {
	Item HistoryItem `json:"item"`
}

type HistoryClearResponse struct {
	Deleted int64 `json:"deleted"`
}

type DraftSlot struct {
	SlotKey string          `json:"slot_key"`
	Payload json.RawMessage `json:"payload" swaggertype:"object"`
}

type DraftsResponse struct {
	// Null when the user has never opened the client on any machine.
	Workspace json.RawMessage `json:"workspace,omitempty" swaggertype:"object"`
	Slots     []DraftSlot     `json:"slots"`
	// Slots the current encryption key could not open.
	Undecryptable int `json:"undecryptable,omitempty"`
}

type DraftsPayload struct {
	Workspace json.RawMessage `json:"workspace" swaggertype:"object"`
	Slots     []DraftSlot     `json:"slots"`
}

type ExchangeRequest struct {
	Method             string              `json:"method"`
	URL                string              `json:"url"`
	Headers            []httpclient.Header `json:"headers,omitempty"`
	Body               string              `json:"body,omitempty"`
	BodyEncoding       string              `json:"body_encoding,omitempty"`
	TimeoutMS          int                 `json:"timeout_ms,omitempty"`
	FollowRedirects    bool                `json:"follow_redirects,omitempty"`
	InsecureSkipVerify bool                `json:"insecure_skip_verify,omitempty"`
}

type ExchangeSent struct {
	Method string `json:"method"`
	URL    string `json:"url"`
}

type ExchangeResult struct {
	Status           int                   `json:"status"`
	StatusText       string                `json:"status_text"`
	Proto            string                `json:"proto"`
	Headers          []httpclient.Header   `json:"headers"`
	Body             string                `json:"body"`
	BodyEncoding     string                `json:"body_encoding"`
	BodyTruncated    bool                  `json:"body_truncated"`
	BodyBytes        int                   `json:"body_bytes"`
	ContentLength    int64                 `json:"content_length"`
	ContentType      string                `json:"content_type,omitempty"`
	RemoteAddr       string                `json:"remote_addr,omitempty"`
	ConnectionReused bool                  `json:"connection_reused"`
	TLS              *httpclient.TLSInfo   `json:"tls,omitempty"`
	Redirects        []httpclient.Redirect `json:"redirects,omitempty"`
	Timings          httpclient.Timings    `json:"timings"`
}

type ExchangeResponse struct {
	OK         bool            `json:"ok"`
	Error      string          `json:"error,omitempty"`
	Sent       ExchangeSent    `json:"sent"`
	Response   *ExchangeResult `json:"response,omitempty"`
	DurationMS float64         `json:"duration_ms"`
}

func profileResponse(profile domainhttp.Profile) ProfileResponse {
	response := ProfileResponse{
		Requests:      make([]RequestItem, 0, len(profile.Requests)),
		Variables:     make([]VariableItem, 0, len(profile.Variables)),
		Undecryptable: profile.Undecryptable,
	}
	for _, item := range profile.Requests {
		response.Requests = append(response.Requests, RequestItem{
			ClientID: item.ClientID,
			Name:     item.Name,
			Payload:  item.Payload,
		})
	}
	for _, item := range profile.Variables {
		response.Variables = append(response.Variables, VariableItem{
			Name:    item.Name,
			Value:   item.Value,
			Enabled: item.Enabled,
		})
	}
	return response
}

func historyItem(entry domainhttp.HistoryEntry) HistoryItem {
	return HistoryItem{
		ClientID:    entry.ClientID,
		Summary:     entry.Summary,
		Request:     entry.Request,
		Response:    entry.Response,
		HasResponse: entry.HasResponse,
		BodyDropped: entry.BodyDropped,
		SentAt:      entry.SentAt,
	}
}

func exchangeResult(result *httpclient.Response) *ExchangeResult {
	view := &ExchangeResult{
		Status:           result.Status,
		StatusText:       result.StatusText,
		Proto:            result.Proto,
		Headers:          result.Headers,
		BodyEncoding:     domainhttp.BodyEncodingText,
		BodyTruncated:    result.BodyTruncated,
		BodyBytes:        result.BodyBytes,
		ContentLength:    result.ContentLength,
		ContentType:      result.ContentType,
		RemoteAddr:       result.RemoteAddr,
		ConnectionReused: result.ConnectionReused,
		TLS:              result.TLS,
		Redirects:        result.Redirects,
		Timings:          result.Timings,
	}
	if view.Headers == nil {
		view.Headers = []httpclient.Header{}
	}
	if utf8.Valid(result.Body) {
		view.Body = string(result.Body)
	} else {
		view.Body = base64.StdEncoding.EncodeToString(result.Body)
		view.BodyEncoding = domainhttp.BodyEncodingBase64
	}
	return view
}
