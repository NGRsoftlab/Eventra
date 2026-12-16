package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	loadjobhttp "epsgen/internal/adapter/http/loadjob"
	placeholderhttp "epsgen/internal/adapter/http/placeholder"
	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainmcp "epsgen/internal/domain/mcp"
	domainplaceholder "epsgen/internal/domain/placeholder"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

type tool struct {
	Name        string
	Title       string
	Description string
	Path        string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	Schema      json.RawMessage
	Run         func(ctx context.Context, args json.RawMessage) (any, error)
}

func (h *Handler) catalog() []tool {
	return []tool{
		{
			Name:        "list_templates",
			Title:       "Шаблоны событий",
			Description: "Список шаблонов без тел: имя, группа, вид, описание. Вид event - события для SIEM, их имя или группу указывают в config.sources[].generation.template; traffic - сессии для сенсоров трафика (раздел «Трафик»).",
			Path:        "/api/templates/list",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      listTemplatesSchema,
			Run:         h.listTemplates,
		},
		{
			Name:        "get_template",
			Title:       "Шаблон события",
			Description: "Шаблон события целиком, вместе с телом и плейсхолдерами.",
			Path:        "/api/templates/",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      getTemplateSchema,
			Run:         h.getTemplate,
		},
		{
			Name:        "render_template",
			Title:       "Сгенерировать событие по шаблону",
			Description: "Подставляет плейсхолдеры и возвращает одно готовое событие. Ничего не отправляет. Подходит, чтобы проверить новый шаблон до сохранения.",
			Path:        "/api/templates/draft/preview",
			ReadOnly:    true,
			Schema:      renderTemplateSchema,
			Run:         h.renderTemplate,
		},
		{
			Name:        "create_template",
			Title:       "Создать шаблон",
			Description: "Сохраняет новый шаблон события в общий каталог. Имя должно быть уникальным. Тело стоит заранее проверить через render_template.",
			Path:        "/api/templates",
			Schema:      createTemplateSchema,
			Run:         h.createTemplate,
		},
		{
			Name:        "update_template",
			Title:       "Изменить шаблон",
			Description: "Перезаписывает шаблон целиком: прочитайте его через get_template и передайте изменённую копию. Задачи, ссылающиеся на шаблон по имени или группе, сразу начнут использовать новое тело.",
			Path:        "/api/templates/",
			Destructive: true,
			Idempotent:  true,
			Schema:      updateTemplateSchema,
			Run:         h.updateTemplate,
		},
		{
			Name:        "list_placeholders",
			Title:       "Плейсхолдеры",
			Description: "Справочник плейсхолдеров, которые можно использовать в шаблонах: токен, категория, описание и пример значения. У пользовательских плейсхолдеров есть id и rule - их правят через update_placeholder.",
			Path:        "/api/placeholders",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      listPlaceholdersSchema,
			Run:         h.listPlaceholders,
		},
		{
			Name:        "preview_placeholder",
			Title:       "Проверить правило плейсхолдера",
			Description: "Генерирует пример значения по правилу плейсхолдера и ничего не сохраняет.",
			Path:        "/api/placeholders/preview",
			ReadOnly:    true,
			Schema:      previewPlaceholderSchema,
			Run:         h.previewPlaceholder,
		},
		{
			Name:        "create_placeholder",
			Title:       "Создать плейсхолдер",
			Description: "Сохраняет пользовательский плейсхолдер: после этого {имя} подставляется во всех шаблонах и задачах. Плейсхолдер с именем системного переопределяет его везде.",
			Path:        "/api/placeholders",
			Schema:      createPlaceholderSchema,
			Run:         h.createPlaceholder,
		},
		{
			Name:        "update_placeholder",
			Title:       "Изменить плейсхолдер",
			Description: "Перезаписывает пользовательский плейсхолдер целиком по id из list_placeholders. Системные плейсхолдеры не правятся.",
			Path:        "/api/placeholders/",
			Destructive: true,
			Idempotent:  true,
			Schema:      updatePlaceholderSchema,
			Run:         h.updatePlaceholder,
		},
		{
			Name:        "list_load_jobs",
			Title:       "Задачи нагрузки",
			Description: "Все задачи нагрузки с состоянием, получателем, темпом и счётчиками текущего прогона.",
			Path:        "/api/load-jobs/list",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      emptySchema,
			Run:         h.listLoadJobs,
		},
		{
			Name:        "get_load_job",
			Title:       "Задача нагрузки",
			Description: "Задача нагрузки целиком, включая config. Используйте как образец для create_load_job и перед update_load_job.",
			Path:        "/api/load-jobs/",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      idSchema,
			Run:         h.getLoadJob,
		},
		{
			Name:        "create_load_job",
			Title:       "Создать задачу нагрузки",
			Description: "Сохраняет новую задачу нагрузки в состоянии «остановлена». Запуск - start_load_job.",
			Path:        "/api/load-jobs",
			Schema:      createLoadJobSchema,
			Run:         h.createLoadJob,
		},
		{
			Name:        "update_load_job",
			Title:       "Изменить задачу нагрузки",
			Description: "Перезаписывает задачу нагрузки целиком. Запущенную задачу сохраняет только с stop_running=true, предварительно остановив её.",
			Path:        "/api/load-jobs/",
			Destructive: true,
			Idempotent:  true,
			Schema:      updateLoadJobSchema,
			Run:         h.updateLoadJob,
		},
		{
			Name:        "start_load_job",
			Title:       "Запустить задачу нагрузки",
			Description: "Запускает генерацию: события уходят получателям из config с заданным темпом, пока задачу не остановят, не истечёт duration или не наберётся max_events.",
			Path:        "/api/load-jobs/",
			Idempotent:  true,
			OpenWorld:   true,
			Schema:      idSchema,
			Run:         h.loadJobAction("start", func(ctx context.Context, id int64) (domainloadjob.View, error) { return h.loadJobs.Start(ctx, id) }),
		},
		{
			Name:        "stop_load_job",
			Title:       "Остановить задачу нагрузки",
			Description: "Останавливает генерацию на всех генераторах и сохраняет итог прогона в историю.",
			Path:        "/api/load-jobs/",
			Idempotent:  true,
			Schema:      idSchema,
			Run:         h.loadJobAction("stop", func(ctx context.Context, id int64) (domainloadjob.View, error) { return h.loadJobs.Stop(ctx, id) }),
		},
		{
			Name:        "restart_load_job",
			Title:       "Перезапустить задачу нагрузки",
			Description: "Останавливает и сразу запускает задачу заново, начиная новый прогон.",
			Path:        "/api/load-jobs/",
			OpenWorld:   true,
			Schema:      idSchema,
			Run:         h.loadJobAction("restart", func(ctx context.Context, id int64) (domainloadjob.View, error) { return h.loadJobs.Restart(ctx, id) }),
		},
		{
			Name:        "list_load_job_runs",
			Title:       "История прогонов",
			Description: "Завершённые прогоны задачи нагрузки: отправлено, потеряно, ошибки, вердикт и сравнение с предыдущим прогоном.",
			Path:        "/api/load-jobs/",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      listRunsSchema,
			Run:         h.listRuns,
		},
		{
			Name:        "list_generators",
			Title:       "Генераторы",
			Description: "Генераторы, на которых может работать нагрузка: встроенный (id 0) и внешние хосты, с признаком доступности и картами для wire.",
			Path:        "/api/load-jobs/executors",
			ReadOnly:    true,
			Idempotent:  true,
			Schema:      emptySchema,
			Run:         h.listGenerators,
		},
		{
			Name:        "preview_events",
			Title:       "Пример событий задачи",
			Description: "Генерирует события так, как их сгенерирует задача нагрузки, по одному на каждый шаблон источников, и ничего не отправляет.",
			Path:        "/api/load-jobs/draft/preview",
			ReadOnly:    true,
			Schema:      previewEventsSchema,
			Run:         h.previewEvents,
		},
		{
			Name:        "send_events",
			Title:       "Отправить события",
			Description: "Генерирует и отправляет получателю от 1 до 20 событий из одного источника задачи - разовая проверка доставки без запуска нагрузки.",
			Path:        "/api/load-jobs/draft/send-batch",
			OpenWorld:   true,
			Schema:      sendEventsSchema,
			Run:         h.sendEvents,
		},
	}
}

type idArgs struct {
	ID int64 `json:"id"`
}

type listTemplatesArgs struct {
	Kind   string `json:"kind"`
	Group  string `json:"group"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

type renderTemplateArgs struct {
	TemplateID int64  `json:"template_id"`
	Body       string `json:"body"`
	JSON       bool   `json:"json"`
}

type templateArgs struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

type listPlaceholdersArgs struct {
	Category string `json:"category"`
}

type placeholderArgs struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Category    string          `json:"category"`
	Description string          `json:"description"`
	Rule        json.RawMessage `json:"rule"`
}

type loadJobArgs struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Config          json.RawMessage `json:"config"`
	ExecutorMode    string          `json:"executor_mode"`
	ExecutorHostID  int64           `json:"executor_host_id"`
	ExecutorHostIDs []int64         `json:"executor_host_ids"`
	StopRunning     bool            `json:"stop_running"`
}

type listRunsArgs struct {
	ID    int64 `json:"id"`
	Limit int   `json:"limit"`
}

type previewEventsArgs struct {
	JobID  int64           `json:"job_id"`
	Config json.RawMessage `json:"config"`
	Count  int             `json:"count"`
}

type sendEventsArgs struct {
	JobID          int64           `json:"job_id"`
	Config         json.RawMessage `json:"config"`
	SourceIndex    int             `json:"source_index"`
	Count          int             `json:"count"`
	ExecutorHostID *int64          `json:"executor_host_id"`
}

func (h *Handler) listTemplates(ctx context.Context, raw json.RawMessage) (any, error) {
	var args listTemplatesArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = domainmcp.DefaultListLimit
	}
	if limit > domainmcp.MaxListLimit {
		limit = domainmcp.MaxListLimit
	}
	page, err := h.templates.List(ctx, strings.TrimSpace(args.Kind), strings.TrimSpace(args.Group), limit, max(args.Offset, 0))
	if err != nil {
		return nil, err
	}
	items := make([]TemplateSummary, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, TemplateSummary{ID: item.ID, Name: item.Name, Group: item.Group, Kind: item.Kind, Description: item.Description})
	}
	return TemplateList{Items: items, Count: len(items), Total: page.Total, Limit: page.Limit, Offset: page.Offset}, nil
}

func (h *Handler) getTemplate(ctx context.Context, raw json.RawMessage) (any, error) {
	var args idArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, domain.Invalid("id is required")
	}
	item, err := h.templates.Get(ctx, args.ID)
	if err != nil {
		return nil, err
	}
	return templateItem(item), nil
}

func (h *Handler) createTemplate(ctx context.Context, raw json.RawMessage) (any, error) {
	var args templateArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID != 0 {
		return nil, domain.Invalid("create_template takes no id, use update_template")
	}
	item, err := domaintemplate.New(args.Name, args.Group, args.Kind, args.Description, args.Body)
	if err != nil {
		return nil, err
	}
	saved, err := h.templates.Create(ctx, item)
	if err != nil {
		return nil, err
	}
	return templateItem(saved), nil
}

func (h *Handler) updateTemplate(ctx context.Context, raw json.RawMessage) (any, error) {
	var args templateArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, domain.Invalid("id is required")
	}
	item, err := domaintemplate.New(args.Name, args.Group, args.Kind, args.Description, args.Body)
	if err != nil {
		return nil, err
	}
	saved, err := h.templates.Update(ctx, args.ID, item)
	if err != nil {
		return nil, err
	}
	return templateItem(saved), nil
}

func templateItem(item domaintemplate.Template) TemplateItem {
	return TemplateItem{Item: TemplateView{
		ID: item.ID, Name: item.Name, Group: item.Group, Kind: item.Kind, Description: item.Description, Body: item.Body,
	}}
}

func (h *Handler) renderTemplate(ctx context.Context, raw json.RawMessage) (any, error) {
	var args renderTemplateArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	var (
		rendered string
		err      error
	)
	switch {
	case args.TemplateID > 0 && args.Body != "":
		return nil, domain.Invalid("pass either template_id or body, not both")
	case args.TemplateID > 0:
		rendered, err = h.templates.PreviewSaved(ctx, args.TemplateID, args.JSON)
	case args.Body != "":
		rendered, err = h.templates.Preview(ctx, args.Body, args.JSON)
	default:
		return nil, domain.Invalid("template_id or body is required")
	}
	if err != nil {
		return nil, err
	}
	return RenderedEvent{Rendered: rendered}, nil
}

func (h *Handler) listPlaceholders(ctx context.Context, raw json.RawMessage) (any, error) {
	var args listPlaceholdersArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	items, err := h.placeholders.List(ctx, strings.TrimSpace(args.Category))
	if err != nil {
		return nil, err
	}
	views := make([]PlaceholderView, 0, len(items))
	for _, item := range items {
		views = append(views, placeholderView(item))
	}
	return PlaceholderList{Items: views, Count: len(views)}, nil
}

func (h *Handler) previewPlaceholder(ctx context.Context, raw json.RawMessage) (any, error) {
	var args placeholderArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID != 0 {
		return nil, domain.Invalid("preview_placeholder takes no id")
	}
	rule, err := args.rule()
	if err != nil {
		return nil, err
	}
	example, err := h.placeholders.Preview(ctx, rule)
	if err != nil {
		return nil, err
	}
	return PlaceholderExample{Example: example}, nil
}

func (h *Handler) createPlaceholder(ctx context.Context, raw json.RawMessage) (any, error) {
	var args placeholderArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID != 0 {
		return nil, domain.Invalid("create_placeholder takes no id, use update_placeholder")
	}
	rule, err := args.rule()
	if err != nil {
		return nil, err
	}
	item, err := h.placeholders.Create(ctx, rule)
	if err != nil {
		return nil, err
	}
	return PlaceholderItem{Item: placeholderView(item)}, nil
}

func (h *Handler) updatePlaceholder(ctx context.Context, raw json.RawMessage) (any, error) {
	var args placeholderArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, domain.Invalid("id is required")
	}
	rule, err := args.rule()
	if err != nil {
		return nil, err
	}
	item, err := h.placeholders.Update(ctx, args.ID, rule)
	if err != nil {
		return nil, err
	}
	return PlaceholderItem{Item: placeholderView(item)}, nil
}

func (args placeholderArgs) rule() (domainplaceholder.Rule, error) {
	if !hasValue(args.Rule) {
		return domainplaceholder.Rule{}, domainplaceholder.ErrRuleRequired
	}
	return placeholderhttp.RuleFromRequest(placeholderhttp.RuleRequest{
		Name:        args.Name,
		Category:    args.Category,
		Description: args.Description,
		Rule:        args.Rule,
	})
}

func placeholderView(item domainplaceholder.Placeholder) PlaceholderView {
	return PlaceholderView{
		ID:          item.ID,
		Name:        item.Name,
		Token:       item.Token,
		Category:    item.Category,
		Description: item.Description,
		Example:     item.Example,
		Local:       item.Local,
		Rule:        item.Rule,
	}
}

func (h *Handler) listLoadJobs(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := decodeArgs(raw, &struct{}{}); err != nil {
		return nil, err
	}
	summaries, err := h.loadJobs.Summaries(ctx)
	if err != nil {
		return nil, err
	}
	items := loadjobhttp.SummaryViews(summaries)
	return loadjobhttp.ListResponse{Items: items, Count: len(items)}, nil
}

func (h *Handler) getLoadJob(ctx context.Context, raw json.RawMessage) (any, error) {
	id, err := decodeID(raw)
	if err != nil {
		return nil, err
	}
	view, err := h.loadJobs.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return loadjobhttp.ItemResponse{Item: loadjobhttp.JobViewOf(view)}, nil
}

func (h *Handler) createLoadJob(ctx context.Context, raw json.RawMessage) (any, error) {
	var args loadJobArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID != 0 || args.StopRunning {
		return nil, domain.Invalid("create_load_job takes no id or stop_running, use update_load_job")
	}
	job, err := args.job()
	if err != nil {
		return nil, err
	}
	view, err := h.loadJobs.Create(ctx, job)
	if err != nil {
		return nil, err
	}
	return loadjobhttp.ItemResponse{Item: loadjobhttp.JobViewOf(view)}, nil
}

func (h *Handler) updateLoadJob(ctx context.Context, raw json.RawMessage) (any, error) {
	var args loadJobArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, domain.Invalid("id is required")
	}
	job, err := args.job()
	if err != nil {
		return nil, err
	}
	view, err := h.loadJobs.Save(ctx, args.ID, job, args.StopRunning)
	if err != nil {
		return nil, err
	}
	return loadjobhttp.ItemResponse{Item: loadjobhttp.JobViewOf(view)}, nil
}

func (args loadJobArgs) job() (domainloadjob.Job, error) {
	cfg, err := decodeConfig(args.Config)
	if err != nil {
		return domainloadjob.Job{}, err
	}
	return loadjobhttp.JobFromRequest(loadjobhttp.Request{
		Name:            args.Name,
		Config:          cfg,
		ExecutorMode:    args.ExecutorMode,
		ExecutorHostID:  args.ExecutorHostID,
		ExecutorHostIDs: args.ExecutorHostIDs,
	})
}

func (h *Handler) loadJobAction(action string,
	run func(context.Context, int64) (domainloadjob.View, error)) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		id, err := decodeID(raw)
		if err != nil {
			return nil, err
		}
		view, err := run(ctx, id)
		if err != nil {
			return nil, err
		}
		return loadjobhttp.ActionResponseOf(action, view), nil
	}
}

func (h *Handler) listRuns(ctx context.Context, raw json.RawMessage) (any, error) {
	var args listRunsArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, domain.Invalid("id is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = domainloadjob.DefaultRunLimit
	}
	if limit > domainmcp.MaxListLimit {
		limit = domainmcp.MaxListLimit
	}
	runs, err := h.loadJobs.Runs(ctx, args.ID, limit)
	if err != nil {
		return nil, err
	}
	items := loadjobhttp.RunViews(runs)
	return loadjobhttp.RunListResponse{Items: items, Count: len(items)}, nil
}

func (h *Handler) listGenerators(_ context.Context, raw json.RawMessage) (any, error) {
	if err := decodeArgs(raw, &struct{}{}); err != nil {
		return nil, err
	}
	items := loadjobhttp.ExecutorOptionViews(h.loadJobs.Executors())
	return loadjobhttp.ExecutorListResponse{Items: items, Count: len(items)}, nil
}

func (h *Handler) previewEvents(ctx context.Context, raw json.RawMessage) (any, error) {
	var args previewEventsArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	var (
		payloads []domainloadjob.PreviewPayload
		err      error
	)
	switch {
	case args.JobID > 0 && hasValue(args.Config):
		return nil, domain.Invalid("pass either job_id or config, not both")
	case args.JobID > 0:
		payloads, err = h.loadJobs.PreviewSaved(ctx, args.JobID, args.Count)
	case hasValue(args.Config):
		cfg, decodeErr := decodeConfig(args.Config)
		if decodeErr != nil {
			return nil, decodeErr
		}
		payloads, err = h.loadJobs.Preview(ctx, cfg, args.Count)
	default:
		return nil, domain.Invalid("job_id or config is required")
	}
	if err != nil {
		return nil, err
	}
	return loadjobhttp.PreviewResponseOf(payloads), nil
}

func (h *Handler) sendEvents(ctx context.Context, raw json.RawMessage) (any, error) {
	var args sendEventsArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	count := args.Count
	if count <= 0 {
		count = 1
	}
	if count > executor.MaxSendBatch {
		return nil, domain.Invalid("count must be at most %d", executor.MaxSendBatch)
	}
	if args.SourceIndex < 0 {
		return nil, domain.Invalid("source_index must not be negative")
	}
	var (
		cfg    executor.Config
		hostID int64
	)
	switch {
	case args.JobID > 0 && hasValue(args.Config):
		return nil, domain.Invalid("pass either job_id or config, not both")
	case args.JobID > 0:
		view, err := h.loadJobs.Get(ctx, args.JobID)
		if err != nil {
			return nil, err
		}
		cfg = view.Config
		if strings.TrimSpace(cfg.Name) == "" {
			cfg.Name = view.Name
		}
		hostID = view.ExecutorHostID
	case hasValue(args.Config):
		decoded, err := decodeConfig(args.Config)
		if err != nil {
			return nil, err
		}
		cfg = decoded
	default:
		return nil, domain.Invalid("job_id or config is required")
	}
	if args.ExecutorHostID != nil {
		if *args.ExecutorHostID < 0 {
			return nil, domain.Invalid("executor_host_id must not be negative")
		}
		hostID = *args.ExecutorHostID
	}
	if args.SourceIndex >= len(cfg.Sources) {
		return nil, domain.Invalid("source_index %d is out of range, the config has %d sources",
			args.SourceIndex, len(cfg.Sources))
	}
	sent, err := h.loadJobs.SendBatch(ctx, cfg, args.SourceIndex, count, hostID)
	if err != nil {
		return nil, err
	}
	return loadjobhttp.SendBatchResponse{Status: "ok", Sent: sent}, nil
}

func decodeArgs(raw json.RawMessage, target any) error {
	if !hasValue(raw) {
		raw = json.RawMessage("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return domain.Invalid("invalid arguments: %s", err.Error())
	}
	return nil
}

func decodeID(raw json.RawMessage) (int64, error) {
	var args idArgs
	if err := decodeArgs(raw, &args); err != nil {
		return 0, err
	}
	if args.ID <= 0 {
		return 0, domain.Invalid("id is required")
	}
	return args.ID, nil
}

func decodeConfig(raw json.RawMessage) (executor.Config, error) {
	var cfg executor.Config
	if !hasValue(raw) {
		return cfg, domain.Invalid("config is required")
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, domain.Invalid("invalid config: %s", err.Error())
	}
	return cfg, nil
}

func hasValue(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}
