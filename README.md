# Eventra

**Платформа для проверки SIEM, коллекторов и сенсоров анализа трафика: от одного реалистичного события до распределённой нагрузки с нескольких хостов.**

Eventra помогает ответить на практические вопросы: доходят ли события до ресивера, срабатывает ли правило корреляции, видит ли сенсор нужную сессию и где стенд перестаёт держать нагрузку. Шаблоны, сценарии, запуск, живой мониторинг и история результатов собраны в одном веб-интерфейсе.

[Возможности](#возможности) · [Быстрый старт](#быстрый-старт) · [Архитектура](#как-это-работает) · [Документация](#документация)

## Что можно проверить

- **Приём и обработку событий** - отправляйте потоки в коллекторы логов, Kafka, HTTP API и базы данных, сравнивайте фактический EPS с планом и отслеживайте ошибки и потери.
- **Правила корреляции SIEM** - проигрывайте одиночные события, серии и цепочки с общим пользователем, хостом или IP-адресом, затем сохраняйте вердикт по каждому прогону.
- **Детекты сенсоров анализа трафика** - создавайте синтетические TCP-, UDP- и ICMP-сессии с реалистичным прикладным обменом и передавайте их сенсору через SPAN/TAP.
- **Пропускную способность сенсора** - подавайте кадры с заданным темпом и профилем IMIX, fixed, SYN или ICMP, чтобы найти предел обработки и точку появления потерь.
- **Регрессии после изменений** - сравнивайте историю запусков по скорости, доставке, ошибкам, потерям и SLA.

## Возможности

- **События под ваш стенд.** Готовые и пользовательские плейсхолдеры, шаблоны и группы событий, локальные переопределения полей, предпросмотр и пробная отправка одного события. Для каждого источника задаются свои EPS, получатель и параметры подключения.
- **Восемь протоколов доставки.** `syslog`, `raw`, `beats`, `netflow`, `http`, `kafka`, `jdbc` и `snmptrap`; UDP, TCP и TLS там, где это поддерживает протокол, собственные CA и клиентские сертификаты для защищённых подключений.
- **Распределённая генерация.** Запуск на встроенном генераторе, одном управляемом хосте или сразу на нескольких. Общий EPS автоматически распределяется между хостами, а при отказе или обслуживании генератора нагрузка перераспределяется между оставшимися без ручного пересчёта.
- **Гибкие сценарии нагрузки.** Несколько источников в одной задаче, дробный EPS, ограничение по времени или числу событий, расписание по времени суток, папки и массовый запуск, автоматическая оценка результата по SLA.
- **Сценарии корреляции.** До 50 шагов с событиями, интервалами и паузами; переменные вычисляются один раз на повтор и связывают всю цепочку. Предпросмотр показывает события до отправки, история сохраняет фактический прогон и вердикт оператора.
- **Трафик на уровне сетевой карты.** Сценарии с диалектами HTTP/2, SMTP, DNS, TLS, SSH, QUIC, MQTT, FTP, SIP, LDAP, SMB2 и другими протоколами. Импорт сессий из PCAP/PCAPNG ускоряет подготовку, а экспорт PCAP позволяет проверить результат в Wireshark до запуска.
- **Живая наблюдаемость.** Дашборд «план против факта», качество трафика, топ задач и ошибок, нагрузка по хостам, журнал размещения шардов, метрики Prometheus и готовый дашборд Grafana.
- **Инструменты для всего цикла проверки.** Python-скрипты в изолированных контейнерах, HTTP-клиент Getman с коллекциями и импортом Postman, SSH-терминал и файловый менеджер, запуск пайплайнов GitLab и встроенный чат.
- **ИИ-ассистент через MCP.** Claude, Cursor и другие MCP-клиенты могут работать с шаблонами, плейсхолдерами и задачами, делать предпросмотр, отправлять события и управлять запусками от имени пользователя и с его правами.
- **Управление доступом и защита данных.** Локальные и доменные учётные записи через LDAP/AD, шесть ролей, аудит действий, HTTPS для интерфейса, mTLS для служебного контура и шифрование сохранённых секретов и пользовательских данных.

## Как это работает

Основной сервис Eventra управляет конфигурацией, пользователями, API и оркестрацией. Генерация вынесена в отдельные исполнители: встроенный `epsgen-generator` работает рядом с платформой, а дополнительные генераторы устанавливаются на Linux-хосты по SSH. Для Python-скриптов предусмотрен отдельный `epsgen-script-runner`.

```mermaid
flowchart LR
    subgraph CLIENTS["Пользователи и автоматизация"]
        UI["Браузер<br/>Vue 3 SPA"]
        API["API и Swagger"]
        MCP["ИИ-ассистенты<br/>MCP"]
    end

    FE["frontend · nginx<br/>HTTPS :443"]
    CORE["Eventra · Go 1.27<br/>API · роли · аудит · оркестрация"]
    DB[("PostgreSQL 16")]

    subgraph NODES["Исполнители"]
        GEN["Встроенный и удалённые<br/>epsgen-generator"]
        RUN["epsgen-script-runner<br/>Python в контейнерах"]
    end

    RC["Ресиверы<br/>syslog · raw · beats · netflow<br/>http · kafka · jdbc · snmptrap"]
    SENSOR["Сенсоры<br/>SPAN / TAP"]
    OBS["Prometheus → Grafana"]

    UI --> FE
    API --> FE
    MCP -->|"Streamable HTTP + token"| FE
    FE -->|"HTTPS · API · WebSocket"| CORE
    CORE --> DB
    GEN <-->|"Исходящий mTLS-канал :8443<br/>команды · аренды · телеметрия"| CORE
    RUN <-->|"Исходящий mTLS-канал :8443"| CORE
    GEN -->|"События"| RC
    GEN -->|"Кадры Ethernet"| SENSOR
    CORE -->|"/metrics"| OBS
```

Стандартная инсталляция поднимает пять контейнеров через Docker Compose: `postgres`, `epsgen`, `epsgen-generator`, `epsgen-script-runner` и `frontend`. Внешние генераторы и раннеры сами подключаются к консоли по mTLS и не слушают входящие порты. Один канал переносит команды, аренды, телеметрию, файлы и логи скриптов.

В браузере состояние задач, уведомления и присутствие пользователей обновляются по WebSocket; при обрыве соединения интерфейс временно переключается на опрос API. Генератор автоматически подбирает число воркеров, поддерживает плавный старт и меняет темп работающих шардов без перезапуска. Аренда останавливает нагрузку, если связь с платформой потеряна дольше заданного срока.

Технологии: Go 1.27, Vue 3, TypeScript, Vite, PostgreSQL 16, Docker Compose.

## Быстрый старт

Для установки нужны Linux x86_64, Docker Engine 20.10+ и Docker Compose plugin. Практический минимум для небольшого стенда - 2 CPU, 4 GB RAM и 20 GB свободного диска.

```bash
sudo dpkg -i epsgen_<version>_amd64.deb
```

`postinst` автоматически запускает `epsgen install`: создаёт ключи и сертификаты, генерирует пароль PostgreSQL, собирает изменившиеся образы и поднимает сервисы. Если автоматическая установка не завершилась, устраните указанную причину и повторите `sudo epsgen install`.

Откройте `https://<host>/` и войдите как `admin / epsgen`. **Сразу смените пароль** в разделе «Профиль → Сменить пароль». Первая задача с шаблоном, предпросмотром, пробной отправкой и разбором результата описана в [быстром старте](frontend/docs/wiki/quickstart.md).

Для локальной разработки с Vite и горячей перезагрузкой:

```bash
docker compose -f docker-compose.dev.yml up -d --build epsgen
docker compose -f docker-compose.dev.yml --profile dev up -d --build --no-deps frontend-dev
```

## Документация

Полное руководство администратора и оператора живёт в `frontend/docs/wiki/` и собирается прямо в интерфейс: пункт **Документация** в боковом меню или кнопка со знаком вопроса в шапке. Раздел доступен всем, кто вошёл, независимо от ролей.

| Раздел | Страницы |
| --- | --- |
| Начало | [Что такое Eventra](frontend/docs/wiki/index.md), [Быстрый старт](frontend/docs/wiki/quickstart.md) |
| Отправка событий | [Обзор](frontend/docs/wiki/overview.md), [Нагрузка](frontend/docs/wiki/load-jobs.md), [Проверка корреляции](frontend/docs/wiki/correlation.md), [Трафик для сенсоров](frontend/docs/wiki/traffic.md), [Нагрузка на интерфейс](frontend/docs/wiki/traffic-load.md), [Протоколы отправки](frontend/docs/wiki/protocols.md), [Шаблоны](frontend/docs/wiki/templates.md), [Плейсхолдеры](frontend/docs/wiki/placeholders.md), [Переопределения полей](frontend/docs/wiki/overrides.md) |
| Инструменты | [Скрипты](frontend/docs/wiki/scripts.md), [Getman](frontend/docs/wiki/getman.md), [SSH](frontend/docs/wiki/ssh.md), [GitLab](frontend/docs/wiki/gitlab.md), [ИИ-ассистент (MCP)](frontend/docs/wiki/mcp.md), [Чат](frontend/docs/wiki/chat.md), [Профиль](frontend/docs/wiki/profile.md) |
| Администрирование | [Установка](frontend/docs/wiki/install.md), [Шифрование](frontend/docs/wiki/encryption.md), [Эксплуатация](frontend/docs/wiki/operations.md), [Пользователи и роли](frontend/docs/wiki/users-roles.md), [Управляемые хосты](frontend/docs/wiki/executors.md), [Размещение нагрузки](frontend/docs/wiki/placement.md), [Настройки платформы](frontend/docs/wiki/settings.md), [Аудит](frontend/docs/wiki/audit.md) |
| Справочник | [Команды Eventra](frontend/docs/wiki/reference-cli.md), [Переменные окружения](frontend/docs/wiki/reference-env.md), [Роли и доступ](frontend/docs/wiki/reference-roles.md), [Метрики Prometheus](frontend/docs/wiki/reference-metrics.md), [Словарь терминов](frontend/docs/wiki/glossary.md) |

### Как править документацию

Одна страница - один markdown-файл в `frontend/docs/wiki/` с фронтматтером:

```text
---
title: Установка
group: Администрирование
order: 310
summary: Одна строка, которая видна под заголовком и в результатах поиска.
---
```

Правила простые:

- `group` собирает страницы в раздел бокового меню, `order` задаёт порядок страниц и разделов;
- заголовок страницы берётся из `title`, поэтому в тексте начинайте с `##`;
- ссылки между страницами пишутся как `[текст](install.md#якорь)` - плагин превращает их в переходы внутри интерфейса;
- якоря получаются из заголовков: строчные буквы, пробелы заменены дефисами.

Сборка живёт в `frontend/plugins/wiki.ts`: vite-плагин читает каталог, рендерит markdown в HTML через `markdown-it` (только `devDependencies` - в рантайм-бандл парсер не попадает), собирает оглавление и поисковый индекс и отдаёт всё модулем `virtual:wiki`. Страница `frontend/src/pages/docs/DocsPage.vue` грузится отдельным чанком, поэтому вес основного бандла не меняется.

При `npm run dev` правки markdown подхватываются сразу. Каталог лежит внутри `frontend/`, потому что контекст сборки образа фронтенда - именно этот каталог.

Внешние контракты (пути API, поля JSON, коды ошибок) документированы в справочнике: меняя их, поправьте и соответствующую страницу.

## Разработка

Документация выше - про эксплуатацию. Этот раздел для тех, кто дописывает Eventra: как устроен код и по каким правилам в него добавляют новое, чтобы правка легла в ту же структуру, а не рядом с ней.

### Архитектура: ports & adapters

```
internal/domain/<модуль>/       сущности, правила, ошибки, интерфейсы портов
internal/usecase/<модуль>/      интеракторы: вся бизнес-логика
internal/adapter/http/<модуль>/ роуты, DTO, мапперы
internal/adapter/postgres/<мод>/ SQL, шифрование колонок
internal/app/                   композиционный корень: сборка и роутер
```

Зависимости идут **только внутрь**: adapter → usecase → domain. Домен не знает ни про HTTP, ни про базу; usecase не знает, откуда пришёл вызов и куда лягут данные. Компилятор этого не проверяет, поэтому смотрите глазами перед коммитом:

- `internal/domain` не импортирует `net/http`, `database/sql`, `internal/adapter`, `internal/usecase`;
- `internal/usecase` не импортирует `net/http`, `database/sql`, `internal/adapter`;
- `internal/adapter/http` не импортирует `internal/adapter/postgres`;
- `internal/app` импортируется только из `cmd/epsgen`.

**Порты объявляет потребитель.** Интерфейс `Repository` живёт в `internal/domain/<модуль>/ports.go`, а не рядом с реализацией: это нужно интерактору, значит это его требование к миру, а не свойство Postgres. Usecase принимает интерфейсы, конкретные адаптеры подставляет `app.New`.

Такая раскладка появилась не из любви к схемам: раньше весь API был одним пакетом, и любая правка в SQL тянула за собой хендлеры. Сейчас модуль можно переписать целиком, не выходя за три его каталога.

### Технические пакеты

Кроме модулей в `internal` лежат чистые технические библиотеки:

Среди них `executor`, `orchestrator`, `render`, `protocol`, `node`, `uplink`, `hostmetrics`, `sshclient`, `gitlab`, `httpclient`, `scriptrunner`, `playbook`, `servicepki`, `servicetls`, `secrets`, `config`, `cleanup`, `imaging`, `filekind`, `attachmentstore`, `logbuf`, `safego`.

Это shared kernel: домену разрешено использовать их типы напрямую (`executor.Config`, `render.CompiledOverrides`, `sshclient.Target`), дублировать их своими структурами не нужно. Всё остальное к домену приходит только через порты.

### Новый модуль: порядок действий

1. `internal/domain/<мод>/<мод>.go` - сущности, конструкторы с валидацией (`New...`), типизированные ошибки.
2. `internal/domain/<мод>/ports.go` - `Repository` и прочие интерфейсы, которые нужны интерактору.
3. `internal/usecase/<мод>/service.go` - `New(repo, ..., Options{}) *Service`; методы возвращают доменные типы и доменные ошибки.
4. `internal/adapter/postgres/<мод>/repository.go` - `NewRepository(db *sql.DB[, cipher Cipher]) *Repository`.
5. `internal/adapter/http/<мод>/handler.go` и `dto.go` - `NewHandler(service Service) *Handler` и `Register(mux *http.ServeMux)`.
6. Проводка в `internal/app/app.go`, регистрация в `internal/app/router.go`.
7. Тесты: usecase на фейках плюс интеграционный тест репозитория.

### Ошибки

Единственный способ сообщить о проблеме - `*domain.Error` из `internal/domain/errors.go`. HTTP-статус выводится из `Kind`, руками статусы в хендлерах не расставляем:

| Kind | Статус |
| --- | --- |
| `KindInvalid` | 400 |
| `KindUnauthorized` | 401 |
| `KindForbidden` | 403 |
| `KindNotFound` | 404 |
| `KindConflict` | 409 |
| `KindRateLimited` | 429 |
| `KindInternal` | 500 |
| `KindUpstream` | 502 |
| `KindUnavailable` | 503 |

Готовые конструкторы: `domain.Invalid(format, args...)`, `domain.Internal(err)`, `domain.New(kind, code, message)`, `domain.Wrap(...)`. Сентинелы: `domain.ErrNotFound`, `ErrAlreadyExists`, `ErrForbidden`, `ErrUnauthorized`, `ErrUnavailable`.

Доменные ошибки модуля объявляйте пакетными переменными рядом с сущностями (`ErrNotConfigured`, `NameConflict(name)`), чтобы `code` в JSON был стабильным: на него завязан фронтенд. `domain.KindOf(err)` даёт вид ошибки, `errors.Is` работает по паре Kind+Code.

### HTTP-адаптер

- Роутинг: `mux.HandleFunc("GET /api/things/{id}", h.get)` - метод прямо в паттерне, `net/http` из Go 1.22.
- Ответы: `httpx.WriteJSON(w, status, body)`. Ошибки - **только** `httpx.Write(w, err)`: он сам разложит `*domain.Error` в статус и `{"error":{"code","message"}}`.
- Разбор: `httpx.DecodeJSON`, `httpx.PathInt64`, `httpx.QueryInt/QueryInt64/QueryBool/QueryPage`, `httpx.ClientAddress`.
- Тело запроса ограничивайте `http.MaxBytesReader`, а предел держите константой в домене модуля (`domaingitlab.MaxRequestBytes`, `domainssh.MaxHostBytes`, `domainhttp.MaxProfileBytes`).
- DTO - отдельные структуры с json-тегами в `dto.go`. Доменные структуры наружу не отдаём.
- Кто пользователь - из контекста: `identity.ActorFrom(ctx)` / `identity.UserFrom(ctx)`. Аутентификацию делает `middleware.Auth`, в хендлерах её не повторяем.
- Публичные пути перечислены в `authhttp.PublicPath`, карта прав - в `internal/domain/auth/policy.go`. Новый раздел, доступный не всем, надо завести **в обоих местах**: в `policy.go` на бэкенде и в `roleViews` во `frontend/src/app/state/lib/view.ts`, иначе вкладка будет видна, а API ответит `403`.

### Postgres-адаптер

Каждый метод, который трогает `r.db`, начинается с охраны - иначе без базы процесс падает по nil pointer:

```go
func (r *Repository) List(ctx context.Context) ([]domainthing.Thing, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	...
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}
```

Там, где нужны ещё и ключи шифрования, охрана экспортируется как `Ready() error` и входит в порт (см. `chat`, `httpclient`, `ssh`).

Остальные правила:

- Ошибки базы заворачивайте: `domain.Internal(err)`, `sql.ErrNoRows` → `domain.ErrNotFound`, код `pq` `23505` → `domain.ErrAlreadyExists`, `23503` → `domain.ErrNotFound`.
- Шифрование персональных данных живёт здесь же, через интерфейс `Cipher` (`Seal`/`Open`), который в проде удовлетворяет `*secrets.Keyring`. Секреты наружу не возвращаем - только флаги вида `HasSecret`.
- Данные, привязанные к пользователю, всегда фильтруются по `owner_user_id` прямо в SQL, а не после выборки.
- Схема - `deploy/postgres/init/001_schema.sql`, идемпотентная (`CREATE TABLE IF NOT EXISTS`). Новые таблицы добавляйте туда же: миграции применяются на старте, см. [Применение схемы БД](frontend/docs/wiki/install.md#применение-схемы-бд).

### Тесты

- Usecase - на фейках в памяти, без базы и без HTTP.
- HTTP-хендлеры - через `httptest` против стаба интерфейса `Service`.
- Репозитории - интеграционно, через `internal/adapter/postgres/pgtest`: `pgtest.DB(t)`, `pgtest.Truncate(t, db, ...)`, `pgtest.User(t, db, name)`, `pgtest.PlainCipher{}`. Без `EPSGEN_TEST_DATABASE_URL` такой тест пропускает себя сам.
- Тесты базы делят одну базу, поэтому гонять их только последовательно:

  ```bash
  EPSGEN_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/epsgen_test go test ./... -p 1
  ```

- Приложение обязано подниматься без базы - это стережёт `TestAppSurvivesWithoutDatabase` в `internal/app`. Если новый модуль ломает старт при пустом DSN, значит забыли охрану `ready()`.
- Не завязывайте тесты на `time.Sleep` там, где можно дождаться события.

### Метрики

Метрики сгруппированы по единице наблюдения:

- `epsgen_runtime_*` - состояние инсталляции: число задач, суммарный плановый и фактический EPS, воркеры и очереди;
- `epsgen_reservation_*` с меткой `reservation_id` - генерация по шардам: сколько сгенерировано, отправлено и потеряно, ошибки по причинам, глубина очереди, adaptive pace scale, число send lanes и латентность отправки;
- `epsgen_executor_*` с меткой `executor_id` - нагрузка хостов: ЦПУ, ОЗУ, swap, диск, load average, аптайм и ресурсы процесса генератора. `executor_id=0` - встроенный executor на хосте Eventra.

Готовый дашборд Grafana лежит в `deploy/grafana/epsgen-generation.json`. Джойны с человекочитаемыми именами выглядят так:

```promql
epsgen_reservation_sent_total
  * on(reservation_id) group_left(reservation_name, target) epsgen_reservation_info

epsgen_executor_cpu_usage_ratio
  * on(executor_id) group_left(executor_name) epsgen_executor_info
```

Метрики хоста доезжают до `/metrics` тем же путём, что и в UI: executor кладёт снимок в телеметрию, Eventra забирает последний из потока. Executor, который молчит или не установлен, отдаёт `epsgen_executor_up 0` и не пишет остальных гаугов - в графиках он не рисует ложный ноль, а просто отсутствует. Проверить возраст данных можно по `epsgen_executor_metrics_age_seconds`.

`/metrics` открыт без авторизации, и метки `hostname`, `kernel`, `distribution` показывают, что стоит на хостах. Это тот же уровень раскрытия, что и имена задач с адресами ресиверов в `epsgen_reservation_info`; если такой сборщик метрик стоит в менее доверенной сети, метки режутся на стороне Prometheus через `metric_relabel_configs`.


### Проверка перед коммитом

```bash
gofmt -l internal cmd && go build ./... && go vet ./... && go test ./...
```

Если менялись хендлеры или DTO - перегенерировать swagger:

```bash
go run github.com/swaggo/swag/cmd/swag init -g cmd/epsgen/main.go --parseInternal --outputTypes go -o docs
```

`/swagger/` отдаётся из `docs/docs.go`, поэтому генерируем только его: `swagger.json` и `swagger.yaml` никем не читались и удалены.

Фронтенд проверяется своим набором:

```bash
npm --prefix frontend run test
npm --prefix frontend run build
```

`test` запускает `vue-tsc --noEmit`, `build` повторяет проверку типов и собирает production-бандл. Форматирование - `npm --prefix frontend run format`.
