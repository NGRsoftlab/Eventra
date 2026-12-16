<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Play, Plus, RefreshCw, Square, X } from "lucide-vue-next";
import AppRowMenu, { type RowMenuItem } from "../../shared/ui/AppRowMenu.vue";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useAppStore } from "../../app/state/store";
import {
  deleteGeneratorJob,
  getGeneratorJob,
  getGeneratorJobs,
  getLoadJobExecutors,
  saveGeneratorJob,
  startSavedGeneratorJob,
  stopSavedGeneratorJob,
  type LoadJobExecutorOption,
} from "../../shared/api/load-jobs";
import type { GeneratorConfig, GeneratorJobSummary } from "../../shared/api/types";

type Profile = "imix" | "fixed" | "syn" | "icmp";

const { showToast, requestConfirm, guarded } = useAppStore();

const jobs = ref<GeneratorJobSummary[]>([]);
const executors = ref<LoadJobExecutorOption[]>([]);
const loading = ref(false);
const error = ref("");
const formOpen = ref(false);
const formDialog = ref<HTMLElement | null>(null);
useModalDialog(formDialog, closeForm);
const saving = ref(false);
const editingID = ref(0);
const editingMode = ref("single");
const editingHostIDs = ref<number[]>([]);
const editingRunning = ref(false);
let refreshTimer: number | null = null;

const form = reactive({
  name: "",
  executorID: 0,
  iface: "",
  profile: "imix" as Profile,
  frameSize: 1514,
  flows: 512,
  pps: 1000000,
  duration: "60s",
  srcIP: "10.0.0.1",
  dstIP: "198.51.100.1",
  dstMAC: "",
  vlan: 0,
});

const profileOptions = [
  { value: "imix", label: "IMIX 60/25/15 · 64/570/1514 Б" },
  { value: "fixed", label: "UDP, один размер" },
  { value: "syn", label: "TCP SYN" },
  { value: "icmp", label: "ICMP echo" },
];

const wireExecutors = computed(() => executors.value.filter((item) => (item.wire_interfaces?.length ?? 0) > 0));
const runningCount = computed(() => jobs.value.filter((item) => item.running).length);
const jobSearch = ref("");
const visibleJobs = computed(() => {
  const needle = jobSearch.value.trim().toLowerCase();
  if (!needle) return jobs.value;
  return jobs.value.filter((job) =>
    `${job.name} ${job.target} ${job.executor_host_name ?? ""}`.toLowerCase().includes(needle)
  );
});
const interfaces = computed(() => {
  const executor = wireExecutors.value.find((item) => item.id === form.executorID);
  return executor?.wire_interfaces ?? [];
});
const meanFrameBytes = computed(() => {
  if (form.profile !== "imix") return Number(form.frameSize) || 0;
  const flows = Math.max(1, Math.min(4096, Number(form.flows) || 512));
  let total = 0;
  for (let index = 0; index < flows; index += 1) {
    const slot = index % 20;
    total += slot < 12 ? 64 : slot < 17 ? 570 : 1514;
  }
  return total / flows;
});
const plannedGbps = computed(() => (Number(form.pps) * (meanFrameBytes.value + 20) * 8) / 1e9);
const formError = computed(() => {
  if (!form.name.trim()) return "Укажите имя потока";
  if (!wireExecutors.value.length)
    return "Нет генератора с разрешёнными интерфейсами: добавьте карту в agent.json хоста";
  if (!form.executorID) return "Выберите генератор";
  if (!form.iface) return "Выберите интерфейс";
  if (!(Number(form.pps) > 0)) return "Темп должен быть больше нуля";
  if (
    form.profile !== "imix" &&
    (Number(form.frameSize) < 60 || Number(form.frameSize) > (Number(form.vlan) > 0 ? 1518 : 1514))
  ) {
    return "Размер кадра 60..1514 без тега и до 1518 с тегом";
  }
  return "";
});

const executorOptions = computed(() =>
  wireExecutors.value.map((item) => ({
    value: item.id,
    label: item.available ? item.name : `${item.name} · недоступен`,
  }))
);
const interfaceOptions = computed(() => interfaces.value.map((name) => ({ value: name, label: name })));

watch(
  () => form.executorID,
  () => {
    if (!interfaces.value.includes(form.iface)) form.iface = interfaces.value[0] || "";
  }
);

watch(interfaces, (list) => {
  if (!list.includes(form.iface)) form.iface = list[0] || "";
});

watch(wireExecutors, (list) => {
  if (form.executorID && list.some((item) => item.id === form.executorID)) return;
  form.executorID = list[0]?.id ?? 0;
});

function errorText(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

async function load() {
  loading.value = true;
  try {
    const [jobResponse, executorResponse] = await Promise.all([getGeneratorJobs(), getLoadJobExecutors()]);
    jobs.value = jobResponse.items
      .filter((item) => item.protocol === "wireload")
      .sort(
        (left, right) =>
          left.name.localeCompare(right.name, "ru", { numeric: true, sensitivity: "base" }) || left.id - right.id
      );
    executors.value = executorResponse.items;
    error.value = "";
  } catch (err) {
    error.value = errorText(err);
  } finally {
    loading.value = false;
  }
}

function resetForm() {
  form.name = `Нагрузка ${new Date().toLocaleString("ru-RU", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" })}`;
  form.executorID = wireExecutors.value[0]?.id ?? 0;
  form.iface = interfaces.value[0] || "";
  form.profile = "imix";
  form.frameSize = 1514;
  form.flows = 512;
  form.pps = 1000000;
  form.duration = "60s";
  form.srcIP = "10.0.0.1";
  form.dstIP = "198.51.100.1";
  form.dstMAC = "";
  form.vlan = 0;
}

function openCreate() {
  error.value = "";
  editingID.value = 0;
  editingMode.value = "single";
  editingHostIDs.value = [];
  editingRunning.value = false;
  resetForm();
  formOpen.value = true;
  void load();
}

async function openEdit(job: GeneratorJobSummary) {
  error.value = "";
  try {
    const { item } = await getGeneratorJob(job.id);
    const source = item.config?.sources?.[0];
    const wire = source?.wire_load || {};
    editingID.value = item.id;
    editingMode.value = item.executor_mode || "single";
    editingHostIDs.value = item.executor_host_ids || [];
    editingRunning.value = item.running;
    form.name = item.name;
    form.executorID = item.executor_host_id ?? 0;
    form.iface = wire.interface || "";
    form.profile = (wire.profile as Profile) || "imix";
    form.frameSize = wire.frame_size || 1514;
    form.flows = wire.flows || 512;
    form.pps = source?.generation?.eps || 1000000;
    form.duration = item.config?.duration || "";
    form.srcIP = wire.src_ip || "10.0.0.1";
    form.dstIP = wire.dst_ip || "198.51.100.1";
    form.dstMAC = wire.dst_mac || "";
    form.vlan = wire.vlan || 0;
    formOpen.value = true;
  } catch (err) {
    error.value = errorText(err);
  }
}

function closeForm() {
  formOpen.value = false;
  editingID.value = 0;
  editingRunning.value = false;
}

function buildConfig(): GeneratorConfig {
  return {
    duration: form.duration.trim(),
    sources: [
      {
        name: `${form.profile} ${form.iface}`,
        type: "wireload",
        generation: { eps: Number(form.pps) },
        wire_load: {
          interface: form.iface,
          profile: form.profile,
          frame_size: form.profile === "imix" ? 0 : Number(form.frameSize),
          flows: Number(form.flows) || 512,
          src_ip: form.srcIP.trim(),
          dst_ip: form.dstIP.trim(),
          dst_mac: form.dstMAC.trim(),
          vlan: Number(form.vlan) || 0,
        },
      },
    ],
  };
}

async function persist(stopRunning: boolean) {
  if (formError.value) {
    error.value = formError.value;
    return;
  }
  const id = editingID.value;
  saving.value = true;
  error.value = "";
  try {
    const saved = await saveGeneratorJob(
      {
        id: id || undefined,
        name: form.name.trim(),
        config: buildConfig(),
        executor_host_id: form.executorID,
        executor_mode: id ? editingMode.value : "single",
        executor_host_ids: id ? editingHostIDs.value : [],
      },
      { stopRunning }
    );
    if (!id) {
      await startSavedGeneratorJob(saved.item.id);
      showToast("Поток запущен", "success");
    } else {
      showToast(stopRunning ? "Поток остановлен и сохранён" : "Поток сохранён", "success");
    }
    closeForm();
    await load();
  } catch (err) {
    error.value = errorText(err);
  } finally {
    saving.value = false;
  }
}

function submit() {
  if (formError.value) {
    error.value = formError.value;
    return;
  }
  if (editingID.value && editingRunning.value) {
    requestConfirm({
      title: "Поток работает",
      message: `Новые настройки применятся после остановки. Остановить поток «${form.name.trim()}» и сохранить?`,
      confirmLabel: "Остановить и сохранить",
      danger: true,
      action: () => persist(true),
    });
    return;
  }
  void persist(false);
}

function rowMenuItems(): RowMenuItem[] {
  return [
    { value: "edit", label: "Редактировать" },
    { value: "delete", label: "Удалить", danger: true },
  ];
}

function onRowMenuSelect(job: GeneratorJobSummary, action: string) {
  if (action === "edit") void openEdit(job);
  if (action === "delete") removeJob(job);
}

function startJob(job: GeneratorJobSummary) {
  guarded(async () => {
    try {
      await startSavedGeneratorJob(job.id);
      await load();
    } catch (err) {
      error.value = errorText(err);
    }
  });
}

function stopJob(job: GeneratorJobSummary) {
  guarded(async () => {
    try {
      await stopSavedGeneratorJob(job.id);
      await load();
    } catch (err) {
      error.value = errorText(err);
    }
  });
}

function removeJob(job: GeneratorJobSummary) {
  requestConfirm({
    title: "Удалить поток",
    message: `Удалить поток "${job.name}"?`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteGeneratorJob(job.id);
      await load();
      showToast("Поток удалён", "success");
    },
  });
}

function actualPPS(job: GeneratorJobSummary) {
  if (!job.running || !job.started_at) return 0;
  const started = Date.parse(job.started_at);
  if (!Number.isFinite(started)) return 0;
  const seconds = Math.max(0.2, (Date.now() - started) / 1000);
  return job.sent / seconds;
}

function formatPPS(value: number) {
  if (!value) return "—";
  if (value >= 1e6) return `${(value / 1e6).toFixed(2)}M`;
  if (value >= 1e3) return `${(value / 1e3).toFixed(1)}k`;
  return Math.round(value).toLocaleString("ru-RU");
}

function formatCount(value: number) {
  return (value || 0).toLocaleString("ru-RU");
}

onMounted(() => {
  void load();
  refreshTimer = window.setInterval(() => {
    if (!loading.value && !formOpen.value) void load();
  }, 3000);
});

onBeforeUnmount(() => {
  if (refreshTimer !== null) window.clearInterval(refreshTimer);
});
</script>

<template>
  <section class="load-page page-fill fill-stack">
    <div class="load-runtime fill-layout">
      <AppTablePanel
        class="load-runtime-panel fill-panel"
        table-class="load-jobs-table"
        :items="visibleJobs"
        :total="jobs.length"
        :colspan="7"
        unit="потоков"
        :reset-key="jobSearch"
      >
        <template #title>
          <h2>Потоки нагрузки</h2>
          <span class="list-count">{{ runningCount }} активных / {{ jobs.length }}</span>
        </template>
        <template #filters>
          <input
            v-model="jobSearch"
            class="filter-input filter-search"
            type="search"
            placeholder="Поиск потоков"
            aria-label="Поиск потоков"
          />
        </template>
        <template #actions>
          <button class="text-button" type="button" :disabled="loading" @click="load()">
            <RefreshCw :size="15" /> Обновить
          </button>
          <button class="primary-button compact-action" type="button" @click="openCreate">
            <Plus :size="15" /> Новый поток
          </button>
        </template>
        <template #head>
          <th>Поток</th>
          <th>Генератор</th>
          <th class="load-status-col">Статус</th>
          <th class="load-numeric-heading">pps план</th>
          <th class="load-numeric-heading">pps факт</th>
          <th class="load-numeric-heading">Отправлено</th>
          <th class="load-actions-heading"></th>
        </template>
        <template #default="{ rows }">
          <tr v-for="job in rows" :key="job.id" class="load-job-row" @click="openEdit(job)">
            <td data-label="Поток">
              <div class="load-job-cell">
                <div class="load-job-name">
                  <button class="table-row-select" type="button" @click.stop="openEdit(job)">
                    <strong>{{ job.name }}</strong>
                  </button>
                  <span class="muted small">{{ job.target }}</span>
                </div>
              </div>
            </td>
            <td data-label="Генератор">
              <span class="muted">{{
                job.executor_host_name || (job.executor_host_id ? `#${job.executor_host_id}` : "встроенный")
              }}</span>
            </td>
            <td class="load-status-col" data-label="Статус">
              <span class="load-status-cell">
                <span class="load-dot" :class="{ running: job.running }"></span>
                {{ job.running ? "работает" : job.state || "остановлен" }}
              </span>
              <span v-if="job.errors" class="danger-cell small">{{ job.errors }} ошибок</span>
            </td>
            <td class="load-numeric-cell" data-label="pps план">{{ formatPPS(job.planned_rate) }}</td>
            <td class="load-numeric-cell" data-label="pps факт">{{ formatPPS(actualPPS(job)) }}</td>
            <td class="load-numeric-cell" data-label="Отправлено">{{ formatCount(job.sent) }}</td>
            <td class="row-actions load-row-actions" data-label="" @click.stop>
              <div class="load-action-buttons">
                <button
                  v-if="!job.running"
                  class="icon-button"
                  type="button"
                  aria-label="Запустить поток"
                  @click="startJob(job)"
                >
                  <Play :size="16" />
                </button>
                <button v-else class="icon-button" type="button" aria-label="Остановить поток" @click="stopJob(job)">
                  <Square :size="16" />
                </button>
                <AppRowMenu
                  :items="rowMenuItems()"
                  aria-label="Действия с потоком"
                  @select="onRowMenuSelect(job, $event)"
                />
              </div>
            </td>
          </tr>
        </template>
        <template #empty>Потоков пока нет</template>
      </AppTablePanel>
      <div v-if="error" class="corr-warning wire-load-error">{{ error }}</div>
    </div>

    <Transition name="app-modal">
      <div v-if="formOpen" class="modal-backdrop" @click.self="closeForm">
        <form
          ref="formDialog"
          class="orchestration-config-dialog wire-load-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="wire-load-title"
          @submit.prevent="submit"
        >
          <div class="preview-dialog-head">
            <h2 id="wire-load-title">{{ editingID ? "Изменить поток" : "Новый поток нагрузки" }}</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeForm">
              <X :size="16" />
            </button>
          </div>
          <div class="wire-load-form">
            <label class="tpl-field wire-load-wide">
              <span>Имя потока</span>
              <input v-model="form.name" class="filter-input" placeholder="Нагрузка на сенсор" />
            </label>
            <label class="tpl-field wire-load-wide">
              <span>Генератор</span>
              <AppSelect v-model="form.executorID" :options="executorOptions" aria-label="Генератор" />
            </label>
            <label class="tpl-field">
              <span>Интерфейс</span>
              <AppSelect v-model="form.iface" :options="interfaceOptions" aria-label="Интерфейс" />
            </label>
            <label class="tpl-field">
              <span>Профиль</span>
              <AppSelect v-model="form.profile" :options="profileOptions" aria-label="Профиль" />
            </label>
            <label v-if="form.profile !== 'imix'" class="tpl-field">
              <span>Размер кадра, байт</span>
              <input
                v-model.number="form.frameSize"
                class="filter-input"
                type="number"
                min="60"
                :max="form.vlan ? 1518 : 1514"
              />
            </label>
            <label class="tpl-field">
              <span>Потоков (5-туплов)</span>
              <input v-model.number="form.flows" class="filter-input" type="number" min="1" max="4096" />
            </label>
            <label class="tpl-field">
              <span>Кадров в секунду</span>
              <input v-model.number="form.pps" class="filter-input" type="number" min="1" />
            </label>
            <label class="tpl-field">
              <span>Длительность</span>
              <input v-model="form.duration" class="filter-input" placeholder="60s, 5m, 1h" />
            </label>
            <label class="tpl-field">
              <span>VLAN</span>
              <input v-model.number="form.vlan" class="filter-input" type="number" min="0" max="4094" />
            </label>
            <label class="tpl-field">
              <span>IP источника</span>
              <input v-model="form.srcIP" class="filter-input" placeholder="10.0.0.1" />
            </label>
            <label class="tpl-field">
              <span>IP назначения</span>
              <input v-model="form.dstIP" class="filter-input" placeholder="198.51.100.1" />
            </label>
            <label class="tpl-field wire-load-wide">
              <span>MAC назначения</span>
              <input v-model="form.dstMAC" class="filter-input" placeholder="пусто — широковещательный" />
            </label>
            <div class="wire-load-summary wire-load-wide">
              <span>
                План: <strong>{{ formatPPS(Number(form.pps)) }} кадров/с</strong> ·
                <strong>{{ plannedGbps.toFixed(2) }} Гбит/с на интерфейсе</strong> (L1, с преамбулой и межкадровым
                интервалом)
              </span>
              <span class="muted small">
                Средний кадр {{ Math.round(meanFrameBytes) }} Б. Значение уходит как generation.eps источника, задача
                получает темп шарда и лимит по времени.
              </span>
            </div>
            <p v-if="formError" class="field-error wire-load-wide">{{ formError }}</p>
            <p v-if="editingRunning" class="muted small wire-load-wide">
              Поток работает: сохранение остановит его, новые настройки применятся после запуска.
            </p>
            <div class="wire-load-actions wire-load-wide">
              <button class="text-button" type="button" @click="closeForm">Отмена</button>
              <button class="primary-button" type="submit" :disabled="saving || Boolean(formError)">
                {{ saving ? (editingID ? "Сохранение…" : "Запуск…") : editingID ? "Сохранить" : "Создать и запустить" }}
              </button>
            </div>
          </div>
        </form>
      </div>
    </Transition>
  </section>
</template>
