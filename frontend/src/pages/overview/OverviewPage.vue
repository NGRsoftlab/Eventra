<script setup lang="ts">
import { computed, ref } from "vue";
import { ArrowUpRight, Radio } from "lucide-vue-next";
import { useAppStore, type RuntimeSample } from "../../app/state/store";
import { plural } from "../../app/state/lib/format";
import { viewHref } from "../../app/state/lib/view";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import type { GeneratorJobSummary } from "../../shared/api/types";

const {
  overviewTotals: totals,
  overviewErrors,
  overviewPlannedRate: plannedEPS,
  overviewActualEPS: actualEPS,
  overviewWorkers: activeWorkers,
  generatorJobs,
  runtimeReservations,
  runtimeSeries,
  runtimeUpdatedAt,
  navigateToView,
  shortDate,
  guarded,
  refreshAll,
} = useAppStore();

useContextRefresh(() => guarded(refreshAll));

const rangeSeconds = ref(300);

const rangeOptions = [
  { value: 60, label: "1 мин" },
  { value: 300, label: "5 мин" },
  { value: 900, label: "15 мин" },
];

function tailSeries(seconds: number) {
  const series = runtimeSeries.value;
  if (series.length === 0) return [] as RuntimeSample[];
  const from = series[series.length - 1].time - seconds * 1000;
  return series.filter((sample) => sample.time >= from);
}

const chartSeries = computed(() => tailSeries(rangeSeconds.value));
const sparkSeries = computed(() => tailSeries(60));
const rateSeries = computed(() => tailSeries(30));

const hasChart = computed(() => chartSeries.value.length >= 2);

function niceCeil(value: number) {
  if (value <= 0) return 10;
  const magnitude = Math.pow(10, Math.floor(Math.log10(value)));
  const normalized = value / magnitude;
  const step = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  return step * magnitude;
}

const chartMax = computed(() => {
  const peak = chartSeries.value.reduce((max, sample) => Math.max(max, sample.actual, sample.planned), 0);
  return niceCeil(peak * 1.1);
});

function seriesPoints(samples: RuntimeSample[], pick: (sample: RuntimeSample) => number, max: number) {
  if (samples.length < 2) return "";
  const first = samples[0].time;
  const span = Math.max(1, samples[samples.length - 1].time - first);
  return samples
    .map((sample) => {
      const x = ((sample.time - first) / span) * 100;
      const y = 100 - (Math.min(pick(sample), max) / max) * 100;
      return `${x.toFixed(2)},${y.toFixed(2)}`;
    })
    .join(" ");
}

function areaPath(points: string) {
  if (!points) return "";
  const list = points.split(" ");
  return `M ${list[0]} ${list
    .slice(1)
    .map((point) => `L ${point}`)
    .join(" ")} L 100,100 L 0,100 Z`;
}

const actualPoints = computed(() => seriesPoints(chartSeries.value, (sample) => sample.actual, chartMax.value));
const plannedPoints = computed(() => seriesPoints(chartSeries.value, (sample) => sample.planned, chartMax.value));
const actualArea = computed(() => areaPath(actualPoints.value));

const sparkMax = computed(() => {
  const peak = sparkSeries.value.reduce((max, sample) => Math.max(max, sample.actual), 0);
  return niceCeil(peak * 1.15);
});
const sparkPoints = computed(() => seriesPoints(sparkSeries.value, (sample) => sample.actual, sparkMax.value));

function clockLabel(time: number) {
  return new Intl.DateTimeFormat("ru-RU", { hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(
    new Date(time)
  );
}

const chartFromLabel = computed(() => (hasChart.value ? clockLabel(chartSeries.value[0].time) : ""));
const chartToLabel = computed(() =>
  hasChart.value ? clockLabel(chartSeries.value[chartSeries.value.length - 1].time) : ""
);

function compact(value: number) {
  if (value >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(2)} млрд`;
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)} млн`;
  if (value >= 10_000) return `${(value / 1000).toFixed(1)} тыс`;
  return value.toLocaleString("ru-RU");
}

function ratePerSecond(pick: (sample: RuntimeSample) => number) {
  const samples = rateSeries.value;
  if (samples.length < 2) return 0;
  const seconds = (samples[samples.length - 1].time - samples[0].time) / 1000;
  if (seconds <= 0) return 0;
  const delta = pick(samples[samples.length - 1]) - pick(samples[0]);
  return delta > 0 ? Math.round(delta / seconds) : 0;
}

const sendRate = computed(() => ratePerSecond((sample) => sample.sent));
const errorRate = computed(() => ratePerSecond((sample) => sample.errors));
const dropRate = computed(() => ratePerSecond((sample) => sample.dropped));

const planAchievement = computed(() => {
  if (plannedEPS.value <= 0) return null;
  return Math.min(999, Math.round((actualEPS.value / plannedEPS.value) * 100));
});

function healthClass(percent: number | null) {
  if (percent === null) return "neutral";
  if (percent >= 95) return "ok";
  if (percent >= 80) return "warning";
  return "critical";
}

const gaugeClass = computed(() => healthClass(planAchievement.value));
const GAUGE_LENGTH = 326.73;
const gaugeDash = computed(() => {
  const percent = Math.min(100, planAchievement.value ?? 0);
  return `${((percent / 100) * GAUGE_LENGTH).toFixed(2)} ${GAUGE_LENGTH}`;
});

const qualityBase = computed(() => totals.value.generated || totals.value.sent + totals.value.dropped);

function share(value: number) {
  const base = qualityBase.value;
  if (base <= 0) return 0;
  return (value / base) * 100;
}

function sharePercent(value: number) {
  const percent = share(value);
  if (percent === 0) return "0%";
  if (percent < 0.01) return "<0,01%";
  return `${percent.toFixed(percent >= 10 ? 0 : 2)}%`;
}

const qualityRows = computed(() => [
  { key: "sent", label: "Доставлено", value: totals.value.sent, tone: "ok" },
  { key: "dropped", label: "Потеряно", value: totals.value.dropped, tone: "warning" },
  { key: "errors", label: "Ошибки", value: totals.value.errors, tone: "critical" },
]);

const activeJobs = computed(() => generatorJobs.value.filter((job) => job.running));

function jobActualEPS(job: GeneratorJobSummary) {
  if (!job.name) return 0;
  return runtimeReservations.value
    .filter((reservation) => reservation.name === job.name)
    .reduce((sum, reservation) => sum + (reservation.actual_eps || 0), 0);
}

const topJobs = computed(() =>
  activeJobs.value
    .map((job) => {
      const actual = jobActualEPS(job);
      const planned = job.planned_rate || 0;
      const percent = planned > 0 ? Math.min(999, Math.round((actual / planned) * 100)) : null;
      return { job, actual, planned, percent };
    })
    .sort((left, right) => right.actual - left.actual || right.planned - left.planned)
    .slice(0, 6)
);

const topJobsPeak = computed(() => topJobs.value.reduce((max, item) => Math.max(max, item.actual, item.planned), 0));

function jobBarWidth(value: number) {
  const peak = topJobsPeak.value;
  if (peak <= 0) return "0%";
  return `${Math.min(100, (value / peak) * 100).toFixed(1)}%`;
}

const hostLoad = computed(() => {
  const buckets = new Map<string, { host: string; names: Set<string>; actual: number; planned: number }>();
  for (const reservation of runtimeReservations.value) {
    const host = reservation.executor_host_name || "встроенный";
    const bucket = buckets.get(host) || { host, names: new Set<string>(), actual: 0, planned: 0 };
    bucket.names.add(reservation.name || reservation.id);
    bucket.actual += reservation.actual_eps || 0;
    bucket.planned += reservation.rate || 0;
    buckets.set(host, bucket);
  }
  return [...buckets.values()]
    .map((bucket) => ({ host: bucket.host, jobs: bucket.names.size, actual: bucket.actual, planned: bucket.planned }))
    .sort((left, right) => right.actual - left.actual || right.planned - left.planned);
});

const hostPeak = computed(() => hostLoad.value.reduce((max, item) => Math.max(max, item.actual, item.planned), 0));

function hostBarWidth(value: number) {
  const peak = hostPeak.value;
  if (peak <= 0) return "0%";
  return `${Math.min(100, (value / peak) * 100).toFixed(1)}%`;
}

const topErrors = computed(() => {
  const buckets = new Map<string, { message: string; count: number; jobs: Set<string> }>();
  function add(message: string, count: number, jobName: string) {
    const bucket = buckets.get(message) || { message, count: 0, jobs: new Set<string>() };
    bucket.count += count;
    if (jobName) bucket.jobs.add(jobName);
    buckets.set(message, bucket);
  }
  for (const job of overviewErrors.value) {
    const summary = job.error_summary || [];
    if (summary.length > 0) {
      for (const item of summary) add(item.message, item.count || 0, job.job_name);
      continue;
    }
    if ((job.total_errors || 0) > 0 || job.last_error) {
      add(job.last_error || "Ошибка без текста", job.total_errors || 1, job.job_name);
    }
  }
  return [...buckets.values()].sort((left, right) => right.count - left.count).slice(0, 5);
});

const errorPeak = computed(() => topErrors.value.reduce((max, item) => Math.max(max, item.count), 0));

function errorTooltip(item: { message: string; jobs: Set<string> }) {
  const jobs = [...item.jobs].join(", ");
  return jobs ? `${item.message} — ${jobs}` : item.message;
}

function errorBarWidth(count: number) {
  const peak = errorPeak.value;
  if (peak <= 0) return "0%";
  return `${Math.min(100, (count / peak) * 100).toFixed(1)}%`;
}

const updatedLabel = computed(() => shortDate(runtimeUpdatedAt.value) || "—");

function openLoad(event: MouseEvent) {
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  navigateToView("load");
}
</script>

<template>
  <section class="view-grid overview-grid page-fill">
    <div class="metric-panel ov-metric">
      <span>Фактический EPS</span>
      <div class="ov-metric-row">
        <strong>{{ actualEPS.toLocaleString("ru-RU") }}</strong>
        <svg v-if="sparkPoints" class="ov-spark" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          <polyline :points="sparkPoints" class="ov-spark-line" vector-effect="non-scaling-stroke" />
        </svg>
      </div>
      <small>
        план {{ plannedEPS.toLocaleString("ru-RU") }}
        <template v-if="planAchievement !== null"> · {{ planAchievement }}% плана</template>
      </small>
    </div>

    <div class="metric-panel">
      <span>Активные задачи</span>
      <strong>{{ totals.running_jobs.toLocaleString("ru-RU") }}</strong>
      <small>
        из {{ totals.total_jobs.toLocaleString("ru-RU") }} ·
        {{ plural(activeWorkers, "воркер", "воркера", "воркеров") }} ·
        {{ plural(totals.sources, "источник", "источника", "источников") }}
      </small>
    </div>

    <div class="metric-panel">
      <span>Отправлено</span>
      <AppTooltip :text="totals.sent.toLocaleString('ru-RU')">
        <strong>{{ compact(totals.sent) }}</strong>
      </AppTooltip>
      <small>{{ sendRate.toLocaleString("ru-RU") }} соб/с · сгенерировано {{ compact(totals.generated) }}</small>
    </div>

    <div class="metric-panel" :class="{ 'metric-warning': totals.errors > 0 }">
      <span>Ошибки и потери</span>
      <AppTooltip :text="totals.errors.toLocaleString('ru-RU')">
        <strong>{{ compact(totals.errors) }}</strong>
      </AppTooltip>
      <small>
        {{ sharePercent(totals.errors) }} от объема · потеряно {{ compact(totals.dropped) }} ({{ dropRate }}/с)
      </small>
    </div>

    <div class="table-panel wide ov-chart-panel">
      <div class="panel-title">
        <div class="template-catalog-title">
          <h2>EPS в реальном времени</h2>
          <span class="ov-legend">
            <span class="ov-legend-item"><i class="ov-legend-mark actual"></i>факт</span>
            <span class="ov-legend-item"><i class="ov-legend-mark planned"></i>план</span>
          </span>
        </div>
        <div class="panel-actions">
          <span class="ov-live"><Radio :size="13" /> {{ updatedLabel }}</span>
          <div class="segmented-control">
            <button
              v-for="option in rangeOptions"
              :key="option.value"
              type="button"
              :class="{ active: rangeSeconds === option.value }"
              :aria-pressed="rangeSeconds === option.value"
              @click="rangeSeconds = option.value"
            >
              {{ option.label }}
            </button>
          </div>
        </div>
      </div>
      <div class="ov-chart-body">
        <div v-if="hasChart" class="ov-chart">
          <div class="ov-chart-axis">
            <span>{{ compact(chartMax) }}</span>
            <span>{{ compact(chartMax / 2) }}</span>
            <span>0</span>
          </div>
          <div class="ov-chart-plot">
            <div class="ov-chart-canvas">
              <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
                <line x1="0" y1="0" x2="100" y2="0" class="ov-chart-grid" vector-effect="non-scaling-stroke" />
                <line x1="0" y1="50" x2="100" y2="50" class="ov-chart-grid" vector-effect="non-scaling-stroke" />
                <line x1="0" y1="100" x2="100" y2="100" class="ov-chart-grid" vector-effect="non-scaling-stroke" />
                <path :d="actualArea" class="ov-chart-area" />
                <polyline
                  v-if="plannedPoints"
                  :points="plannedPoints"
                  class="ov-chart-planned"
                  vector-effect="non-scaling-stroke"
                />
                <polyline :points="actualPoints" class="ov-chart-actual" vector-effect="non-scaling-stroke" />
              </svg>
            </div>
            <div class="ov-chart-times">
              <span>{{ chartFromLabel }}</span>
              <span>{{ chartToLabel }}</span>
            </div>
          </div>
        </div>
        <div v-else class="empty-state ov-chart-empty">Собираем данные, график появится через несколько секунд</div>
      </div>
    </div>

    <div class="table-panel ov-panel">
      <div class="panel-title"><h2>Достижение плана</h2></div>
      <div class="ov-gauge-body">
        <div class="ov-gauge" :class="gaugeClass">
          <svg viewBox="0 0 120 120" aria-hidden="true">
            <circle cx="60" cy="60" r="52" class="ov-gauge-track" />
            <circle
              cx="60"
              cy="60"
              r="52"
              class="ov-gauge-value"
              :stroke-dasharray="gaugeDash"
              transform="rotate(-90 60 60)"
            />
          </svg>
          <div class="ov-gauge-center">
            <strong>{{ planAchievement === null ? "—" : `${planAchievement}%` }}</strong>
            <span>плана</span>
          </div>
        </div>
        <p class="ov-gauge-note">
          <template v-if="planAchievement === null">Нет запущенных задач</template>
          <template v-else
            >{{ actualEPS.toLocaleString("ru-RU") }} из {{ plannedEPS.toLocaleString("ru-RU") }} EPS</template
          >
        </p>
      </div>
    </div>

    <div class="table-panel ov-panel">
      <div class="panel-title"><h2>Качество трафика</h2></div>
      <div class="ov-meters">
        <div v-for="row in qualityRows" :key="row.key" class="ov-meter">
          <div class="ov-meter-head">
            <span>{{ row.label }}</span>
            <span class="ov-meter-value">
              <em>{{ compact(row.value) }}</em>
              <strong>{{ sharePercent(row.value) }}</strong>
            </span>
          </div>
          <span class="ov-track">
            <span class="ov-fill" :class="row.tone" :style="{ width: `${Math.min(100, share(row.value))}%` }"></span>
          </span>
        </div>
        <p class="ov-meters-note">
          <template v-if="qualityBase > 0">{{ errorRate }} ошибок/с за последние 30 секунд</template>
          <template v-else>Данных пока нет</template>
        </p>
      </div>
    </div>

    <div class="table-panel ov-panel ov-span-2">
      <div class="panel-title">
        <div class="template-catalog-title">
          <h2>Топ задач по EPS</h2>
          <span class="list-count">{{ activeJobs.length }}</span>
        </div>
        <div class="panel-actions">
          <a class="text-button compact-action" :href="viewHref('load')" @click="openLoad">
            Все задачи <ArrowUpRight :size="14" />
          </a>
        </div>
      </div>
      <div class="ov-bars">
        <div v-for="item in topJobs" :key="item.job.id" class="ov-bar-row">
          <div class="ov-bar-head">
            <AppTooltip :text="item.job.target">
              <span class="ov-bar-name">{{ item.job.name }}</span>
            </AppTooltip>
            <span class="ov-bar-value">
              <strong>{{ item.actual.toLocaleString("ru-RU") }}</strong>
              / {{ item.planned.toLocaleString("ru-RU") }}
              <em v-if="item.percent !== null" :class="healthClass(item.percent)">{{ item.percent }}%</em>
            </span>
          </div>
          <span class="ov-track">
            <span class="ov-fill planned" :style="{ width: jobBarWidth(item.planned) }"></span>
            <span class="ov-fill accent" :style="{ width: jobBarWidth(item.actual) }"></span>
          </span>
        </div>
        <div v-if="topJobs.length === 0" class="empty-state">Нет активных задач</div>
      </div>
    </div>

    <div class="table-panel ov-panel ov-span-2">
      <div class="panel-title"><h2>Нагрузка по хостам</h2></div>
      <div class="ov-bars">
        <div v-for="item in hostLoad" :key="item.host" class="ov-bar-row">
          <div class="ov-bar-head">
            <span class="ov-bar-name"
              >{{ item.host }}<em>· {{ plural(item.jobs, "задача", "задачи", "задач") }}</em></span
            >
            <span class="ov-bar-value">
              <strong>{{ item.actual.toLocaleString("ru-RU") }}</strong>
              / {{ item.planned.toLocaleString("ru-RU") }}
            </span>
          </div>
          <span class="ov-track">
            <span class="ov-fill planned" :style="{ width: hostBarWidth(item.planned) }"></span>
            <span class="ov-fill accent" :style="{ width: hostBarWidth(item.actual) }"></span>
          </span>
        </div>
        <div v-if="hostLoad.length === 0" class="empty-state">Хосты простаивают</div>
      </div>
    </div>

    <div class="table-panel ov-panel ov-span-2">
      <div class="panel-title">
        <div class="template-catalog-title">
          <h2>Топ ошибок</h2>
          <span v-if="topErrors.length" class="list-count">{{ topErrors.length }}</span>
        </div>
        <div class="panel-actions">
          <a class="text-button compact-action" :href="viewHref('load')" @click="openLoad">
            Все ошибки <ArrowUpRight :size="14" />
          </a>
        </div>
      </div>
      <div class="ov-bars">
        <div v-for="item in topErrors" :key="item.message" class="ov-bar-row">
          <div class="ov-bar-head">
            <AppTooltip :text="errorTooltip(item)" placement="bottom">
              <span class="ov-bar-name danger">{{ item.message }}</span>
            </AppTooltip>
            <span class="ov-bar-value"
              ><strong>{{ compact(item.count) }}</strong></span
            >
          </div>
          <span class="ov-track">
            <span class="ov-fill critical" :style="{ width: errorBarWidth(item.count) }"></span>
          </span>
        </div>
        <div v-if="topErrors.length === 0" class="empty-state">Ошибок нет</div>
      </div>
    </div>
  </section>
</template>
