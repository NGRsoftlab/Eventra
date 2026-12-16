package ssh

import (
	"time"

	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

type HostRequest struct {
	Name     string  `json:"name"`
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username"`
	Password *string `json:"password"`
}

type HostResponse struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	HasSecret bool   `json:"has_secret"`
	SortOrder int    `json:"sort_order"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type HostsResponse struct {
	Items []HostResponse `json:"items"`
	Count int            `json:"count"`
}

type TestResponse struct {
	OK            bool   `json:"ok"`
	Fingerprint   string `json:"fingerprint"`
	KeyType       string `json:"key_type"`
	ServerVersion string `json:"server_version,omitempty"`
	Pinned        bool   `json:"pinned"`
}

type KnownHostResponse struct {
	ID          int64     `json:"id"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	KeyType     string    `json:"key_type"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

type KnownHostsResponse struct {
	Items []KnownHostResponse `json:"items"`
	Count int                 `json:"count"`
}

type OpenSessionRequest struct {
	HostID int64 `json:"host_id"`
	Cols   int   `json:"cols"`
	Rows   int   `json:"rows"`
}

type SessionsResponse struct {
	Items []sshclient.SessionInfo `json:"items"`
	Count int                     `json:"count"`
}

type PathRequest struct {
	Path string `json:"path"`
}

type RenameRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type ChmodRequest struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

type PathResponse struct {
	Path string `json:"path"`
}

type FileContentResponse struct {
	Path    string    `json:"path"`
	Content string    `json:"content"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Mode    string    `json:"mode"`
}

type FileSavedResponse struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

type UploadResponse struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func hostResponse(host domainssh.Host) HostResponse {
	return HostResponse{
		ID:        host.ID,
		Name:      host.Name,
		Host:      host.Host,
		Port:      host.Port,
		Username:  host.Username,
		HasSecret: host.HasSecret,
		SortOrder: host.SortOrder,
		CreatedAt: formatTime(host.CreatedAt),
		UpdatedAt: formatTime(host.UpdatedAt),
	}
}

func knownHostResponse(host domainssh.KnownHost) KnownHostResponse {
	return KnownHostResponse{
		ID:          host.ID,
		Host:        host.Host,
		Port:        host.Port,
		KeyType:     host.KeyType,
		Fingerprint: host.Fingerprint,
		CreatedAt:   host.CreatedAt,
	}
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}
