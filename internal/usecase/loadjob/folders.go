package loadjob

import (
	"context"
	"errors"
	"strconv"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainloadjob "epsgen/internal/domain/loadjob"
)

func (s *Service) Folders(ctx context.Context) ([]domainloadjob.Folder, error) {
	folders, err := s.repo.Folders(ctx)
	if errors.Is(err, domain.ErrUnavailable) {
		return []domainloadjob.Folder{}, nil
	}
	return folders, err
}

func (s *Service) CreateFolder(ctx context.Context, name string) (domainloadjob.Folder, error) {
	folder, err := domainloadjob.NewFolder(name)
	if err != nil {
		return domainloadjob.Folder{}, err
	}
	saved, err := s.repo.InsertFolder(ctx, folder)
	if err != nil {
		err = folderError(err, folder.Name)
		s.audit.RecordFailure(ctx, folderEvent("load_job_folder.create", 0, folder.Name, nil), err)
		return domainloadjob.Folder{}, err
	}
	s.audit.Record(ctx, folderEvent("load_job_folder.create", saved.ID, saved.Name, nil))
	return saved, nil
}

func (s *Service) RenameFolder(ctx context.Context, id int64, name string) (domainloadjob.Folder, error) {
	folder, err := domainloadjob.NewFolder(name)
	if err != nil {
		return domainloadjob.Folder{}, err
	}
	saved, err := s.repo.RenameFolder(ctx, id, folder.Name)
	if err != nil {
		err = folderError(err, folder.Name)
		s.audit.RecordFailure(ctx, folderEvent("load_job_folder.rename", id, folder.Name, nil), err)
		return domainloadjob.Folder{}, err
	}
	s.audit.Record(ctx, folderEvent("load_job_folder.rename", saved.ID, saved.Name, nil))
	return saved, nil
}

func (s *Service) DeleteFolder(ctx context.Context, id int64) error {
	if err := s.repo.DeleteFolder(ctx, id); err != nil {
		err = folderError(err, "")
		s.audit.RecordFailure(ctx, folderEvent("load_job_folder.delete", id, "", nil), err)
		return err
	}
	s.audit.Record(ctx, folderEvent("load_job_folder.delete", id, "", nil))
	return nil
}

func (s *Service) MoveJobs(ctx context.Context, folderID int64, jobIDs []int64) (int64, error) {
	if folderID < 0 {
		return 0, domain.Invalid("id папки не может быть отрицательным")
	}
	ids, err := domainloadjob.NormalizeMove(jobIDs)
	if err != nil {
		return 0, err
	}
	moved, err := s.repo.MoveJobs(ctx, folderID, ids)
	if err != nil {
		err = folderError(err, "")
		s.audit.RecordFailure(ctx, folderEvent("load_job_folder.move", folderID, "", map[string]any{"job_ids": ids}), err)
		return 0, err
	}
	s.audit.Record(ctx, folderEvent("load_job_folder.move", folderID, "",
		map[string]any{"job_ids": ids, "moved": moved}))
	return moved, nil
}

func folderError(err error, name string) error {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domainloadjob.ErrFolderNotFound
	case errors.Is(err, domain.ErrAlreadyExists):
		return domainloadjob.FolderNameConflict(name)
	}
	return err
}

func folderEvent(action string, id int64, name string, details map[string]any) audit.Event {
	event := audit.Event{
		Action:     action,
		EntityType: "load_job_folder",
		EntityName: name,
		Details:    details,
	}
	if id > 0 {
		event.EntityID = strconv.FormatInt(id, 10)
	}
	return event
}
