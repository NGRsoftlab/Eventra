---
title: Аудит
group: Администрирование
order: 370
summary: Журнал действий: что пишется, как искать и как этим пользоваться.
---

Раздел «Аудит» доступен только admin. Он показывает журнал важных действий в системе.

По умолчанию аудит хранится 7 дней, очистка идёт раз в час. И срок, и интервал меняются в разделе [«Настройки»](settings.md#хранение-данных).

Страница загружает события порциями по 200: когда событий больше, под таблицей появляется кнопка **Загрузить ещё**. Так за один раз не приезжает слишком много данных, а вся история за срок хранения остаётся доступной.

## Метрики

В верхних карточках считается вся история за срок хранения (при введённом поиске - только подходящие события):

- **Всего** - количество событий;
- **За 24ч** - события за последние сутки;
- **Ошибки** - события с action, заканчивающимся на `.failed`;
- **Уникальных авторов** - сколько пользователей совершали действия.

## Таблица аудита

В строке события:

- **Время**;
- **Пользователь** и user id;
- **Действие**;
- **Сущность** - entity type, id, name;
- **Адрес** - IP и user-agent;
- **Детали** - JSON с дополнительными данными.

Поиск ищет по всей истории за срок хранения, без учёта регистра, по:

- action;
- entity type;
- entity name;
- entity id;
- actor username;
- remote addr;
- user agent;
- details JSON.

Наведение на детали показывает отформатированный JSON.

Правый клик по событию позволяет сразу отфильтровать таблицу по пользователю, действию или сущности, скопировать событие целиком в JSON либо скопировать видимую строку.

## Что пишется в аудит

Действия по разделам:

- вход: `auth.login`, `auth.logout`;
- пользователи: `user.create`, `user.delete`, `user.roles.update`, `user.active.update`, `user.password.set`, `user.password.change`, `user.message.broadcast`;
- профиль: `profile.avatar.save`, `profile.avatar.delete`;
- каталог: `template.create`, `template.update`, `template.delete`, `placeholder.create`, `placeholder.update`, `placeholder.delete`;
- нагрузка: `load_job.create`, `load_job.update`, `load_job.delete`, `load_job.start`, `load_job.restart`, `load_job.stop`, `load_job.stop_all`, `load_job.send_one`;
- скрипты: `script.create`, `script.update`, `script.delete`, `script.start`, `script.stop`;
- Getman: `http.send`, `http.profile.requests.save`, `http.profile.variables.save`, `http.profile.share`, `http.history.clear`, `http.history.strip_responses`;
- SSH: `ssh.host.create`, `ssh.host.update`, `ssh.host.delete`, `ssh.host.test`, `ssh.known_host.delete`, `ssh.session.open`, `ssh.session.close`, `ssh.file.upload`, `ssh.file.download`, `ssh.file.download_archive`, `ssh.file.mkdir`, `ssh.file.rename`, `ssh.file.delete`, `ssh.file.chmod`;
- GitLab: `gitlab.settings.*`, `gitlab.project.*`, `gitlab.group.*`, `gitlab.run.start`, `gitlab.run.stop`;
- управляемые хосты: `executor.host.create`, `executor.host.update`, `executor.host.delete`, `executor.host.check`, `executor.run.install`, `executor.run.upgrade`, `executor.run.start`, `executor.run.stop`, `executor.run.restart`, `executor.run.uninstall`;
- платформа: `settings.update`, `ldap.settings.update`, `ldap.settings.test`;
- система: `system.boot` - запуск сервиса Eventra.

Переписка в чате в журнал не пишется вообще: дублировать метаданные переписки в аудит признано лишним.

Если операция завершилась ошибкой, action получает суффикс `.failed`, а details содержит текст ошибки. Неудачные входы тоже попадают в журнал с причиной: `unknown_user`, `invalid_password`, `inactive`, `ldap_disabled` и коды отказов каталога.

## Как использовать аудит

Типовые вопросы, на которые отвечает аудит:

- кто запустил или остановил нагрузку;
- кто изменил шаблон перед неудачным тестом;
- кто поменял плейсхолдер или переопределил правило;
- кто менял настройки платформы или LDAP;
- кто создал или деактивировал пользователя;
- кто подключался по SSH и какие файлы забирал.
