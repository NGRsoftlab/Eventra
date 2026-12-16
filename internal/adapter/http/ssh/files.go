package ssh

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

// @Summary List a directory over SFTP
// @Description An empty path opens the login directory.
// @Tags ssh
// @Produce json
// @Param session_id path string true "Session ID"
// @Param path query string false "Absolute remote path"
// @Success 200 {object} sshclient.Listing
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/files [get]
func (h *Handler) listFiles(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	listing, err := session.List(r.URL.Query().Get("path"))
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, listing)
}

// @Summary Create a remote directory
// @Tags ssh
// @Accept json
// @Produce json
// @Param session_id path string true "Session ID"
// @Param payload body PathRequest true "Directory path"
// @Success 200 {object} PathResponse
// @Router /api/ssh/sessions/{session_id}/files/mkdir [post]
func (h *Handler) makeDirectory(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	var req PathRequest
	if err := decodeFilesBody(w, r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := session.Mkdir(req.Path)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.mkdir", session, map[string]any{"path": created})
	httpx.WriteJSON(w, http.StatusOK, PathResponse{Path: created})
}

// @Summary Rename or move a remote entry
// @Tags ssh
// @Accept json
// @Produce json
// @Param session_id path string true "Session ID"
// @Param payload body RenameRequest true "Source and destination"
// @Success 200 {object} PathResponse
// @Router /api/ssh/sessions/{session_id}/files/rename [post]
func (h *Handler) renameFile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	var req RenameRequest
	if err := decodeFilesBody(w, r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	if strings.TrimSpace(req.From) == "" || strings.TrimSpace(req.To) == "" {
		httpx.WriteBadRequest(w, "from and to are required")
		return
	}
	from, to, err := session.Rename(req.From, req.To)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.rename", session, map[string]any{"from": from, "to": to})
	httpx.WriteJSON(w, http.StatusOK, PathResponse{Path: to})
}

// @Summary Delete a remote file or empty directory
// @Tags ssh
// @Accept json
// @Produce json
// @Param session_id path string true "Session ID"
// @Param payload body PathRequest true "Path to remove"
// @Success 200 {object} httpx.DeleteResponse
// @Router /api/ssh/sessions/{session_id}/files/delete [post]
func (h *Handler) deleteFile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	var req PathRequest
	if err := decodeFilesBody(w, r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	removed, err := session.Remove(req.Path)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.delete", session, map[string]any{"path": removed})
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Change permissions on a remote entry
// @Tags ssh
// @Accept json
// @Produce json
// @Param session_id path string true "Session ID"
// @Param payload body ChmodRequest true "Path and octal mode"
// @Success 200 {object} PathResponse
// @Router /api/ssh/sessions/{session_id}/files/chmod [post]
func (h *Handler) chmodFile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	var req ChmodRequest
	if err := decodeFilesBody(w, r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	mode, err := strconv.ParseUint(strings.TrimSpace(req.Mode), 8, 32)
	if err != nil || mode > 0o777 {
		httpx.WriteBadRequest(w, "mode must be an octal permission string such as 644")
		return
	}
	target, err := session.Chmod(req.Path, uint32(mode))
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.chmod", session, map[string]any{"path": target, "mode": req.Mode})
	httpx.WriteJSON(w, http.StatusOK, PathResponse{Path: target})
}

// @Summary Download a remote file
// @Description Streams straight from SFTP to the response, so the file is never
// @Description held in memory and the browser shows its own progress.
// @Tags ssh
// @Produce octet-stream
// @Param session_id path string true "Session ID"
// @Param path query string true "Absolute remote path"
// @Success 200 {file} binary
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/download [get]
func (h *Handler) downloadFile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	remotePath := r.URL.Query().Get("path")
	file, info, err := session.Open(remotePath)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	defer func() { _ = file.Close() }()

	name := path.Base(info.Name)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.Header().Set("Content-Disposition", httpx.ContentDisposition(name, false))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	h.service.RecordFileAction(r.Context(), "ssh.file.download", session,
		map[string]any{"path": remotePath, "size": info.Size})
	if _, err := io.Copy(w, file); err != nil {
		log.Printf("api: ssh download %s aborted: %v", remotePath, err)
	}
}

// @Summary Download a remote directory as a tar.gz archive
// @Description The archive is produced while it is sent, so nothing is staged
// @Description on disk. Symlinks are stored as symlinks and never followed.
// @Tags ssh
// @Produce octet-stream
// @Param session_id path string true "Session ID"
// @Param path query string true "Absolute remote directory"
// @Success 200 {file} binary
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/download-archive [get]
func (h *Handler) downloadDirectory(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	remotePath := r.URL.Query().Get("path")
	entry, resolved, err := session.Stat(remotePath)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	if !entry.IsDir {
		httpx.WriteBadRequest(w, "path is not a directory")
		return
	}

	name := path.Base(resolved)
	if name == "/" || name == "." {
		name = "root"
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", httpx.ContentDisposition(name+".tar.gz", false))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	h.service.RecordFileAction(r.Context(), "ssh.file.download_archive", session, map[string]any{"path": resolved})
	if _, written, err := session.ArchiveDirectory(resolved, w); err != nil {
		log.Printf("api: ssh archive %s aborted after %d bytes: %v", resolved, written, err)
	}
}

// @Summary Upload a file to the remote host
// @Description The request body is the file itself and is streamed into SFTP.
// @Tags ssh
// @Accept octet-stream
// @Produce json
// @Param session_id path string true "Session ID"
// @Param path query string true "Absolute remote path including the file name"
// @Success 200 {object} UploadResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/upload [post]
func (h *Handler) uploadFile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	remotePath := strings.TrimSpace(r.URL.Query().Get("path"))
	if remotePath == "" {
		httpx.WriteBadRequest(w, "path is required")
		return
	}

	limit := h.MaxUploadBytes()
	body := r.Body
	if limit > 0 {
		body = http.MaxBytesReader(w, r.Body, limit)
	}
	written, target, err := session.Create(remotePath, body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.service.RecordFileFailure(r.Context(), "ssh.file.upload", session, err,
				map[string]any{"reason": "too_large", "limit": limit})
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "ssh_upload_too_large",
				fmt.Sprintf("upload exceeds the %d byte limit", limit))
			return
		}
		writeSFTPError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.upload", session,
		map[string]any{"path": target, "size": written})
	httpx.WriteJSON(w, http.StatusOK, UploadResponse{Path: target, Size: written})
}

// @Summary Read a remote text file for editing
// @Description Only regular UTF-8 files up to 2 MiB are returned. mod_time and
// @Description size identify the version and are passed back when saving.
// @Tags ssh
// @Produce json
// @Param session_id path string true "Session ID"
// @Param path query string true "Absolute remote path"
// @Success 200 {object} FileContentResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/files/content [get]
func (h *Handler) readFileContent(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	entry, target, content, err := session.ReadText(r.URL.Query().Get("path"), domainssh.MaxEditBytes)
	if err != nil {
		writeEditError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.read", session,
		map[string]any{"path": target, "size": entry.Size})
	httpx.WriteJSON(w, http.StatusOK, FileContentResponse{
		Path:    target,
		Content: string(content),
		Size:    entry.Size,
		ModTime: entry.ModTime,
		Mode:    entry.Mode,
	})
}

// @Summary Save a remote text file
// @Description The request body is the new file content. The file must already
// @Description exist; it is rewritten in place, so owner and permissions stay.
// @Description With mod_time and size the save is refused with ssh_file_changed
// @Description when the file differs from that version; without them it overwrites.
// @Tags ssh
// @Accept plain
// @Produce json
// @Param session_id path string true "Session ID"
// @Param path query string true "Absolute remote path"
// @Param mod_time query string false "Version modification time, RFC 3339"
// @Param size query int false "Version size in bytes"
// @Success 200 {object} FileSavedResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/files/content [put]
func (h *Handler) writeFileContent(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	remotePath := strings.TrimSpace(query.Get("path"))
	if remotePath == "" {
		httpx.WriteBadRequest(w, "path is required")
		return
	}
	var expected *sshclient.FileVersion
	if rawTime := strings.TrimSpace(query.Get("mod_time")); rawTime != "" {
		modTime, err := time.Parse(time.RFC3339Nano, rawTime)
		if err != nil {
			httpx.WriteBadRequest(w, "mod_time must be an RFC 3339 timestamp")
			return
		}
		size, err := strconv.ParseInt(strings.TrimSpace(query.Get("size")), 10, 64)
		if err != nil || size < 0 {
			httpx.WriteBadRequest(w, "size is required together with mod_time")
			return
		}
		expected = &sshclient.FileVersion{ModTime: modTime, Size: size}
	}

	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, domainssh.MaxEditBytes))
	if err != nil {
		writeEditError(w, err)
		return
	}
	entry, target, err := session.WriteText(remotePath, content, expected)
	if err != nil {
		if errors.Is(err, sshclient.ErrFileChanged) {
			h.service.RecordFileFailure(r.Context(), "ssh.file.edit", session, err,
				map[string]any{"path": target, "reason": "changed"})
		}
		writeEditError(w, err)
		return
	}
	h.service.RecordFileAction(r.Context(), "ssh.file.edit", session,
		map[string]any{"path": target, "size": entry.Size})
	httpx.WriteJSON(w, http.StatusOK, FileSavedResponse{Path: target, Size: entry.Size, ModTime: entry.ModTime})
}

func writeEditError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), errors.Is(err, sshclient.ErrFileTooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "ssh_file_too_large",
			fmt.Sprintf("the editor opens files up to %d bytes", domainssh.MaxEditBytes))
	case errors.Is(err, sshclient.ErrFileNotText):
		httpx.Write(w, domainssh.ErrFileNotText)
	case errors.Is(err, sshclient.ErrFileChanged):
		httpx.Write(w, domainssh.ErrFileChanged)
	default:
		writeSFTPError(w, err)
	}
}
