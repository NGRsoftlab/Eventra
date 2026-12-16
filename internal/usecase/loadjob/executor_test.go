package loadjob

import (
	"context"
	"testing"
	"time"

	domainloadjob "epsgen/internal/domain/loadjob"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

func TestStartSendsTheJobToItsExecutor(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[7] = "gen-1"
	ctx := context.Background()

	created, err := service.Create(ctx, domainloadjob.Job{
		Name:           "pinned",
		Config:         jobConfig(t, "pinned"),
		ExecutorHostID: 7,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ExecutorHostID != 7 {
		t.Fatalf("created view = %+v", created)
	}
	if created.ExecutorHostName != "gen-1" {
		t.Fatalf("the view must resolve the executor name, got %q", created.ExecutorHostName)
	}

	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if runtime.startOpts.ExecutorHostID != 7 {
		t.Fatalf("start options = %+v, the job must be pinned to executor 7", runtime.startOpts)
	}

	stored, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.ExecutorHostID != 7 {
		t.Fatalf("stored job = %+v", stored)
	}
}

func TestStartWithoutAnExecutorUsesTheBuiltInGenerator(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	ctx := context.Background()

	created, err := service.Create(ctx, domainloadjob.Job{Name: "plain", Config: jobConfig(t, "plain")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := service.Start(ctx, created.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if runtime.startOpts.ExecutorHostID != 0 {
		t.Fatalf("start options = %+v, a job with no executor must stay on the built-in generator", runtime.startOpts)
	}
}

func TestSaveKeepsTheChosenExecutor(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[3] = "gen-3"
	ctx := context.Background()

	created, err := service.Create(ctx, domainloadjob.Job{Name: "movable", Config: jobConfig(t, "movable")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	updated, err := service.Save(ctx, created.ID, domainloadjob.Job{
		Name:           "movable",
		Config:         jobConfig(t, "movable"),
		ExecutorHostID: 3,
	}, false)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if updated.ExecutorHostID != 3 || updated.ExecutorHostName != "gen-3" {
		t.Fatalf("updated view = %+v", updated)
	}
	stored, err := repo.ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stored.ExecutorHostID != 3 {
		t.Fatalf("stored job = %+v", stored)
	}
}

func TestSendOneFollowsTheChosenExecutor(t *testing.T) {
	catalog := fakeCatalog{"demo-tpl": domaintemplate.Template{Name: "demo-tpl", Group: "demo", Body: "body"}}
	service, _, runtime := newService(t, catalog)
	cfg := executor.Config{
		Name: "draft",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: "127.0.0.1", Port: 65000, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 1, Template: executor.TemplateConfig{Name: "demo-tpl"}},
		}},
	}
	if err := service.SendOne(context.Background(), cfg, 0, 5); err != nil {
		t.Fatalf("send one: %v", err)
	}
	if runtime.sentTo != 5 {
		t.Fatalf("send-one went to executor %d, want 5", runtime.sentTo)
	}
}

func TestReconcileWaitsForAPinnedNodeAndRestartsLostSlices(t *testing.T) {
	service, repo, runtime := newService(t, fakeCatalog{})
	runtime.names[9] = "gen-9"
	ctx := context.Background()

	pinned, err := service.Create(ctx, domainloadjob.Job{
		Name:           "pinned",
		Config:         jobConfig(t, "pinned"),
		ExecutorHostID: 9,
	})
	if err != nil {
		t.Fatalf("create pinned: %v", err)
	}
	local, err := service.Create(ctx, domainloadjob.Job{Name: "local", Config: jobConfig(t, "local")})
	if err != nil {
		t.Fatalf("create local: %v", err)
	}
	if _, err := service.Start(ctx, pinned.ID); err != nil {
		t.Fatalf("start pinned: %v", err)
	}
	if _, err := service.Start(ctx, local.ID); err != nil {
		t.Fatalf("start local: %v", err)
	}

	runtime.statuses = map[string]executor.Status{}
	runtime.down[9] = true

	if err := service.ReconcileRuntimeState(ctx); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	stillRunning, err := repo.ByID(ctx, pinned.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if stillRunning.State != domainloadjob.StateRunning {
		t.Fatalf("a job whose executor is unreachable must be left running, got %q", stillRunning.State)
	}

	restarted, err := repo.ByID(ctx, local.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if restarted.State != domainloadjob.StateRunning {
		t.Fatalf("a slice the reachable generator lost while the console watched must be restarted, got %q", restarted.State)
	}
	if _, ok := runtime.statuses[domainloadjob.SliceRuntimeID(restarted.RuntimeJobID, 0)]; !ok {
		t.Fatalf("statuses = %+v, want the lost slice running again", runtime.statuses)
	}
	if kinds := repo.eventKinds(local.ID); kinds[len(kinds)-1] != domainloadjob.EventRestarted {
		t.Fatalf("events = %v, want the restart in the journal", kinds)
	}
}

func TestExecutorsAreListedForThePicker(t *testing.T) {
	service, _, runtime := newService(t, fakeCatalog{})
	if options := service.Executors(); len(options) != 0 {
		t.Fatalf("without executors the list must be empty, got %+v", options)
	}

	runtime.names[1] = "gen-1"
	runtime.names[2] = "gen-2"
	runtime.down[2] = true

	byID := map[int64]domainloadjob.ExecutorOption{}
	for _, option := range service.Executors() {
		byID[option.ID] = option
	}
	if len(byID) != 2 {
		t.Fatalf("options = %+v", byID)
	}
	if !byID[1].Available || byID[2].Available {
		t.Fatalf("availability is wrong: %+v", byID)
	}
	if byID[1].Name != "gen-1" {
		t.Fatalf("name = %q", byID[1].Name)
	}
}

func TestRuntimeViewsCarryTheExecutorStamp(t *testing.T) {
	started := time.Now().UTC()
	views := domainloadjob.RuntimeViews([]executor.Status{{
		ID:               "run-a",
		Name:             "job",
		Running:          true,
		ExecutorHostID:   4,
		ExecutorHostName: "gen-4",
		StartedAt:        started,
	}})
	if len(views) != 1 {
		t.Fatalf("views = %+v", views)
	}
	if views[0].ExecutorHostID != 4 || views[0].ExecutorHostName != "gen-4" {
		t.Fatalf("view lost the executor: %+v", views[0])
	}
	if summary := views[0].Summarize(); summary.ExecutorHostName != "gen-4" {
		t.Fatalf("summary lost the executor: %+v", summary)
	}
}
