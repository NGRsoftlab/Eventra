<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { Copy, FileClock, Pencil, Play, Plus, Square, Trash2 } from "lucide-vue-next";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useAppStore } from "../../app/state/store";
import { plural } from "../../app/state/lib/format";
import { openLiveFeed, type LiveFeed } from "../../shared/api/live-feed";
import {
  cancelCorrelationRun,
  correlationScenariosStreamURL,
  deleteCorrelationScenario,
  listCorrelationScenarios,
  startCorrelationRun,
} from "../../shared/api/correlation";
import type { CorrelationKind, CorrelationScenarioSummary } from "../../shared/api/types";
import RunsDialog from "./RunsDialog.vue";
import ScenarioEditor from "./ScenarioEditor.vue";
import {
  formatDuration,
  runStatusClass,
  runStatusLabel,
  targetLabel,
  verdictClass,
  verdictLabel,
} from "./scenario-form";

const props = withDefaults(defineProps<{ kind?: CorrelationKind }>(), { kind: "siem" });

const { guarded, shortDate, showToast, requestConfirm } = useAppStore();

const isTraffic = computed(() => props.kind === "traffic");

function ofKind(items: CorrelationScenarioSummary[]) {
  return items.filter((item) => (item.kind || "siem") === props.kind);
}

const POLL_MS = 3000;

type Mode = "list" | "edit";

const scenarios = ref<CorrelationScenarioSummary[]>([]);
const loading = ref(false);
const mode = ref<Mode>("list");
const editingId = ref<number | null>(null);
const copying = ref(false);
const runsFor = ref<{ id: number; name: string; expected: string; runId: string | null } | null>(null);
const feedLive = ref(false);
let pollTimer: ReturnType<typeof setInterval> | null = null;
let feed: LiveFeed | undefined;

const runningCount = computed(() => scenarios.value.filter((item) => item.last_run?.status === "running").length);

const scenarioSearch = ref("");
const visibleScenarios = computed(() => {
  const needle = scenarioSearch.value.trim().toLowerCase();
  if (!needle) return scenarios.value;
  return scenarios.value.filter((item) => `${item.name} ${item.description ?? ""}`.toLowerCase().includes(needle));
});

async function refresh() {
  loading.value = true;
  try {
    scenarios.value = ofKind((await listCorrelationScenarios(props.kind)).items);
  } finally {
    loading.value = false;
  }
}

useContextRefresh(() => guarded(refresh));

function startCreate() {
  editingId.value = null;
  copying.value = false;
  mode.value = "edit";
}

function startEdit(id: number) {
  editingId.value = id;
  copying.value = false;
  mode.value = "edit";
}

function startCopy(id: number) {
  editingId.value = id;
  copying.value = true;
  mode.value = "edit";
}

async function closeEditor() {
  mode.value = "list";
  await guarded(refresh);
}

async function run(item: CorrelationScenarioSummary) {
  const started = (await startCorrelationRun(item.id)).run;
  showToast(
    `Сценарий «${item.name}» запущен: ${
      isTraffic.value
        ? plural(started.total_events, "сессия", "сессии", "сессий")
        : plural(started.total_events, "событие", "события", "событий")
    }`,
    "success"
  );
  await refresh();
  runsFor.value = { id: item.id, name: item.name, expected: item.expected, runId: started.id };
}

async function stop(item: CorrelationScenarioSummary) {
  if (!item.last_run) return;
  await cancelCorrelationRun(item.last_run.id);
  await refresh();
}

function openRuns(item: CorrelationScenarioSummary) {
  runsFor.value = { id: item.id, name: item.name, expected: item.expected, runId: null };
}

function confirmRemove(item: CorrelationScenarioSummary) {
  requestConfirm({
    title: `Удалить сценарий «${item.name}»?`,
    message: `Удалить сценарий «${item.name}» вместе с историей прогонов?`,
    confirmLabel: "Удалить сценарий",
    danger: true,
    action: async () => {
      await deleteCorrelationScenario(item.id);
      showToast(`Сценарий «${item.name}» удалён`, "success");
      await refresh();
    },
  });
}

function syncPolling() {
  const needed = mode.value === "list" && runningCount.value > 0 && !feedLive.value;
  if (needed && !pollTimer) {
    pollTimer = setInterval(() => void refresh().catch(() => undefined), POLL_MS);
  } else if (!needed && pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

function startFeed() {
  if (!("WebSocket" in window)) return;
  feed = openLiveFeed(correlationScenariosStreamURL(), {
    onOpen: () => {
      feedLive.value = true;
    },
    onDown: () => {
      feedLive.value = false;
    },
    onMessage: (data) => {
      try {
        scenarios.value = ofKind((JSON.parse(data) as { items?: CorrelationScenarioSummary[] }).items || []);
        feedLive.value = true;
      } catch {
        return;
      }
    },
  });
}

watch([runningCount, mode, feedLive], syncPolling);

onMounted(() => {
  void guarded(refresh);
  startFeed();
});

onBeforeUnmount(() => {
  feed?.close();
  feed = undefined;
  if (pollTimer) clearInterval(pollTimer);
});
</script>

<template>
  <section class="correlation-page" :class="{ 'page-fill fill-stack': mode === 'list' }">
    <AppTablePanel
      v-if="mode === 'list'"
      class="fill-panel"
      :items="visibleScenarios"
      :colspan="6"
      unit="сценариев"
      :reset-key="scenarioSearch"
    >
      <template #title>
        <h2>{{ isTraffic ? "Сценарии трафика" : "Проверка корреляции" }}</h2>
        <span class="list-count">{{ runningCount }} идёт / {{ scenarios.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="scenarioSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск сценариев"
          aria-label="Поиск сценариев"
        />
      </template>
      <template #actions>
        <button class="primary-button compact-action" type="button" @click="startCreate">
          <Plus :size="15" /> Новый сценарий
        </button>
      </template>
      <template #head>
        <th>Сценарий</th>
        <th>{{ isTraffic ? "Сессии" : "Получатель" }}</th>
        <th>Шаги</th>
        <th>Последний прогон</th>
        <th>Вердикт</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Сценарий">
            <strong>{{ item.name }}</strong>
            <div v-if="item.description" class="muted small">{{ item.description }}</div>
          </td>
          <td :data-label="isTraffic ? 'Сессии' : 'Получатель'" class="mono small">{{ targetLabel(item.target) }}</td>
          <td data-label="Шаги">
            {{ plural(item.steps.length, "шаг", "шага", "шагов") }} ·
            {{
              isTraffic
                ? plural(item.total_events, "сессия", "сессии", "сессий")
                : plural(item.total_events, "событие", "события", "событий")
            }}
            <div class="muted small">{{ formatDuration(item.duration_ms) }}</div>
          </td>
          <td data-label="Последний прогон">
            <template v-if="item.last_run">
              <span class="run-badge" :class="runStatusClass(item.last_run.status)">
                {{ runStatusLabel(item.last_run.status) }}
                <template v-if="item.last_run.status === 'running'">
                  {{ item.last_run.sent_events }}/{{ item.last_run.total_events }}
                </template>
              </span>
              <div class="muted small">{{ shortDate(item.last_run.started_at) }}</div>
            </template>
            <span v-else class="muted small">—</span>
          </td>
          <td data-label="Вердикт">
            <span v-if="item.last_run" class="run-badge" :class="verdictClass(item.last_run.verdict)">
              {{ verdictLabel(item.last_run.verdict) }}
            </span>
            <span v-else class="muted small">—</span>
          </td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip v-if="item.last_run?.status === 'running'" text="Остановить">
                <button class="icon-button" type="button" @click.stop="guarded(() => stop(item))">
                  <Square :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-else text="Запустить">
                <button class="icon-button" type="button" @click.stop="guarded(() => run(item))">
                  <Play :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Прогоны и вердикт">
                <button class="icon-button" type="button" @click.stop="openRuns(item)">
                  <FileClock :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Редактировать">
                <button class="icon-button" type="button" @click.stop="startEdit(item.id)">
                  <Pencil :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Копировать">
                <button class="icon-button" type="button" @click.stop="startCopy(item.id)">
                  <Copy :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button class="icon-button" type="button" @click.stop="confirmRemove(item)">
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>
        <template v-if="loading">Загрузка…</template>
        <template v-else>Сценариев пока нет</template>
      </template>
    </AppTablePanel>

    <ScenarioEditor
      v-else
      :scenario-id="editingId"
      :copy="copying"
      :taken-names="scenarios.map((item) => item.name)"
      :kind="kind"
      @close="closeEditor"
    />

    <RunsDialog
      v-if="runsFor"
      :key="`${runsFor.id}-${runsFor.runId}`"
      :scenario-id="runsFor.id"
      :scenario-name="runsFor.name"
      :expected="runsFor.expected"
      :run-id="runsFor.runId"
      :traffic="isTraffic"
      @changed="guarded(refresh)"
      @close="runsFor = null"
    />
  </section>
</template>
