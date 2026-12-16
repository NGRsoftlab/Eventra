<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { CircleCheck, CircleX, Square, X } from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { openLiveFeed, type LiveFeed } from "../../shared/api/live-feed";
import {
  cancelCorrelationRun,
  correlationRunStreamURL,
  getCorrelationRun,
  listCorrelationRuns,
  setCorrelationVerdict,
} from "../../shared/api/correlation";
import type { CorrelationRun, CorrelationVerdict } from "../../shared/api/types";
import {
  formatDuration,
  highlightSegments,
  runStatusClass,
  runStatusLabel,
  verdictClass,
  verdictLabel,
} from "./scenario-form";

const props = defineProps<{
  scenarioId: number;
  scenarioName: string;
  expected: string;
  runId?: string | null;
  traffic?: boolean;
}>();
const emit = defineEmits<{ close: []; changed: [] }>();

const { guarded, shortDate, showToast } = useAppStore();

const POLL_MS = 1000;

const runs = ref<CorrelationRun[]>([]);
const selectedId = ref<string | null>(props.runId ?? null);
const selected = ref<CorrelationRun | null>(null);
const comment = ref("");
const saving = ref(false);
const feedLive = ref(false);
let pollTimer: ReturnType<typeof setTimeout> | null = null;
let runFeed: LiveFeed | undefined;
let runFeedId: string | null = null;
let disposed = false;
const dialog = ref<HTMLElement | null>(null);

useModalDialog(dialog, () => emit("close"));

const active = computed(() => selected.value?.status === "running");
const progress = computed(() => {
  const run = selected.value;
  if (!run || !run.total_events) return 0;
  return Math.min(100, Math.round((run.sent_events / run.total_events) * 100));
});

function iterationValues(iteration: number) {
  return selected.value?.iterations.find((item) => item.iteration === iteration)?.values || [];
}

function segments(body: string, iteration: number) {
  return highlightSegments(body, iterationValues(iteration));
}

function elapsed(run: CorrelationRun) {
  const end = run.finished_at ? new Date(run.finished_at).getTime() : Date.now();
  return formatDuration(Math.max(0, end - new Date(run.started_at).getTime()));
}

async function refreshList() {
  runs.value = (await listCorrelationRuns(props.scenarioId, 50)).items;
  if (!selectedId.value && runs.value.length) selectedId.value = runs.value[0].id;
}

function applyRun(run: CorrelationRun) {
  if (run.id !== selectedId.value) return;
  const wasActive = selected.value?.id === run.id && selected.value.status === "running";
  selected.value = run;
  const index = runs.value.findIndex((item) => item.id === run.id);
  if (index >= 0) runs.value[index] = { ...run, events: undefined };
  if (wasActive && run.status !== "running") emit("changed");
}

async function refreshSelected() {
  if (!selectedId.value) {
    selected.value = null;
    return;
  }
  applyRun((await getCorrelationRun(selectedId.value)).run);
}

function closeRunFeed() {
  runFeed?.close();
  runFeed = undefined;
  runFeedId = null;
  feedLive.value = false;
}

function syncLive() {
  if (disposed) return;
  const target = active.value ? (selected.value?.id ?? null) : null;
  if (target !== runFeedId) {
    closeRunFeed();
    if (target && "WebSocket" in window) {
      runFeedId = target;
      runFeed = openLiveFeed(correlationRunStreamURL(target), {
        onOpen: () => {
          feedLive.value = true;
        },
        onDown: () => {
          feedLive.value = false;
        },
        onMessage: (data) => {
          try {
            applyRun((JSON.parse(data) as { run: CorrelationRun }).run);
            feedLive.value = true;
          } catch {
            return;
          }
        },
      });
    }
  }
  schedulePoll();
}

function schedulePoll() {
  stopPoll();
  if (disposed || !active.value || feedLive.value) return;
  pollTimer = setTimeout(async () => {
    try {
      await refreshSelected();
    } catch {}
    schedulePoll();
  }, POLL_MS);
}

function stopPoll() {
  if (pollTimer) clearTimeout(pollTimer);
  pollTimer = null;
}

async function cancel() {
  if (!selected.value) return;
  selected.value = (await cancelCorrelationRun(selected.value.id)).run;
  await refreshList();
  emit("changed");
}

async function saveVerdict(verdict: CorrelationVerdict) {
  if (!selected.value || saving.value) return;
  saving.value = true;
  try {
    const run = (await setCorrelationVerdict(selected.value.id, verdict, comment.value)).run;
    selected.value = { ...run, events: selected.value.events };
    const index = runs.value.findIndex((item) => item.id === run.id);
    if (index >= 0) runs.value[index] = run;
    showToast(verdict ? `Вердикт: ${verdictLabel(verdict)}` : "Вердикт сброшен", "success");
    emit("changed");
  } finally {
    saving.value = false;
  }
}

async function loadSelected() {
  await refreshSelected();
  comment.value = selected.value?.verdict_comment || "";
}

async function refreshDialog() {
  await refreshList();
  await refreshSelected();
}

useContextRefresh(() => guarded(refreshDialog));

watch(selectedId, () => guarded(loadSelected));
watch(() => (active.value ? (selected.value?.id ?? null) : null), syncLive);
watch(feedLive, schedulePoll);

onMounted(() =>
  guarded(async () => {
    await refreshList();
    if (props.runId) await loadSelected();
    syncLive();
  })
);

onBeforeUnmount(() => {
  disposed = true;
  stopPoll();
  closeRunFeed();
});
</script>

<template>
  <Transition name="app-modal" appear>
    <div class="modal-backdrop" @click.self="emit('close')">
      <div
        ref="dialog"
        class="executor-task-dialog corr-runs-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="corr-runs-title"
      >
        <div class="preview-dialog-head">
          <h2 id="corr-runs-title">Прогоны: {{ scenarioName }}</h2>
          <div class="preview-dialog-actions">
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="emit('close')">
              <X :size="18" />
            </button>
          </div>
        </div>

        <div class="executor-task-layout">
          <div class="executor-task-list">
            <table>
              <thead>
                <tr>
                  <th>Старт</th>
                  <th>Статус</th>
                  <th>Событий</th>
                  <th>Вердикт</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="run in runs"
                  :key="run.id"
                  :class="{ selected: selectedId === run.id }"
                  @click="selectedId = run.id"
                >
                  <td data-label="Старт">
                    <button
                      class="table-row-select"
                      type="button"
                      :aria-current="selectedId === run.id ? 'true' : undefined"
                      @click.stop="selectedId = run.id"
                    >
                      {{ shortDate(run.started_at) }}
                    </button>
                    <div class="muted small">{{ run.started_by || "—" }}</div>
                  </td>
                  <td data-label="Статус">
                    <span class="run-badge" :class="runStatusClass(run.status)">{{ runStatusLabel(run.status) }}</span>
                  </td>
                  <td data-label="Событий">{{ run.sent_events }} / {{ run.total_events }}</td>
                  <td data-label="Вердикт">
                    <span class="run-badge" :class="verdictClass(run.verdict)">{{ verdictLabel(run.verdict) }}</span>
                  </td>
                </tr>
                <tr v-if="runs.length === 0">
                  <td colspan="4"><div class="empty-state">Прогонов ещё не было</div></td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-if="selected" class="executor-task-detail corr-run-detail">
            <div class="executor-task-detail-head">
              <strong>
                <span class="run-badge" :class="runStatusClass(selected.status)">{{
                  runStatusLabel(selected.status)
                }}</span>
              </strong>
              <span class="mono">{{ selected.id }}</span>
              <button v-if="active" class="text-button compact-action" type="button" @click="guarded(cancel)">
                <Square :size="14" /> Остановить
              </button>
            </div>

            <div class="corr-progress" :class="{ active }">
              <div class="corr-progress-bar" :style="{ width: `${progress}%` }"></div>
            </div>

            <div class="detail-grid compact">
              <div>
                <span>Отправлено</span>
                <strong>{{ selected.sent_events }} / {{ selected.total_events }}</strong>
              </div>
              <div>
                <span>Длительность</span>
                <strong>{{ elapsed(selected) }}</strong>
              </div>
            </div>
            <div v-if="selected.error" class="executor-task-error">{{ selected.error }}</div>

            <div class="corr-verdict">
              <div class="corr-verdict-head">
                <strong>{{ traffic ? "Сработал ли сенсор?" : "Сработал ли коррелятор?" }}</strong>
                <span class="run-badge" :class="verdictClass(selected.verdict)">{{
                  verdictLabel(selected.verdict)
                }}</span>
                <span v-if="selected.verdict_by" class="muted small">
                  {{ selected.verdict_by }} · {{ shortDate(selected.verdict_at) }}
                </span>
              </div>
              <p v-if="expected" class="tpl-hint">Ожидается: {{ expected }}</p>
              <label>
                Комментарий
                <textarea
                  v-model="comment"
                  rows="2"
                  :disabled="active"
                  placeholder="Номер инцидента или что показал SIEM"
                ></textarea>
              </label>
              <div class="corr-verdict-actions">
                <button
                  class="text-button compact-action corr-verdict-ok"
                  type="button"
                  :disabled="active || saving"
                  @click="guarded(() => saveVerdict('triggered'))"
                >
                  <CircleCheck :size="15" /> Сработало
                </button>
                <button
                  class="text-button compact-action corr-verdict-fail"
                  type="button"
                  :disabled="active || saving"
                  @click="guarded(() => saveVerdict('not_triggered'))"
                >
                  <CircleX :size="15" /> Не сработало
                </button>
                <button
                  v-if="selected.verdict"
                  class="text-button compact-action"
                  type="button"
                  :disabled="active || saving"
                  @click="guarded(() => saveVerdict(''))"
                >
                  Сбросить
                </button>
              </div>
            </div>

            <div v-for="iteration in selected.iterations" :key="iteration.iteration" class="corr-iteration">
              <div class="corr-iteration-head">
                <strong>Повтор {{ iteration.iteration }}</strong>
                <span v-for="value in iteration.values" :key="value.name" class="small">
                  <span class="mono corr-var">{{ value.name }}</span> = <span class="mono">{{ value.value }}</span>
                </span>
              </div>
              <div
                v-for="(event, index) in (selected.events || []).filter(
                  (item) => item.iteration === iteration.iteration
                )"
                :key="index"
                class="preview-dialog-item"
              >
                <div class="corr-event-meta">
                  <span class="mono">{{ new Date(event.sent_at).toLocaleTimeString("ru-RU") }}</span>
                  <strong>{{ event.step + 1 }}. {{ event.step_name || "Шаг" }}</strong>
                  <span v-if="event.repeat > 1" class="run-badge corr-repeat">×{{ event.repeat }}</span>
                  <span v-else class="muted small">событие {{ event.index + 1 }}</span>
                  <span v-if="event.template" class="muted small mono">{{ event.template }}</span>
                  <span v-if="event.truncated" class="muted small">тело обрезано при сохранении</span>
                </div>
                <div v-if="event.error" class="executor-task-error">{{ event.error }}</div>
                <pre><template v-for="(segment, segmentIndex) in segments(event.body, event.iteration)" :key="segmentIndex"><mark v-if="segment.variable" class="corr-var" :title="segment.variable">{{ segment.text }}</mark><template v-else>{{ segment.text }}</template></template></pre>
              </div>
            </div>
          </div>
          <div v-else class="executor-task-detail">
            <div class="empty-state">Выберите прогон слева</div>
          </div>
        </div>
      </div>
    </div>
  </Transition>
</template>
