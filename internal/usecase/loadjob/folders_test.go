package loadjob

import (
	"context"
	"errors"
	"testing"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
)

func TestFolderNamesAreTrimmedAndUnique(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})
	ctx := context.Background()

	folder, err := service.CreateFolder(ctx, "  mix-beats  ")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if folder.Name != "mix-beats" {
		t.Fatalf("name = %q, want it trimmed", folder.Name)
	}
	_, err = service.CreateFolder(ctx, "MIX-BEATS")
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("a namesake folder must conflict, got %v", err)
	}
	if _, err := service.CreateFolder(ctx, "   "); !errors.Is(err, domainloadjob.ErrFolderNameRequired) {
		t.Fatalf("blank name = %v", err)
	}
	if _, err := service.RenameFolder(ctx, folder.ID+100, "ueba"); !errors.Is(err, domainloadjob.ErrFolderNotFound) {
		t.Fatalf("renaming a missing folder = %v", err)
	}
}

func TestMovingJobsBetweenFolders(t *testing.T) {
	service, repo, _ := newService(t, fakeCatalog{})
	ctx := context.Background()
	first, _ := repo.Insert(ctx, domainloadjob.Job{Name: "a", Config: jobConfig(t, "a")})
	second, _ := repo.Insert(ctx, domainloadjob.Job{Name: "b", Config: jobConfig(t, "b")})
	folder, err := service.CreateFolder(ctx, "steps")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	moved, err := service.MoveJobs(ctx, folder.ID, []int64{first.ID, second.ID, first.ID})
	if err != nil || moved != 2 {
		t.Fatalf("moved = %d, err = %v", moved, err)
	}
	view, err := service.Get(ctx, first.ID)
	if err != nil || view.FolderID != folder.ID {
		t.Fatalf("view folder = %d, err = %v", view.FolderID, err)
	}

	if _, err := service.MoveJobs(ctx, folder.ID+100, []int64{first.ID}); !errors.Is(err, domainloadjob.ErrFolderNotFound) {
		t.Fatalf("moving into a missing folder = %v", err)
	}
	if _, err := service.MoveJobs(ctx, folder.ID, nil); !errors.Is(err, domainloadjob.ErrMoveJobsEmpty) {
		t.Fatalf("empty move = %v", err)
	}

	moved, err = service.MoveJobs(ctx, 0, []int64{second.ID})
	if err != nil || moved != 1 || repo.jobs[second.ID].FolderID != 0 {
		t.Fatalf("taking a job out of the folder: moved = %d err = %v", moved, err)
	}

	if err := service.DeleteFolder(ctx, folder.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := repo.jobs[first.ID]; !ok || repo.jobs[first.ID].FolderID != 0 {
		t.Fatalf("deleting a folder must keep its jobs outside of any folder: %+v", repo.jobs[first.ID])
	}
}
