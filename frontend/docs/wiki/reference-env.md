---
title: Переменные окружения
group: Справочник
order: 420
summary: Переменные установки и сервисов Eventra со значениями по умолчанию.
---

Переменные живут в `/etc/epsgen/epsgen.env`: часть относится к CLI и Docker Compose, остальные настраивают отдельные сервисы. В эталоне `epsgen.env.default` только переменные, которые обычно правят: `EPSGEN_AUTO_INSTALL`, `POSTGRES_PASSWORD`, `EPSGEN_FRONTEND_BIND`, `EPSGEN_SYSTEM_ADMIN_USER`, `EPSGEN_AGENT_PUBLIC_URL`, `EPSGEN_TLS_SAN`. Остальные действуют со значением из колонки «По умолчанию»; чтобы его поменять, допишите в файл строку `ИМЯ=значение`.

Файл принадлежит хосту: обновление пакета дописывает только новые ключи и не трогает существующие значения, см. [Установка](install.md).

## Инсталлятор и compose

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_ENV` | `/etc/epsgen/epsgen.env` | путь к самому файлу настроек; читается из окружения перед его загрузкой |
| `EPSGEN_HOME` | `/opt/epsgen` | каталог с деревом проекта, монтируется в контейнер только на чтение |
| `EPSGEN_COMPOSE_FILE` | `docker-compose.installer.yml` | compose-файл, с которым работают команды CLI |
| `EPSGEN_AUTO_INSTALL` | `1` | `0` - `dpkg -i` только распакует пакет, `epsgen install` придётся запустить руками |
| `EPSGEN_BUILD_STATE` | `/etc/epsgen/build.state` | файл с отпечатками исходников: по нему `install` решает, какие образы пересобирать |
| `EPSGEN_REBUILD` | `0` | `1` - собрать все образы, не глядя на отпечатки; то же делает `epsgen install --rebuild` |
| `EPSGEN_RELEASE` | содержимое `/opt/epsgen/VERSION` | версионный тег локальных образов; CLI подставляет автоматически |
| `EPSGEN_UPDATE_FEED_URL` | GitHub Releases репозитория | GitHub-совместимый API списка релизов |
| `EPSGEN_UPDATE_CHECK_INTERVAL` | `6h` | интервал фоновой проверки обновлений |
| `EPSGEN_RELEASE_PUBLIC_KEY` | вписывается release pipeline | 32-байтовый Ed25519 public key в hex для проверки подписи |
| `EPSGEN_UPDATE_ALLOW_HTTP` | `0` | `1` разрешает HTTP assets для локальной отладки; для эксплуатации оставьте выключенным |
| `EPSGEN_UPDATER_SOCKET` | `/run/epsgen/updater.sock` | Unix socket host updater |
| `EPSGEN_SNAPSHOT_DIR` | `/var/backups/epsgen/snapshots` | каталог полных snapshot |
| `EPSGEN_FRONTEND_BIND` | `0.0.0.0:443` | адрес и порт, на которых публикуется веб-интерфейс |
| `EPSGEN_BIND` | `127.0.0.1:8080` | адрес и порт API Eventra |
| `POSTGRES_DB` | `epsgen` | имя базы |
| `POSTGRES_USER` | `postgres` | пользователь базы |
| `POSTGRES_PASSWORD` | генерируется при первой установке | пароль базы; при живом томе не меняется |
| `POSTGRES_BIND` | `127.0.0.1:5432` | адрес и порт публикации PostgreSQL |
| `EPSGEN_TLS_AUTO` | `1` | `0` - не выпускать self-signed сертификат при установке, если его нет (для своего сертификата это не нужно: существующие файлы установка не трогает) |
| `EPSGEN_TLS_REGENERATE` | `0` | внутренний флаг `epsgen regen-cert`; вручную не задают |
| `EPSGEN_TLS_DIR` | `/etc/epsgen/certs` | каталог с сертификатом и ключом веб-интерфейса и API |
| `EPSGEN_TLS_COMMON_NAME` | `epsgen.local` | CN самоподписанного сертификата |
| `EPSGEN_TLS_SAN` | `DNS:localhost,IP:127.0.0.1,DNS:epsgen,DNS:epsgen.local` | SAN сертификата: сюда добавляют имена и IP, по которым открывают интерфейс |
| `EPSGEN_MTLS_DIR` | `/etc/epsgen/mtls` | каталог внутреннего PKI служебных сервисов; существующие ключи установка не перезаписывает |
| `EPSGEN_MTLS_CA_FILE` | `/etc/epsgen/mtls/ca.crt` | доверенный внутренний CA для mTLS |
| `EPSGEN_MTLS_CA_KEY_FILE` | `/etc/epsgen/mtls/ca.key` | ключ CA для выпуска сертификатов удалённым сервисам |
| `EPSGEN_MTLS_CLIENT_CERT_FILE` | `/etc/epsgen/mtls/platform.crt` | клиентский сертификат платформы |
| `EPSGEN_MTLS_CLIENT_KEY_FILE` | `/etc/epsgen/mtls/platform.key` | клиентский ключ платформы |
| `EPSGEN_MTLS_GENERATOR_CERT_FILE` | `/etc/epsgen/mtls/generator.crt` | сертификат встроенного генератора; консоль принимает встроенный генератор только с этим сертификатом |
| `EPSGEN_MTLS_GENERATOR_KEY_FILE` | `/etc/epsgen/mtls/generator.key` | ключ встроенного генератора; права `0640`, группа `10001` - пользователь контейнера генератора |
| `EPSGEN_MTLS_SCRIPT_RUNNER_CERT_FILE` | `/etc/epsgen/mtls/script-runner.crt` | сертификат встроенного раннера скриптов; консоль принимает встроенный раннер только с этим сертификатом |
| `EPSGEN_MTLS_SCRIPT_RUNNER_KEY_FILE` | `/etc/epsgen/mtls/script-runner.key` | ключ встроенного раннера скриптов |

Все пути `EPSGEN_MTLS_*_FILE`, которые обрабатывает штатный инсталлятор, должны лежать непосредственно в `EPSGEN_MTLS_DIR`: каталог целиком защищён правами `0700`, а в контейнеры монтируются только нужные конкретному процессу файлы. Ключи - только владельцу (`0600`), кроме ключа генератора: его читает непривилегированный пользователь контейнера. Права выставляет каждый запуск `epsgen install`, в том числе при обновлении пакета.

Сертификат встроенной ноды, выпущенный тем же CA, но не совпадающий с файлом из `EPSGEN_MTLS_GENERATOR_CERT_FILE` или `EPSGEN_MTLS_SCRIPT_RUNNER_CERT_FILE`, консоль отклоняет. Если сертификат перевыпустили вручную, перезапускать консоль не нужно: файл перечитывается при каждом подключении ноды.

## Сервис Eventra

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_DATABASE_URL` | подставляется compose | DSN PostgreSQL; без него разделы с хранением ответят `503` |
| `EPSGEN_LISTEN_ADDR` | `:8080` | адрес прослушивания внутри контейнера |
| `EPSGEN_TLS_CERT_FILE` | `/etc/epsgen/certs/epsgen.crt` | сертификат HTTPS; вместе с ключом включает TLS |
| `EPSGEN_TLS_KEY_FILE` | `/etc/epsgen/certs/epsgen.key` | приватный ключ HTTPS |
| `EPSGEN_SYSTEM_ADMIN_USER` | `admin` | какая учётная запись считается системным администратором |
| `EPSGEN_AUTH_SESSION_TTL` | `12h` | время жизни сессии, формат `time.Duration`: `30m`, `12h`, `24h` |
| `EPSGEN_CORS_ALLOWED_ORIGINS` | `http://localhost:5173,http://localhost:3000` | источники, которым разрешены запросы и WebSocket; нужен, только когда интерфейс открывают не через собственный nginx |
| `EPSGEN_ACCESS_LOG` | `1` | `0` полностью отключает лог HTTP-запросов |
| `EPSGEN_ACCESS_LOG_PROBES` | `0` | `1` добавляет в лог `/healthz` и `/metrics` |
| `EPSGEN_SCHEMA_FILE` | `$EPSGEN_HOME/deploy/postgres/init/001_schema.sql` | какой файл схемы применять при старте |
| `EPSGEN_SCHEMA_FORCE_APPLY` | `0` | `1` принудительно применяет схему при каждом старте |
| `EPSGEN_CHAT_ATTACHMENTS_DIR` | `$EPSGEN_STATE_DIR/chat-attachments` | каталог файлового хранилища вложений [чата](chat.md#вложения); создаётся с правами `0700`, файлы - `0600` |

## Ключ шифрования

Читается по порядку: первая заполненная переменная выигрывает.

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_SECRET_KEY` | генерируется при первой установке | 32 байта в hex или base64 |
| `EPSGEN_SECRET_KEY_FILE` | - | путь к готовому файлу ключа |
| `EPSGEN_STATE_DIR` | `/var/lib/epsgen` | каталог, в котором ищется `secret.key` |

Подробности - в разделе [Шифрование](encryption.md).

## Генератор

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_GENERATOR_CONSOLE_URL` | `https://epsgen:8443` в compose | адрес [канала связи с нодами](#канал-связи-с-нодами) консоли; генератор сам подключается к нему своим mTLS-сертификатом. Без него генератор не стартует |
| `EPSGEN_GENERATOR_BINARY` | `/usr/lib/epsgen/epsgen-generator` | бинарь для установки на [управляемые хосты](executors.md) |
| `EPSGEN_GENERATOR_GOGC` | `400`, если известен потолок памяти | цель сборщика мусора в процессе генератора: чем выше, тем реже GC и больше память. Значение по умолчанию применяется только при известном потолке - лимите памяти контейнера или заданном `GOMEMLIMIT`; без потолка генератор оставляет значение Go (`100`). Явно заданное значение применяется всегда. `-1` отключает подмену |
| `EPSGEN_DIAGNOSTICS_BIND` | `127.0.0.1:6060` в compose | локальный незашифрованный listener для container healthcheck; принимается только числовой loopback-адрес и наружу не публикуется |
| `EPSGEN_GENERATOR_DEBUG` | `true` только в dev compose | включает Go pprof на локальном diagnostics-listener; в штатной установке выключен |
| `GOMEMLIMIT` | 80 % лимита памяти контейнера | мягкий потолок памяти процесса; генератор выводит его из cgroup-лимита контейнера, если переменная не задана явно. Без потолка процесс может вырасти до лимита docker-хоста и получить `137` от OOM-killer |
| `EPSGEN_GENERATOR_TLS_CA_FILE` | - | внутренний CA, которым генератор проверяет сертификат консоли |
| `EPSGEN_GENERATOR_TLS_CERT_FILE` | - | сертификат, которым генератор представляется консоли |
| `EPSGEN_GENERATOR_TLS_KEY_FILE` | - | ключ этого сертификата |

В dev compose pprof доступен только изнутри контейнера. Сгруппированный список горутин:

```bash
docker exec epsgen-generator wget -qO- 'http://127.0.0.1:6060/debug/pprof/goroutine?debug=1'
```

Для полного стека каждой горутины замените `debug=1` на `debug=2`. Горутинные профили генерации помечены `assignment_id` и `assignment_name`, поэтому параллельные задачи различимы в одном снимке. Для сравнения снимите профиль без задач, после запуска первой и после запуска второй задачи. В installer compose pprof не регистрируется, а diagnostics-listener отдаёт только `/healthz`.

## Канал связи с нодами

Генератор и раннер скриптов сами подключаются к консоли и держат одно постоянное WebSocket-соединение: по нему идут команды, аренда, телеметрия, файлы и логи скриптов, терминал. Портов на хостах сервисы не слушают.

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_AGENT_BIND` | `0.0.0.0:8443` в compose | адрес, на котором консоль принимает подключения нод. Пусто - канал выключен, а генерация идёт внутри процесса консоли (так работает запуск без compose). Нужен внутренний CA (`EPSGEN_MTLS_CA_FILE` и `EPSGEN_MTLS_CA_KEY_FILE`): серверный сертификат консоль выпускает себе сама при старте |
| `EPSGEN_AGENT_PUBLISH` | `0.0.0.0:8443` | адрес и порт на хосте, на которые compose публикует канал |
| `EPSGEN_AGENT_PUBLIC_URL` | `https://<IP хоста>:8443`, выставляет `epsgen install` | адрес канала для сервисов на других хостах: записывается в их конфиг при установке. Без него установка сервиса на хост не запускается |
| `EPSGEN_AGENT_ADDRESSES` | пусто | дополнительные DNS-имена и IP через запятую, которые попадут в сертификат канала. Всегда добавляются хост из `EPSGEN_AGENT_PUBLIC_URL`, `epsgen`, `localhost`, `127.0.0.1` и имя хоста консоли |

Нода предъявляет сертификат внутреннего CA с именем `epsgen-generator` / `epsgen-script-runner` (встроенные) или с суффиксом `-<id>` (хост из «Сервисов»). Консоль принимает хост, только пока его сервис установлен или устанавливается, и только с последним выданным ему сертификатом.

## Раннер скриптов

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_SCRIPT_RUNNER_CONSOLE_URL` | `https://epsgen:8443` в compose | адрес [канала связи с нодами](#канал-связи-с-нодами) консоли: по нему идут запуск, файлы, лог и терминал скриптов. Без него раннер не стартует |
| `EPSGEN_SCRIPT_RUNNER_BINARY` | `/usr/lib/epsgen/epsgen-script-runner` | бинарь для установки на [управляемые хосты](executors.md) |
| `EPSGEN_SCRIPT_RUNNER_TIMEOUT` | `30s` | таймаут запроса к раннеру |
| `EPSGEN_SCRIPT_RUNNER_TLS_CA_FILE` | - | CA, которому доверяет сам script runner при проверке клиентского сертификата |
| `EPSGEN_SCRIPT_RUNNER_TLS_CERT_FILE` | - | серверный сертификат script runner |
| `EPSGEN_SCRIPT_RUNNER_TLS_KEY_FILE` | - | серверный ключ script runner |

## SSH

Эти переменные задают только стартовые значения. После первого сохранения на странице [Настройки платформы](settings.md) используются значения из интерфейса, и правка `epsgen.env` уже ни на что не влияет.

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `EPSGEN_SSH_CONNECT_TIMEOUT` | `10s` | таймаут установки соединения |
| `EPSGEN_SSH_IDLE_TIMEOUT` | `30m` | простой, после которого сессия закрывается |
| `EPSGEN_SSH_MAX_SESSIONS_PER_USER` | `10` | сколько одновременных сессий разрешено пользователю |
| `EPSGEN_SSH_MAX_UPLOAD_BYTES` | `0` | предел размера загружаемого файла; `0` - без ограничения |
