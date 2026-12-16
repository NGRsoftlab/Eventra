package loadjob

import (
	"net/http"
	"strconv"
	"strings"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
)

// @Summary List load job folders
// @Description Folders are shared by everyone who sees the load page. A job outside of any folder has no folder_id.
// @Tags generator
// @Produce json
// @Success 200 {object} FolderListResponse
// @Router /api/load-job-folders [get]
func (h *Handler) folders(w http.ResponseWriter, r *http.Request) {
	folders, err := h.service.Folders(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]FolderView, 0, len(folders))
	for _, folder := range folders {
		items = append(items, folderView(folder))
	}
	httpx.WriteJSON(w, http.StatusOK, FolderListResponse{Items: items, Count: len(items)})
}

// @Summary Create a load job folder
// @Tags generator
// @Accept json
// @Produce json
// @Param body body FolderRequest true "Folder name"
// @Success 200 {object} FolderItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/load-job-folders [post]
func (h *Handler) createFolder(w http.ResponseWriter, r *http.Request) {
	var req FolderRequest
	r.Body = http.MaxBytesReader(w, r.Body, domainloadjob.MaxFolderBytes)
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	folder, err := h.service.CreateFolder(r.Context(), req.Name)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, FolderItemResponse{Item: folderView(folder)})
}

// @Summary Rename a load job folder
// @Tags generator
// @Accept json
// @Produce json
// @Param id path int true "Folder ID"
// @Param body body FolderRequest true "New folder name"
// @Success 200 {object} FolderItemResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/load-job-folders/{id} [put]
func (h *Handler) renameFolder(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	var req FolderRequest
	r.Body = http.MaxBytesReader(w, r.Body, domainloadjob.MaxFolderBytes)
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	folder, err := h.service.RenameFolder(r.Context(), id, req.Name)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, FolderItemResponse{Item: folderView(folder)})
}

// @Summary Delete a load job folder
// @Description Jobs of the folder stay and end up outside of any folder.
// @Tags generator
// @Produce json
// @Param id path int true "Folder ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/load-job-folders/{id} [delete]
func (h *Handler) deleteFolder(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.DeleteFolder(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Move load jobs into a folder
// @Description 0 as the folder id takes the jobs out of any folder. Running jobs keep running.
// @Tags generator
// @Accept json
// @Produce json
// @Param id path int true "Folder ID, 0 for no folder"
// @Param body body MoveJobsRequest true "Jobs to move"
// @Success 200 {object} MoveJobsResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/load-job-folders/{id}/jobs [put]
func (h *Handler) moveJobs(w http.ResponseWriter, r *http.Request) {
	folderID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || folderID < 0 {
		httpx.Write(w, domain.Invalid("id must be a non-negative integer"))
		return
	}
	var req MoveJobsRequest
	r.Body = http.MaxBytesReader(w, r.Body, domainloadjob.MaxMoveBytes)
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	moved, err := h.service.MoveJobs(r.Context(), folderID, req.JobIDs)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MoveJobsResponse{Moved: moved})
}
