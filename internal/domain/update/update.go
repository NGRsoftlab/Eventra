package update

import (
	"time"

	"epsgen/internal/hostupdate"
)

type CheckState struct {
	CurrentVersion string              `json:"current_version"`
	Available      *hostupdate.Release `json:"available,omitempty"`
	LastCheckedAt  time.Time           `json:"last_checked_at,omitempty"`
	LastError      string              `json:"last_error,omitempty"`
}

type Status struct {
	CheckState
	UpdaterAvailable bool              `json:"updater_available"`
	UpdaterError     string            `json:"updater_error,omitempty"`
	Operation        hostupdate.Status `json:"operation"`
}
