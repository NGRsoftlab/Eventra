package hostupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type DaemonOptions struct {
	SocketPath  string
	StateDir    string
	CacheDir    string
	CLIPath     string
	VersionFile string
	SnapshotDir string
	FeedURL     string
	PublicKey   string
	HTTPClient  HTTPDoer
	RunCommand  func(ctx context.Context, step, path string, args, extraEnv []string) error
}

type Daemon struct {
	options DaemonOptions
	mu      sync.Mutex
	status  Status
	server  *http.Server
}

func NewDaemon(options DaemonOptions) (*Daemon, error) {
	if options.SocketPath == "" {
		options.SocketPath = DefaultSocket
	}
	if options.StateDir == "" {
		options.StateDir = DefaultStateDir
	}
	if options.CacheDir == "" {
		options.CacheDir = "/var/cache/epsgen/releases"
	}
	if options.CLIPath == "" {
		options.CLIPath = "/usr/local/bin/epsgen"
	}
	if options.VersionFile == "" {
		options.VersionFile = "/opt/epsgen/VERSION"
	}
	if options.SnapshotDir == "" {
		options.SnapshotDir = DefaultBackupDir
	}
	if options.FeedURL == "" {
		options.FeedURL = DefaultFeedURL
	}
	if options.HTTPClient == nil {
		options.HTTPClient = &http.Client{Timeout: 30 * time.Minute}
	}
	if err := os.MkdirAll(options.StateDir, 0700); err != nil {
		return nil, err
	}
	daemon := &Daemon{options: options}
	if err := daemon.loadStatus(); err != nil {
		return nil, err
	}
	return daemon, nil
}

func (d *Daemon) Serve(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(d.options.SocketPath), 0700); err != nil {
		return err
	}
	_ = os.Remove(d.options.SocketPath)
	listener, err := net.Listen("unix", d.options.SocketPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(d.options.SocketPath)
	}()
	if err := os.Chmod(d.options.SocketPath, 0600); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", d.handleStatus)
	mux.HandleFunc("GET /v1/snapshots", d.handleSnapshots)
	mux.HandleFunc("POST /v1/check", d.handleCheck)
	mux.HandleFunc("POST /v1/apply", d.handleApply)
	mux.HandleFunc("POST /v1/restore", d.handleRestore)
	d.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.server.Shutdown(shutdownCtx)
	}()
	log.Printf("epsgen-updater: listening on %s", d.options.SocketPath)
	err = d.server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (d *Daemon) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, d.currentStatus())
}

func (d *Daemon) handleSnapshots(w http.ResponseWriter, _ *http.Request) {
	items, err := d.listSnapshots()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (d *Daemon) listSnapshots() ([]Snapshot, error) {
	entries, err := os.ReadDir(d.options.SnapshotDir)
	if errors.Is(err, os.ErrNotExist) {
		return []Snapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	items := make([]Snapshot, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !ValidSnapshotID(entry.Name()) {
			continue
		}
		dir := filepath.Join(d.options.SnapshotDir, entry.Name())
		data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			continue
		}
		var item Snapshot
		if json.Unmarshal(data, &item) != nil || item.ID != entry.Name() {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if info, infoErr := entry.Info(); infoErr == nil {
					item.Size += info.Size()
				}
			}
			return nil
		})
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID > items[j].ID })
	return items, nil
}

func (d *Daemon) handleCheck(w http.ResponseWriter, r *http.Request) {
	var request struct {
		FeedURL string `json:"feed_url"`
		Version string `json:"version"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	feed := request.FeedURL
	if feed == "" {
		feed = d.options.FeedURL
	}
	release, err := FetchRelease(r.Context(), d.options.HTTPClient, feed, request.Version)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, release)
}

func (d *Daemon) handleApply(w http.ResponseWriter, r *http.Request) {
	var release Release
	if err := decodeJSON(w, r, &release); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if NormalizeVersion(release.Version) == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("release version is required"))
		return
	}
	if strings.TrimSpace(d.options.PublicKey) == "" {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("EPSGEN_RELEASE_PUBLIC_KEY is not configured"))
		return
	}
	if !d.begin("update", release.Version) {
		writeError(w, http.StatusConflict, fmt.Errorf("another update operation is running"))
		return
	}
	go d.apply(release)
	writeJSON(w, http.StatusAccepted, d.currentStatus())
}

func (d *Daemon) handleRestore(w http.ResponseWriter, r *http.Request) {
	var request RestoreRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !ValidSnapshotID(request.SnapshotID) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid snapshot id"))
		return
	}
	if !d.begin("restore", "") {
		writeError(w, http.StatusConflict, fmt.Errorf("another update operation is running"))
		return
	}
	d.mu.Lock()
	d.status.SnapshotID = request.SnapshotID
	_ = d.saveStatusLocked()
	d.mu.Unlock()
	go d.restore(request.SnapshotID)
	writeJSON(w, http.StatusAccepted, d.currentStatus())
}

func (d *Daemon) apply(release Release) {
	ctx := context.Background()
	current, err := d.currentVersion()
	if err == nil {
		comparison, compareErr := CompareVersions(release.Version, current)
		if compareErr != nil {
			d.fail("update", compareErr, false)
			return
		}
		if comparison <= 0 {
			d.fail("update", fmt.Errorf("release %s is not newer than installed %s", release.Version, current), false)
			return
		}
	}
	destination := filepath.Join(d.options.CacheDir, NormalizeVersion(release.Version))
	d.progress("downloading", "Проверка подписи и загрузка релиза", "")
	manifest, err := DownloadAndVerify(ctx, d.options.HTTPClient, release, d.options.PublicKey, destination)
	if err != nil {
		d.fail("update", err, false)
		return
	}
	if manifest.MinUpdater != "" && current != "" {
		comparison, compareErr := CompareVersions(current, manifest.MinUpdater)
		if compareErr != nil || comparison < 0 {
			d.fail("update", fmt.Errorf("release requires updater %s or newer; installed %s", manifest.MinUpdater, current), false)
			return
		}
	}
	packagePath := filepath.Join(destination, manifest.Package)
	idFile := filepath.Join(d.options.StateDir, "snapshot.id")
	_ = os.Remove(idFile)
	d.progress("snapshotting", "Создание полного snapshot", "")
	if err := d.command(ctx, "snapshot", d.options.CLIPath, []string{"snapshot", "create", "--reason", "pre-update", "--id-file", idFile}, nil); err != nil {
		d.fail("update", err, false)
		return
	}
	snapshotBytes, err := os.ReadFile(idFile)
	if err != nil || !ValidSnapshotID(strings.TrimSpace(string(snapshotBytes))) {
		d.fail("update", fmt.Errorf("snapshot id was not created"), false)
		return
	}
	snapshotID := strings.TrimSpace(string(snapshotBytes))
	d.progress("installing", "Установка пакета "+release.Version, snapshotID)
	if err := d.command(ctx, "dpkg", "dpkg", []string{"-i", packagePath}, []string{"EPSGEN_AUTO_INSTALL=0"}); err != nil {
		d.rollbackAfterFailure(snapshotID, err)
		return
	}
	if err := d.command(ctx, "install", d.options.CLIPath, []string{"install", "--maintenance"}, nil); err != nil {
		d.rollbackAfterFailure(snapshotID, err)
		return
	}
	d.progress("checking", "Проверка новой версии", snapshotID)
	if err := d.command(ctx, "health", d.options.CLIPath, []string{"update", "health", release.Version}, nil); err != nil {
		d.rollbackAfterFailure(snapshotID, err)
		return
	}
	if err := d.command(ctx, "expose", d.options.CLIPath, []string{"update", "finish"}, nil); err != nil {
		d.rollbackAfterFailure(snapshotID, err)
		return
	}
	d.succeed("update", release.Version, snapshotID, "Обновление установлено")
}

func (d *Daemon) restore(snapshotID string) {
	ctx := context.Background()
	d.progress("restoring", "Восстановление snapshot "+snapshotID, snapshotID)
	if err := d.command(ctx, "restore", d.options.CLIPath, []string{"snapshot", "restore-internal", snapshotID}, nil); err != nil {
		d.fail("restore", err, false)
		return
	}
	version, _ := d.currentVersion()
	d.progress("checking", "Проверка восстановленной версии", snapshotID)
	if err := d.command(ctx, "health", d.options.CLIPath, []string{"update", "health", version}, nil); err != nil {
		d.fail("restore", err, false)
		return
	}
	if err := d.command(ctx, "expose", d.options.CLIPath, []string{"update", "finish"}, nil); err != nil {
		d.fail("restore", err, false)
		return
	}
	d.succeed("restore", version, snapshotID, "Snapshot восстановлен")
}

func (d *Daemon) rollbackAfterFailure(snapshotID string, cause error) {
	d.progress("rolling_back", "Ошибка обновления; автоматический откат", snapshotID)
	ctx := context.Background()
	if err := d.command(ctx, "rollback", d.options.CLIPath, []string{"snapshot", "restore-internal", snapshotID, "--no-safety"}, nil); err != nil {
		d.fail("update", fmt.Errorf("%v; automatic rollback failed: %w", cause, err), false)
		return
	}
	version, _ := d.currentVersion()
	if err := d.command(ctx, "health", d.options.CLIPath, []string{"update", "health", version}, nil); err != nil {
		d.fail("update", fmt.Errorf("%v; restored stack is unhealthy: %w", cause, err), false)
		return
	}
	if err := d.command(ctx, "expose", d.options.CLIPath, []string{"update", "finish"}, nil); err != nil {
		d.fail("update", fmt.Errorf("%v; frontend restart after rollback failed: %w", cause, err), false)
		return
	}
	d.fail("update", cause, true)
}

func (d *Daemon) currentVersion() (string, error) {
	data, err := os.ReadFile(d.options.VersionFile)
	if err != nil {
		return "", err
	}
	return NormalizeVersion(string(data)), nil
}

func (d *Daemon) command(ctx context.Context, step, path string, args, extraEnv []string) error {
	if d.options.RunCommand != nil {
		return d.options.RunCommand(ctx, step, path, args, extraEnv)
	}
	logPath := filepath.Join(d.options.StateDir, "operation.log")
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	_, _ = fmt.Fprintf(file, "\n[%s] %s %s\n", time.Now().UTC().Format(time.RFC3339), path, strings.Join(args, " "))
	command := exec.CommandContext(ctx, path, args...)
	command.Env = append(os.Environ(), extraEnv...)
	command.Stdout = file
	command.Stderr = file
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w (see %s)", step, err, logPath)
	}
	return nil
}

func (d *Daemon) begin(operation, version string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if isRunning(d.status.State) {
		return false
	}
	now := time.Now().UTC()
	d.status = Status{State: "pending", Operation: operation, Version: NormalizeVersion(version), StartedAt: now, UpdatedAt: now}
	_ = d.saveStatusLocked()
	return true
}

func (d *Daemon) progress(state, message, snapshotID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.State = state
	d.status.Message = message
	d.status.SnapshotID = snapshotID
	d.status.Error = ""
	d.status.UpdatedAt = time.Now().UTC()
	_ = d.saveStatusLocked()
}

func (d *Daemon) succeed(operation, version, snapshotID, message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().UTC()
	d.status.State = "succeeded"
	d.status.Operation = operation
	d.status.Version = version
	d.status.SnapshotID = snapshotID
	d.status.Message = message
	d.status.Error = ""
	d.status.UpdatedAt = now
	d.status.FinishedAt = now
	_ = d.saveStatusLocked()
}

func (d *Daemon) fail(operation string, cause error, rolledBack bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().UTC()
	d.status.State = "failed"
	d.status.Operation = operation
	d.status.Error = cause.Error()
	d.status.Message = "Операция завершилась ошибкой"
	d.status.RolledBack = rolledBack
	d.status.UpdatedAt = now
	d.status.FinishedAt = now
	_ = d.saveStatusLocked()
}

func (d *Daemon) currentStatus() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

func (d *Daemon) loadStatus() error {
	data, err := os.ReadFile(filepath.Join(d.options.StateDir, "status.json"))
	if errors.Is(err, os.ErrNotExist) {
		d.status = Status{State: "idle", UpdatedAt: time.Now().UTC()}
		return d.saveStatusLocked()
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &d.status); err != nil {
		return err
	}
	if isRunning(d.status.State) {
		d.status.State = "failed"
		d.status.Error = "updater restarted before the operation completed"
		d.status.FinishedAt = time.Now().UTC()
		d.status.UpdatedAt = time.Now().UTC()
		return d.saveStatusLocked()
	}
	return nil
}

func (d *Daemon) saveStatusLocked() error {
	data, err := json.MarshalIndent(d.status, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(d.options.StateDir, "status.json")
	partial := path + ".partial"
	if err := os.WriteFile(partial, data, 0600); err != nil {
		return err
	}
	return os.Rename(partial, path)
}

func isRunning(state string) bool {
	switch state {
	case "pending", "downloading", "snapshotting", "installing", "checking", "restoring", "rolling_back":
		return true
	default:
		return false
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxReleaseMetadataBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func DaemonLogReader(path string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(path, "operation.log"))
}
