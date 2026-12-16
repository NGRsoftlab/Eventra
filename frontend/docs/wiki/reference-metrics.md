---
title: Метрики Prometheus
group: Справочник
order: 460
summary: Что отдаёт /metrics: метрики рантайма, задач и хостов, примеры join и готовый дашборд Grafana.
---

Метрики доступны по `GET /metrics` в текстовом формате Prometheus. Путь публичный: авторизация не требуется, чтобы сборщик не нуждался в сессии.

Отдельный экспортёр ставить не нужно: endpoint входит в поставку Eventra.

## Метрики рантайма

Общие по инсталляции, без меток.

| Метрика | Тип | Что означает |
| --- | --- | --- |
| `epsgen_runtime_load_jobs` | gauge | сколько задач настроено всего |
| `epsgen_runtime_running_load_jobs` | gauge | сколько запущено сейчас |
| `epsgen_runtime_target_rate` | gauge | суммарный плановый EPS запущенных задач |
| `epsgen_runtime_actual_eps` | gauge | суммарный фактический EPS, среднее за пять секунд |
| `epsgen_runtime_workers` | gauge | сколько генераторных воркеров занято |
| `epsgen_runtime_queue_depth` | gauge | события, отрендеренные, но ещё не отданные отправителю |
| `epsgen_runtime_queue_capacity` | gauge | оценка общей ёмкости очередей в событиях по максимальному наблюдавшемуся размеру пакета |

Первое, на что смотрят: `epsgen_runtime_actual_eps` против `epsgen_runtime_target_rate`, и `queue_depth` против `queue_capacity` - очередь, подошедшая к ёмкости, означает, что скоро появятся потери.

Обе метрики `actual_eps` платформа считает сама, скользящим окном в пять секунд по времени снятия счётчика, и обновляет раз в секунду независимо от того, кто и как часто читает. Скрейп не влияет на значение, а брать от них `rate()` не нужно - это уже темп, а не счётчик. Если нужен другой интервал усреднения, считайте его от `epsgen_reservation_sent_total`.

## Метрики задач

Метка `reservation_id` - идентификатор шарда запуска: `<runtime_job_id>-s<N>`. У задачи на одном генераторе один шард `-s0`, у задачи на нескольких хостах по шарду на каждый генератор. Итог по задаче - сумма по её шардам, например `sum by (reservation_name) (epsgen_reservation_actual_eps * on(reservation_id) group_left(reservation_name) epsgen_reservation_info)`. Запуски, начатые до обновления, сохраняют прежние идентификаторы: без суффикса или с `-x<id хоста>`. Человеческие имена лежат в `epsgen_reservation_info`, к которому остальные метрики присоединяются.

| Метрика | Тип | Что означает |
| --- | --- | --- |
| `epsgen_reservation_info` | gauge | всегда 1; метки: имя задачи, вид, состояние, цель, протокол, транспорт |
| `epsgen_reservation_target_rate` | gauge | плановый EPS запуска |
| `epsgen_reservation_actual_eps` | gauge | измеренный EPS запуска, среднее за пять секунд |
| `epsgen_reservation_rate_per_worker` | gauge | доля плана на одного воркера |
| `epsgen_reservation_workers` | gauge | число воркеров запуска |
| `epsgen_reservation_sources` | gauge | число источников в задаче |
| `epsgen_reservation_started_at_seconds` | gauge | время старта; `time() - значение` даёт аптайм |
| `epsgen_reservation_generated_total` | counter | сгенерировано событий |
| `epsgen_reservation_sent_total` | counter | отправлено событий |
| `epsgen_reservation_dropped_total` | counter | отброшено из-за переполненной очереди |
| `epsgen_reservation_errors_total` | counter | ошибок всего |
| `epsgen_reservation_errors_by_reason_total` | counter | ошибки с меткой причины, не более десяти причин на запуск |
| `epsgen_reservation_queue_depth` | gauge | глубина очереди отправки |
| `epsgen_reservation_queue_capacity` | gauge | оценка ёмкости очередей в событиях по максимальному наблюдавшемуся размеру пакета |
| `epsgen_reservation_sender_lanes` | gauge | сколько горутин отправки обслуживают запуск |
| `epsgen_reservation_pace_scale` | summary | коэффициент подстройки темпа |
| `epsgen_reservation_send_duration_seconds` | histogram | латентность отправки |

## Метрики хостов

Метка `executor_id`; `executor_id="0"` - встроенный генератор на хосте инсталляции. Описания хоста лежат в `epsgen_executor_info` (имя, hostname, ОС, архитектура, ядро, дистрибутив, признак встроенного).

| Группа | Метрики |
| --- | --- |
| Доступность | `epsgen_executor_up`, `epsgen_executor_metrics_age_seconds`, `epsgen_executor_uptime_seconds` |
| CPU | `epsgen_executor_cpu_cores`, `epsgen_executor_cpu_usage_ratio`, `epsgen_executor_cpu_user_ratio`, `epsgen_executor_cpu_system_ratio`, `epsgen_executor_cpu_iowait_ratio`, `epsgen_executor_cpu_steal_ratio` |
| Load average | `epsgen_executor_load1`, `epsgen_executor_load5`, `epsgen_executor_load15` |
| Память | `epsgen_executor_memory_total_bytes`, `epsgen_executor_memory_used_bytes`, `epsgen_executor_memory_available_bytes`, `epsgen_executor_memory_cached_bytes`, `epsgen_executor_memory_used_ratio` |
| Swap | `epsgen_executor_swap_total_bytes`, `epsgen_executor_swap_used_bytes` |
| Диск | `epsgen_executor_disk_total_bytes`, `epsgen_executor_disk_free_bytes`, `epsgen_executor_disk_used_ratio` |
| Процесс генератора | `epsgen_executor_process_cpu_ratio`, `epsgen_executor_process_resident_bytes`, `epsgen_executor_process_heap_bytes`, `epsgen_executor_process_goroutines`, `epsgen_executor_process_threads` |

Executor, который молчит или не установлен, отдаёт `epsgen_executor_up 0` и не пишет остальные гауги: в графиках он не рисует ложный ноль, а просто отсутствует. Свежесть данных проверяется по `epsgen_executor_metrics_age_seconds`.

## Как соединять с именами

```promql
epsgen_reservation_sent_total
  * on(reservation_id) group_left(reservation_name, target) epsgen_reservation_info
```

```promql
epsgen_executor_cpu_usage_ratio
  * on(executor_id) group_left(executor_name) epsgen_executor_info
```

Полезные выражения:

```promql
sum(rate(epsgen_reservation_sent_total[1m]))
```

```promql
epsgen_runtime_actual_eps / clamp_min(epsgen_runtime_target_rate, 1)
```

```promql
epsgen_reservation_queue_depth / clamp_min(epsgen_reservation_queue_capacity, 1)
```

## Дашборд Grafana

В репозитории лежит готовый дашборд `deploy/grafana/epsgen-generation.json`: импортируйте его в Grafana и выберите Prometheus, который скрейпит `/metrics`.

## Что видно снаружи

`/metrics` открыт без авторизации, а метки `hostname`, `kernel`, `distribution` рассказывают, что стоит на хостах; `epsgen_reservation_info` показывает имена задач и адреса ресиверов. Если сборщик метрик стоит в менее доверенной сети, режьте метки на стороне Prometheus через `metric_relabel_configs` или закройте путь на обратном прокси.
