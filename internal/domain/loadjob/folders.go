package loadjob

import (
	"strings"
	"time"
	"unicode/utf8"

	"epsgen/internal/domain"
)

const (
	MaxFolderNameRunes = 80
	MaxFolderBytes     = 4 << 10
	MaxMoveBytes       = 256 << 10
	MaxMoveJobs        = 1000
)

var (
	ErrFolderNameRequired = domain.New(domain.KindInvalid, "load_job_folder_name_required", "название папки обязательно")
	ErrFolderNameTooLong  = domain.New(domain.KindInvalid, "load_job_folder_name_too_long",
		"название папки длиннее 80 символов")
	ErrFolderNotFound  = domain.New(domain.KindNotFound, "load_job_folder_not_found", "папка не найдена")
	ErrMoveJobsEmpty   = domain.New(domain.KindInvalid, "load_job_move_empty", "не выбрано ни одной задачи")
	ErrMoveJobsTooMany = domain.New(domain.KindInvalid, "load_job_move_too_many",
		"за один раз можно переместить не больше 1000 задач")
)

func FolderNameConflict(name string) *domain.Error {
	return domain.New(domain.KindConflict, "load_job_folder_exists", "папка «"+name+"» уже есть")
}

type Folder struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewFolder(name string) (Folder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Folder{}, ErrFolderNameRequired
	}
	if utf8.RuneCountInString(name) > MaxFolderNameRunes {
		return Folder{}, ErrFolderNameTooLong
	}
	return Folder{Name: name}, nil
}

func NormalizeMove(jobIDs []int64) ([]int64, error) {
	seen := make(map[int64]struct{}, len(jobIDs))
	result := make([]int64, 0, len(jobIDs))
	for _, id := range jobIDs {
		if id <= 0 {
			return nil, domain.Invalid("id задачи должен быть положительным")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	if len(result) == 0 {
		return nil, ErrMoveJobsEmpty
	}
	if len(result) > MaxMoveJobs {
		return nil, ErrMoveJobsTooMany
	}
	return result, nil
}
