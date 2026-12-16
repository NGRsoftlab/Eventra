package chat

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"epsgen/internal/adapter/http/httpx"
	domainchat "epsgen/internal/domain/chat"
)

// @Summary Upload a chat attachment
// @Description The request body is the file itself. Images are recompressed and get a preview, other files are stored as they are. The name travels in the query parameter so the body stays a single stream. Uploaded but unsent attachments are dropped after the pending TTL.
// @Tags chat
// @Accept octet-stream
// @Produce json
// @Param name query string true "Original file name shown to the recipient"
// @Success 200 {object} AttachmentResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/chat/attachments [post]
func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Ready(r.Context()); err != nil {
		httpx.Write(w, err)
		return
	}
	body := r.Body
	limit := h.MaxUploadBytes()
	if limit > 0 {
		body = http.MaxBytesReader(w, r.Body, limit)
	}
	item, err := h.service.Upload(r.Context(), r.URL.Query().Get("name"), body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Write(w, domainchat.AttachmentTooLarge(limit))
			return
		}
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, AttachmentResponse{Attachment: attachmentView(item)})
}

// @Summary Download a chat attachment
// @Description Streams the stored file to the caller. Only the sender and the recipient of the message the attachment belongs to may read it. The response carries a strong ETag built from the content digest, so repeat views come from the browser cache.
// @Tags chat
// @Produce octet-stream
// @Param id path int true "Attachment identifier"
// @Success 200 {file} binary
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/chat/attachments/{id} [get]
func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, file, err := h.service.Attachment(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	h.serveFile(w, r, item, file, false)
}

// @Summary Download the preview of a chat attachment
// @Tags chat
// @Produce jpeg
// @Param id path int true "Attachment identifier"
// @Success 200 {file} binary
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/chat/attachments/{id}/preview [get]
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, file, err := h.service.Preview(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	h.serveFile(w, r, item, file, true)
}

// @Summary Drop an uploaded but unsent attachment
// @Tags chat
// @Produce json
// @Param id path int true "Attachment identifier"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/chat/attachments/{id} [delete]
func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.Cancel(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, item domainchat.Attachment, file io.ReadCloser, preview bool) {
	mime := item.MIME
	digest := item.Digest
	size := item.Size
	if preview {
		mime = item.PreviewMIME
		digest = item.PreviewDigest
		size = item.PreviewSize
	}
	if digest == "" {
		httpx.Write(w, domainchat.ErrAttachmentNotFound)
		return
	}
	tag := `"` + digest + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	if !preview {
		w.Header().Set("Content-Disposition", httpx.ContentDisposition(item.Name, item.Image()))
	}
	if _, err := io.Copy(w, file); err != nil {
		log.Printf("api: chat attachment %d aborted: %v", item.ID, err)
	}
}
