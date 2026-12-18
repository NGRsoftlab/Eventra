---
title: Команды Eventra
group: Справочник
order: 410
summary: CLI на хосте инсталляции: install, update, snapshot, restore, status, logs, backup и purge.
---

Пакет кладёт обёртку в `/usr/local/bin/epsgen`. Она читает `/etc/epsgen/epsgen.env` и работает через `docker compose` с файлом `$EPSGEN_HOME/$EPSGEN_COMPOSE_FILE`. Systemd unit'а нет: жизненным циклом управляют эти команды.

Почти все команды требуют доступа к Docker, то есть root или пользователя в группе `docker`; `purge` работает только от root.

```bash
epsgen <команда>
```

| Команда | Что делает |
| --- | --- |
| `install [--rebuild]` | обновляет изменившиеся компоненты, генерирует недостающие секреты и сертификаты, запускает сервисы, обновляет схему базы и печатает URL интерфейса |
| `status` (`ps`) | показывает состояние контейнеров |
| `logs [сервис]` | следит за логами всех сервисов или одного: `epsgen`, `epsgen-generator`, `frontend`, `postgres` |
| `down` | останавливает и удаляет контейнеры, сохраняя тома и настройки |
| `regen-cert` | перевыпускает self-signed сертификат по текущему `EPSGEN_TLS_SAN` и перезапускает сервис Eventra и frontend |
| `backup_db [-o ФАЙЛ\|КАТАЛОГ]` | снимает дамп базы в сжатый custom-формат `pg_dump` |
| `restore_db [-y] ФАЙЛ` | восстанавливает базу из такого дампа, временно останавливая зависящие от неё сервисы |
| `update check [ВЕРСИЯ]` | получает последний или выбранный стабильный релиз через host updater |
| `update apply [-y] [ВЕРСИЯ]` | проверяет подпись, создаёт полный snapshot и устанавливает релиз |
| `update status` | показывает сохранённое состояние последней операции обновления/отката |
| `snapshot create [--reason ПРИЧИНА]` | сохраняет базу, пакетные файлы, конфигурацию, state и образы |
| `snapshot list` | перечисляет полные snapshot и их размер |
| `snapshot verify ID` | проверяет SHA-256 файлов и читаемость дампа |
| `restore [-y] ID` | через host updater восстанавливает всю установку из snapshot |
| `purge [-y]` | останавливает всё и удаляет контейнеры, локальные образы, тома, сертификаты, задание бэкапа, `/opt/epsgen` и `/etc/epsgen` |
| `help` | краткая справка (то же, что запуск без аргументов) |

## install

```bash
sudo epsgen install
sudo epsgen install --rebuild
```

Идемпотентна: её можно запускать сколько угодно раз. Существующие ключ шифрования, пароль базы, токены, веб-сертификат, внутренний CA, mTLS-ключи и учётная запись администратора не перезаписываются. Пошаговый разбор - в разделе [Установка](install.md#установка-из-debian-пакета).

Образы пересобираются выборочно: неизменившиеся компоненты остаются запущенными, а в выводе появляется `sources unchanged, keeping <образ>`. Поэтому обновление одного интерфейса не прерывает работу остальных сервисов.

Флаг `--rebuild` (или `EPSGEN_REBUILD=1`) собирает все образы принудительно, игнорируя отпечатки. Он нужен, когда образ разошёлся с исходниками помимо файлов: например, обновилась база `alpine` или образ правили руками.

Запускать `install` нужно после любой правки `/etc/epsgen/epsgen.env`: compose перечитывает файл только при запуске контейнеров. Отпечатки на это не влияют - образы не пересобираются, но контейнеры с изменившимися переменными пересоздаются.

## logs

```bash
sudo epsgen logs
sudo epsgen logs epsgen
sudo epsgen logs epsgen-generator
sudo epsgen logs frontend
sudo epsgen logs postgres
```

Команда выводит логи в режиме следования (`-f`). Префиксы строк разобраны в разделе [Эксплуатация](operations.md#логи-сервиса-eventra).

## backup_db

```bash
sudo epsgen backup_db
sudo epsgen backup_db -o /var/backups/epsgen/epsgen.dump
```

Без `-o` файл называется `epsgen-YYYYmmdd-HHMMSS.dump` и создаётся в текущем каталоге. В `-o` можно передать и каталог (`-o /var/backups/epsgen/`) - тогда имя файла будет тем же автоматическим. Относительные пути считаются от каталога, из которого запущена команда. Формат - `pg_dump --format=custom --compress=9 --no-owner --no-acl`.

Дамп содержит только базу. Вместе с ним нужно сохранить `/etc/epsgen/epsgen.env`: без `EPSGEN_SECRET_KEY` зашифрованные поля не открыть, без `POSTGRES_PASSWORD` не подключиться к восстановленной базе.

Эту же команду каждую ночь дёргает задание cron, которое заводит установка пакета, - см. [Ежедневный бэкап по расписанию](operations.md#ежедневный-бэкап-по-расписанию).

## restore_db

```bash
sudo epsgen restore_db /var/backups/epsgen/epsgen-20260902-033000.dump
sudo epsgen restore_db -y /root/epsgen.dump
```

Заливает дамп, снятый `backup_db`, обратно в базу стенда. На время восстановления команда останавливает зависящие от базы сервисы, а после завершения возвращает в работу те, которые были запущены до этого.

Восстановление идёт одной транзакцией: при любой ошибке база остаётся ровно в том состоянии, в каком была, команда завершается с кодом `1`. Текущие данные при успешном восстановлении затираются полностью.

Без `-y` команда спрашивает подтверждение; в неинтерактивном запуске (cron, CI) без `-y` она откажется работать. Ключ шифрования в дамп не входит: если восстанавливаете на другой хост, положите туда `EPSGEN_SECRET_KEY` из старого `/etc/epsgen/epsgen.env`, иначе часть полей не прочитается, см. [Шифрование](encryption.md).

## update

```bash
sudo epsgen update check
sudo epsgen update check v1.0.2
sudo epsgen update apply v1.0.2
sudo epsgen update status
```

`apply` сначала скачивает manifest и подпись, затем пакет. Без корректной Ed25519-подписи и совпадающего SHA-256 установка не начинается. До распаковки создаётся полный snapshot. Во время health-check frontend остановлен; при сбое запускается автоматический откат. Без `-y` команда спрашивает подтверждение.

Команды обращаются к `/usr/lib/epsgen/epsgen-updater` через `/run/epsgen/updater.sock`. Служба работает от root и не принимает произвольные команды или пути. Её состояние и журнал находятся в `/var/lib/epsgen/update/status.json` и `operation.log`.

## snapshot и restore

```bash
sudo epsgen snapshot create
sudo epsgen snapshot list
sudo epsgen snapshot verify SNAPSHOT_ID
sudo epsgen restore SNAPSHOT_ID
```

Полный snapshot содержит базу, дерево `/opt/epsgen`, `/etc/epsgen`, CLI, state и сохранённые Docker-образы. Он включает секреты и доступен только root. `restore` создаёт защитный snapshot, восстанавливает дамп в чистую временную базу и запускает прежние версионные образы. `snapshot prune-daily [ДНЕЙ]` удаляет только ежедневные snapshot старше заданного срока (по умолчанию семь дней) и вызывается из cron. Подробнее — [Эксплуатация](operations.md#полные-snapshot-и-откат-версии).

## purge

```bash
sudo epsgen purge
sudo epsgen purge -y
```

Удаляет **всё**, включая том с базой, сертификаты и задание cron `/etc/cron.d/epsgen-backup`. Без `-y` спрашивает подтверждение. Дампы и полные snapshot в `/var/backups/epsgen`, а также CLI `/usr/local/bin/epsgen` сохраняются - удалить пакет целиком можно через `dpkg --purge epsgen`.

Перед purge снимите дамп: восстановить данные после него нечем.

## Ручные команды compose

Если нужен доступ к сервисам напрямую, CLI - это тонкая обёртка над compose, и то же самое делается вручную:

```bash
sudo env EPSGEN_RELEASE="$(cat /opt/epsgen/VERSION)" docker compose --env-file /etc/epsgen/epsgen.env -f /opt/epsgen/docker-compose.installer.yml up -d
```

```bash
sudo env EPSGEN_RELEASE="$(cat /opt/epsgen/VERSION)" docker compose --env-file /etc/epsgen/epsgen.env -f /opt/epsgen/docker-compose.installer.yml down
```
