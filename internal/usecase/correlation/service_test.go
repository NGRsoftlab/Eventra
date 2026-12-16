package correlation

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/domain"
	domaincorrelation "epsgen/internal/domain/correlation"
	"epsgen/internal/domain/identity"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

type fakeRepo struct {
	mu        sync.Mutex
	nextID    int64
	scenarios map[int64]domaincorrelation.Scenario
	runs      map[string]domaincorrelation.Run
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{scenarios: map[int64]domaincorrelation.Scenario{}, runs: map[string]domaincorrelation.Run{}}
}

func (r *fakeRepo) List(context.Context) ([]domaincorrelation.Scenario, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	items := []domaincorrelation.Scenario{}
	for _, item := range r.scenarios {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (r *fakeRepo) ByID(_ context.Context, id int64) (domaincorrelation.Scenario, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.scenarios[id]
	if !ok {
		return domaincorrelation.Scenario{}, domain.ErrNotFound
	}
	return item, nil
}

func (r *fakeRepo) Insert(_ context.Context, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	item.ID = r.nextID
	r.scenarios[item.ID] = item
	return item, nil
}

func (r *fakeRepo) Update(_ context.Context, id int64, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.scenarios[id]; !ok {
		return domaincorrelation.Scenario{}, domain.ErrNotFound
	}
	item.ID = id
	r.scenarios[id] = item
	return item, nil
}

func (r *fakeRepo) Delete(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.scenarios, id)
	return nil
}

func (r *fakeRepo) InsertRun(_ context.Context, run domaincorrelation.Run) (domaincorrelation.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs[run.ID] = run.Clone()
	return run, nil
}

func (r *fakeRepo) UpdateRun(_ context.Context, run domaincorrelation.Run) (domaincorrelation.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs[run.ID] = run.Clone()
	return run, nil
}

func (r *fakeRepo) GetRun(_ context.Context, id string) (domaincorrelation.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[id]
	if !ok {
		return domaincorrelation.Run{}, domain.ErrNotFound
	}
	return run.Clone(), nil
}

func (r *fakeRepo) ListRuns(_ context.Context, scenarioID int64, _ int) ([]domaincorrelation.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	runs := []domaincorrelation.Run{}
	for _, run := range r.runs {
		if run.ScenarioID == scenarioID {
			runs = append(runs, run.Clone())
		}
	}
	return runs, nil
}

func (r *fakeRepo) LatestRuns(context.Context) ([]domaincorrelation.Run, error) {
	return nil, nil
}

func (r *fakeRepo) MarkActiveRunsInterrupted(context.Context, string, time.Time) (int64, error) {
	return 0, nil
}

func (r *fakeRepo) DeleteRunsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type fakeTemplates struct {
	items []domaintemplate.Template
}

func (f fakeTemplates) List(context.Context) ([]domaintemplate.Template, error) {
	return f.items, nil
}

func (f fakeTemplates) ByName(_ context.Context, name string) (domaintemplate.Template, error) {
	for _, item := range f.items {
		if item.Name == name {
			return item, nil
		}
	}
	return domaintemplate.Template{}, domain.ErrNotFound
}

type fakePlaceholders map[string]any

func (f fakePlaceholders) Overrides(context.Context) (map[string]any, error) {
	return f, nil
}

type fakeSender struct {
	mu          sync.Mutex
	unavailable bool
	failAt      int
	payloads    []string
	sent        chan struct{}
}

func (f *fakeSender) SendOne(ctx context.Context, cfg executor.Config, _ int, _ int64) error {
	f.mu.Lock()
	f.payloads = append(f.payloads, cfg.Sources[0].Generation.Template.Body)
	count := len(f.payloads)
	f.mu.Unlock()
	if f.sent != nil {
		f.sent <- struct{}{}
	}
	if f.failAt > 0 && count == f.failAt {
		return errors.New("connection refused")
	}
	return ctx.Err()
}

func (f *fakeSender) AvailableFor(int64) bool {
	return !f.unavailable
}

func (f *fakeSender) Payloads() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.payloads...)
}

type fakeClock struct {
	mu    sync.Mutex
	waits []time.Duration
	block bool
}

func (c *fakeClock) Now() time.Time {
	return time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, d)
	ch := make(chan time.Time, 1)
	if !c.block {
		ch <- c.Now()
	}
	return ch
}

type fixture struct {
	service *Service
	repo    *fakeRepo
	sender  *fakeSender
	clock   *fakeClock
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	repo := newFakeRepo()
	sender := &fakeSender{}
	clock := &fakeClock{}
	templates := fakeTemplates{items: []domaintemplate.Template{
		{Name: "win-4625", Group: "windows-auth", Body: "4625 src={attacker_ip} user={victim} host={hostname}"},
		{Name: "win-4624", Group: "windows-auth", Body: "4624 src={attacker_ip} user={victim}"},
	}}
	service := New(repo, templates, fakePlaceholders{"victim": []any{"alice", "bob"}}, sender, nil, Options{Clock: clock})
	return fixture{service: service, repo: repo, sender: sender, clock: clock}
}

func scenario() domaincorrelation.Scenario {
	return domaincorrelation.Scenario{
		Name: "brute force",
		Target: executor.SourceConfig{
			Type:     "syslog",
			Receiver: executor.ReceiverConfig{Host: "127.0.0.1", Port: 514, Transport: "udp"},
			Sender:   executor.SenderConfig{Hostname: "dc01.corp"},
		},
		Variables: []domaincorrelation.Variable{
			{Name: "attacker_ip", Values: []string{"{public_ip}"}},
			{Name: "victim", Values: []string{"{victim}"}},
		},
		Steps: []domaincorrelation.Step{
			{Name: "fail", Event: domaincorrelation.Event{Template: "win-4625"}, Count: 3, Interval: time.Second, DelayAfter: 5 * time.Second},
			{Name: "ok", Event: domaincorrelation.Event{Group: "windows-auth"}, Overrides: map[string]any{"victim": map[string]any{"type": "template", "value": "{ref:run_id}"}}},
		},
		Iterations: 2,
	}
}

func actorContext() context.Context {
	return identity.WithActor(context.Background(), identity.Actor{User: identity.User{ID: 7, Username: "operator1"}})
}

func TestStartSendsScenarioWithPinnedVariables(t *testing.T) {
	f := newFixture(t)
	ctx := actorContext()
	created, err := f.service.Create(ctx, scenario())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	run, err := f.service.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	f.service.wg.Wait()

	stored, err := f.service.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if stored.Status != domaincorrelation.StatusSucceeded || stored.SentEvents != 8 || stored.StartedBy != "operator1" {
		t.Fatalf("unexpected run: %+v", stored)
	}
	if len(stored.Iterations) != 2 || len(stored.Events) != 4 {
		t.Fatalf("iterations=%d events=%d", len(stored.Iterations), len(stored.Events))
	}
	for _, event := range stored.Events {
		wantRepeat := 1
		if event.Step == 0 {
			wantRepeat = 3
		}
		if event.Repeat != wantRepeat {
			t.Fatalf("step %d collapsed to repeat %d, want %d", event.Step, event.Repeat, wantRepeat)
		}
	}
	payloads := f.sender.Payloads()
	for index, payload := range payloads {
		iteration := stored.Iterations[index/4]
		ip, victim := iteration.Values[0].Value, iteration.Values[1].Value
		if !strings.Contains(payload, "src="+ip) {
			t.Fatalf("payload %d %q does not carry pinned ip %q", index, payload, ip)
		}
		wantUser := victim
		if index%4 == 3 {
			wantUser = run.ID
		}
		if !strings.Contains(payload, "user="+wantUser) {
			t.Fatalf("payload %d %q does not carry user %q", index, payload, wantUser)
		}
		if strings.Contains(payload, "{") {
			t.Fatalf("payload %d left unrendered tokens: %q", index, payload)
		}
	}
	if !strings.Contains(payloads[0], "host=dc01.corp") {
		t.Fatalf("sender hostname lost: %q", payloads[0])
	}
	want := []time.Duration{time.Second, time.Second, 5 * time.Second, time.Second, time.Second, 5 * time.Second}
	if len(f.clock.waits) != len(want) {
		t.Fatalf("waits = %v, want %v", f.clock.waits, want)
	}
	for index := range want {
		if f.clock.waits[index] != want[index] {
			t.Fatalf("waits = %v, want %v", f.clock.waits, want)
		}
	}
}

func TestStartRejectsMissingTemplatesAndUnavailableExecutor(t *testing.T) {
	f := newFixture(t)
	ctx := actorContext()
	item := scenario()
	item.Steps[0].Event = domaincorrelation.Event{Template: "missing"}
	created, err := f.service.Create(ctx, item)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := f.service.Start(ctx, created.ID); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("expected invalid error, got %v", err)
	}

	other, err := f.service.Create(ctx, domaincorrelation.Scenario{
		Name:   "other",
		Target: scenario().Target,
		Steps:  []domaincorrelation.Step{{Event: domaincorrelation.Event{Body: "x"}}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	f.sender.unavailable = true
	if _, err := f.service.Start(ctx, other.ID); !errors.Is(err, domaincorrelation.ErrExecutorUnavailable) {
		t.Fatalf("expected executor unavailable, got %v", err)
	}
}

func TestCancelStopsRunAndBlocksDoubleStart(t *testing.T) {
	f := newFixture(t)
	f.clock.block = true
	f.sender.sent = make(chan struct{}, 16)
	ctx := actorContext()
	created, err := f.service.Create(ctx, scenario())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	run, err := f.service.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	<-f.sender.sent

	if _, err := f.service.Start(ctx, created.ID); !errors.Is(err, domaincorrelation.ErrRunInProgress) {
		t.Fatalf("expected run in progress, got %v", err)
	}
	if _, err := f.service.SetVerdict(ctx, run.ID, domaincorrelation.VerdictTriggered, ""); !errors.Is(err, domaincorrelation.ErrRunActive) {
		t.Fatalf("expected run active, got %v", err)
	}

	cancelled, err := f.service.Cancel(ctx, run.ID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	f.service.wg.Wait()
	if cancelled.Status != domaincorrelation.StatusCancelled || cancelled.SentEvents != 1 || cancelled.FinishedAt == nil {
		t.Fatalf("unexpected cancelled run: %+v", cancelled)
	}
	if _, err := f.service.Cancel(ctx, run.ID); !errors.Is(err, domaincorrelation.ErrRunFinished) {
		t.Fatalf("expected run finished, got %v", err)
	}

	judged, err := f.service.SetVerdict(ctx, run.ID, domaincorrelation.VerdictNotTriggered, "  no incident  ")
	if err != nil {
		t.Fatalf("SetVerdict: %v", err)
	}
	if judged.Verdict != domaincorrelation.VerdictNotTriggered || judged.VerdictComment != "no incident" ||
		judged.VerdictBy != "operator1" || judged.VerdictAt == nil {
		t.Fatalf("unexpected verdict: %+v", judged)
	}

	f.clock.block = false
	if _, err := f.service.Start(ctx, created.ID); err != nil {
		t.Fatalf("restart after cancel: %v", err)
	}
	f.service.wg.Wait()
}

func TestSendFailureStopsRun(t *testing.T) {
	f := newFixture(t)
	f.sender.failAt = 2
	ctx := actorContext()
	created, err := f.service.Create(ctx, scenario())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	run, err := f.service.Start(ctx, created.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	f.service.wg.Wait()
	stored, err := f.service.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if stored.Status != domaincorrelation.StatusFailed || stored.SentEvents != 1 || len(stored.Events) != 2 ||
		stored.Events[1].Error == "" || !strings.Contains(stored.Error, "connection refused") {
		t.Fatalf("unexpected failed run: %+v", stored)
	}
	if len(f.sender.Payloads()) != 2 {
		t.Fatalf("run kept sending after failure: %d", len(f.sender.Payloads()))
	}
}

func TestPreviewRendersFirstIteration(t *testing.T) {
	f := newFixture(t)
	preview, err := f.service.Preview(actorContext(), scenario())
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(preview.Events) != 4 || preview.TotalEvents != 8 || preview.Duration != 14*time.Second {
		t.Fatalf("unexpected preview: events=%d total=%d duration=%s", len(preview.Events), preview.TotalEvents, preview.Duration)
	}
	if len(f.sender.Payloads()) != 0 {
		t.Fatalf("preview must not send events")
	}
}

func TestOnChangeFiresOnEditsEventsAndFinish(t *testing.T) {
	f := newFixture(t)
	f.sender.failAt = 2
	var changes atomic.Int32
	var finishedSeen atomic.Bool
	f.service.OnChange(func() {
		changes.Add(1)
		f.repo.mu.Lock()
		defer f.repo.mu.Unlock()
		for _, run := range f.repo.runs {
			if !run.Active() {
				finishedSeen.Store(true)
			}
		}
	})
	ctx := actorContext()
	created, err := f.service.Create(ctx, scenario())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if changes.Load() != 1 {
		t.Fatalf("create notified %d times", changes.Load())
	}
	if _, err := f.service.Start(ctx, created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	f.service.wg.Wait()
	if changes.Load() < 5 {
		t.Fatalf("run notified only %d times", changes.Load())
	}
	if !finishedSeen.Load() {
		t.Fatal("finish was not announced after the run was persisted")
	}
}

func TestPCAPBuildsTrafficScenario(t *testing.T) {
	f := newFixture(t)
	item := domaincorrelation.Scenario{
		Kind: domaincorrelation.KindTraffic,
		Name: "upload",
		Target: executor.SourceConfig{
			Type:     "wire",
			Receiver: executor.ReceiverConfig{Host: "198.51.100.10", Port: 80},
		},
		Steps: []domaincorrelation.Step{{Name: "get", Event: domaincorrelation.Event{Body: "GET / HTTP/1.1"}, Count: 2}},
	}
	data, err := f.service.PCAP(actorContext(), item)
	if err != nil {
		t.Fatalf("PCAP: %v", err)
	}
	if len(data) < 24 || data[0] != 0xd4 || data[1] != 0xc3 || data[2] != 0xb2 || data[3] != 0xa1 {
		t.Fatalf("not a pcap file: % x", data[:min(len(data), 8)])
	}
	if len(f.sender.Payloads()) != 0 {
		t.Fatal("pcap export must not send events")
	}
	if _, err := f.service.PCAP(actorContext(), scenario()); !errors.Is(err, domaincorrelation.ErrNotTraffic) {
		t.Fatalf("PCAP(siem) err = %v", err)
	}
	created, err := f.service.Create(actorContext(), item)
	if err != nil {
		t.Fatalf("Create(draft): %v", err)
	}
	if _, err := f.service.Start(actorContext(), created.ID); !errors.Is(err, domaincorrelation.ErrTrafficExecutor) {
		t.Fatalf("Start(draft) err = %v, want ErrTrafficExecutor", err)
	}
}
