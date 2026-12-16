package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainmcp "epsgen/internal/domain/mcp"
	domainplaceholder "epsgen/internal/domain/placeholder"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
	loadjobusecase "epsgen/internal/usecase/loadjob"
	templateusecase "epsgen/internal/usecase/template"
)

const (
	protocolHeader        = "MCP-Protocol-Version"
	latestProtocolVersion = "2025-11-25"
	defaultHeaderVersion  = "2025-03-26"
	serverName            = "epsgen"
	serverTitle           = "EPS Generator"
)

var protocolVersions = []string{latestProtocolVersion, "2025-06-18", defaultHeaderVersion}

const instructions = "Генератор событий безопасности для нагрузочного и функционального тестирования SIEM. " +
	"Событие собирается из шаблона с плейсхолдерами (list_templates, list_placeholders, render_template). " +
	"Новый шаблон проверьте через render_template до create_template; правило своего плейсхолдера - через preview_placeholder до create_placeholder. " +
	"Задача нагрузки описывает источники: получатель, протокол, шаблон и темп в событиях в секунду. " +
	"Разовую проверку доставки делает send_events, длительную нагрузку - start_load_job и stop_load_job. " +
	"Перед send_events и start_load_job убедитесь, что получатель в config тот, что нужен: события уходят в реальную сеть."

type LoadJobs interface {
	Summaries(ctx context.Context) ([]domainloadjob.Summary, error)
	Get(ctx context.Context, id int64) (domainloadjob.View, error)
	Create(ctx context.Context, job domainloadjob.Job) (domainloadjob.View, error)
	Save(ctx context.Context, id int64, job domainloadjob.Job, stopRunning bool) (domainloadjob.View, error)
	Start(ctx context.Context, id int64) (domainloadjob.View, error)
	Restart(ctx context.Context, id int64) (domainloadjob.View, error)
	Stop(ctx context.Context, id int64) (domainloadjob.View, error)
	Preview(ctx context.Context, cfg executor.Config, count int) ([]domainloadjob.PreviewPayload, error)
	PreviewSaved(ctx context.Context, id int64, count int) ([]domainloadjob.PreviewPayload, error)
	SendBatch(ctx context.Context, cfg executor.Config, sourceIndex int, count int, executorHostID int64) (int, error)
	Executors() []domainloadjob.ExecutorOption
	Runs(ctx context.Context, jobID int64, limit int) ([]loadjobusecase.RunView, error)
}

type Templates interface {
	List(ctx context.Context, kind string, group string, limit int, offset int) (templateusecase.Page, error)
	Get(ctx context.Context, id int64) (domaintemplate.Template, error)
	Create(ctx context.Context, item domaintemplate.Template) (domaintemplate.Template, error)
	Update(ctx context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error)
	Preview(ctx context.Context, body string, asJSON bool) (string, error)
	PreviewSaved(ctx context.Context, id int64, asJSON bool) (string, error)
}

type Placeholders interface {
	List(ctx context.Context, category string) ([]domainplaceholder.Placeholder, error)
	Preview(ctx context.Context, rule domainplaceholder.Rule) (string, error)
	Create(ctx context.Context, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error)
	Update(ctx context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error)
}

type Access interface {
	Allow(user identity.User, path string) bool
}

type Options struct {
	AllowedOrigins []string
	Version        string
}

type Handler struct {
	loadJobs     LoadJobs
	templates    Templates
	placeholders Placeholders
	access       Access
	options      Options
	tools        []tool
}

func NewHandler(loadJobs LoadJobs, templates Templates, placeholders Placeholders, access Access,
	options Options) *Handler {
	if strings.TrimSpace(options.Version) == "" {
		options.Version = "dev"
	}
	handler := &Handler{
		loadJobs:     loadJobs,
		templates:    templates,
		placeholders: placeholders,
		access:       access,
		options:      options,
	}
	handler.tools = handler.catalog()
	return handler
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/mcp", h.post)
	mux.HandleFunc("GET /api/mcp", h.stream)
	mux.HandleFunc("DELETE /api/mcp", h.terminate)
}

// @Summary MCP endpoint (Streamable HTTP transport)
// @Description JSON-RPC 2.0 messages of the Model Context Protocol: initialize, ping, tools/list, tools/call. Requests get a single application/json response, notifications and responses get 202. Authorization: Bearer access token from the profile page, cookies are not accepted here.
// @Tags mcp
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param message body RPCMessage true "JSON-RPC request, notification or a batch of them"
// @Success 200 {object} RPCResponse
// @Success 202 "Notification accepted"
// @Failure 400 {object} RPCResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} RPCResponse
// @Router /api/mcp [post]
func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		writeRPC(w, http.StatusForbidden, failure(nil, codeInvalidRequest, "origin is not allowed"))
		return
	}
	if version := strings.TrimSpace(r.Header.Get(protocolHeader)); version != "" && !slices.Contains(protocolVersions, version) {
		writeRPC(w, http.StatusBadRequest, failure(nil, codeInvalidRequest,
			fmt.Sprintf("unsupported protocol version %q, supported: %s", version, strings.Join(protocolVersions, ", "))))
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeRPC(w, http.StatusUnsupportedMediaType, failure(nil, codeInvalidRequest, "content type must be application/json"))
		return
	}
	if !acceptsJSON(r.Header.Values("Accept")) {
		writeRPC(w, http.StatusNotAcceptable, failure(nil, codeInvalidRequest, "accept must allow application/json"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, domainmcp.MaxRequestBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeRPC(w, http.StatusRequestEntityTooLarge, failure(nil, codeInvalidRequest,
				fmt.Sprintf("message must not exceed %d bytes", domainmcp.MaxRequestBytes)))
			return
		}
		writeRPC(w, http.StatusBadRequest, failure(nil, codeParseError, err.Error()))
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		h.batch(r.Context(), w, body)
		return
	}
	var msg message
	if err := json.Unmarshal(body, &msg); err != nil {
		writeRPC(w, http.StatusBadRequest, failure(nil, codeParseError, "parse error: "+err.Error()))
		return
	}
	reply := h.handle(r.Context(), msg)
	if reply == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	status := http.StatusOK
	if reply.Error != nil && (reply.Error.Code == codeInvalidRequest || reply.Error.Code == codeParseError) {
		status = http.StatusBadRequest
	}
	writeRPC(w, status, reply)
}

// @Summary MCP server-sent event stream (not offered)
// @Description The server answers every request inline and never opens a standalone SSE stream, as the Streamable HTTP transport allows.
// @Tags mcp
// @Security BearerAuth
// @Failure 405 "Method Not Allowed"
// @Router /api/mcp [get]
func (h *Handler) stream(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// @Summary MCP session termination (not offered)
// @Description The server is stateless and issues no Mcp-Session-Id, so there is no session to terminate.
// @Tags mcp
// @Security BearerAuth
// @Failure 405 "Method Not Allowed"
// @Router /api/mcp [delete]
func (h *Handler) terminate(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func (h *Handler) batch(ctx context.Context, w http.ResponseWriter, body []byte) {
	var items []json.RawMessage
	if err := json.Unmarshal(body, &items); err != nil {
		writeRPC(w, http.StatusBadRequest, failure(nil, codeParseError, "parse error: "+err.Error()))
		return
	}
	if len(items) == 0 {
		writeRPC(w, http.StatusBadRequest, failure(nil, codeInvalidRequest, "empty batch"))
		return
	}
	if len(items) > domainmcp.MaxBatchMessages {
		writeRPC(w, http.StatusBadRequest, failure(nil, codeInvalidRequest,
			fmt.Sprintf("a batch must not exceed %d messages", domainmcp.MaxBatchMessages)))
		return
	}
	replies := make([]*response, 0, len(items))
	for _, item := range items {
		var msg message
		if err := json.Unmarshal(item, &msg); err != nil {
			replies = append(replies, failure(nil, codeInvalidRequest, "invalid message: "+err.Error()))
			continue
		}
		if reply := h.handle(ctx, msg); reply != nil {
			replies = append(replies, reply)
		}
	}
	if len(replies) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, replies)
}

func (h *Handler) handle(ctx context.Context, msg message) *response {
	if msg.JSONRPC != jsonrpcVersion {
		return failure(validIDOrNil(msg.ID), codeInvalidRequest, `jsonrpc must be "2.0"`)
	}
	if msg.reply() {
		return nil
	}
	if msg.Method == "" {
		return failure(validIDOrNil(msg.ID), codeInvalidRequest, "method is required")
	}
	if msg.notification() {
		return nil
	}
	if !validID(msg.ID) {
		return failure(nil, codeInvalidRequest, "id must be a string or a number")
	}
	switch msg.Method {
	case "initialize":
		return h.initialize(msg)
	case "ping":
		return success(msg.ID, struct{}{})
	case "tools/list":
		return success(msg.ID, listToolsResult{Tools: h.descriptors(ctx)})
	case "tools/call":
		return h.call(ctx, msg)
	default:
		return failure(msg.ID, codeMethodNotFound, "method not found: "+msg.Method)
	}
}

func (h *Handler) initialize(msg message) *response {
	var params initializeParams
	if hasValue(msg.Params) {
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return failure(msg.ID, codeInvalidParams, "invalid initialize params: "+err.Error())
		}
	}
	version := latestProtocolVersion
	if slices.Contains(protocolVersions, params.ProtocolVersion) {
		version = params.ProtocolVersion
	}
	return success(msg.ID, initializeResult{
		ProtocolVersion: version,
		Capabilities:    serverCapabilities{Tools: toolsCapability{ListChanged: false}},
		ServerInfo:      implementation{Name: serverName, Title: serverTitle, Version: h.options.Version},
		Instructions:    instructions,
	})
}

func (h *Handler) descriptors(ctx context.Context) []toolDescriptor {
	result := make([]toolDescriptor, 0, len(h.tools))
	for _, item := range h.tools {
		if !h.permitted(ctx, item) {
			continue
		}
		result = append(result, toolDescriptor{
			Name:        item.Name,
			Title:       item.Title,
			Description: item.Description,
			InputSchema: item.Schema,
			Annotations: toolAnnotations{
				Title:           item.Title,
				ReadOnlyHint:    item.ReadOnly,
				DestructiveHint: item.Destructive,
				IdempotentHint:  item.Idempotent,
				OpenWorldHint:   item.OpenWorld,
			},
		})
	}
	return result
}

func (h *Handler) call(ctx context.Context, msg message) *response {
	var params callToolParams
	if !hasValue(msg.Params) {
		return failure(msg.ID, codeInvalidParams, "params are required")
	}
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return failure(msg.ID, codeInvalidParams, "invalid tools/call params: "+err.Error())
	}
	selected, ok := h.lookup(ctx, params.Name)
	if !ok {
		return failure(msg.ID, codeInvalidParams, "unknown tool: "+params.Name)
	}
	result, err := selected.Run(ctx, params.Arguments)
	if err != nil {
		if domain.KindOf(err) == domain.KindInternal {
			log.Printf("mcp: tool %s failed: %v", selected.Name, err)
		}
		return success(msg.ID, callToolResult{
			Content: []textContent{{Type: "text", Text: errorText(err)}},
			IsError: true,
		})
	}
	structured, err := json.Marshal(result)
	if err != nil {
		return failure(msg.ID, codeInternalError, err.Error())
	}
	return success(msg.ID, callToolResult{
		Content:           []textContent{{Type: "text", Text: string(structured)}},
		StructuredContent: structured,
	})
}

func (h *Handler) lookup(ctx context.Context, name string) (tool, bool) {
	for _, item := range h.tools {
		if item.Name == name {
			return item, h.permitted(ctx, item)
		}
	}
	return tool{}, false
}

func (h *Handler) permitted(ctx context.Context, item tool) bool {
	user, ok := identity.UserFrom(ctx)
	if !ok || h.access == nil {
		return false
	}
	return h.access.Allow(user, item.Path)
}

func (h *Handler) originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	if strings.EqualFold(parsed.Host, r.Host) {
		return true
	}
	if forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ","); forwarded != "" &&
		strings.EqualFold(parsed.Host, strings.TrimSpace(forwarded)) {
		return true
	}
	for _, allowed := range h.options.AllowedOrigins {
		allowed = strings.TrimSpace(allowed)
		if allowed == "*" || strings.EqualFold(strings.TrimSuffix(allowed, "/"), origin) {
			return true
		}
	}
	return false
}

func acceptsJSON(values []string) bool {
	if len(values) == 0 {
		return true
	}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			switch mediaType {
			case "application/json", "application/*", "*/*":
				return true
			}
		}
	}
	return false
}

func errorText(err error) string {
	if domainErr, ok := domain.AsError(err); ok {
		message := domainErr.Message
		if message == "" {
			message = domainErr.Error()
		}
		if domainErr.Code != "" {
			return domainErr.Code + ": " + message
		}
		return message
	}
	return err.Error()
}

func validIDOrNil(id json.RawMessage) json.RawMessage {
	if validID(id) {
		return id
	}
	return nil
}

func writeRPC(w http.ResponseWriter, status int, reply *response) {
	httpx.WriteJSON(w, status, reply)
}
