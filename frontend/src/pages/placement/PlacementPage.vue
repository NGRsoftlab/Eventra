<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useAppStore } from "../../app/state/store";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { placementStreamURL } from "../../shared/api/http";
import { openLiveFeed, type LiveFeed } from "../../shared/api/live-feed";
import { getPlacement, setNodeDraining, type PlacementNode, type PlacementOverview } from "../../shared/api/placement";

const { guarded, shortDate, requestConfirm, showToast } = useAppStore();

const overview = ref<PlacementOverview>({ generated_at: "", nodes: [], jobs: [], events: [] });
const loaded = ref(false);
let feed: LiveFeed | undefined;

function apply(next: PlacementOverview) {
  overview.value = next;
  loaded.value = true;
}

async function refresh() {
  apply(await getPlacement());
}

useContextRefresh(() => guarded(refresh));

onMounted(() => {
  void guarded(refresh);
  feed = openLiveFeed(placementStreamURL(), {
    onMessage: (data) => {
      try {
        apply(JSON.parse(data) as PlacementOverview);
      } catch {
        return;
      }
    },
  });
});

onBeforeUnmount(() => {
  feed?.close();
  feed = undefined;
});

const eventKinds: Record<string, string> = {
  placed: "размещена на генераторе",
  restarted: "перезапущена на том же генераторе",
  released: "снята с генератора, ждёт другой",
  moved: "перенесена на другой генератор",
  start_failed: "генератор не принял нагрузку",
  resized: "изменён темп",
  dropped: "снята насовсем, темп ушёл другим генераторам",
  completed: "отработала",
  stopped: "остановлена",
  stopped_after_console_loss: "остановлена: платформа молчала дольше аренды",
};

const reasons: Record<string, string> = {
  node_restarted: "генератор перезапустился",
  node_unhealthy: "генератор не отвечает",
  node_quarantined: "генератор в карантине",
  node_drained: "генератор выведен из работы",
  node_lost: "генератор пропал",
  node_joined: "добавился генератор",
  rebalance: "перераспределение между генераторами",
  equalize: "темп поделён поровну",
  shutdown: "остановка платформы",
  saved: "задачу изменили",
  restart: "задачу перезапустили",
  stop_all: "кнопка «Остановить всё»",
  lease_expired: "истекла аренда",
  lease_revoked: "аренду отозвали",
  stopped: "остановлена",
  completed: "отработала",
};

const sliceStates: Record<string, string> = {
  running: "работает",
  pending: "ждёт свободный генератор",
  stopping: "ждёт, пока старый генератор замолчит",
};

const jobNames = computed(() => new Map(overview.value.jobs.map((job) => [job.id, job.name])));

const sliceRows = computed(() =>
  overview.value.jobs.flatMap((job) =>
    job.slices.map((slice) => ({ ...slice, job_id: job.id, job_name: job.name, job_mode: job.mode }))
  )
);

const healthyNodes = computed(() => overview.value.nodes.filter((node) => node.healthy).length);
const runningSlices = computed(() => sliceRows.value.filter((slice) => slice.running).length);
const plannedEPS = computed(() => overview.value.jobs.reduce((sum, job) => sum + job.total_rate, 0));
const actualEPS = computed(() => overview.value.jobs.reduce((sum, job) => sum + job.actual_eps, 0));

const nodeSearch = ref("");
const visibleNodes = computed(() => {
  const needle = nodeSearch.value.trim().toLowerCase();
  if (!needle) return overview.value.nodes;
  return overview.value.nodes.filter((node) => node.name.toLowerCase().includes(needle));
});

const sliceSearch = ref("");
const visibleSlices = computed(() => {
  const needle = sliceSearch.value.trim().toLowerCase();
  if (!needle) return sliceRows.value;
  return sliceRows.value.filter((slice) =>
    `${slice.job_name} ${slice.host_name} ${slice.runtime_id}`.toLowerCase().includes(needle)
  );
});

const eventSearch = ref("");
const visibleEvents = computed(() => {
  const needle = eventSearch.value.trim().toLowerCase();
  if (!needle) return overview.value.events;
  return overview.value.events.filter((event) => {
    const haystack = [
      jobNames.value.get(event.job_id) || `#${event.job_id}`,
      eventKinds[event.kind] || event.kind,
      route(event),
      reasons[event.reason || ""] || "",
    ]
      .join(" ")
      .toLowerCase();
    return haystack.includes(needle);
  });
});

function eps(value: number) {
  if (!value) return "0";
  return value >= 100 ? Math.round(value).toLocaleString("ru-RU") : Number(value.toFixed(2)).toLocaleString("ru-RU");
}

function restarts(epoch: number) {
  return epoch > 1 ? `перезапусков: ${epoch - 1}` : "";
}

function seconds(ms: number) {
  return `${Math.max(0, Math.round(ms / 1000))} с`;
}

function toggleDrain(node: PlacementNode) {
  const draining = !node.draining;
  requestConfirm({
    title: draining ? "Вывести генератор из работы" : "Вернуть генератор в работу",
    message: draining
      ? `На "${node.name}" перестанут ставить новые шарды, а шарды задач на нескольких хостах уедут на другие генераторы. Задачи, привязанные только к нему, останутся на месте.`
      : `"${node.name}" снова получит шарды: задачи на нескольких хостах разложатся и на него, не чаще раза в минуту на задачу.`,
    confirmLabel: draining ? "Вывести" : "Вернуть",
    danger: draining,
    action: async () => {
      await setNodeDraining(node.host_id, draining);
      showToast(draining ? `"${node.name}" выведен из работы` : `"${node.name}" возвращён в работу`, "success");
    },
  });
}

function nodeState(node: PlacementNode) {
  if (node.draining) return { label: "выведен из работы", tone: "unknown" };
  if (node.quarantined) return { label: "карантин", tone: "degraded" };
  if (!node.healthy) return { label: "нет связи", tone: "offline" };
  return { label: "в работе", tone: "running" };
}

function nodeStateDetail(node: PlacementNode) {
  if (node.draining && node.drained_at) return `с ${shortDate(node.drained_at)}`;
  if (node.quarantined && node.quarantined_until) return `до ${shortDate(node.quarantined_until)}`;
  if (!node.healthy && node.unhealthy_since) {
    const fence = node.fenced_at ? `, замолчит не позже ${shortDate(node.fenced_at)}` : "";
    return `с ${shortDate(node.unhealthy_since)}${fence}`;
  }
  if (node.healthy_since) return `с ${shortDate(node.healthy_since)}`;
  return "";
}

function leaseLabel(node: PlacementNode) {
  if (!node.fenceable) return "не поддерживает";
  if (!node.lease) return "нет";
  if (node.lease.expired) return "истекла";
  return `ещё ${seconds(node.lease.remaining_ms)} из ${seconds(node.lease.ttl_ms)}`;
}

function features(node: PlacementNode) {
  const list = [];
  if (node.fenceable) list.push("аренда");
  if (node.resizable) list.push("смена темпа");
  return list.length ? list.join(", ") : "старая версия";
}

function reasonLabel(reason?: string) {
  if (!reason) return "";
  return reasons[reason] || reason;
}

function route(event: { from_host?: string; to_host?: string }) {
  if (event.from_host && event.to_host && event.from_host !== event.to_host) {
    return `${event.from_host} → ${event.to_host}`;
  }
  return event.to_host || event.from_host || "";
}
</script>

<template>
  <section class="view-grid overview-grid placement-grid">
    <div class="metric-panel" :class="{ 'metric-warning': loaded && healthyNodes < overview.nodes.length }">
      <span>Генераторы в работе</span>
      <strong>{{ healthyNodes }} / {{ overview.nodes.length }}</strong>
    </div>
    <div class="metric-panel">
      <span>Задачи</span>
      <strong>{{ overview.jobs.length.toLocaleString("ru-RU") }}</strong>
    </div>
    <div class="metric-panel">
      <span>Шарды работают</span>
      <strong>{{ runningSlices }} / {{ sliceRows.length }}</strong>
    </div>
    <div class="metric-panel">
      <span>EPS факт / план</span>
      <strong>{{ eps(actualEPS) }} / {{ eps(plannedEPS) }}</strong>
    </div>

    <AppTablePanel
      class="wide"
      :items="visibleNodes"
      :colspan="7"
      :rows="6"
      unit="генераторов"
      :reset-key="nodeSearch"
    >
      <template #title>
        <strong>Генераторы</strong>
      </template>
      <template #filters>
        <input
          v-model="nodeSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск генераторов"
          aria-label="Поиск генераторов"
        />
      </template>
      <template #head>
        <th>Генератор</th>
        <th>Состояние</th>
        <th>Аренда</th>
        <th>Возможности</th>
        <th>Шарды</th>
        <th>EPS факт / план</th>
        <th></th>
      </template>
      <template #default="{ rows }">
        <tr v-for="node in rows" :key="node.host_id">
          <td data-label="Генератор">
            <strong>{{ node.name }}</strong>
            <small>#{{ node.host_id }}</small>
          </td>
          <td data-label="Состояние">
            <span class="inline-status" :class="nodeState(node).tone">{{ nodeState(node).label }}</span>
            <small>{{ nodeStateDetail(node) }}</small>
          </td>
          <td data-label="Аренда">
            <AppTooltip :text="node.lease ? `Держит ${node.lease.holder}` : 'Аренды нет'" placement="bottom">
              <span>{{ leaseLabel(node) }}</span>
            </AppTooltip>
          </td>
          <td data-label="Возможности">{{ features(node) }}</td>
          <td data-label="Шарды">{{ node.slices }}</td>
          <td data-label="EPS">{{ eps(node.actual_eps) }} / {{ eps(node.planned_eps) }}</td>
          <td class="row-actions" data-label="">
            <button class="text-button compact-action" type="button" @click="toggleDrain(node)">
              {{ node.draining ? "Вернуть в работу" : "Вывести из работы" }}
            </button>
          </td>
        </tr>
      </template>
      <template #empty>Генераторов пока нет</template>
    </AppTablePanel>

    <AppTablePanel
      class="wide"
      :items="visibleSlices"
      :colspan="7"
      :rows="10"
      unit="шардов"
      :reset-key="sliceSearch"
    >
      <template #title>
        <strong>Шарды идущих задач</strong>
      </template>
      <template #filters>
        <input
          v-model="sliceSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск шардов"
          aria-label="Поиск шардов"
        />
      </template>
      <template #head>
        <th>Задача</th>
        <th>Шард</th>
        <th>Генератор</th>
        <th>Состояние</th>
        <th>EPS факт / план</th>
        <th>Отправлено / ошибки</th>
        <th>Изменена</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="slice in rows" :key="`${slice.job_id}-${slice.slot}`">
          <td data-label="Задача">
            <strong>{{ slice.job_name }}</strong>
            <small>{{ slice.runtime_id }}</small>
          </td>
          <td data-label="Шард">
            <strong>#{{ slice.slot }}</strong>
            <small v-if="restarts(slice.epoch)">{{ restarts(slice.epoch) }}</small>
          </td>
          <td data-label="Генератор">{{ slice.host_name }}</td>
          <td data-label="Состояние">
            <span class="inline-status" :class="slice.running ? 'running' : 'unknown'">
              {{ slice.running ? "работает" : sliceStates[slice.state] || slice.state }}
            </span>
            <small v-if="slice.stop_reason">{{ reasonLabel(slice.stop_reason) }}</small>
          </td>
          <td data-label="EPS">{{ eps(slice.actual_eps) }} / {{ eps(slice.rate) }}</td>
          <td data-label="Отправлено">
            {{ slice.sent.toLocaleString("ru-RU") }} / {{ slice.errors.toLocaleString("ru-RU") }}
          </td>
          <td data-label="Изменена">{{ shortDate(slice.updated_at) }}</td>
        </tr>
      </template>
      <template #empty>Идущих задач пока нет</template>
    </AppTablePanel>

    <AppTablePanel
      class="wide"
      :items="visibleEvents"
      :colspan="6"
      :rows="12"
      unit="событий"
      :reset-key="eventSearch"
    >
      <template #title>
        <strong>Журнал размещения</strong>
      </template>
      <template #filters>
        <input
          v-model="eventSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск по журналу"
          aria-label="Поиск по журналу"
        />
      </template>
      <template #head>
        <th>Время</th>
        <th>Задача</th>
        <th>Событие</th>
        <th>Генератор</th>
        <th>Темп</th>
        <th>Причина</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="event in rows" :key="event.id">
          <td data-label="Время">{{ shortDate(event.at) }}</td>
          <td data-label="Задача">
            <strong>{{ jobNames.get(event.job_id) || `#${event.job_id}` }}</strong>
            <small v-if="event.slot !== undefined">шард #{{ event.slot }}</small>
          </td>
          <td data-label="Событие">{{ eventKinds[event.kind] || event.kind }}</td>
          <td data-label="Генератор">{{ route(event) }}</td>
          <td data-label="Темп">{{ event.rate ? eps(event.rate) : "" }}</td>
          <td data-label="Причина">{{ reasonLabel(event.reason) }}</td>
        </tr>
      </template>
      <template #empty>Журнал пуст</template>
    </AppTablePanel>
  </section>
</template>
