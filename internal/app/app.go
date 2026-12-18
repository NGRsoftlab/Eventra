package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"epsgen"
	"epsgen/internal/adapter/exchange"
	apitokenhttp "epsgen/internal/adapter/http/apitoken"
	audithttp "epsgen/internal/adapter/http/audit"
	authhttp "epsgen/internal/adapter/http/auth"
	avatarhttp "epsgen/internal/adapter/http/avatar"
	chathttp "epsgen/internal/adapter/http/chat"
	correlationhttp "epsgen/internal/adapter/http/correlation"
	gitlabhttp "epsgen/internal/adapter/http/gitlab"
	httpclienthttp "epsgen/internal/adapter/http/httpclient"
	ldaphttp "epsgen/internal/adapter/http/ldap"
	loadjobhttp "epsgen/internal/adapter/http/loadjob"
	mcphttp "epsgen/internal/adapter/http/mcp"
	"epsgen/internal/adapter/http/middleware"
	notificationhttp "epsgen/internal/adapter/http/notification"
	placeholderhttp "epsgen/internal/adapter/http/placeholder"
	remotehosthttp "epsgen/internal/adapter/http/remotehost"
	runtimehttp "epsgen/internal/adapter/http/runtime"
	scripthttp "epsgen/internal/adapter/http/script"
	settingshttp "epsgen/internal/adapter/http/settings"
	snakehttp "epsgen/internal/adapter/http/snake"
	sshhttp "epsgen/internal/adapter/http/ssh"
	systemhttp "epsgen/internal/adapter/http/system"
	templatehttp "epsgen/internal/adapter/http/template"
	updatehttp "epsgen/internal/adapter/http/update"
	ldapadapter "epsgen/internal/adapter/ldap"
	"epsgen/internal/adapter/memory/sessions"
	apitokenpg "epsgen/internal/adapter/postgres/apitoken"
	auditpg "epsgen/internal/adapter/postgres/audit"
	avatarpg "epsgen/internal/adapter/postgres/avatar"
	chatpg "epsgen/internal/adapter/postgres/chat"
	correlationpg "epsgen/internal/adapter/postgres/correlation"
	gitlabpg "epsgen/internal/adapter/postgres/gitlab"
	httpclientpg "epsgen/internal/adapter/postgres/httpclient"
	ldappg "epsgen/internal/adapter/postgres/ldap"
	loadjobpg "epsgen/internal/adapter/postgres/loadjob"
	notificationpg "epsgen/internal/adapter/postgres/notification"
	"epsgen/internal/adapter/postgres/pgdb"
	placeholderpg "epsgen/internal/adapter/postgres/placeholder"
	remotehostpg "epsgen/internal/adapter/postgres/remotehost"
	scriptpg "epsgen/internal/adapter/postgres/script"
	settingspg "epsgen/internal/adapter/postgres/settings"
	snakepg "epsgen/internal/adapter/postgres/snake"
	sshpg "epsgen/internal/adapter/postgres/ssh"
	templatepg "epsgen/internal/adapter/postgres/template"
	updatepg "epsgen/internal/adapter/postgres/update"
	userspg "epsgen/internal/adapter/postgres/users"
	"epsgen/internal/adapter/realtime"
	"epsgen/internal/adapter/runner"
	runtimeadapter "epsgen/internal/adapter/runtime"
	"epsgen/internal/adapter/security/password"
	sshadapter "epsgen/internal/adapter/sshclient"
	"epsgen/internal/adapter/uplinkserver"
	"epsgen/internal/attachmentstore"
	"epsgen/internal/cleanup"
	"epsgen/internal/config"
	domainchat "epsgen/internal/domain/chat"
	domaincorrelation "epsgen/internal/domain/correlation"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainremotehost "epsgen/internal/domain/remotehost"
	domainscript "epsgen/internal/domain/script"
	domainsettings "epsgen/internal/domain/settings"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/executor"
	"epsgen/internal/gitlab"
	"epsgen/internal/hostupdate"
	"epsgen/internal/orchestrator"
	"epsgen/internal/playbook"
	"epsgen/internal/safego"
	"epsgen/internal/secrets"
	"epsgen/internal/servicepki"
	"epsgen/internal/sshclient"
	"epsgen/internal/uplink"
	apitokenuc "epsgen/internal/usecase/apitoken"
	audituc "epsgen/internal/usecase/audit"
	authuc "epsgen/internal/usecase/auth"
	avataruc "epsgen/internal/usecase/avatar"
	chatuc "epsgen/internal/usecase/chat"
	correlationuc "epsgen/internal/usecase/correlation"
	gitlabuc "epsgen/internal/usecase/gitlab"
	httpclientuc "epsgen/internal/usecase/httpclient"
	ldapuc "epsgen/internal/usecase/ldap"
	loadjobuc "epsgen/internal/usecase/loadjob"
	notificationuc "epsgen/internal/usecase/notification"
	placeholderuc "epsgen/internal/usecase/placeholder"
	remotehostuc "epsgen/internal/usecase/remotehost"
	scriptuc "epsgen/internal/usecase/script"
	settingsuc "epsgen/internal/usecase/settings"
	snakeuc "epsgen/internal/usecase/snake"
	sshuc "epsgen/internal/usecase/ssh"
	templateuc "epsgen/internal/usecase/template"
	updateuc "epsgen/internal/usecase/update"
)

const restoreStepTimeout = 5 * time.Second

type generationRuntime interface {
	domainloadjob.Runtime
	GenerationStats() []executor.GenerationStats
	StartTelemetry(ctx context.Context)
}

func leasePolicy(settings domainsettings.Settings) runtimeadapter.LeasePolicy {
	return runtimeadapter.LeasePolicy{TTL: settings.Generation.LeaseTTL, Renew: settings.Generation.LeaseRenew}
}

func newGenerationRuntime(cfg *config.Config) runtimeadapter.Member {
	if cfg.Uplink.Enabled() {
		log.Printf("epsgen: the built-in generator connects over the uplink")
		return nil
	}
	log.Printf("epsgen: generation runs in this process")
	return runtimeadapter.NewExecutor(executor.New("epsgen"))
}

type nodePresence struct {
	generators *runtimeadapter.Pool
	scripts    *runner.ScriptPool
}

func (p nodePresence) Connected(component string, hostID int64) bool {
	if component == domainremotehost.ComponentScriptRunner {
		return p.scripts.Connected(hostID)
	}
	return p.generators.UplinkConnected(hostID)
}

func (p nodePresence) deployPresence(component string, hostID int64) bool {
	return p.Connected(component, hostID)
}

type nodeIssuer struct {
	authority *servicepki.Authority
}

func (i nodeIssuer) IssueClient(commonName string) (playbook.Credentials, string, error) {
	bundle, serial, err := i.authority.IssueClient(commonName)
	if err != nil {
		return playbook.Credentials{}, "", err
	}
	return playbook.Credentials{CA: bundle.CA, Cert: bundle.Cert, Key: bundle.Key}, serial, nil
}

func issuerFor(authority *servicepki.Authority) domainremotehost.Issuer {
	if authority == nil {
		return nil
	}
	return nodeIssuer{authority: authority}
}

type App struct {
	cfg          *config.Config
	db           *sql.DB
	hub          *realtime.Hub
	chat         *chathttp.Handler
	chatSvc      *chatuc.Service
	auth         *authhttp.Handler
	avatars      *avatarhttp.Handler
	snake        *snakehttp.Handler
	apiTokens    *apitokenhttp.Handler
	mcp          *mcphttp.Handler
	guard        *authhttp.Guard
	audit        *audithttp.Handler
	auditor      *audituc.Service
	templates    *templatehttp.Handler
	placeholders *placeholderhttp.Handler
	scripts      *scripthttp.Handler
	scriptSvc    *scriptuc.Service

	generation      generationRuntime
	loadjobs        *loadjobhttp.Handler
	loadjobSvc      *loadjobuc.Service
	correlation     *correlationhttp.Handler
	correlationSvc  *correlationuc.Service
	runtime         *runtimehttp.Handler
	notifications   *notificationhttp.Handler
	notificationSvc *notificationuc.Service
	updates         *updatehttp.Handler
	updateSvc       *updateuc.Service
	system          *systemhttp.Handler
	httpClient      *httpclienthttp.Handler
	httpClientSvc   *httpclientuc.Service
	ssh             *sshhttp.Handler
	sshSessions     *sshadapter.Sessions
	gitlab          *gitlabhttp.Handler
	gitlabSvc       *gitlabuc.Service
	executors       *remotehosthttp.Handler
	executorSvc     *remotehostuc.Service
	executorPool    *runtimeadapter.Pool
	uplink          *uplinkserver.Server
	settings        *settingshttp.Handler
	settingsSvc     *settingsuc.Service
	ldap            *ldaphttp.Handler
	ldapSvc         *ldapuc.Service
}

func New(ctx context.Context) (*App, error) {
	cfg := config.Default()
	config.ApplyEnv(cfg)

	app := &App{cfg: cfg}
	if databaseURL := config.DatabaseURLFromEnv(); databaseURL != "" {
		connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		db, err := pgdb.Connect(connectCtx, databaseURL)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("connect postgres: %w", err)
		}
		app.db = db
	} else {
		log.Printf("epsgen: EPSGEN_DATABASE_URL is not set, running with in-memory storage: jobs, scripts and audit trail are not persisted")
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	app.hub = realtime.NewHub()
	auditRepo := auditpg.New(app.db)
	directory := userspg.NewDirectory(app.db)

	var (
		cipher  chatpg.Cipher
		keyring *secrets.Keyring
	)
	if loaded, err := secrets.Load(); err != nil {
		log.Printf("epsgen: WARNING encryption keyring unavailable: %v", err)
		log.Printf("epsgen: WARNING encrypted per-user storage is DISABLED — HTTP client saved " +
			"requests, variables, history and drafts will not persist. The installer provisions " +
			"the key; supply EPSGEN_SECRET_KEY (32 bytes hex or base64) or point " +
			"EPSGEN_SECRET_KEY_FILE at an existing key file.")
	} else {
		keyring = loaded
		cipher = loaded
	}

	var blobs domainchat.BlobStore
	if keyring != nil {
		store, err := attachmentstore.New(attachmentDir(), keyring)
		switch {
		case err != nil:
			log.Printf("epsgen: WARNING chat attachments are DISABLED: %v", err)
		case store.Ready() != nil:
			log.Printf("epsgen: WARNING chat attachments are DISABLED: storage is not configured")
		default:
			blobs = store
			log.Printf("epsgen: chat attachments are stored in %s", store.Dir())
		}
	}

	app.ldapSvc = ldapuc.New(ldappg.NewRepository(app.db, cipher), ldapadapter.NewDirectory(), auditRepo)
	app.ldapSvc.Load(ctx)
	app.ldap = ldaphttp.NewHandler(app.ldapSvc)

	authService := authuc.New(
		userspg.NewRepository(app.db),
		sessions.New(),
		password.NewHasher(),
		realtime.NewPresence(app.hub),
		app.ldapSvc,
		auditRepo,
		authuc.Options{
			SessionTTL:          cfg.API.Auth.SessionTTL,
			SystemAdminUsername: cfg.API.Auth.SystemAdminUsername,
		},
	)
	apiTokenService := apitokenuc.New(apitokenpg.NewRepository(app.db), auditRepo, apitokenuc.Options{})
	app.auth = authhttp.NewHandler(authService, cfg.API.Auth.CookieName)
	app.guard = authhttp.NewGuard(authService, apiTokenService, cfg.API.Auth.CookieName)
	app.apiTokens = apitokenhttp.NewHandler(apiTokenService)

	app.avatars = avatarhttp.NewHandler(avataruc.New(avatarpg.NewRepository(app.db), auditRepo))
	app.snake = snakehttp.NewHandler(snakeuc.New(snakepg.NewRepository(app.db), snakeuc.Options{}))

	app.auditor = audituc.New(auditRepo)
	app.audit = audithttp.NewHandler(app.auditor)

	app.settingsSvc = settingsuc.New(settingspg.NewRepository(app.db), auditRepo, seedSettings(cfg))
	app.settingsSvc.Load(ctx)
	app.settings = settingshttp.NewHandler(app.settingsSvc)
	current := app.settingsSvc.Current()

	placeholderService := placeholderuc.New(placeholderpg.NewRepository(app.db), auditRepo)
	templateRepo := templatepg.NewRepository(app.db)
	app.placeholders = placeholderhttp.NewHandler(placeholderService)
	templateService := templateuc.New(templateRepo, placeholderService, auditRepo)
	app.templates = templatehttp.NewHandler(templateService)

	executorPool := runtimeadapter.NewPool(newGenerationRuntime(cfg), nil)
	executorPool.SetLeasePolicy(leasePolicy(current))
	var executorRuntime generationRuntime = executorPool
	app.generation = executorRuntime
	planner := runtimeadapter.NewPlanner(orchestrator.New())
	if _, err := planner.UpdateSettings(orchestrator.Settings{
		RampUp:         current.EffectiveRampUp(),
		AdaptivePacing: current.Generation.AdaptivePacing,
	}); err != nil {
		log.Printf("epsgen: apply orchestration settings: %v", err)
	}
	app.loadjobSvc = loadjobuc.New(
		loadjobpg.NewRepository(app.db),
		executorRuntime,
		planner,
		loadjobuc.NewTemplateResolver(templateRepo),
		loadjobuc.NewOverridesApplier(placeholderService),
		auditRepo,
	)
	originPatterns := realtime.OriginPatterns(cfg.API.CORSAllowedOrigins)
	app.loadjobs = loadjobhttp.NewHandler(app.loadjobSvc, originPatterns)
	app.mcp = mcphttp.NewHandler(app.loadjobSvc, templateService, placeholderService, authService, mcphttp.Options{
		AllowedOrigins: cfg.API.CORSAllowedOrigins,
		Version:        epsgen.Version,
	})
	app.correlationSvc = correlationuc.New(
		correlationpg.NewRepository(app.db),
		templateRepo,
		placeholderService,
		executorRuntime,
		auditRepo,
		correlationuc.Options{},
	)
	app.correlation = correlationhttp.NewHandler(app.correlationSvc, originPatterns)
	app.correlationSvc.OnChange(app.correlation.Kick)
	app.runtime = runtimehttp.NewHandler(app.loadjobSvc, auditRepo, originPatterns)
	app.notificationSvc = notificationuc.New(notificationpg.NewRepository(app.db), app.hub)
	app.notifications = notificationhttp.NewHandler(app.hub, app.notificationSvc, auditRepo, originPatterns)
	app.updateSvc = updateuc.New(
		updatepg.NewRepository(app.db),
		hostupdate.NewClient(cfg.API.Update.UpdaterSocket),
		app.notificationSvc,
		authService,
		auditRepo,
		updateuc.Options{
			CurrentVersion: epsgen.Version,
			FeedURL:        cfg.API.Update.FeedURL,
			CheckInterval:  cfg.API.Update.CheckInterval,
		},
	)
	app.updates = updatehttp.NewHandler(app.updateSvc)

	scriptPool := runner.NewScriptPool()
	app.scriptSvc = scriptuc.New(
		scriptpg.NewRepository(app.db),
		scriptPool,
		auditRepo,
	)

	app.httpClientSvc = httpclientuc.New(
		httpclientpg.NewRepository(app.db, cipher),
		directory,
		exchange.NewHTTP(),
		auditRepo,
	)
	app.httpClient = httpclienthttp.NewHandler(app.httpClientSvc)

	sshRepo := sshpg.NewRepository(app.db, cipher)
	dialer := sshclient.NewDialer(sshRepo, current.SSH.ConnectTimeout)
	app.sshSessions = sshadapter.NewSessions(
		sshclient.NewManager(dialer, current.SSH.MaxSessionsPerUser, current.SSH.IdleTimeout))
	app.ssh = sshhttp.NewHandler(
		sshuc.New(sshRepo, sshadapter.NewConnector(dialer), app.sshSessions, auditRepo),
		originPatterns,
		current.SSH.MaxUploadBytes,
	)

	app.gitlabSvc = gitlabuc.New(
		gitlabpg.NewRepository(app.db, cipher),
		runner.NewClients(cfg.API.GitLab.RequestTimeout),
		gitlab.NewRunner(gitlab.Options{RequestTimeout: cfg.API.GitLab.RequestTimeout}),
		auditRepo,
		gitlabuc.Options{RequestTimeout: cfg.API.GitLab.RequestTimeout},
	)
	app.gitlab = gitlabhttp.NewHandler(app.gitlabSvc)

	authority, err := servicepki.Load(cfg.ServicePKI)
	if err != nil {
		return nil, fmt.Errorf("load service PKI: %w", err)
	}
	presence := nodePresence{generators: executorPool, scripts: scriptPool}
	binaries := playbook.NewBinarySource(cfg.Generator.BinaryPath)
	scriptRunnerBinaries := playbook.NewBinarySource(cfg.ScriptRunner.BinaryPath)
	if !binaries.Available() {
		log.Printf("epsgen: WARNING generator binary %s is missing, executor installation is disabled",
			binaries.Path())
	}
	app.executorSvc = remotehostuc.New(
		remotehostpg.NewRepository(app.db, cipher),
		playbook.NewRunner(dialer, playbook.Options{Presence: presence.deployPresence}),
		binaries,
		presence,
		executorPool,
		auditRepo,
		remotehostuc.Options{
			OnFleetChange:        app.syncExecutorPool,
			ScriptRunnerBinaries: scriptRunnerBinaries,
			Issuer:               issuerFor(authority),
			Capabilities:         executorPool,
			ConsoleURL:           cfg.Uplink.PublicURL,
		},
	)
	app.executors = remotehosthttp.NewHandler(app.executorSvc, originPatterns)
	app.scripts = scripthttp.NewHandler(app.scriptSvc, originPatterns, app.executorSvc)
	app.scriptSvc.OnChange(app.scripts.Kick)
	app.executorPool = executorPool
	app.uplink = newUplinkServer(cfg.Uplink, authority)
	if app.uplink != nil {
		app.uplink.Register(uplink.RoleGenerator, executorPool.AttachUplink)
		app.uplink.Register(uplink.RoleScriptRunner, scriptPool.AttachUplink)
	}
	executorPool.SetSource(app.executorTargets)
	scriptPool.SetSource(app.scriptRunnerTargets)
	app.system = systemhttp.NewHandler(app.loadjobSvc, executorRuntime, app.executorSvc)

	app.chatSvc = chatuc.New(
		chatpg.NewRepository(app.db, cipher),
		directory,
		realtime.NewPresence(app.hub),
		realtime.NewChatNotifier(app.hub),
		blobs,
		chatuc.Options{Limits: current.Chat.Limits()},
	)
	app.chat = chathttp.NewHandler(app.chatSvc, current.Chat.MaxFileBytes)

	app.settingsSvc.Subscribe(func(updated domainsettings.Settings) {
		executorPool.SetLeasePolicy(leasePolicy(updated))
		if _, err := planner.UpdateSettings(orchestrator.Settings{
			RampUp:         updated.EffectiveRampUp(),
			AdaptivePacing: updated.Generation.AdaptivePacing,
		}); err != nil {
			log.Printf("epsgen: apply orchestration settings: %v", err)
		}
		dialer.SetConnectTimeout(updated.SSH.ConnectTimeout)
		app.sshSessions.SetLimits(updated.SSH.MaxSessionsPerUser, updated.SSH.IdleTimeout)
		app.ssh.SetMaxUploadBytes(updated.SSH.MaxUploadBytes)
		app.chatSvc.SetLimits(updated.Chat.Limits())
		app.chat.SetMaxUploadBytes(updated.Chat.MaxFileBytes)
	})
	return app, nil
}

func newUplinkServer(cfg config.UplinkConfig, authority *servicepki.Authority) *uplinkserver.Server {
	if !cfg.Enabled() {
		return nil
	}
	if authority == nil {
		log.Printf("epsgen: WARNING EPSGEN_AGENT_BIND is set but the service CA is not configured, uplink is disabled")
		return nil
	}
	cert, ca, err := authority.ServerCertificate("epsgen-uplink-endpoint", uplinkserver.Addresses(cfg.PublicURL, cfg.Addresses)...)
	if err != nil {
		log.Printf("epsgen: WARNING issue uplink certificate: %v, uplink is disabled", err)
		return nil
	}
	server := uplinkserver.NewServer(ca, cert)
	for role, certFile := range map[string]string{
		uplink.RoleGenerator:    cfg.GeneratorCertFile,
		uplink.RoleScriptRunner: cfg.ScriptRunnerCertFile,
	} {
		if certFile = strings.TrimSpace(certFile); certFile == "" {
			log.Printf("epsgen: WARNING the built-in %s certificate is not pinned, any %s certificate from the service CA is accepted",
				role, uplink.Identity(role, 0))
			continue
		}
		server.PinLocal(role, certFile)
	}
	return server
}

func (a *App) scriptRunnerTargets(ctx context.Context) ([]runner.ScriptTarget, error) {
	endpoints, err := a.executorSvc.ScriptRunnerEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]runner.ScriptTarget, 0, len(endpoints))
	for _, endpoint := range endpoints {
		targets = append(targets, runner.ScriptTarget{
			HostID: endpoint.HostID, Name: endpoint.Name, Installed: endpoint.Accepting, CertSerial: endpoint.CertSerial,
		})
	}
	return targets, nil
}

func (a *App) executorTargets(ctx context.Context) ([]runtimeadapter.Target, error) {
	endpoints, err := a.executorSvc.Endpoints(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]runtimeadapter.Target, 0, len(endpoints))
	for _, endpoint := range endpoints {
		targets = append(targets, runtimeadapter.Target{
			HostID:     endpoint.HostID,
			Name:       endpoint.Name,
			Installed:  endpoint.Accepting,
			CertSerial: endpoint.CertSerial,
		})
	}
	return targets, nil
}

func (a *App) syncExecutorPool() {
	if a.executorPool == nil {
		return
	}
	safego.Go("executor pool sync", func() {
		ctx, cancel := context.WithTimeout(context.Background(), restoreStepTimeout)
		defer cancel()
		a.executorPool.Sync(ctx)
	})
}

func attachmentDir() string {
	if dir := strings.TrimSpace(os.Getenv("EPSGEN_CHAT_ATTACHMENTS_DIR")); dir != "" {
		return dir
	}
	stateDir := strings.TrimSpace(os.Getenv("EPSGEN_STATE_DIR"))
	if stateDir == "" {
		stateDir = secrets.DefaultStateDir
	}
	return filepath.Join(stateDir, "chat-attachments")
}

func seedSettings(cfg *config.Config) domainsettings.Settings {
	seed := domainsettings.Defaults()
	seed.SSH = domainsettings.SSH{
		ConnectTimeout:     cfg.API.SSH.ConnectTimeout,
		IdleTimeout:        cfg.API.SSH.IdleTimeout,
		MaxSessionsPerUser: cfg.API.SSH.MaxSessionsPerUser,
		MaxUploadBytes:     cfg.API.SSH.MaxUploadBytes,
	}
	return seed
}

func (a *App) Close() {
	if a.db == nil {
		return
	}
	log.Printf("epsgen: closing storage")
	if err := a.db.Close(); err != nil {
		log.Printf("close store: %v", err)
	}
}

func (a *App) Restore(ctx context.Context) {
	if a.executorPool != nil {
		syncCtx, cancel := context.WithTimeout(ctx, restoreStepTimeout)
		a.executorPool.Sync(syncCtx)
		cancel()
	}
	steps := []struct {
		label string
		run   func(context.Context) error
	}{
		{"reconcile runtime state", a.loadjobSvc.ReconcileRuntimeState},
		{"recover script runs", a.scriptSvc.Recover},
		{"recover correlation runs", a.correlationSvc.Recover},
		{"recover gitlab runs", a.gitlabSvc.Recover},
		{"recover executor deploy runs", a.executorSvc.Recover},
	}
	var wg sync.WaitGroup
	for _, step := range steps {
		safego.GoWait(&wg, "app restore "+step.label, func() {
			stepCtx, cancel := context.WithTimeout(ctx, restoreStepTimeout)
			defer cancel()
			if err := step.run(stepCtx); err != nil {
				log.Printf("%s: %v", step.label, err)
			}
		})
	}
	wg.Wait()
}

func (a *App) StartBackgroundTasks(ctx context.Context) {
	feeds := append(a.runtime.Feeds(), a.notifications.Feeds()...)
	feeds = append(feeds, a.loadjobs.Feeds()...)
	feeds = append(feeds, a.correlation.Feeds()...)
	feeds = append(feeds, a.scripts.Feeds()...)
	for _, feed := range append(feeds, a.executors.Feeds()...) {
		feed.SetBaseContext(ctx)
	}
	a.generation.StartTelemetry(ctx)
	a.updateSvc.Start(ctx)
	if a.uplink != nil {
		if err := a.uplink.Start(ctx, a.cfg.Uplink.BindAddr); err != nil {
			log.Printf("epsgen: WARNING %v", err)
		}
	}
	a.loadjobSvc.StartReconciler(ctx, loadjobuc.DefaultReconcileInterval)
	a.loadjobSvc.StartRateSampler(ctx, loadjobuc.DefaultRateSampleInterval)
	a.auditor.StartCleanup(ctx, a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.Audit }))
	a.scriptSvc.StartRunCleanup(ctx, a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.ScriptRuns }))
	a.correlationSvc.StartRunCleanup(ctx, func() cleanup.Policy {
		return cleanup.Policy{TTL: domaincorrelation.RunRetention, Interval: domaincorrelation.RunCleanupInterval}
	})
	a.scriptSvc.StartVenvCleanup(ctx, domainscript.VenvPrunePeriod)
	a.loadjobSvc.StartRunCleanup(ctx, a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.LoadJobRuns }))
	a.loadjobSvc.StartRunErrorCleanup(ctx,
		a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.LoadJobRunErrors }))
	a.httpClientSvc.StartHistoryCleanup(ctx,
		a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.HTTPClientHistory }))
	a.sshSessions.StartReaper(ctx, domainssh.ReapInterval)
	a.gitlabSvc.StartRunCleanup(ctx, a.retention(func(r domainsettings.Retention) cleanup.Policy { return r.GitLabRuns }))
	a.chatSvc.StartCleanup(ctx, func() cleanup.Policy {
		ttl := a.settingsSvc.Current().Chat.PendingTTL
		if ttl <= 0 {
			ttl = domainchat.DefaultPendingTTL
		}
		interval := ttl
		if interval > time.Hour {
			interval = time.Hour
		}
		return cleanup.Policy{TTL: ttl, Interval: interval}
	})
	a.executorSvc.StartRunCleanup(ctx, func() cleanup.Policy {
		return cleanup.Policy{TTL: domainremotehost.RunRetention, Interval: domainremotehost.RunCleanupInterval}
	})
	log.Printf("epsgen: background tasks started (audit, script run, load job run, gitlab run, chat attachment and venv cleanup)")
}

func (a *App) retention(pick func(domainsettings.Retention) cleanup.Policy) cleanup.Source {
	return a.settingsSvc.Policy(pick)
}

func (a *App) Handler() http.Handler {
	return middleware.Chain(
		a.routes(),
		middleware.CORS(a.cfg.API.CORSAllowedOrigins, a.cfg.API.CORSAllowCredential),
		middleware.RequestLog(),
		middleware.Recover(),
		middleware.Auth(middleware.AuthOptions{
			Authenticator: a.guard,
			Authorizer:    a.guard,
			Public:        authhttp.PublicPath,
			Challenge:     authhttp.Challenge,
		}),
	)
}

func (a *App) ListenAddr() string {
	if addr := a.cfg.API.ListenAddr; addr != "" {
		return addr
	}
	return ":8080"
}

func (a *App) Shutdown(server *http.Server) {
	log.Printf("epsgen: shutdown signal received, tearing down live work")

	a.sshSessions.CloseAll()
	correlationCtx, correlationCancel := context.WithTimeout(context.Background(), restoreStepTimeout)
	a.correlationSvc.StopAll(correlationCtx)
	correlationCancel()
	generatorsCtx, generatorsCancel := context.WithTimeout(context.Background(), restoreStepTimeout)
	a.loadjobSvc.StopGenerators(generatorsCtx)
	generatorsCancel()

	stopCtx, stopCancel := context.WithTimeout(context.Background(), config.ScriptShutdownTimeout)
	a.scriptSvc.StopAll(stopCtx)
	stopCancel()

	gitlabCtx, gitlabCancel := context.WithTimeout(context.Background(), config.GitLabShutdownTimeout)
	a.gitlabSvc.StopAll(gitlabCtx)
	gitlabCancel()

	executorCtx, executorCancel := context.WithTimeout(context.Background(), config.GitLabShutdownTimeout)
	a.executorSvc.StopAll(executorCtx)
	executorCancel()

	if a.uplink != nil {
		a.uplink.Close()
	}

	log.Printf("epsgen: draining http server (timeout %s)", config.DefaultShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), config.DefaultShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("epsgen: graceful drain did not finish (%v), closing remaining connections", err)
		_ = server.Close()
	}
}

func (a *App) Serve(server *http.Server) error {
	log.Printf("epsgen: listening on %s tls=%t cors_origins=%v",
		server.Addr, a.cfg.API.TLS.Enabled,
		a.cfg.API.CORSAllowedOrigins)
	var err error
	if a.cfg.API.TLS.Enabled {
		err = server.ListenAndServeTLS(a.cfg.API.TLS.CertFile, a.cfg.API.TLS.KeyFile)
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
