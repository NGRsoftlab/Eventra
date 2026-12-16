package script

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/realtime"
	domainremotehost "epsgen/internal/domain/remotehost"
	domainscript "epsgen/internal/domain/script"
)

type Service interface {
	List(ctx context.Context) ([]domainscript.Script, error)
	Get(ctx context.Context, id int64) (domainscript.Script, error)
	Create(ctx context.Context, item domainscript.Script) (domainscript.Script, error)
	Update(ctx context.Context, id int64, item domainscript.Script) (domainscript.Script, error)
	Delete(ctx context.Context, id int64) error
	File(ctx context.Context, scriptID int64, name string) (domainscript.File, error)
	PutFiles(ctx context.Context, scriptID int64, files []domainscript.File) (domainscript.Script, error)
	DeleteFile(ctx context.Context, scriptID int64, name string) (domainscript.Script, error)
	RenameFile(ctx context.Context, scriptID int64, oldName, newName string) (domainscript.Script, error)
	DeleteDirectory(ctx context.Context, scriptID int64, path string) (domainscript.Script, error)
	RenameDirectory(ctx context.Context, scriptID int64, oldPath, newPath string) (domainscript.Script, error)
	ListRuns(ctx context.Context, scriptID int64, limit int) ([]domainscript.Run, error)
	ActiveRuns(ctx context.Context) ([]domainscript.Run, error)
	Start(ctx context.Context, scriptID int64) (domainscript.Run, error)
	Stop(ctx context.Context, runID string) (domainscript.Run, error)
	GetRun(ctx context.Context, runID string) (domainscript.Run, error)
	Subscribe(ctx context.Context, runID string, buffer int) (domainscript.Run, domainscript.Subscription, error)
	RunnerStatus(runID string) (domainscript.RunStatus, bool)
	Attach(runID string, buffer int) domainscript.TerminalAttachment
	Write(runID string, data []byte) error
	Resize(runID string, cols, rows int) error
}

type Handler struct {
	service        Service
	originPatterns []string
	runnerCatalog  RunnerCatalog
	activeRuns     *realtime.Feed
}

type RunnerCatalog interface {
	List(ctx context.Context) ([]domainremotehost.Host, error)
}

func NewHandler(service Service, originPatterns []string, catalogs ...RunnerCatalog) *Handler {
	handler := &Handler{service: service, originPatterns: originPatterns}
	if len(catalogs) > 0 {
		handler.runnerCatalog = catalogs[0]
	}
	handler.activeRuns = realtime.NewFeed("script-runs", func(ctx context.Context) (any, error) {
		return handler.activeRunsSnapshot(ctx)
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.activeRuns}
}

func (h *Handler) Kick() {
	h.activeRuns.Kick()
}

func (h *Handler) activeRunsSnapshot(ctx context.Context) (RunListResponse, error) {
	runs, err := h.service.ActiveRuns(ctx)
	if err != nil {
		return RunListResponse{}, err
	}
	views := runViews(runs)
	for index := range views {
		views[index].LogTail = ""
	}
	return RunListResponse{Items: views, Count: len(views)}, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scripts", h.list)
	mux.HandleFunc("GET /api/scripts/runners", h.listRunners)
	mux.HandleFunc("POST /api/scripts", h.create)
	mux.HandleFunc("GET /api/scripts/{id}", h.get)
	mux.HandleFunc("PUT /api/scripts/{id}", h.save)
	mux.HandleFunc("DELETE /api/scripts/{id}", h.delete)
	mux.HandleFunc("POST /api/scripts/{id}/files", h.uploadFiles)
	mux.HandleFunc("GET /api/scripts/{id}/files/{name}", h.getFile)
	mux.HandleFunc("PUT /api/scripts/{id}/files/{name}", h.putFile)
	mux.HandleFunc("DELETE /api/scripts/{id}/files/{name}", h.deleteFile)
	mux.HandleFunc("POST /api/scripts/{id}/files/{name}/rename", h.renameFile)
	mux.HandleFunc("POST /api/scripts/{id}/directories/delete", h.deleteDirectory)
	mux.HandleFunc("POST /api/scripts/{id}/directories/rename", h.renameDirectory)
	mux.HandleFunc("GET /api/scripts/{id}/runs", h.listRuns)
	mux.HandleFunc("POST /api/scripts/{id}/start", h.start)
	mux.HandleFunc("GET /api/script-runs/active/stream", h.streamActiveRuns)
	mux.HandleFunc("GET /api/script-runs/{run_id}", h.getRun)
	mux.HandleFunc("POST /api/script-runs/{run_id}/stop", h.stopRun)
	mux.HandleFunc("GET /api/script-runs/{run_id}/stream", h.streamRun)
	mux.HandleFunc("GET /api/script-runs/{run_id}/attach", h.attachRun)
}

// @Summary List hosts that can run scripts
// @Description The built-in runner plus external hosts with an installed script runner.
// @Tags scripts
// @Produce json
// @Success 200 {object} RunnerListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/scripts/runners [get]
func (h *Handler) listRunners(w http.ResponseWriter, r *http.Request) {
	if h.runnerCatalog == nil {
		httpx.Write(w, domainscript.ErrRunnerOff)
		return
	}
	hosts, err := h.runnerCatalog.List(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]RunnerView, 0, len(hosts))
	for _, host := range hosts {
		if !host.Local && !host.ScriptRunnerInstalled() {
			continue
		}
		items = append(items, RunnerView{ID: host.ID, Name: host.Name, Local: host.Local})
	}
	httpx.WriteJSON(w, http.StatusOK, RunnerListResponse{Items: items, Count: len(items)})
}

// @Summary List scripts
// @Tags scripts
// @Produce json
// @Success 200 {object} ListResponse
// @Router /api/scripts [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.List(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := scriptViews(items)
	httpx.WriteJSON(w, http.StatusOK, ListResponse{Items: views, Count: len(views), Total: len(views)})
}

// @Summary Create a script
// @Tags scripts
// @Accept json
// @Produce json
// @Param script body Request true "Script with its files"
// @Success 201 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/scripts [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainscript.MaxUploadBytes)
	item, err := readScript(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := h.service.Create(r.Context(), item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ItemResponse{Item: scriptView(created)})
}

// @Summary Get a script by id
// @Tags scripts
// @Produce json
// @Param id path int true "Script ID"
// @Success 200 {object} ItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id} [get]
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
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(item)})
}

// @Summary Save script settings
// @Description Files are left as they are; the files field is ignored.
// @Tags scripts
// @Accept json
// @Produce json
// @Param id path int true "Script ID"
// @Param script body Request true "Script settings"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id} [put]
func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainscript.MaxUploadBytes)
	item, err := readScriptMetadata(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.Update(r.Context(), id, item)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Upload files into a script
// @Description Each part is one file. A part named file:<url-encoded path> keeps its directory, otherwise the part file name is used. Existing files are replaced.
// @Tags scripts
// @Accept mpfd
// @Produce json
// @Param id path int true "Script ID"
// @Param file formData file true "File to upload, may repeat"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/files [post]
func (h *Handler) uploadFiles(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainscript.MaxUploadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		httpx.Write(w, domainscript.InvalidUpload(err))
		return
	}
	files := []domainscript.File{}
	for {
		part, nextErr := reader.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			httpx.Write(w, domainscript.InvalidUpload(nextErr))
			return
		}
		name := part.FileName()
		if encoded := strings.TrimPrefix(part.FormName(), "file:"); encoded != part.FormName() {
			name, err = url.PathUnescape(encoded)
			if err != nil {
				_ = part.Close()
				httpx.Write(w, domainscript.InvalidUpload(err))
				return
			}
		}
		if name == "" {
			_ = part.Close()
			continue
		}
		content, readErr := io.ReadAll(io.LimitReader(part, domainscript.MaxFileBytes+1))
		_ = part.Close()
		if readErr != nil {
			httpx.Write(w, domainscript.InvalidUpload(readErr))
			return
		}
		files = append(files, domainscript.File{Name: name, Content: content})
	}
	updated, err := h.service.PutFiles(r.Context(), id, files)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Download a script file
// @Tags scripts
// @Produce octet-stream
// @Param id path int true "Script ID"
// @Param name path string true "File path inside the script, url-encoded"
// @Success 200 {file} binary
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/files/{name} [get]
func (h *Handler) getFile(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	file, err := h.service.File(r.Context(), id, r.PathValue("name"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(file.Name))
	if contentType == "" {
		contentType = http.DetectContentType(file.Content)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": file.Name}))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Content)
}

// @Summary Write a script file
// @Description The request body is the file content. The file is created if it does not exist.
// @Tags scripts
// @Accept octet-stream
// @Produce json
// @Param id path int true "Script ID"
// @Param name path string true "File path inside the script, url-encoded"
// @Param content body string true "File content"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/files/{name} [put]
func (h *Handler) putFile(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainscript.MaxFileBytes)
	content, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.Write(w, domainscript.InvalidUpload(err))
		return
	}
	updated, err := h.service.PutFiles(r.Context(), id, []domainscript.File{{Name: r.PathValue("name"), Content: content}})
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Delete a script file
// @Tags scripts
// @Produce json
// @Param id path int true "Script ID"
// @Param name path string true "File path inside the script, url-encoded"
// @Success 200 {object} ItemResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/files/{name} [delete]
func (h *Handler) deleteFile(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.DeleteFile(r.Context(), id, r.PathValue("name"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Rename or move a script file
// @Tags scripts
// @Accept json
// @Produce json
// @Param id path int true "Script ID"
// @Param name path string true "Current file path inside the script, url-encoded"
// @Param body body RenameFileRequest true "New file path"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/files/{name}/rename [post]
func (h *Handler) renameFile(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*1024)
	var request RenameFileRequest
	if err := httpx.DecodeJSON(r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.RenameFile(r.Context(), id, r.PathValue("name"), request.Name)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Delete a script directory with everything inside
// @Tags scripts
// @Accept json
// @Produce json
// @Param id path int true "Script ID"
// @Param body body DirectoryRequest true "Directory path"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/directories/delete [post]
func (h *Handler) deleteDirectory(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*1024)
	var request DirectoryRequest
	if err := httpx.DecodeJSON(r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.DeleteDirectory(r.Context(), id, request.Path)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Rename or move a script directory
// @Tags scripts
// @Accept json
// @Produce json
// @Param id path int true "Script ID"
// @Param body body RenameDirectoryRequest true "Current and new directory path"
// @Success 200 {object} ItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/directories/rename [post]
func (h *Handler) renameDirectory(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*1024)
	var request RenameDirectoryRequest
	if err := httpx.DecodeJSON(r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.RenameDirectory(r.Context(), id, request.Path, request.NewPath)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ItemResponse{Item: scriptView(updated)})
}

// @Summary Delete a script
// @Tags scripts
// @Produce json
// @Param id path int true "Script ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id} [delete]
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

// @Summary List runs of a script, newest first
// @Tags scripts
// @Produce json
// @Param id path int true "Script ID"
// @Param limit query int false "Maximum number of runs"
// @Success 200 {object} RunListResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/runs [get]
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	runs, err := h.service.ListRuns(r.Context(), id, httpx.QueryInt(r, "limit", domainscript.DefaultRunLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := runViews(runs)
	httpx.WriteJSON(w, http.StatusOK, RunListResponse{Items: views, Count: len(views)})
}

// @Summary Start a script on its runner
// @Tags scripts
// @Produce json
// @Param id path int true "Script ID"
// @Success 202 {object} RunResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/scripts/{id}/start [post]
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

// @Summary Stop a script run
// @Tags scripts
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/script-runs/{run_id}/stop [post]
func (h *Handler) stopRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Stop(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runView(run)})
}

// @Summary Stream unfinished script runs of every script over WebSocket
// @Description Each text frame carries a RunListResponse with queued, preparing and running runs; log_tail is left out. Unchanged snapshots are suppressed, starting, stopping and finishing a run push a fresh frame at once.
// @Tags scripts
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/script-runs/active/stream [get]
func (h *Handler) streamActiveRuns(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.activeRuns, h.originPatterns)
}

// @Summary Get a script run
// @Tags scripts
// @Produce json
// @Param run_id path string true "Run ID"
// @Success 200 {object} RunResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/script-runs/{run_id} [get]
func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.GetRun(r.Context(), r.PathValue("run_id"))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunResponse{Run: runView(run)})
}

// @Summary Stream the log of a script run
// @Description Server-sent events: tail, status, line and end.
// @Tags scripts
// @Produce text/event-stream
// @Param run_id path string true "Run ID"
// @Success 200 {string} string "event stream"
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/script-runs/{run_id}/stream [get]
func (h *Handler) streamRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("run_id"))
	if runID == "" {
		httpx.Write(w, domainscript.ErrRunRequired)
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

	if subscription.Lines == nil {
		stream.Event("status", run.Status)
		if run.LogTail != "" {
			stream.Event("tail", run.LogTail)
		}
		stream.Event("end", run.Status)
		return
	}
	if !subscription.Found {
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
		case line, ok := <-subscription.Lines:
			if !ok {
				if status, found := h.service.RunnerStatus(runID); found {
					stream.Event("end", status.Status)
				} else {
					stream.Event("end", "finished")
				}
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
