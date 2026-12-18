package hostupdate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultFeedURL   = "https://api.github.com/repos/NGRsoftlab/Eventra/releases"
	DefaultSocket    = "/run/epsgen/updater.sock"
	DefaultStateDir  = "/var/lib/epsgen/update"
	DefaultBackupDir = "/var/backups/epsgen/snapshots"
)

type Release struct {
	Version      string `json:"version"`
	Title        string `json:"title"`
	Notes        string `json:"notes"`
	PageURL      string `json:"page_url"`
	PackageURL   string `json:"package_url"`
	ManifestURL  string `json:"manifest_url"`
	SignatureURL string `json:"signature_url"`
	PublishedAt  string `json:"published_at,omitempty"`
}

type Manifest struct {
	Version    string `json:"version"`
	Package    string `json:"package"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	MinUpdater string `json:"min_updater,omitempty"`
}

type Status struct {
	State      string    `json:"state"`
	Operation  string    `json:"operation,omitempty"`
	Version    string    `json:"version,omitempty"`
	SnapshotID string    `json:"snapshot_id,omitempty"`
	Message    string    `json:"message,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	RolledBack bool      `json:"rolled_back,omitempty"`
}

type RestoreRequest struct {
	SnapshotID string `json:"snapshot_id"`
}

type Snapshot struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
	Size      int64  `json:"size"`
}

var snapshotIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidSnapshotID(id string) bool {
	return snapshotIDPattern.MatchString(id) && !strings.Contains(id, "..")
}

func NormalizeVersion(value string) string {
	return strings.TrimPrefix(strings.TrimSpace(value), "v")
}

func CompareVersions(left, right string) (int, error) {
	l, err := versionParts(left)
	if err != nil {
		return 0, err
	}
	r, err := versionParts(right)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if l[i] < r[i] {
			return -1, nil
		}
		if l[i] > r[i] {
			return 1, nil
		}
	}
	return 0, nil
}

func versionParts(value string) ([3]int, error) {
	var result [3]int
	value = NormalizeVersion(value)
	if value == "" {
		return result, fmt.Errorf("empty version")
	}
	if index := strings.IndexAny(value, "-+"); index >= 0 {
		value = value[:index]
	}
	parts := strings.Split(value, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return result, fmt.Errorf("invalid semantic version %q", value)
	}
	for i, part := range parts {
		if part == "" {
			return result, fmt.Errorf("invalid semantic version %q", value)
		}
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return result, fmt.Errorf("invalid semantic version %q", value)
		}
		result[i] = number
	}
	return result, nil
}
