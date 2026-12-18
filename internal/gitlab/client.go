package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRequestTimeout = 30 * time.Second
	MaxBranchPageSize     = 100
	maxErrorBodyBytes     = 4 << 10
)

var (
	ErrNotFound     = errors.New("gitlab: resource not found")
	ErrUnauthorized = errors.New("gitlab: token rejected")
)

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

type Project struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
}

type Pipeline struct {
	ID     int64  `json:"id"`
	Ref    string `json:"ref"`
	Status string `json:"status"`
	WebURL string `json:"web_url"`
}

type Job struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Stage  string `json:"stage"`
	Status string `json:"status"`
	WebURL string `json:"web_url"`
}

type Identity struct {
	Version  string `json:"version"`
	Username string `json:"username"`
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	if e.message == "" {
		return fmt.Sprintf("gitlab: HTTP %d", e.status)
	}
	return fmt.Sprintf("gitlab: HTTP %d: %s", e.status, e.message)
}

func isUnplayableJob(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) && apiErr.status == http.StatusBadRequest &&
		strings.Contains(strings.ToLower(apiErr.message), "unplayable job")
}

func NewClient(baseURL, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		http:    &http.Client{Timeout: timeout},
	}
}

func (c *Client) BaseURL() string {
	return c.baseURL
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, out any) error {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrUnauthorized, readErrorBody(resp.Body))
	case resp.StatusCode >= 400:
		return &apiError{status: resp.StatusCode, message: readErrorBody(resp.Body)}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func readErrorBody(body io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(body, maxErrorBodyBytes))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(raw))
	var payload struct {
		Message any    `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &payload) == nil {
		if payload.Error != "" {
			return payload.Error
		}
		switch value := payload.Message.(type) {
		case string:
			if value != "" {
				return value
			}
		case map[string]any, []any:
			if encoded, err := json.Marshal(value); err == nil {
				return string(encoded)
			}
		}
	}
	if len(text) > 300 {
		return text[:300] + "…"
	}
	return text
}

func projectPath(projectID string) string {
	return "/api/v4/projects/" + url.PathEscape(strings.TrimSpace(projectID))
}

func (c *Client) Identity(ctx context.Context) (Identity, error) {
	var identity Identity
	var user struct {
		Username string `json:"username"`
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v4/user", nil, &user); err != nil {
		return Identity{}, err
	}
	identity.Username = user.Username
	if err := c.do(ctx, http.MethodGet, "/api/v4/version", nil, &version); err == nil {
		identity.Version = version.Version
	}
	return identity, nil
}

func (c *Client) Project(ctx context.Context, projectID string) (Project, error) {
	var project Project
	if err := c.do(ctx, http.MethodGet, projectPath(projectID), nil, &project); err != nil {
		return Project{}, err
	}
	return project, nil
}

func (c *Client) BranchExists(ctx context.Context, projectID, branch string) (bool, error) {
	path := projectPath(projectID) + "/repository/branches/" + url.PathEscape(branch)
	err := c.do(ctx, http.MethodGet, path, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (c *Client) Branches(ctx context.Context, projectID string, search string, limit int) ([]string, error) {
	if limit <= 0 || limit > MaxBranchPageSize {
		limit = MaxBranchPageSize
	}
	query := url.Values{"per_page": {strconv.Itoa(limit)}}
	if trimmed := strings.TrimSpace(search); trimmed != "" {
		query.Set("search", trimmed)
	}
	var branches []struct {
		Name    string `json:"name"`
		Default bool   `json:"default"`
	}
	if err := c.do(ctx, http.MethodGet, projectPath(projectID)+"/repository/branches", query, &branches); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(branches))
	for _, branch := range branches {
		if branch.Default {
			names = append([]string{branch.Name}, names...)
			continue
		}
		names = append(names, branch.Name)
	}
	return names, nil
}

func (c *Client) CreateBranch(ctx context.Context, projectID, branch, ref string) error {
	query := url.Values{"branch": {branch}, "ref": {ref}}
	return c.do(ctx, http.MethodPost, projectPath(projectID)+"/repository/branches", query, nil)
}

func (c *Client) DeleteBranch(ctx context.Context, projectID, branch string) error {
	path := projectPath(projectID) + "/repository/branches/" + url.PathEscape(branch)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) LatestPipeline(ctx context.Context, projectID, branch string) (Pipeline, bool, error) {
	var pipelines []Pipeline
	query := url.Values{"ref": {branch}, "order_by": {"id"}, "sort": {"desc"}, "per_page": {"1"}}
	if err := c.do(ctx, http.MethodGet, projectPath(projectID)+"/pipelines", query, &pipelines); err != nil {
		return Pipeline{}, false, err
	}
	if len(pipelines) == 0 {
		return Pipeline{}, false, nil
	}
	return pipelines[0], true, nil
}

func (c *Client) Pipeline(ctx context.Context, projectID string, pipelineID int64) (Pipeline, error) {
	var pipeline Pipeline
	path := projectPath(projectID) + "/pipelines/" + strconv.FormatInt(pipelineID, 10)
	if err := c.do(ctx, http.MethodGet, path, nil, &pipeline); err != nil {
		return Pipeline{}, err
	}
	return pipeline, nil
}

func (c *Client) PipelineJobs(ctx context.Context, projectID string, pipelineID int64) ([]Job, error) {
	var jobs []Job
	path := projectPath(projectID) + "/pipelines/" + strconv.FormatInt(pipelineID, 10) + "/jobs"
	query := url.Values{"per_page": {"100"}, "include_retried": {"false"}}
	if err := c.do(ctx, http.MethodGet, path, query, &jobs); err != nil {
		return nil, err
	}
	return jobs, nil
}

func (c *Client) PlayJob(ctx context.Context, projectID string, jobID int64) error {
	path := projectPath(projectID) + "/jobs/" + strconv.FormatInt(jobID, 10) + "/play"
	return c.do(ctx, http.MethodPost, path, nil, nil)
}

func (c *Client) ArtifactURL(projectID string, jobID int64) string {
	return c.baseURL + projectPath(projectID) + "/jobs/" + strconv.FormatInt(jobID, 10) + "/artifacts"
}
