package playbook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/sshclient"
)

var errStepSkipped = errors.New("playbook: step skipped")

type step struct {
	name  string
	title string
	run   func(ctx context.Context, s *session) error
}

func planFor(action string) []step {
	switch action {
	case ActionInstall, ActionUpgrade:
		return []step{
			{"connect", "Подключение по SSH", stepConnect},
			{"preflight", "Проверка хоста", stepPreflight},
			{"user", "Пользователь и рабочий каталог", stepUser},
			{"binary", "Доставка бинаря", stepBinary},
			{"tls", "Сертификат mTLS", stepTLS},
			{"config", "Конфигурация", stepConfig},
			{"unit", "Systemd-юнит", stepUnit},
			{"service", "Запуск сервиса", stepService},
			{"health", "Подключение к консоли", stepHealth},
		}
	case ActionStart, ActionRestart:
		return []step{
			{"connect", "Подключение по SSH", stepConnect},
			{"preflight", "Проверка хоста", stepPreflight},
			{"service", "Запуск сервиса", stepService},
			{"health", "Подключение к консоли", stepHealth},
		}
	case ActionStop:
		return []step{
			{"connect", "Подключение по SSH", stepConnect},
			{"preflight", "Проверка хоста", stepPreflight},
			{"service", "Остановка сервиса", stepService},
		}
	case ActionUninstall:
		return []step{
			{"connect", "Подключение по SSH", stepConnect},
			{"preflight", "Проверка хоста", stepPreflight},
			{"remove", "Удаление с хоста", stepRemove},
		}
	}
	return nil
}

type session struct {
	runner *Runner
	entry  *run
	req    RunRequest
	conn   *sshclient.Connection
	priv   privilege
	info   Preflight
}

func (s *session) close() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

func (s *session) onLine(stream string, line string) {
	if stream == "stderr" {
		s.entry.logf("  ! %s", line)
		return
	}
	s.entry.logf("  %s", line)
}

func (s *session) run(ctx context.Context, command string) (sshclient.CommandResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, s.runner.opts.CommandWait)
	defer cancel()
	return s.conn.Exec(runCtx, s.priv.request(command, s.onLine))
}

func (s *session) mustRun(ctx context.Context, command string) error {
	result, err := s.run(ctx, command)
	if err != nil {
		return err
	}
	return result.Err()
}

func (s *session) quiet(ctx context.Context, command string) (sshclient.CommandResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, s.runner.opts.CommandWait)
	defer cancel()
	return s.conn.Exec(runCtx, s.priv.request(command, nil))
}

func (s *session) installFile(ctx context.Context, content []byte, remotePath string, mode string,
	owner string, group string) error {
	staging := stagingPath()
	if _, err := s.conn.Upload(ctx, staging, bytes.NewReader(content), 0o600); err != nil {
		return err
	}
	defer s.cleanup(ctx, staging)
	return s.mustRun(ctx, installCommand(mode, owner, group, staging, remotePath))
}

func (s *session) cleanup(ctx context.Context, path string) {
	_, _ = s.quiet(context.WithoutCancel(ctx), "rm -f "+shellQuote(path))
}

func stagingPath() string {
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	return remoteTempPathPrefix + strconv.FormatInt(time.Now().UTC().UnixNano(), 36) + "-" + hex.EncodeToString(suffix)
}

func (r *Runner) execute(ctx context.Context, entry *run, req RunRequest, plan []step) {
	defer close(entry.done)
	defer entry.cancel()

	release, ok := r.acquire(ctx)
	if !ok {
		entry.finalize()
		return
	}
	defer release()

	entry.update(func(status *RunStatus) { status.Status = StatusRunning })
	entry.logf("%s %s: хост %q (%s)", actionLabel(req.Action), req.Component, req.HostName, req.Target.Address())

	current := &session{runner: r, entry: entry, req: req}
	defer current.close()

	for index, item := range plan {
		if ctx.Err() != nil {
			break
		}
		started := time.Now().UTC()
		entry.updateStep(index, func(status *StepStatus) {
			status.Status = StatusRunning
			status.StartedAt = &started
		})
		entry.logf("[%s] %s", item.name, item.title)

		err := item.run(ctx, current)
		switch {
		case errors.Is(err, errStepSkipped):
			entry.updateStep(index, func(status *StepStatus) {
				status.Status = StatusSkipped
				finishStep(status)
			})
		case err != nil:
			message := err.Error()
			entry.updateStep(index, func(status *StepStatus) {
				status.Status = StatusFailed
				status.Error = message
				finishStep(status)
			})
			entry.update(func(status *RunStatus) {
				if status.Error == "" {
					status.Error = message
				}
			})
			entry.logf("[%s] ошибка: %s", item.name, message)
			r.skipRest(entry, plan, index+1, item.name)
			entry.finalize()
			return
		default:
			entry.updateStep(index, func(status *StepStatus) {
				status.Status = StatusSucceeded
				finishStep(status)
			})
		}
	}
	entry.finalize()
}

func (r *Runner) skipRest(entry *run, plan []step, from int, blocker string) {
	for index := from; index < len(plan); index++ {
		entry.updateStep(index, func(status *StepStatus) {
			status.Status = StatusSkipped
			status.Error = fmt.Sprintf("не выполнялся: шаг %q завершился с ошибкой", blocker)
			finishStep(status)
		})
	}
}

func stepConnect(ctx context.Context, s *session) error {
	conn, err := s.runner.dialer.Dial(ctx, s.req.Target, s.req.Actor)
	if err != nil {
		return err
	}
	s.conn = conn
	s.info.Fingerprint = conn.Fingerprint
	s.entry.update(func(status *RunStatus) { status.Fingerprint = conn.Fingerprint })
	s.entry.logf("  подключено, ключ хоста %s %s", conn.KeyType, conn.Fingerprint)
	return nil
}

func stepPreflight(ctx context.Context, s *session) error {
	info, priv, err := probe(ctx, s.conn, s.req.Target.Password, s.runner.opts.CommandWait)
	if err != nil {
		return err
	}
	info.Fingerprint = s.info.Fingerprint
	s.info = info
	s.priv = priv
	s.entry.logf("  %s %s, systemd=%t, root=%t, sudo=%t", info.OS, info.Arch, info.Systemd, info.Root, info.Sudo)

	if !info.Systemd {
		return errors.New("на хосте не найден systemd: установка поддерживается только для systemd-хостов")
	}
	if !priv.available() {
		return errors.New("нужен root или sudo: пользователь не может выполнять привилегированные команды")
	}
	if s.req.Action == ActionInstall || s.req.Action == ActionUpgrade {
		if !supportedArch(info.Arch) {
			return fmt.Errorf("архитектура %s не поддерживается: нужен x86_64", info.Arch)
		}
		if s.req.Component == "script_runner" {
			check, checkErr := s.quiet(ctx, "command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1")
			if checkErr != nil || check.Failed() {
				return errors.New("на хосте недоступен Docker, необходимый для script runner")
			}
		}
	}
	return nil
}

func stepUser(ctx context.Context, s *session) error {
	if s.req.Component == "script_runner" {
		return s.mustRun(ctx, "install -d -m 0700 -o root -g root "+shellQuote(ScriptRunnerStateDir))
	}
	if err := s.mustRun(ctx, createUserCommand()); err != nil {
		return err
	}
	return s.mustRun(ctx, fmt.Sprintf("install -d -m 0750 -o %s -g %s %s",
		ServiceUser, ServiceGroup, shellQuote(StateDir)))
}

func stepBinary(ctx context.Context, s *session) error {
	if s.req.Binary.Open == nil {
		return fmt.Errorf("бинарь %s недоступен на сервере epsgen", componentBinaryPath(s.req.Component))
	}
	s.entry.update(func(status *RunStatus) { status.BinarySHA256 = s.req.Binary.SHA256 })

	if s.req.Binary.SHA256 != "" {
		existing, err := s.quiet(ctx, "sha256sum "+shellQuote(componentBinaryPath(s.req.Component))+" 2>/dev/null | cut -d' ' -f1")
		if err == nil && strings.TrimSpace(existing.Stdout) == s.req.Binary.SHA256 {
			s.entry.logf("  на хосте уже лежит тот же бинарь (%s), загрузка не нужна", shortSHA(s.req.Binary.SHA256))
			return errStepSkipped
		}
	}

	source, err := s.req.Binary.Open()
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()

	staging := stagingPath()
	written, err := s.conn.Upload(ctx, staging, source, 0o700)
	if err != nil {
		return err
	}
	defer s.cleanup(ctx, staging)
	s.entry.logf("  загружено %d байт в %s", written, staging)

	if s.req.Binary.SHA256 != "" {
		check, checkErr := s.quiet(ctx, "sha256sum "+shellQuote(staging)+" | cut -d' ' -f1")
		if checkErr != nil {
			return checkErr
		}
		if remote := strings.TrimSpace(check.Stdout); remote != "" && remote != s.req.Binary.SHA256 {
			return fmt.Errorf("контрольная сумма не совпала: ожидали %s, на хосте %s",
				shortSHA(s.req.Binary.SHA256), shortSHA(remote))
		}
	}

	if err := s.mustRun(ctx, installCommand("0755", "root", "root", staging, componentBinaryPath(s.req.Component))); err != nil {
		return err
	}
	s.entry.logf("  установлен %s (%s)", componentBinaryPath(s.req.Component), shortSHA(s.req.Binary.SHA256))
	return nil
}

func stepConfig(ctx context.Context, s *session) error {
	file := config.NodeFile{
		ConsoleURL: s.req.Instance.ConsoleURL,
		TLS: config.ServiceTLSConfig{
			CAFile:   tlsCAPath(s.req.Component),
			CertFile: tlsCertPath(s.req.Component),
			KeyFile:  tlsKeyPath(s.req.Component),
		},
	}
	if s.req.Component == "generator" {
		file.WireInterfaces = s.req.Instance.WireInterfaces
	}
	payload, err := config.RenderNodeFile(file)
	if err != nil {
		return err
	}
	path := configPath(s.req.Component)
	mode := "0640"
	group := ServiceGroup
	if s.req.Component == "script_runner" {
		mode = "0600"
		group = "root"
	}
	if err := s.installFile(ctx, payload, path, mode, "root", group); err != nil {
		return err
	}
	s.entry.logf("  записан %s, консоль %s", path, s.req.Instance.ConsoleURL)
	if len(file.WireInterfaces) > 0 {
		s.entry.logf("  интерфейсы для зеркала: %s", strings.Join(file.WireInterfaces, ", "))
	}
	return nil
}

func stepTLS(ctx context.Context, s *session) error {
	credentials := s.req.Instance.Credentials
	if len(credentials.CA) == 0 || len(credentials.Cert) == 0 || len(credentials.Key) == 0 {
		return errors.New("сертификат агента не выпущен: внутренний CA не настроен на сервере epsgen")
	}
	owner, group := ServiceUser, ServiceGroup
	if s.req.Component == "script_runner" {
		owner, group = "root", "root"
	}
	if err := s.mustRun(ctx, fmt.Sprintf("install -d -m 0700 -o %s -g %s %s", owner, group, shellQuote(tlsDir(s.req.Component)))); err != nil {
		return err
	}
	files := []struct {
		content []byte
		path    string
		mode    string
	}{
		{credentials.CA, tlsCAPath(s.req.Component), "0644"},
		{credentials.Cert, tlsCertPath(s.req.Component), "0644"},
		{credentials.Key, tlsKeyPath(s.req.Component), "0600"},
	}
	for _, file := range files {
		if err := s.installFile(ctx, file.content, file.path, file.mode, owner, group); err != nil {
			return err
		}
	}
	s.entry.logf("  установлен клиентский сертификат %s", tlsCertPath(s.req.Component))
	return nil
}

func stepUnit(ctx context.Context, s *session) error {
	if err := s.installFile(ctx, []byte(componentUnitFile(s.req.Component)), componentUnitPath(s.req.Component), "0644", "root", "root"); err != nil {
		return err
	}
	if err := s.mustRun(ctx, "systemctl daemon-reload"); err != nil {
		return err
	}
	s.entry.logf("  записан %s", componentUnitPath(s.req.Component))
	legacy, err := s.run(ctx, legacyCleanupCommand(s.req.Component))
	if err != nil {
		return err
	}
	for _, instance := range strings.Fields(legacy.Stdout) {
		s.entry.logf("  старый экземпляр %s%s.service остановлен и удалён", unitTemplate(s.req.Component), instance)
	}
	return nil
}

func stepService(ctx context.Context, s *session) error {
	unit := unitName(s.req.Component)
	var command string
	switch s.req.Action {
	case ActionInstall, ActionUpgrade:
		command = "systemctl enable " + shellQuote(unit) + " && systemctl restart " + shellQuote(unit)
	case ActionStart:
		command = "systemctl start " + shellQuote(unit)
	case ActionRestart:
		command = "systemctl restart " + shellQuote(unit)
	case ActionStop:
		command = "systemctl stop " + shellQuote(unit)
	default:
		return fmt.Errorf("неизвестное действие %q", s.req.Action)
	}
	if err := s.mustRun(ctx, command); err != nil {
		s.journal(ctx, unit)
		return err
	}
	if s.req.Action == ActionStop {
		s.entry.logf("  %s остановлен", unit)
		return nil
	}
	if err := s.mustRun(ctx, "systemctl is-active "+shellQuote(unit)); err != nil {
		s.journal(ctx, unit)
		return err
	}
	s.entry.logf("  %s активен", unit)
	return nil
}

func stepHealth(ctx context.Context, s *session) error {
	presence := s.runner.opts.Presence
	if presence == nil {
		return errStepSkipped
	}
	deadline := time.Now().Add(s.runner.opts.HealthWait)
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if presence(s.req.Component, s.req.HostID) {
			s.entry.logf("  сервис подключился к консоли")
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
		if attempt%5 == 0 {
			s.entry.logf("  ждём подключения к %s", s.req.Instance.ConsoleURL)
		}
		if err := sleepCtx(ctx, s.runner.opts.HealthPoll); err != nil {
			return err
		}
	}
	s.journal(ctx, unitName(s.req.Component))
	return fmt.Errorf("сервис не подключился к консоли %s за %s: проверьте, что хост достаёт до неё и что EPSGEN_AGENT_PUBLIC_URL верен",
		s.req.Instance.ConsoleURL, s.runner.opts.HealthWait)
}

func stepRemove(ctx context.Context, s *session) error {
	unit := unitName(s.req.Component)
	if _, err := s.run(ctx, "systemctl disable --now "+shellQuote(unit)+" || true"); err != nil {
		return err
	}
	if _, err := s.run(ctx, legacyCleanupCommand(s.req.Component)); err != nil {
		return err
	}
	if err := s.mustRun(ctx, "rm -rf "+shellQuoteAll(configPath(s.req.Component), componentStateDir(s.req.Component)+"/"+ServiceInstance)); err != nil {
		return err
	}
	s.entry.logf("  %s остановлен, конфиг и сертификат удалены", unit)
	if err := s.mustRun(ctx, "rm -f "+shellQuoteAll(componentBinaryPath(s.req.Component), componentUnitPath(s.req.Component))+
		" && rmdir "+shellQuote(componentConfigDir(s.req.Component))+" 2>/dev/null || true"); err != nil {
		return err
	}
	if err := s.mustRun(ctx, "systemctl daemon-reload"); err != nil {
		return err
	}
	s.entry.logf("  бинарь и systemd-юнит удалены")
	return nil
}

func (s *session) journal(ctx context.Context, unit string) {
	result, err := s.quiet(context.WithoutCancel(ctx),
		"journalctl -u "+shellQuote(unit)+" -n 30 --no-pager 2>/dev/null || true")
	if err != nil {
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(result.Stdout), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		s.entry.logf("  journal| %s", line)
	}
}

func supportedArch(arch string) bool {
	return strings.EqualFold(arch, "x86_64") || strings.EqualFold(arch, "amd64")
}

func actionLabel(action string) string {
	switch action {
	case ActionInstall:
		return "установка"
	case ActionUpgrade:
		return "обновление"
	case ActionStart:
		return "запуск"
	case ActionStop:
		return "остановка"
	case ActionRestart:
		return "перезапуск"
	case ActionUninstall:
		return "удаление"
	}
	return action
}

func shortSHA(value string) string {
	if len(value) > 12 {
		return value[:12]
	}
	return value
}
