package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domaingitlab "epsgen/internal/domain/gitlab"
	"epsgen/internal/gitlab"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "gitlab_runs", "gitlab_group_items", "gitlab_groups", "gitlab_projects",
		"gitlab_settings", "gitlab_user_tokens")
	return NewRepository(db, pgtest.PlainCipher{})
}

func TestSettingsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	if _, err := repo.Settings(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty settings: %v", err)
	}
	saved, err := repo.SaveSettings(ctx, domaingitlab.Settings{
		BaseURL:           "https://gitlab.example.com",
		SourceBranch:      "master",
		UpdatedByUsername: "admin",
	})
	if err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if saved.BaseURL != "https://gitlab.example.com" || saved.UpdatedByUsername != "admin" {
		t.Fatalf("saved settings = %+v", saved)
	}
	again, err := repo.SaveSettings(ctx, domaingitlab.Settings{
		BaseURL:      "https://gitlab.example.com",
		SourceBranch: "release",
	})
	if err != nil || again.SourceBranch != "release" {
		t.Fatalf("second save = %+v %v", again, err)
	}
}

func TestUserTokensArePerUser(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	alice := pgtest.User(t, repo.db, "gitlab-alice")
	bob := pgtest.User(t, repo.db, "gitlab-bob")

	if state, err := repo.UserToken(ctx, alice); err != nil || state.HasToken {
		t.Fatalf("empty token state = %+v %v", state, err)
	}
	if _, err := repo.UserTokenSecret(ctx, alice); !errors.Is(err, domaingitlab.ErrTokenNotSet) {
		t.Fatalf("missing token: %v", err)
	}
	if _, err := repo.SaveUserToken(ctx, alice, "glpat-alice"); err != nil {
		t.Fatalf("save alice: %v", err)
	}
	if _, err := repo.SaveUserToken(ctx, bob, "glpat-bob"); err != nil {
		t.Fatalf("save bob: %v", err)
	}
	if state, err := repo.SaveUserToken(ctx, alice, "glpat-alice-2"); err != nil || !state.HasToken {
		t.Fatalf("replace alice = %+v %v", state, err)
	}
	if token, err := repo.UserTokenSecret(ctx, alice); err != nil || token != "glpat-alice-2" {
		t.Fatalf("alice token = %q %v", token, err)
	}
	if token, err := repo.UserTokenSecret(ctx, bob); err != nil || token != "glpat-bob" {
		t.Fatalf("bob token = %q %v", token, err)
	}
	if err := repo.DeleteUserToken(ctx, alice); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.UserTokenSecret(ctx, alice); !errors.Is(err, domaingitlab.ErrTokenNotSet) {
		t.Fatalf("deleted token: %v", err)
	}
	if _, err := repo.SaveUserToken(ctx, 1<<40, "glpat-ghost"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestProjectsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	project, err := repo.InsertProject(ctx, domaingitlab.Project{
		Name:         "api",
		ProjectID:    "42",
		SourceBranch: "develop",
		Steps:        []string{"build", "deploy"},
		Artifact:     true,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if project.ID == 0 || len(project.Steps) != 2 || !project.Artifact {
		t.Fatalf("inserted project = %+v", project)
	}

	if _, err := repo.InsertProject(ctx, domaingitlab.Project{Name: "API", ProjectID: "43"}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected a name conflict, got %v", err)
	}

	loaded, err := repo.Project(ctx, project.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.ProjectID != "42" || loaded.SourceBranch != "develop" {
		t.Fatalf("loaded project = %+v", loaded)
	}

	updated, err := repo.UpdateProject(ctx, project.ID, domaingitlab.Project{
		Name:      "api-v2",
		ProjectID: "77",
		Steps:     []string{"test"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "api-v2" || updated.ProjectID != "77" || len(updated.Steps) != 1 || updated.Artifact {
		t.Fatalf("updated project = %+v", updated)
	}

	items, err := repo.ListProjects(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].Name != "api-v2" {
		t.Fatalf("listed projects = %+v", items)
	}

	if err := repo.DeleteProject(ctx, project.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Project(ctx, project.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected the project to be gone, got %v", err)
	}
	if err := repo.DeleteProject(ctx, project.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestGroupsCarryTheirItems(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	first, err := repo.InsertProject(ctx, domaingitlab.Project{Name: "api", ProjectID: "1"})
	if err != nil {
		t.Fatalf("insert first project: %v", err)
	}
	second, err := repo.InsertProject(ctx, domaingitlab.Project{Name: "web", ProjectID: "2"})
	if err != nil {
		t.Fatalf("insert second project: %v", err)
	}

	artifact := true
	group, err := repo.InsertGroup(ctx, domaingitlab.Group{
		Name:        "release",
		Description: "полный релиз",
		Sequential:  true,
		Items: []domaingitlab.GroupItem{
			{ProjectID: first.ID, BranchOverride: "release-9000", StepsOverride: []string{"build"}, ArtifactOverride: &artifact},
			{ProjectID: second.ID, DependsOn: []int64{first.ID}},
		},
	})
	if err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if len(group.Items) != 2 || len(group.Items[1].DependsOn) != 1 || group.Items[1].DependsOn[0] != first.ID {
		t.Fatalf("group items = %+v", group.Items)
	}

	loaded, err := repo.Group(ctx, group.ID)
	if err != nil {
		t.Fatalf("load group: %v", err)
	}
	if !loaded.Sequential {
		t.Fatalf("sequential flag was lost: %+v", loaded)
	}
	if loaded.Items[0].ProjectName != "api" || loaded.Items[0].SortOrder != 0 {
		t.Fatalf("first item = %+v", loaded.Items[0])
	}
	if len(loaded.Items[0].StepsOverride) != 1 || loaded.Items[0].ArtifactOverride == nil ||
		loaded.Items[0].BranchOverride != "release-9000" {
		t.Fatalf("overrides were lost: %+v", loaded.Items[0])
	}
	if loaded.Items[1].StepsOverride != nil || loaded.Items[1].BranchOverride != "" {
		t.Fatalf("second item should not carry overrides: %+v", loaded.Items[1])
	}

	updated, err := repo.UpdateGroup(ctx, group.ID, domaingitlab.Group{
		Name:  "release",
		Items: []domaingitlab.GroupItem{{ProjectID: second.ID}},
	})
	if err != nil {
		t.Fatalf("update group: %v", err)
	}
	if len(updated.Items) != 1 || updated.Items[0].ProjectID != second.ID {
		t.Fatalf("updated group = %+v", updated)
	}
	if updated.Sequential {
		t.Fatalf("sequential flag was not cleared: %+v", updated)
	}

	groups, err := repo.ListGroups(ctx)
	if err != nil {
		t.Fatalf("list groups: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Items) != 1 || groups[0].Sequential {
		t.Fatalf("listed groups = %+v", groups)
	}

	if err := repo.DeleteProject(ctx, second.ID); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	orphaned, err := repo.Group(ctx, group.ID)
	if err != nil {
		t.Fatalf("load group after project delete: %v", err)
	}
	if len(orphaned.Items) != 0 {
		t.Fatalf("group items should follow the deleted project: %+v", orphaned.Items)
	}

	if err := repo.DeleteGroup(ctx, group.ID); err != nil {
		t.Fatalf("delete group: %v", err)
	}
	if _, err := repo.Group(ctx, group.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected the group to be gone, got %v", err)
	}
}

func TestRunsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	started := time.Now().UTC().Truncate(time.Millisecond)

	run, err := repo.InsertRun(ctx, domaingitlab.Run{
		ID:                "run-1",
		Kind:              "project",
		TargetID:          7,
		TargetName:        "api",
		Status:            gitlab.StatusRunning,
		Targets:           json.RawMessage(`[{"project_id":7}]`),
		Events:            json.RawMessage(`[{"id":1,"kind":"source","status":"succeeded"}]`),
		StartedByUsername: "admin",
		StartedAt:         &started,
	})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if run.TargetID != 7 || run.StartedAt == nil || !strings.Contains(string(run.Events), `"kind":"source"`) {
		t.Fatalf("inserted run = %+v", run)
	}

	if _, err := repo.InsertRun(ctx, domaingitlab.Run{ID: "run-1", Kind: "project", Status: gitlab.StatusRunning}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected a duplicate run to be rejected, got %v", err)
	}

	groupRun, err := repo.InsertRun(ctx, domaingitlab.Run{ID: "run-2", Kind: "group", Status: gitlab.StatusRunning})
	if err != nil {
		t.Fatalf("insert group run: %v", err)
	}
	if groupRun.TargetID != 0 || string(groupRun.Targets) != "[]" {
		t.Fatalf("group run = %+v", groupRun)
	}

	finished := started.Add(time.Minute)
	updated, err := repo.UpdateRun(ctx, domaingitlab.Run{
		ID:         "run-1",
		Status:     gitlab.StatusSucceeded,
		LogTail:    "done",
		StartedAt:  &started,
		FinishedAt: &finished,
	})
	if err != nil {
		t.Fatalf("update run: %v", err)
	}
	if updated.Status != gitlab.StatusSucceeded || updated.LogTail != "done" || updated.FinishedAt == nil {
		t.Fatalf("updated run = %+v", updated)
	}
	if updated.TargetName != "api" {
		t.Fatalf("update must not clear the target name: %+v", updated)
	}

	if _, err := repo.UpdateRun(ctx, domaingitlab.Run{ID: "missing", Status: gitlab.StatusSucceeded}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("update of a missing run: %v", err)
	}

	runs, err := repo.ListRuns(ctx, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("listed runs = %d", len(runs))
	}

	failed, err := repo.MarkActiveRunsFailed(ctx, "рестарт сервиса", time.Now().UTC())
	if err != nil {
		t.Fatalf("mark active failed: %v", err)
	}
	if failed != 1 {
		t.Fatalf("expected one active run to be failed, got %d", failed)
	}
	stale, err := repo.Run(ctx, "run-2")
	if err != nil {
		t.Fatalf("load failed run: %v", err)
	}
	if stale.Status != gitlab.StatusFailed || stale.Error != "рестарт сервиса" || stale.FinishedAt == nil {
		t.Fatalf("recovered run = %+v", stale)
	}

	deleted, err := repo.DeleteRunsOlderThan(ctx, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("delete old runs: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected both runs to be pruned, got %d", deleted)
	}
	if _, err := repo.Run(ctx, "run-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected the run to be gone, got %v", err)
	}
}
