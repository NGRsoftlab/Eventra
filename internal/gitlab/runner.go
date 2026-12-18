package gitlab

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"epsgen/internal/logbuf"
	"epsgen/internal/safego"
)

const (
	DefaultPollInterval      = 2 * time.Second
	DefaultPipelineWait      = 5 * time.Minute
	DefaultJobWait           = 60 * time.Minute
	DefaultBranchSettleDelay = 0
	DefaultLogCapacity       = 256 << 10
	MaxLogTailBytes          = 256 << 10

	branchPrefix   = "autodeploy-"
	branchSuffixLn = 6
	alphabet       = "abcdefghijklmnopqrstuvwxyz0123456789"
)

var ErrRunNotFound = errors.New("gitlab: run not found")

type Options struct {
	Concurrency       int
	PollInterval      time.Duration
	PipelineWait      time.Duration
	JobWait           time.Duration
	BranchSettleDelay time.Duration
	LogCapacity       int
	RequestTimeout    time.Duration
}

func (o Options) normalized() Options {
	if o.Concurrency < 0 {
		o.Concurrency = 0
	}
	if o.RequestTimeout <= 0 {
		o.RequestTimeout = DefaultRequestTimeout
	}
	if o.PollInterval <= 0 {
		o.PollInterval = DefaultPollInterval
	}
	if o.PipelineWait <= 0 {
		o.PipelineWait = DefaultPipelineWait
	}
	if o.JobWait <= 0 {
		o.JobWait = DefaultJobWait
	}
	if o.BranchSettleDelay < 0 {
		o.BranchSettleDelay = 0
	}
	if o.LogCapacity <= 0 {
		o.LogCapacity = DefaultLogCapacity
	}
	return o
}

type run struct {
	mu       sync.Mutex
	status   RunStatus
	log      *logbuf.Buffer
	cancel   context.CancelFunc
	onUpdate func(RunStatus)
	done     chan struct{}
}

type Runner struct {
	mu   sync.Mutex
	runs map[string]*run
	opts Options
	sem  chan struct{}
}

func NewRunner(opts Options) *Runner {
	opts = opts.normalized()
	runner := &Runner{
		runs: map[string]*run{},
		opts: opts,
	}
	if opts.Concurrency > 0 {
		runner.sem = make(chan struct{}, opts.Concurrency)
	}
	return runner
}

func (r *Runner) acquire(ctx context.Context) (func(), bool) {
	if r.sem == nil {
		return func() {}, true
	}
	select {
	case r.sem <- struct{}{}:
		return func() { <-r.sem }, true
	case <-ctx.Done():
		return func() {}, false
	}
}

func (r *Runner) Start(req RunRequest) (RunStatus, error) {
	if strings.TrimSpace(req.Connection.BaseURL) == "" || strings.TrimSpace(req.Connection.Token) == "" {
		return RunStatus{}, errors.New("gitlab: connection is not configured")
	}
	if len(req.Targets) == 0 {
		return RunStatus{}, errors.New("gitlab: run has no projects")
	}
	client := NewClient(req.Connection.BaseURL, req.Connection.Token, r.opts.RequestTimeout)
	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	entry := &run{
		log:      logbuf.New(r.opts.LogCapacity),
		cancel:   cancel,
		onUpdate: req.OnUpdate,
		done:     make(chan struct{}),
	}
	entry.status = RunStatus{
		RunID:      req.RunID,
		Kind:       req.Kind,
		TargetID:   req.TargetID,
		TargetName: req.TargetName,
		Status:     StatusQueued,
		Targets:    make([]TargetStatus, 0, len(req.Targets)),
		Events:     make([]RunEvent, 0),
		StartedAt:  &now,
		UpdatedAt:  now,
	}
	for _, target := range req.Targets {
		entry.status.Targets = append(entry.status.Targets, TargetStatus{
			ProjectRowID: target.ProjectRowID,
			Name:         target.Name,
			ProjectID:    target.ProjectID,
			SourceBranch: target.SourceBranch,
			Status:       StatusQueued,
			Phase:        PhaseQueued,
			Steps:        cloneSteps(target.Steps),
			DependsOn:    append([]int64(nil), target.DependsOn...),
		})
	}

	r.mu.Lock()
	if _, exists := r.runs[req.RunID]; exists {
		r.mu.Unlock()
		cancel()
		return RunStatus{}, fmt.Errorf("gitlab: run %s is already active", req.RunID)
	}
	r.runs[req.RunID] = entry
	r.mu.Unlock()

	targets := append([]Target(nil), req.Targets...)
	safego.Go("gitlab run "+req.RunID, func() { r.execute(ctx, client, entry, targets, req.Sequential) })

	return entry.snapshot(), nil
}

func (r *Runner) execute(ctx context.Context, client *Client, entry *run, targets []Target, sequential bool) {
	defer close(entry.done)
	defer entry.cancel()

	entry.update(func(status *RunStatus) { status.Status = StatusRunning })
	summary := entry.snapshot()
	entry.logf("запуск %s %q: проектов %d, %s",
		kindLabel(summary.Kind), summary.TargetName, len(targets), r.modeLabel(sequential, targets))
	entry.recordEvent(RunEvent{
		Kind:   "run",
		Key:    "run",
		Title:  summary.TargetName,
		Detail: fmt.Sprintf("проектов %d, %s", len(targets), r.modeLabel(sequential, targets)),
		Status: StatusRunning,
	})

	if sequential {
		r.executeSequential(ctx, client, entry, targets)
	} else {
		r.executeParallel(ctx, client, entry, targets)
	}

	entry.finalize()
}

func (r *Runner) executeParallel(ctx context.Context, client *Client, entry *run, targets []Target) {
	for _, target := range targets {
		if len(target.DependsOn) > 0 {
			r.executeDependent(ctx, client, entry, targets)
			return
		}
	}
	var wg sync.WaitGroup
	for index, target := range targets {
		safego.GoWaitWith(&wg, "gitlab target "+target.Name, func() {
			release, ok := r.acquire(ctx)
			if !ok {
				entry.updateTarget(index, func(item *TargetStatus) {
					item.Status = StatusCancelled
					item.Phase = ""
					finish(item)
				})
				return
			}
			defer release()
			r.runTarget(ctx, client, entry, index, target)
		}, func(err error) {
			entry.updateTarget(index, func(item *TargetStatus) {
				item.Status = StatusFailed
				item.Phase = ""
				item.Error = err.Error()
				finish(item)
			})
		})
	}
	wg.Wait()
}

func (r *Runner) executeDependent(ctx context.Context, client *Client, entry *run, targets []Target) {
	indexByProject := make(map[int64]int, len(targets))
	for index, target := range targets {
		indexByProject[target.ProjectRowID] = index
	}
	pending := make(map[int]struct{}, len(targets))
	for index := range targets {
		pending[index] = struct{}{}
	}
	completed := make(map[int]string, len(targets))
	running := make(map[int]struct{}, len(targets))
	results := make(chan int, len(targets))
	cancelled := false

	for len(completed) < len(targets) {
		if !cancelled {
			for index, target := range targets {
				if _, ok := pending[index]; !ok {
					continue
				}
				blocker, ready := dependencyBlocker(target, targets, indexByProject, completed)
				if !ready {
					continue
				}
				delete(pending, index)
				if blocker != "" {
					r.skipDependent(entry, index, target, blocker)
					completed[index] = entry.targetStatus(index)
					continue
				}
				running[index] = struct{}{}
				safego.GoWith("gitlab target "+target.Name, func() {
					defer func() { results <- index }()
					release, ok := r.acquire(ctx)
					if !ok {
						entry.updateTarget(index, func(item *TargetStatus) {
							item.Status = StatusCancelled
							item.Phase = ""
							finish(item)
						})
						return
					}
					defer release()
					r.runTarget(ctx, client, entry, index, target)
				}, func(err error) {
					entry.updateTarget(index, func(item *TargetStatus) {
						item.Status = StatusFailed
						item.Phase = ""
						item.Error = err.Error()
						finish(item)
					})
				})
			}
		}

		if len(running) == 0 {
			if len(completed) == len(targets) {
				break
			}
			if cancelled || ctx.Err() != nil {
				for index := range pending {
					entry.updateTarget(index, func(item *TargetStatus) {
						item.Status = StatusCancelled
						item.Phase = ""
						finish(item)
					})
					completed[index] = StatusCancelled
				}
				continue
			}
			for index := range pending {
				entry.updateTarget(index, func(item *TargetStatus) {
					item.Status = StatusFailed
					item.Phase = ""
					item.Error = "циклическая или неизвестная зависимость"
					finish(item)
				})
				completed[index] = StatusFailed
			}
			break
		}

		if cancelled {
			index := <-results
			delete(running, index)
			completed[index] = entry.targetStatus(index)
			continue
		}
		select {
		case index := <-results:
			delete(running, index)
			completed[index] = entry.targetStatus(index)
		case <-ctx.Done():
			cancelled = true
		}
	}
}

func dependencyBlocker(target Target, targets []Target, indexByProject map[int64]int, completed map[int]string) (string, bool) {
	for _, dependency := range target.DependsOn {
		index, ok := indexByProject[dependency]
		if !ok {
			return "неизвестная зависимость", true
		}
		status, done := completed[index]
		if !done {
			return "", false
		}
		if status != StatusSucceeded {
			return fmt.Sprintf("%s (%s)", targets[index].Name, status), true
		}
	}
	return "", true
}

func (r *Runner) skipDependent(entry *run, index int, target Target, blocker string) {
	detail := fmt.Sprintf("зависимость %s не завершилась успешно", blocker)
	status := StatusSkipped
	if blocker == "неизвестная зависимость" {
		status = StatusFailed
	}
	entry.updateTarget(index, func(item *TargetStatus) {
		item.Status = status
		item.Phase = ""
		item.CurrentStep = ""
		item.Error = detail
		finish(item)
	})
	entry.logf("[%s] пропущен: %s", target.Name, detail)
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "target",
		Key:     "target",
		Title:   "Проект пропущен",
		Detail:  detail,
		Status:  status,
	})
}

func (r *Runner) executeSequential(ctx context.Context, client *Client, entry *run, targets []Target) {
	for index, target := range targets {
		release, ok := r.acquire(ctx)
		if !ok {
			entry.updateTarget(index, func(item *TargetStatus) {
				item.Status = StatusCancelled
				finish(item)
			})
			return
		}
		r.runTarget(ctx, client, entry, index, target)
		release()

		if ctx.Err() != nil {
			return
		}
		if entry.targetStatus(index) == StatusSucceeded {
			continue
		}
		r.skipRest(entry, targets, index+1, target.Name)
		return
	}
}

func (r *Runner) skipRest(entry *run, targets []Target, from int, blocker string) {
	for index := from; index < len(targets); index++ {
		entry.updateTarget(index, func(item *TargetStatus) {
			item.Status = StatusSkipped
			item.Phase = ""
			item.CurrentStep = ""
			item.Error = fmt.Sprintf("не запускался: предыдущий проект %q завершился с ошибкой", blocker)
			finish(item)
		})
		entry.logf("[%s] пропущен: %q завершился с ошибкой", targets[index].Name, blocker)
		entry.recordEvent(RunEvent{
			Project: targets[index].Name,
			Kind:    "target",
			Key:     "target",
			Title:   "Проект пропущен",
			Detail:  fmt.Sprintf("предыдущий проект %q завершился с ошибкой", blocker),
			Status:  StatusSkipped,
		})
	}
}

func (r *Runner) runTarget(ctx context.Context, client *Client, entry *run, index int, target Target) {
	started := time.Now().UTC()
	entry.updateTarget(index, func(item *TargetStatus) {
		item.Status = StatusRunning
		item.Phase = PhaseSourceCheck
		item.StartedAt = &started
	})
	entry.logf("[%s] старт: проект %s, ветка-источник %s", target.Name, target.ProjectID, target.SourceBranch)
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "source",
		Key:     "source",
		Title:   "Проверка ветки-источника",
		Detail:  target.SourceBranch,
		Status:  StatusRunning,
	})

	branch, err := r.prepareBranch(ctx, client, entry, index, target)
	if err != nil {
		r.failTarget(ctx, entry, index, target, "", err)
		return
	}

	defer func() {
		entry.recordEvent(RunEvent{
			Project: target.Name,
			Kind:    "cleanup",
			Key:     "cleanup",
			Title:   "Удаление временной ветки",
			Detail:  branch,
			Status:  StatusRunning,
		})
		cleanupCtx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
		defer cancel()
		if delErr := client.DeleteBranch(cleanupCtx, target.ProjectID, branch); delErr != nil {
			entry.logf("[%s] не удалось удалить ветку %s: %v", target.Name, branch, delErr)
			entry.recordEvent(RunEvent{
				Project: target.Name,
				Kind:    "cleanup",
				Key:     "cleanup",
				Title:   "Ветка не удалена",
				Detail:  delErr.Error(),
				Status:  StatusWarning,
			})
			return
		}
		entry.logf("[%s] ветка %s удалена", target.Name, branch)
		entry.recordEvent(RunEvent{
			Project: target.Name,
			Kind:    "cleanup",
			Key:     "cleanup",
			Title:   "Временная ветка удалена",
			Detail:  branch,
			Status:  StatusSucceeded,
		})
	}()

	pipeline, err := r.awaitPipeline(ctx, client, entry, index, target, branch)
	if err != nil {
		r.failTarget(ctx, entry, index, target, branch, err)
		return
	}
	entry.updateTarget(index, func(item *TargetStatus) {
		item.PipelineID = pipeline.ID
		item.PipelineURL = pipeline.WebURL
	})

	if len(target.Steps) == 0 {
		entry.logf("[%s] шагов нет, ждём завершения пайплайна %d", target.Name, pipeline.ID)
		if err := r.awaitPipelineFinished(ctx, client, entry, index, target, pipeline.ID); err != nil {
			r.failTarget(ctx, entry, index, target, branch, err)
			return
		}
		r.succeedTarget(entry, index, target)
		return
	}

	var lastJob Job
	for stepIndex, step := range target.Steps {
		entry.updateTarget(index, func(item *TargetStatus) {
			item.Phase = PhaseJob
			item.CurrentStep = step
		})
		job, err := r.playStep(ctx, client, entry, target, pipeline.ID, step)
		if err != nil {
			r.failTarget(ctx, entry, index, target, branch, err)
			return
		}
		lastJob = job
		entry.updateTarget(index, func(item *TargetStatus) { item.DoneSteps = stepIndex + 1 })
	}
	entry.updateTarget(index, func(item *TargetStatus) { item.CurrentStep = "" })

	if target.Artifact && lastJob.ID > 0 {
		artifact := client.ArtifactURL(target.ProjectID, lastJob.ID)
		entry.updateTarget(index, func(item *TargetStatus) { item.ArtifactURL = artifact })
		entry.logf("[%s] артефакт: %s", target.Name, artifact)
		entry.recordEvent(RunEvent{
			Project: target.Name,
			Kind:    "artifact",
			Key:     "artifact",
			Title:   "Артефакт готов",
			Detail:  lastJob.Name,
			Status:  StatusSucceeded,
			URL:     artifact,
		})
	}
	entry.logf("[%s] настроенные шаги завершены, ждём итог пайплайна %d", target.Name, pipeline.ID)
	if err := r.awaitPipelineFinished(ctx, client, entry, index, target, pipeline.ID); err != nil {
		r.failTarget(ctx, entry, index, target, branch, err)
		return
	}
	r.succeedTarget(entry, index, target)
}

func (r *Runner) prepareBranch(ctx context.Context, client *Client, entry *run, index int, target Target) (string, error) {
	exists, err := client.BranchExists(ctx, target.ProjectID, target.SourceBranch)
	if err != nil {
		return "", fmt.Errorf("проверка ветки %s: %w", target.SourceBranch, err)
	}
	if !exists {
		return "", fmt.Errorf("ветка-источник %q не найдена в проекте %s", target.SourceBranch, target.ProjectID)
	}
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "source",
		Key:     "source",
		Title:   "Ветка-источник проверена",
		Detail:  target.SourceBranch,
		Status:  StatusSucceeded,
	})

	branch, err := generateBranchName()
	if err != nil {
		return "", err
	}
	entry.updateTarget(index, func(item *TargetStatus) { item.Phase = PhaseBranchCreate })
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "branch",
		Key:     "branch",
		Title:   "Создание временной ветки",
		Detail:  target.SourceBranch,
		Status:  StatusRunning,
	})
	if err := client.CreateBranch(ctx, target.ProjectID, branch, target.SourceBranch); err != nil {
		return "", fmt.Errorf("создание ветки %s: %w", branch, err)
	}
	entry.updateTarget(index, func(item *TargetStatus) { item.Branch = branch })
	entry.logf("[%s] ветка %s создана от %s", target.Name, branch, target.SourceBranch)
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "branch",
		Key:     "branch",
		Title:   "Временная ветка создана",
		Detail:  fmt.Sprintf("%s ← %s", branch, target.SourceBranch),
		Status:  StatusSucceeded,
	})

	if r.opts.BranchSettleDelay > 0 {
		if err := sleepCtx(ctx, r.opts.BranchSettleDelay); err != nil {
			return branch, err
		}
	}
	return branch, nil
}

func (r *Runner) awaitPipeline(ctx context.Context, client *Client, entry *run, index int, target Target, branch string) (Pipeline, error) {
	entry.updateTarget(index, func(item *TargetStatus) { item.Phase = PhasePipelineWait })
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "pipeline",
		Key:     "pipeline",
		Title:   "Ожидание пайплайна",
		Detail:  branch,
		Status:  StatusRunning,
	})
	deadline := time.Now().Add(r.opts.PipelineWait)
	for {
		pipeline, found, err := client.LatestPipeline(ctx, target.ProjectID, branch)
		if err != nil {
			return Pipeline{}, fmt.Errorf("поиск пайплайна для %s: %w", branch, err)
		}
		if found {
			entry.logf("[%s] пайплайн %d найден (%s)", target.Name, pipeline.ID, pipeline.Status)
			entry.recordEvent(RunEvent{
				Project: target.Name,
				Kind:    "pipeline",
				Key:     "pipeline",
				Title:   fmt.Sprintf("Пайплайн #%d", pipeline.ID),
				Detail:  pipeline.Status,
				Status:  StatusSucceeded,
				URL:     pipeline.WebURL,
			})
			return pipeline, nil
		}
		if time.Now().After(deadline) {
			return Pipeline{}, fmt.Errorf("пайплайн для ветки %s не появился за %s", branch, r.opts.PipelineWait)
		}
		if err := sleepCtx(ctx, r.opts.PollInterval); err != nil {
			return Pipeline{}, err
		}
	}
}

func (r *Runner) awaitPipelineFinished(ctx context.Context, client *Client, entry *run, index int, target Target, pipelineID int64) error {
	entry.updateTarget(index, func(item *TargetStatus) {
		item.Phase = PhasePipelineFinish
		item.CurrentStep = ""
	})
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "pipeline_final",
		Key:     "pipeline_final",
		Title:   fmt.Sprintf("Итог пайплайна #%d", pipelineID),
		Status:  StatusRunning,
	})
	started := time.Now()
	deadline := started.Add(r.opts.JobWait)
	lastStatus := ""
	for {
		pipeline, err := client.Pipeline(ctx, target.ProjectID, pipelineID)
		if err != nil {
			return fmt.Errorf("чтение статуса пайплайна %d: %w", pipelineID, err)
		}
		if pipeline.Status != lastStatus {
			lastStatus = pipeline.Status
			entry.logf("[%s] пайплайн %d: %s (прошло %s)", target.Name, pipelineID, pipeline.Status,
				roundDuration(time.Since(started)))
			entry.recordEvent(RunEvent{
				Project: target.Name,
				Kind:    "pipeline_final",
				Key:     "pipeline_final",
				Title:   fmt.Sprintf("Итог пайплайна #%d", pipelineID),
				Detail:  pipeline.Status,
				Status:  StatusRunning,
				URL:     pipeline.WebURL,
			})
		}
		if isPipelineTerminal(pipeline.Status) {
			eventStatus := StatusFailed
			if pipeline.Status == "success" || pipeline.Status == "manual" {
				eventStatus = StatusSucceeded
			}
			entry.recordEvent(RunEvent{
				Project: target.Name,
				Kind:    "pipeline_final",
				Key:     "pipeline_final",
				Title:   fmt.Sprintf("Итог пайплайна #%d", pipelineID),
				Detail:  pipeline.Status,
				Status:  eventStatus,
				URL:     pipeline.WebURL,
			})
			if eventStatus == StatusSucceeded {
				return nil
			}
			return fmt.Errorf("пайплайн %d завершился со статусом %s", pipelineID, pipeline.Status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("пайплайн %d не завершился за %s", pipelineID, r.opts.JobWait)
		}
		if err := sleepCtx(ctx, r.opts.PollInterval); err != nil {
			return err
		}
	}
}

func (r *Runner) playStep(ctx context.Context, client *Client, entry *run, target Target, pipelineID int64, step string) (Job, error) {
	jobs, err := client.PipelineJobs(ctx, target.ProjectID, pipelineID)
	if err != nil {
		return Job{}, fmt.Errorf("чтение задач пайплайна %d: %w", pipelineID, err)
	}
	job, found := findJob(jobs, step)
	if !found {
		return Job{}, fmt.Errorf("задача %q не найдена в пайплайне %d", step, pipelineID)
	}
	entry.recordEvent(RunEvent{
		Project: target.Name,
		Kind:    "job",
		Key:     step,
		Title:   step,
		Detail:  fmt.Sprintf("job %d · %s", job.ID, job.Status),
		Status:  StatusRunning,
		URL:     job.WebURL,
	})

	if job.Status == "manual" || job.Status == "created" {
		if err := r.startJob(ctx, client, entry, target, pipelineID, job); err != nil {
			return Job{}, fmt.Errorf("запуск задачи %q: %w", step, err)
		}
	} else {
		entry.logf("[%s] задача %q уже в статусе %s, ждём завершения", target.Name, step, job.Status)
	}

	finished, err := r.awaitJob(ctx, client, entry, target, pipelineID, step)
	if err != nil {
		return Job{}, err
	}
	if finished.Status != "success" {
		return finished, fmt.Errorf("задача %q завершилась со статусом %s", step, finished.Status)
	}
	entry.logf("[%s] задача %q успешно завершена", target.Name, step)
	return finished, nil
}

func (r *Runner) startJob(ctx context.Context, client *Client, entry *run, target Target, pipelineID int64, job Job) error {
	name := job.Name
	deadline := time.Now().Add(r.opts.PipelineWait)
	waitLogged := false
	var playErr error
	for {
		if job.Status != "manual" && job.Status != "created" {
			entry.logf("[%s] задача %q уже в статусе %s, ждём завершения", target.Name, name, job.Status)
			return nil
		}
		if job.Status == "manual" {
			playErr = client.PlayJob(ctx, target.ProjectID, job.ID)
			if playErr == nil {
				entry.logf("[%s] задача %q запущена (id=%d)", target.Name, name, job.ID)
				return nil
			}
			if !isUnplayableJob(playErr) {
				return playErr
			}
		}
		if !waitLogged {
			entry.logf("[%s] задача %q ещё не готова к запуску (%s), ждём", target.Name, name, job.Status)
			waitLogged = true
		}
		if time.Now().After(deadline) {
			if job.Status == "manual" && playErr != nil {
				return playErr
			}
			return fmt.Errorf("задача %q не стала доступной для запуска за %s (статус %s)", name, r.opts.PipelineWait, job.Status)
		}
		if err := sleepCtx(ctx, r.opts.PollInterval); err != nil {
			return err
		}
		jobs, err := client.PipelineJobs(ctx, target.ProjectID, pipelineID)
		if err != nil {
			return fmt.Errorf("чтение задач пайплайна %d: %w", pipelineID, err)
		}
		var found bool
		job, found = findJob(jobs, name)
		if !found {
			return fmt.Errorf("задача %q пропала из пайплайна %d", name, pipelineID)
		}
	}
}

func (r *Runner) awaitJob(ctx context.Context, client *Client, entry *run, target Target, pipelineID int64, step string) (Job, error) {
	started := time.Now()
	deadline := started.Add(r.opts.JobWait)
	lastStatus := ""
	for {
		jobs, err := client.PipelineJobs(ctx, target.ProjectID, pipelineID)
		if err != nil {
			return Job{}, fmt.Errorf("чтение задач пайплайна %d: %w", pipelineID, err)
		}
		job, found := findJob(jobs, step)
		if !found {
			return Job{}, fmt.Errorf("задача %q пропала из пайплайна %d", step, pipelineID)
		}
		if job.Status != lastStatus {
			lastStatus = job.Status
			entry.logf("[%s] задача %q: %s (прошло %s)", target.Name, step, job.Status, roundDuration(time.Since(started)))
			entry.recordEvent(RunEvent{
				Project: target.Name,
				Kind:    "job",
				Key:     step,
				Title:   step,
				Detail:  fmt.Sprintf("job %d · %s", job.ID, job.Status),
				Status:  jobEventStatus(job.Status),
				URL:     job.WebURL,
			})
		}
		if isJobTerminal(job.Status) {
			return job, nil
		}
		if time.Now().After(deadline) {
			return job, fmt.Errorf("задача %q не завершилась за %s", step, r.opts.JobWait)
		}
		if err := sleepCtx(ctx, r.opts.PollInterval); err != nil {
			return Job{}, err
		}
	}
}

func (r *Runner) succeedTarget(entry *run, index int, target Target) {
	entry.updateTarget(index, func(item *TargetStatus) {
		item.Status = StatusSucceeded
		item.Phase = ""
		item.CurrentStep = ""
		finish(item)
	})
	entry.logf("[%s] готово", target.Name)
}

func (r *Runner) failTarget(ctx context.Context, entry *run, index int, target Target, branch string, cause error) {
	status := StatusFailed
	if ctx.Err() != nil && errors.Is(cause, context.Canceled) {
		status = StatusCancelled
	}
	entry.update(func(current *RunStatus) {
		if index < 0 || index >= len(current.Targets) {
			return
		}
		item := &current.Targets[index]
		item.Status = status
		item.Phase = ""
		item.CurrentStep = ""
		item.Error = cause.Error()
		finish(item)
		now := time.Now().UTC()
		for eventIndex := range current.Events {
			event := &current.Events[eventIndex]
			if event.Project != target.Name || (event.Status != StatusRunning && event.Status != StatusQueued) {
				continue
			}
			event.Status = status
			event.Detail = cause.Error()
			event.UpdatedAt = now
			event.FinishedAt = &now
		}
	})
	if status == StatusCancelled {
		entry.logf("[%s] отменено", target.Name)
		return
	}
	entry.logf("[%s] ОШИБКА: %v", target.Name, cause)
}

func (r *Runner) Status(runID string) (RunStatus, bool) {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, false
	}
	return entry.snapshot(), true
}

func (r *Runner) Stop(runID string) (RunStatus, error) {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	entry.markCancelling()
	entry.cancel()
	select {
	case <-entry.done:
	case <-time.After(15 * time.Second):
	}
	return entry.snapshot(), nil
}

func (r *Runner) StopAll() {
	r.mu.Lock()
	entries := make([]*run, 0, len(r.runs))
	for _, entry := range r.runs {
		entries = append(entries, entry)
	}
	r.mu.Unlock()
	for _, entry := range entries {
		entry.markCancelling()
		entry.cancel()
	}
	for _, entry := range entries {
		select {
		case <-entry.done:
		case <-time.After(15 * time.Second):
		}
	}
}

func (r *Runner) ActiveRuns() []RunStatus {
	r.mu.Lock()
	entries := make([]*run, 0, len(r.runs))
	for _, entry := range r.runs {
		entries = append(entries, entry)
	}
	r.mu.Unlock()
	out := make([]RunStatus, 0, len(entries))
	for _, entry := range entries {
		status := entry.snapshot()
		if !IsTerminal(status.Status) {
			out = append(out, status)
		}
	}
	return out
}

func (r *Runner) Subscribe(runID string, buffer int) Subscription {
	r.mu.Lock()
	entry, ok := r.runs[runID]
	r.mu.Unlock()
	if !ok {
		return Subscription{Cancel: func() {}}
	}
	lines, cancel := entry.log.Subscribe(buffer)
	status := entry.snapshot()
	return Subscription{
		Tail:     entry.log.Tail(MaxLogTailBytes),
		Lines:    lines,
		Cancel:   cancel,
		Terminal: IsTerminal(status.Status),
		Found:    true,
	}
}

func (r *Runner) PruneFinished(olderThan time.Duration) {
	threshold := time.Now().UTC().Add(-olderThan)
	r.mu.Lock()
	stale := make([]*run, 0)
	for id, entry := range r.runs {
		status := entry.snapshot()
		if !IsTerminal(status.Status) {
			continue
		}
		if status.FinishedAt != nil && status.FinishedAt.After(threshold) {
			continue
		}
		stale = append(stale, entry)
		delete(r.runs, id)
	}
	r.mu.Unlock()
	for _, entry := range stale {
		entry.log.CloseSubscribers()
	}
}

func (e *run) snapshot() RunStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	status := e.status.clone()
	status.LogTail = e.log.Tail(MaxLogTailBytes)
	return status
}

func (e *run) update(mutate func(*RunStatus)) {
	e.mu.Lock()
	mutate(&e.status)
	e.status.UpdatedAt = time.Now().UTC()
	snapshot := e.status.clone()
	e.mu.Unlock()
	snapshot.LogTail = e.log.Tail(MaxLogTailBytes)
	if e.onUpdate != nil {
		e.onUpdate(snapshot)
	}
}

func (e *run) updateTarget(index int, mutate func(*TargetStatus)) {
	e.update(func(status *RunStatus) {
		if index < 0 || index >= len(status.Targets) {
			return
		}
		mutate(&status.Targets[index])
	})
}

func (e *run) targetStatus(index int) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if index < 0 || index >= len(e.status.Targets) {
		return ""
	}
	return e.status.Targets[index].Status
}

func (e *run) markCancelling() {
	e.update(func(status *RunStatus) {
		if IsTerminal(status.Status) {
			return
		}
		status.Error = "остановлено пользователем"
	})
}

func (e *run) finalize() {
	now := time.Now().UTC()
	e.mu.Lock()
	failed := 0
	cancelled := 0
	for i := range e.status.Targets {
		switch e.status.Targets[i].Status {
		case StatusFailed:
			failed++
		case StatusCancelled:
			cancelled++
		case StatusQueued, StatusRunning:
			e.status.Targets[i].Status = StatusCancelled
			e.status.Targets[i].Phase = ""
			finish(&e.status.Targets[i])
			cancelled++
		}
	}
	switch {
	case failed > 0:
		e.status.Status = StatusFailed
		if e.status.Error == "" {
			e.status.Error = fmt.Sprintf("проектов с ошибкой: %d из %d", failed, len(e.status.Targets))
		}
	case cancelled > 0:
		e.status.Status = StatusCancelled
	default:
		e.status.Status = StatusSucceeded
	}
	e.status.FinishedAt = &now
	e.status.UpdatedAt = now
	succeeded := countTargets(e.status, StatusSucceeded)
	upsertEvent(&e.status, RunEvent{
		Kind:   "run",
		Key:    "run",
		Title:  e.status.TargetName,
		Detail: fmt.Sprintf("успешно %d из %d", succeeded, len(e.status.Targets)),
		Status: e.status.Status,
	}, now)
	finalStatus := e.status.Status
	targetCount := len(e.status.Targets)
	e.mu.Unlock()

	e.logf("итог: %s (успешно %d из %d)", finalStatus, succeeded, targetCount)
	if e.onUpdate != nil {
		e.onUpdate(e.snapshot())
	}
	e.log.CloseSubscribers()
}

func (e *run) recordEvent(event RunEvent) {
	now := time.Now().UTC()
	e.update(func(status *RunStatus) {
		upsertEvent(status, event, now)
	})
}

func upsertEvent(status *RunStatus, event RunEvent, now time.Time) {
	for index := range status.Events {
		current := &status.Events[index]
		if current.Project != event.Project || current.Kind != event.Kind || current.Key != event.Key {
			continue
		}
		current.Title = event.Title
		current.Detail = event.Detail
		current.Status = event.Status
		current.URL = event.URL
		current.UpdatedAt = now
		if isEventTerminal(event.Status) {
			current.FinishedAt = &now
		} else {
			current.FinishedAt = nil
		}
		return
	}
	event.ID = int64(len(status.Events) + 1)
	event.StartedAt = now
	event.UpdatedAt = now
	if isEventTerminal(event.Status) {
		event.FinishedAt = &now
	}
	status.Events = append(status.Events, event)
}

func isEventTerminal(status string) bool {
	return status == StatusSucceeded || status == StatusFailed || status == StatusCancelled ||
		status == StatusSkipped || status == StatusWarning
}

func (e *run) logf(format string, args ...any) {
	line := fmt.Sprintf("%s %s", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
	e.log.WriteLine(line)
}

func countTargets(status RunStatus, want string) int {
	count := 0
	for _, target := range status.Targets {
		if target.Status == want {
			count++
		}
	}
	return count
}

func finish(item *TargetStatus) {
	if item.FinishedAt == nil {
		now := time.Now().UTC()
		item.FinishedAt = &now
	}
}

func findJob(jobs []Job, name string) (Job, bool) {
	var latest Job
	found := false
	for _, job := range jobs {
		if job.Name != name {
			continue
		}
		if !found || job.ID > latest.ID {
			latest = job
			found = true
		}
	}
	return latest, found
}

func isJobTerminal(status string) bool {
	switch status {
	case "success", "failed", "canceled", "cancelled", "skipped":
		return true
	}
	return false
}

func isPipelineTerminal(status string) bool {
	switch status {
	case "success", "failed", "canceled", "cancelled", "skipped", "manual":
		return true
	}
	return false
}

func jobEventStatus(status string) string {
	switch status {
	case "success":
		return StatusSucceeded
	case "failed":
		return StatusFailed
	case "canceled", "cancelled":
		return StatusCancelled
	case "skipped":
		return StatusSkipped
	default:
		return StatusRunning
	}
}

func sleepCtx(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func roundDuration(value time.Duration) time.Duration {
	return value.Round(time.Second)
}

func (r *Runner) modeLabel(sequential bool, targets []Target) string {
	if sequential {
		return "последовательно, по порядку"
	}
	for _, target := range targets {
		if len(target.DependsOn) > 0 {
			return "по зависимостям, независимые параллельно"
		}
	}
	if r.opts.Concurrency <= 0 {
		return "все параллельно"
	}
	return fmt.Sprintf("параллельно до %d на инстанс", r.opts.Concurrency)
}

func kindLabel(kind string) string {
	if kind == KindGroup {
		return "группы"
	}
	return "проекта"
}

func generateBranchName() (string, error) {
	suffix := strings.Builder{}
	limit := big.NewInt(int64(len(alphabet)))
	for i := 0; i < branchSuffixLn; i++ {
		index, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		suffix.WriteByte(alphabet[index.Int64()])
	}
	return branchPrefix + suffix.String(), nil
}
