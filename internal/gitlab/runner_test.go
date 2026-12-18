package gitlab

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeGitLab struct {
	mu           sync.Mutex
	branches     map[string]bool
	jobStatus    map[string]string
	played       []string
	deleted      []string
	failStep     string
	noPipeline   bool
	createdCount int
}

func newFakeGitLab(steps ...string) *fakeGitLab {
	fake := &fakeGitLab{
		branches:  map[string]bool{"master": true},
		jobStatus: map[string]string{},
	}
	for _, step := range steps {
		fake.jobStatus[step] = "manual"
	}
	return fake
}

func (f *fakeGitLab) jobID(name string) int64 {
	return int64(len(name)*100 + int(name[0]))
}

func (f *fakeGitLab) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := r.URL.Path

		switch {
		case strings.Contains(path, "/repository/branches/"):
			branch := path[strings.LastIndex(path, "/")+1:]
			if r.Method == http.MethodDelete {
				delete(f.branches, branch)
				f.deleted = append(f.deleted, branch)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if !f.branches[branch] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeFakeJSON(w, map[string]any{"name": branch})

		case strings.HasSuffix(path, "/repository/branches") && r.Method == http.MethodPost:
			branch := r.URL.Query().Get("branch")
			f.branches[branch] = true
			f.createdCount++
			writeFakeJSON(w, map[string]any{"name": branch})

		case strings.HasSuffix(path, "/pipelines"):
			if f.noPipeline {
				writeFakeJSON(w, []any{})
				return
			}
			writeFakeJSON(w, []map[string]any{{"id": 42, "status": "running", "web_url": "https://gitlab.test/p/42"}})

		case strings.HasSuffix(path, "/jobs") && strings.Contains(path, "/pipelines/"):
			jobs := make([]map[string]any, 0, len(f.jobStatus))
			for name, status := range f.jobStatus {
				jobs = append(jobs, map[string]any{"id": f.jobID(name), "name": name, "status": status})
			}
			writeFakeJSON(w, jobs)

		case strings.Contains(path, "/pipelines/") && r.Method == http.MethodGet:
			writeFakeJSON(w, map[string]any{
				"id": 42, "status": f.pipelineStatus(), "web_url": "https://gitlab.test/p/42",
			})

		case strings.HasSuffix(path, "/play") && r.Method == http.MethodPost:
			for name := range f.jobStatus {
				if !strings.HasSuffix(path, "/jobs/"+strconv.FormatInt(f.jobID(name), 10)+"/play") {
					continue
				}
				f.played = append(f.played, name)
				if name == f.failStep {
					f.jobStatus[name] = "failed"
				} else {
					f.jobStatus[name] = "success"
				}
			}
			writeFakeJSON(w, map[string]any{"status": "pending"})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (f *fakeGitLab) pipelineStatus() string {
	status := "success"
	for _, jobStatus := range f.jobStatus {
		switch jobStatus {
		case "failed":
			return "failed"
		case "canceled", "cancelled":
			return "canceled"
		case "running", "pending", "created":
			status = "running"
		case "manual":
			if status == "success" {
				status = "manual"
			}
		}
	}
	return status
}

func writeFakeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func writeFakeUnplayable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": "400 Bad request - Unplayable Job"})
}

func testOptions() Options {
	return Options{
		PollInterval:      2 * time.Millisecond,
		PipelineWait:      2 * time.Second,
		JobWait:           2 * time.Second,
		BranchSettleDelay: time.Millisecond,
	}
}

func waitForRun(t *testing.T, runner *Runner, runID string) RunStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status, ok := runner.Status(runID)
		if ok && IsTerminal(status.Status) {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run %s did not finish in time", runID)
	return RunStatus{}
}

func TestRunnerPlaysStepsInOrderAndCleansUpBranch(t *testing.T) {
	fake := newFakeGitLab("build-binary", "deploy")
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-1",
		Kind:       KindProject,
		TargetName: "script-executor",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "script-executor",
			ProjectID:    "1038",
			SourceBranch: "master",
			Steps:        []string{"build-binary", "deploy"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-1")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	if len(status.Targets) != 1 || status.Targets[0].DoneSteps != 2 {
		t.Fatalf("unexpected target status: %+v", status.Targets)
	}
	jobEvents := 0
	for _, event := range status.Events {
		if event.Kind == "job" {
			jobEvents++
			if event.Status != StatusSucceeded || event.FinishedAt == nil {
				t.Fatalf("job event = %+v, want one finished event per step", event)
			}
		}
	}
	if jobEvents != 2 {
		t.Fatalf("job events = %d, want 2", jobEvents)
	}
	if !strings.Contains(status.LogTail, "итог: succeeded") {
		t.Fatalf("final log line is missing: %q", status.LogTail)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := strings.Join(fake.played, ","); got != "build-binary,deploy" {
		t.Fatalf("played = %q, want build-binary,deploy", got)
	}
	if fake.createdCount != 1 {
		t.Fatalf("created %d branches, want 1", fake.createdCount)
	}
	if len(fake.deleted) != 1 || !strings.HasPrefix(fake.deleted[0], branchPrefix) {
		t.Fatalf("deleted = %v, want one autodeploy-* branch", fake.deleted)
	}
	if len(fake.branches) != 1 || !fake.branches["master"] {
		t.Fatalf("branches left behind: %v", fake.branches)
	}
}

func TestRunnerWaitsForCreatedJobToBecomeManual(t *testing.T) {
	fake := newFakeGitLab("build-docker-test")
	fake.jobStatus["build-docker-test"] = "created"
	inner := fake.handler()
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/jobs") && strings.Contains(r.URL.Path, "/pipelines/") {
			fake.mu.Lock()
			reads++
			if reads == 3 {
				fake.jobStatus["build-docker-test"] = "manual"
			}
			fake.mu.Unlock()
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/play") {
			fake.mu.Lock()
			status := fake.jobStatus["build-docker-test"]
			fake.mu.Unlock()
			if status == "created" {
				writeFakeUnplayable(w)
				return
			}
		}
		inner.ServeHTTP(w, r)
	}))
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-created-job",
		Kind:       KindProject,
		TargetName: "gateway",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "gateway",
			ProjectID:    "232",
			SourceBranch: "master",
			Steps:        []string{"build-docker-test"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-created-job")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.played) != 1 || fake.played[0] != "build-docker-test" {
		t.Fatalf("played = %v, want one build-docker-test", fake.played)
	}
}

func TestRunnerWaitsForAutomaticJobWithoutPlaying(t *testing.T) {
	fake := newFakeGitLab("build-docker-test")
	fake.jobStatus["build-docker-test"] = "created"
	inner := fake.handler()
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/jobs") && strings.Contains(r.URL.Path, "/pipelines/") {
			fake.mu.Lock()
			reads++
			switch reads {
			case 3:
				fake.jobStatus["build-docker-test"] = "pending"
			case 5:
				fake.jobStatus["build-docker-test"] = "success"
			}
			fake.mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	}))
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-automatic-job",
		Kind:       KindProject,
		TargetName: "gateway",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "gateway",
			ProjectID:    "232",
			SourceBranch: "master",
			Steps:        []string{"build-docker-test"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-automatic-job")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q, targets = %+v", status.Status, status.Error, status.Targets)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.played) != 0 {
		t.Fatalf("played = %v, automatic job must not be played", fake.played)
	}
}

func TestRunnerRetriesUnplayableManualJob(t *testing.T) {
	fake := newFakeGitLab("build-docker-test")
	inner := fake.handler()
	playAttempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/play") {
			fake.mu.Lock()
			playAttempts++
			attempt := playAttempts
			fake.mu.Unlock()
			if attempt == 1 {
				writeFakeUnplayable(w)
				return
			}
		}
		inner.ServeHTTP(w, r)
	}))
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-unplayable-job",
		Kind:       KindProject,
		TargetName: "gateway",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "gateway",
			ProjectID:    "232",
			SourceBranch: "master",
			Steps:        []string{"build-docker-test"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-unplayable-job")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if playAttempts != 2 {
		t.Fatalf("play attempts = %d, want 2", playAttempts)
	}
}

func TestRunnerStopsTargetOnFailedStep(t *testing.T) {
	fake := newFakeGitLab("build-binary", "deploy")
	fake.failStep = "build-binary"
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-2",
		Kind:       KindProject,
		TargetName: "script-executor",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "script-executor",
			ProjectID:    "1038",
			SourceBranch: "master",
			Steps:        []string{"build-binary", "deploy"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-2")
	if status.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", status.Status)
	}
	if !strings.Contains(status.Targets[0].Error, "build-binary") {
		t.Fatalf("target error = %q", status.Targets[0].Error)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := strings.Join(fake.played, ","); got != "build-binary" {
		t.Fatalf("played = %q, want only build-binary", got)
	}
	if len(fake.deleted) != 1 {
		t.Fatalf("temporary branch was not deleted: %v", fake.deleted)
	}
}

func TestRunnerReportsAnEmptyStepsArrayForTargetsWithoutSteps(t *testing.T) {
	fake := newFakeGitLab()
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	started, err := runner.Start(RunRequest{
		RunID:      "run-no-steps",
		Kind:       KindProject,
		TargetName: "census",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    []Target{{Name: "census", ProjectID: "286", SourceBranch: "master"}},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	assertStepsArray(t, started)
	assertStepsArray(t, waitForRun(t, runner, "run-no-steps"))
}

func assertStepsArray(t *testing.T, status RunStatus) {
	t.Helper()
	encoded, err := json.Marshal(status.Targets)
	if err != nil {
		t.Fatalf("marshal targets: %v", err)
	}
	if strings.Contains(string(encoded), `"steps":null`) {
		t.Fatalf("targets = %s, want an empty steps array instead of null", encoded)
	}
}

func TestRunnerFailsWhenSourceBranchMissing(t *testing.T) {
	fake := newFakeGitLab("build")
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-3",
		Kind:       KindProject,
		TargetName: "census",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "census",
			ProjectID:    "286",
			SourceBranch: "release-9000",
			Steps:        []string{"build"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-3")
	if status.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", status.Status)
	}
	if !strings.Contains(status.Targets[0].Error, "release-9000") {
		t.Fatalf("target error = %q", status.Targets[0].Error)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.createdCount != 0 {
		t.Fatalf("branch was created despite the missing source branch")
	}
}

func TestRunnerTimesOutWhenPipelineNeverAppears(t *testing.T) {
	fake := newFakeGitLab("build")
	fake.noPipeline = true
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	options := testOptions()
	options.PipelineWait = 20 * time.Millisecond
	runner := NewRunner(options)
	if _, err := runner.Start(RunRequest{
		RunID:      "run-4",
		Kind:       KindProject,
		TargetName: "gateway",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name:         "gateway",
			ProjectID:    "232",
			SourceBranch: "master",
			Steps:        []string{"build"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-4")
	if status.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", status.Status)
	}
	if !strings.Contains(status.Targets[0].Error, "пайплайн") {
		t.Fatalf("target error = %q", status.Targets[0].Error)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.deleted) != 1 {
		t.Fatalf("temporary branch was not cleaned up: %v", fake.deleted)
	}
}

func TestRunnerFailsWhenPipelineFailsWithoutConfiguredSteps(t *testing.T) {
	fake := newFakeGitLab()
	fake.jobStatus["verify"] = "failed"
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-pipeline-failed",
		Kind:       KindProject,
		TargetName: "api",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    []Target{{Name: "api", ProjectID: "42", SourceBranch: "master"}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-pipeline-failed")
	if status.Status != StatusFailed || !strings.Contains(status.Targets[0].Error, "failed") {
		t.Fatalf("status = %+v, want a failed pipeline", status)
	}
}

func TestRunnerChecksPipelineAfterTheLastConfiguredStep(t *testing.T) {
	fake := newFakeGitLab("deploy")
	fake.jobStatus["verify"] = "failed"
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-final-pipeline-failed",
		Kind:       KindProject,
		TargetName: "api",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{{
			Name: "api", ProjectID: "42", SourceBranch: "master", Steps: []string{"deploy"},
		}},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-final-pipeline-failed")
	if status.Status != StatusFailed || status.Targets[0].DoneSteps != 1 {
		t.Fatalf("status = %+v, want the step done and the pipeline failed", status)
	}
	if !strings.Contains(status.Targets[0].Error, "пайплайн 42") {
		t.Fatalf("target error = %q", status.Targets[0].Error)
	}
}

func blockingBranchServer(t *testing.T, fake *fakeGitLab) (*httptest.Server, chan struct{}, chan struct{}) {
	t.Helper()
	arrived := make(chan struct{}, 64)
	release := make(chan struct{})
	inner := fake.handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/repository/branches") {
			arrived <- struct{}{}
			<-release
		}
		inner.ServeHTTP(w, r)
	}))
	return server, arrived, release
}

func groupTargets(count int) []Target {
	targets := make([]Target, 0, count)
	for i := 0; i < count; i++ {
		targets = append(targets, Target{
			Name:         "svc-" + strconv.Itoa(i),
			ProjectID:    strconv.Itoa(100 + i),
			SourceBranch: "master",
			Steps:        []string{"build"},
		})
	}
	return targets
}

func recordingBranchServer(t *testing.T, fake *fakeGitLab) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	order := []string{}
	inner := fake.handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/repository/branches") {
			mu.Lock()
			order = append(order, projectFromPath(r.URL.Path))
			mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	}))
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), order...)
	}
}

func projectFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for index, part := range parts {
		if part == "projects" && index+1 < len(parts) {
			return parts[index+1]
		}
	}
	return ""
}

func TestRunnerSequentialGroupRunsTargetsInOrder(t *testing.T) {
	fake := newFakeGitLab("build")
	server, order := recordingBranchServer(t, fake)
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-sequential",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(3),
		Sequential: true,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-sequential")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	if got := strings.Join(order(), ","); got != "100,101,102" {
		t.Fatalf("projects started in order %q, want 100,101,102", got)
	}
}

func TestRunnerSequentialGroupWaitsForTheCurrentTarget(t *testing.T) {
	fake := newFakeGitLab("build")
	server, arrived, release := blockingBranchServer(t, fake)
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-sequential-wait",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(3),
		Sequential: true,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the first target never started")
	}
	select {
	case <-arrived:
		t.Fatal("the second target started before the first one finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	status := waitForRun(t, runner, "run-sequential-wait")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
}

func TestRunnerSequentialGroupSkipsTheRestAfterAFailure(t *testing.T) {
	fake := newFakeGitLab("build")
	fake.failStep = "build"
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-sequential-failure",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(3),
		Sequential: true,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-sequential-failure")
	if status.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", status.Status)
	}
	if status.Targets[0].Status != StatusFailed {
		t.Fatalf("first target = %q, want failed", status.Targets[0].Status)
	}
	for _, target := range status.Targets[1:] {
		if target.Status != StatusSkipped {
			t.Fatalf("target %s = %q, want skipped", target.Name, target.Status)
		}
		if !strings.Contains(target.Error, "svc-0") {
			t.Fatalf("target %s error = %q", target.Name, target.Error)
		}
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.createdCount != 1 {
		t.Fatalf("created %d branches, want only the one of the failed target", fake.createdCount)
	}
}

func TestRunnerRunsEveryTargetInParallelByDefault(t *testing.T) {
	const targetCount = 8
	fake := newFakeGitLab("build")
	server, arrived, release := blockingBranchServer(t, fake)
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-parallel",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(targetCount),
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	for i := 0; i < targetCount; i++ {
		select {
		case <-arrived:
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d of %d targets reached GitLab at the same time", i, targetCount)
		}
	}
	close(release)

	status := waitForRun(t, runner, "run-parallel")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
}

func TestRunnerRespectsExplicitConcurrencyLimit(t *testing.T) {
	fake := newFakeGitLab("build")
	server, arrived, release := blockingBranchServer(t, fake)
	defer server.Close()

	options := testOptions()
	options.Concurrency = 1
	runner := NewRunner(options)
	if _, err := runner.Start(RunRequest{
		RunID:      "run-limited",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(3),
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the first target never started")
	}
	select {
	case <-arrived:
		t.Fatal("a second target started while the limit is 1")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	status := waitForRun(t, runner, "run-limited")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
}

func TestRunnerDependenciesWaitWithoutBlockingIndependentTargets(t *testing.T) {
	fake := newFakeGitLab("build")
	arrived := make(chan string, 3)
	release := make(chan struct{})
	inner := fake.handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/repository/branches") {
			project := projectFromPath(r.URL.Path)
			arrived <- project
			if project == "100" {
				<-release
			}
		}
		inner.ServeHTTP(w, r)
	}))
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-dependencies",
		Kind:       KindGroup,
		TargetName: "deploy",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{
			{ProjectRowID: 1, Name: "executor", ProjectID: "100", SourceBranch: "master", Steps: []string{"build"}},
			{ProjectRowID: 2, Name: "runner", ProjectID: "101", SourceBranch: "master", Steps: []string{"build"}, DependsOn: []int64{1}},
			{ProjectRowID: 3, Name: "docs", ProjectID: "102", SourceBranch: "master", Steps: []string{"build"}},
		},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	started := map[string]bool{}
	for len(started) < 2 {
		select {
		case project := <-arrived:
			started[project] = true
		case <-time.After(10 * time.Second):
			t.Fatal("independent targets did not start")
		}
	}
	if !started["100"] || !started["102"] {
		t.Fatalf("started = %v, want the parent and the independent project", started)
	}
	select {
	case project := <-arrived:
		t.Fatalf("project %s started before its dependency finished", project)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	status := waitForRun(t, runner, "run-dependencies")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	select {
	case project := <-arrived:
		if project != "101" {
			t.Fatalf("last project = %s, want the dependent runner", project)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dependent target did not start")
	}
}

func TestRunnerSkipsOnlyDescendantsOfAFailedTarget(t *testing.T) {
	fake := newFakeGitLab("build")
	inner := fake.handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && projectFromPath(r.URL.Path) == "100" &&
			strings.HasSuffix(r.URL.Path, "/jobs") && strings.Contains(r.URL.Path, "/pipelines/") {
			writeFakeJSON(w, []map[string]any{{"id": fake.jobID("build"), "name": "build", "status": "failed"}})
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-dependency-failed",
		Kind:       KindGroup,
		TargetName: "deploy",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{
			{ProjectRowID: 1, Name: "executor", ProjectID: "100", SourceBranch: "master", Steps: []string{"build"}},
			{ProjectRowID: 2, Name: "runner", ProjectID: "101", SourceBranch: "master", Steps: []string{"build"}, DependsOn: []int64{1}},
			{ProjectRowID: 3, Name: "docs", ProjectID: "102", SourceBranch: "master", Steps: []string{"build"}},
		},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-dependency-failed")
	if status.Targets[0].Status != StatusFailed || status.Targets[1].Status != StatusSkipped ||
		status.Targets[2].Status != StatusSucceeded {
		t.Fatalf("targets = %+v", status.Targets)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.createdCount != 2 {
		t.Fatalf("created %d branches, want parent and independent project only", fake.createdCount)
	}
}

func TestRunnerStopRightAfterStart(t *testing.T) {
	fake := newFakeGitLab("build")
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-stop",
		Kind:       KindProject,
		TargetName: "gateway",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets:    groupTargets(1),
	}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := runner.Stop("run-stop"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	status, ok := runner.Status("run-stop")
	if !ok || !IsTerminal(status.Status) {
		t.Fatalf("status = %+v, ok = %v", status, ok)
	}
}

func TestRunnerGroupRunAggregatesTargets(t *testing.T) {
	fake := newFakeGitLab("build-docker-test")
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	runner := NewRunner(testOptions())
	if _, err := runner.Start(RunRequest{
		RunID:      "run-5",
		Kind:       KindGroup,
		TargetName: "update_services",
		Connection: Connection{BaseURL: server.URL, Token: "token"},
		Targets: []Target{
			{Name: "census", ProjectID: "286", SourceBranch: "master", Steps: []string{"build-docker-test"}},
			{Name: "gateway", ProjectID: "232", SourceBranch: "master", Steps: []string{"build-docker-test"}},
		},
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	status := waitForRun(t, runner, "run-5")
	if status.Status != StatusSucceeded {
		t.Fatalf("status = %q, error = %q", status.Status, status.Error)
	}
	if len(status.Targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(status.Targets))
	}
	for _, target := range status.Targets {
		if target.Status != StatusSucceeded {
			t.Fatalf("target %s = %q", target.Name, target.Status)
		}
	}
}
