<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  CircleHelp,
  Eye,
  FileText,
  Folder,
  FolderInput,
  FolderPlus,
  GripVertical,
  OctagonX,
  Play,
  Plus,
  Save,
  Send,
  SlidersHorizontal,
  Square,
  Trash2,
  X,
} from "lucide-vue-next";
import AppRowMenu from "../../shared/ui/AppRowMenu.vue";
import AppPasswordInput from "../../shared/ui/AppPasswordInput.vue";
import AppPrompt from "../../shared/ui/AppPrompt.vue";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import GeneratorPreviewModal from "../../shared/ui/GeneratorPreviewModal.vue";
import TargetCell from "../../shared/ui/TargetCell.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { setContextMenuActions, writeClipboard } from "../../shared/ui/context-menu";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useAppStore } from "../../app/state/store";
import type { GeneratorIssue, GeneratorSourceTab } from "../../app/state/lib/generator-config";
import { MAX_EVENT_LIMIT, scheduleTZOptions, sourceTLSEnabled } from "../../app/state/lib/generator-config";
import { plural } from "../../app/state/lib/format";
import {
  defaultReceiverPortForProtocol,
  isDefaultReceiverPort,
  jdbcDriverSupportsCACertificate,
  jdbcDriverSupportsClientCertificate,
  protocolSupportsTLS,
  protocolSupportsTLSToggle,
  protocolTLSFollowsTransport,
  protocolTLSIsAlwaysOn,
  transportIsStream,
} from "../../app/state/lib/protocol";
import { getGeneratorJobRunErrors, getGeneratorJobRuns, getTemplate } from "../../shared/api/client";
import {
  ALL_EXECUTORS_ID,
  EXTERNAL_EXECUTORS_ID,
  PICKED_EXECUTORS_ID,
  EXECUTOR_MODE_ALL,
  EXECUTOR_MODE_EXTERNAL,
  EXECUTOR_MODE_SET,
  getLoadJobExecutors,
  startSavedGeneratorJob,
  stopSavedGeneratorJob,
  type LoadJobExecutorOption,
} from "../../shared/api/load-jobs";
import { NO_FOLDER, useLoadFolders, type FolderStats } from "./useLoadFolders";
import AppTagPicker from "../../shared/ui/AppTagPicker.vue";
import type {
  GeneratorJobSummary,
  GeneratorVerdict,
  LoadJobRun,
  LoadJobFolder,
  LoadJobRunError,
  TemplateRecord,
} from "../../shared/api/types";

const {
  generatorJobs,
  runtimeReservations,
  configFilter,
  loadMode,
  selectedGeneratorJob,
  generatorForm,
  knownExecutors,
  generatorSources,
  generatorPreview,
  generatorPreviewStats,
  sendingSourceEvent,
  generatorTemplateOptions,
  generatorExactTemplateOptions,
  generatorPlannedRate,
  generatorFormIssues,
  sourceProtocol,
  guarded,
  refreshAll,
  pickGeneratorJob,
  newGeneratorJob,
  duplicateGeneratorJob,
  addGeneratorSource: storeAddGeneratorSource,
  removeGeneratorSource: storeRemoveGeneratorSource,
  addScheduleWindow,
  removeScheduleWindow,
  renderGeneratorPreview,
  sendGeneratorSourceEvent,
  persistGeneratorJob,
  startGeneratorJob,
  restartGeneratorJob,
  haltGenerator,
  confirmRemoveGeneratorJob,
  confirmEmergencyStopGenerators,
  requestConfirm,
  showToast,
} = useAppStore();

const eventJobs = computed(() => generatorJobs.value.filter((item) => item.protocol !== "wireload"));

const hasRunningJobs = computed(() => eventJobs.value.some((item) => item.running));

const designerBaseline = ref("");

function designerSnapshot() {
  return JSON.stringify({ form: generatorForm, sources: generatorSources.value });
}

const designerDirty = computed(() => loadMode.value === "designer" && designerSnapshot() !== designerBaseline.value);

function backToRuntime() {
  if (!designerDirty.value) {
    loadMode.value = "runtime";
    return;
  }
  requestConfirm({
    title: "Несохранённые изменения",
    message: "Изменения задачи не сохранены. Выйти без сохранения?",
    confirmLabel: "Выйти",
    danger: true,
    action: async () => {
      loadMode.value = "runtime";
    },
  });
}

function warnBeforeUnload(event: BeforeUnloadEvent) {
  if (!designerDirty.value) return;
  event.preventDefault();
  event.returnValue = "";
}

const previewOpen = ref(false);
const rawTemplateOpen = ref(false);
const rawTemplateDialog = ref<HTMLElement | null>(null);
useModalDialog(rawTemplateDialog, () => (rawTemplateOpen.value = false));
const rawTemplate = ref<TemplateRecord | null>(null);
const loadStateFilter = ref<"all" | "running" | "stopped" | "sla_failed">("all");
const loadStateOptions = [
  { value: "all", label: "Все состояния" },
  { value: "running", label: "Запущенные" },
  { value: "stopped", label: "Остановленные" },
  { value: "sla_failed", label: "SLA failed" },
];
const protocolOptions = [
  { value: "syslog", label: "syslog" },
  { value: "raw", label: "raw" },
  { value: "beats", label: "beats" },
  { value: "netflow", label: "netflow" },
  { value: "jdbc", label: "jdbc" },
  { value: "http", label: "http" },
  { value: "kafka", label: "kafka" },
  { value: "snmptrap", label: "snmptrap" },
];
const tzOptions = scheduleTZOptions();
const syslogFramingOptions = [
  { value: "lf", label: "lf (перевод строки)" },
  { value: "octet", label: "octet-counting (RFC 6587)" },
];
const rawEncodingOptions = [
  { value: "text", label: "text" },
  { value: "hex", label: "hex" },
  { value: "base64", label: "base64" },
];
const beatsCodecOptions = [
  { value: "json", label: "json (объект как событие)" },
  { value: "plain", label: "plain (строкой в message)" },
];
const rawCodecOptions = [
  { value: "none", label: "как есть" },
  { value: "json_lines", label: "json_lines (событие в одну строку)" },
];
const udpOversizeOptions = [
  { value: "truncate", label: "обрезать" },
  { value: "error", label: "ошибка" },
  { value: "allow", label: "отправить как есть" },
];
const kafkaAuthOptions = [
  { value: "none", label: "без SASL" },
  { value: "plain", label: "SASL/PLAIN" },
  { value: "scram-sha-256", label: "SASL/SCRAM-SHA-256" },
  { value: "scram-sha-512", label: "SASL/SCRAM-SHA-512" },
];
const kafkaCompressionOptions = [
  { value: "none", label: "none" },
  { value: "gzip", label: "gzip" },
  { value: "snappy", label: "snappy" },
  { value: "lz4", label: "lz4" },
  { value: "zstd", label: "zstd" },
];
const kafkaAcksOptions = [
  { value: "all", label: "all" },
  { value: "leader", label: "leader" },
  { value: "none", label: "none" },
];
const jdbcDriverOptions = [
  { value: "postgres", label: "postgres" },
  { value: "oracle", label: "oracle" },
  { value: "mssql", label: "mssql" },
  { value: "mysql", label: "mysql" },
  { value: "clickhouse", label: "clickhouse" },
];
const jdbcDefaultPorts: Record<string, number> = {
  postgres: 5432,
  oracle: 1521,
  mssql: 1433,
  mysql: 3306,
  clickhouse: 9000,
};
const httpSchemeOptions = [
  { value: "http", label: "http" },
  { value: "https", label: "https" },
];
const httpMethodOptions = [
  { value: "POST", label: "POST" },
  { value: "PUT", label: "PUT" },
  { value: "DELETE", label: "DELETE" },
  { value: "GET", label: "GET" },
];
const netflowVersionOptions = [
  { value: 5, label: "v5" },
  { value: 9, label: "v9" },
  { value: 10, label: "v10 (IPFIX)" },
];
const snmpVersionOptions = [
  { value: "v2c", label: "v2c" },
  { value: "v1", label: "v1" },
];
// Бэкенд разбирает длительность через time.ParseDuration, а он не знает единицу «d»:
// сутки задаются часами.
const durationHint = [
  "h — часы, m — минуты, s — секунды; можно склеивать: 1h30m.",
  "Суток нет: 48h. Пусто или «forever» — до ручной остановки.",
].join("\n");
const eventsHint = [
  "Сколько событий сгенерировать за прогон. В счёт идут и отправленные, и ушедшие с ошибкой, и отброшенные.",
  "Число делится между генераторами поровну, каждый останавливается ровно на своей доле.",
].join("\n");
const filteredLoadJobs = computed(() => {
  const needle = configFilter.value.trim().toLowerCase();
  return eventJobs.value
    .filter((item) => {
      if (loadStateFilter.value === "running") return item.running || item.state === "running";
      if (loadStateFilter.value === "stopped") return !item.running && item.state !== "running";
      if (loadStateFilter.value === "sla_failed") return item.verdict && !item.verdict.passed;
      return true;
    })
    .filter((item) => {
      if (!needle) return true;
      return [item.name, item.state, item.target, item.last_error || ""].some((value) =>
        String(value || "")
          .toLowerCase()
          .includes(needle)
      );
    })
    .slice()
    .sort((left, right) => left.name.localeCompare(right.name, "ru", { numeric: true, sensitivity: "base" }));
});

const loadFiltering = computed(() => configFilter.value.trim() !== "" || loadStateFilter.value !== "all");
const loadFolders = useLoadFolders({ jobs: eventJobs, visibleJobs: filteredLoadJobs, filtering: loadFiltering });
const loadRows = loadFolders.rows;
const promptDialog = ref<InstanceType<typeof AppPrompt> | null>(null);

const loadSummary = computed(() => {
  const jobs = loadFiltering.value
    ? `${filteredLoadJobs.value.length} из ${eventJobs.value.length} задач`
    : `${eventJobs.value.length} задач`;
  const folders = loadFolders.folders.value.length;
  return folders > 0 ? `${jobs} · папок: ${folders}` : jobs;
});

function continuedFolder(rows: { kind: string; folderID?: number }[]) {
  const first = rows[0];
  if (!first || first.kind !== "job" || !first.folderID) return null;
  return loadFolders.folderByID.value.get(first.folderID) || null;
}

function folderJobs(folder: LoadJobFolder) {
  return loadFolders.jobsByFolder.value.get(folder.id) || [];
}

function folderStatusLabel(stats: FolderStats) {
  return `${stats.running} / ${stats.total}`;
}

async function askFolderName(title: string, value = "", confirmLabel = "Сохранить") {
  const name = await promptDialog.value?.show({ title, label: "Название папки", value, confirmLabel });
  return name?.trim() || null;
}

async function createFolder(jobIDs: number[] = []) {
  const name = await askFolderName("Новая папка", "", "Создать");
  if (!name) return;
  await guarded(async () => {
    const folder = await loadFolders.create(name);
    if (jobIDs.length > 0) await loadFolders.move(folder.id, jobIDs);
    showToast(`Папка «${folder.name}» создана`, "success");
  });
}

async function renameFolder(folder: LoadJobFolder) {
  const name = await askFolderName("Переименовать папку", folder.name);
  if (!name || name === folder.name) return;
  await guarded(async () => {
    const saved = await loadFolders.rename(folder.id, name);
    showToast(`Папка переименована в «${saved.name}»`, "success");
  });
}

function confirmDeleteFolder(folder: LoadJobFolder) {
  const count = folderJobs(folder).length;
  requestConfirm({
    title: "Удалить папку",
    message:
      count > 0
        ? `Удалить папку «${folder.name}»? Задачи из неё (${count}) останутся в списке без папки.`
        : `Удалить пустую папку «${folder.name}»?`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await loadFolders.remove(folder.id);
      showToast(`Папка «${folder.name}» удалена`, "success");
    },
  });
}

async function runForFolder(
  jobs: GeneratorJobSummary[],
  run: (id: number) => Promise<unknown>,
  verb: string,
  failedVerb: string
) {
  const failures: string[] = [];
  for (const job of jobs) {
    try {
      await run(job.id);
    } catch (err) {
      failures.push(`${job.name}: ${err instanceof Error ? err.message : String(err)}`);
    }
  }
  await refreshAll();
  if (failures.length > 0) {
    throw new Error(`${failedVerb} ${failures.length} из ${jobs.length}: ${failures.join("; ")}`);
  }
  showToast(`${verb}: ${jobs.length}`, "success");
}

function confirmStartFolder(folder: LoadJobFolder) {
  const jobs = folderJobs(folder).filter((job) => !job.running);
  if (jobs.length === 0) return;
  requestConfirm({
    title: "Запустить папку",
    message: `Запустить задачи папки «${folder.name}» (${jobs.length})? Уже работающие не трогаются.`,
    confirmLabel: "Запустить",
    danger: false,
    action: () => runForFolder(jobs, startSavedGeneratorJob, "Запущено задач", "Не запустились"),
  });
}

function stopFolder(folder: LoadJobFolder) {
  const jobs = folderJobs(folder).filter((job) => job.running);
  if (jobs.length === 0) return;
  return guarded(() => runForFolder(jobs, stopSavedGeneratorJob, "Остановлено задач", "Не остановились"));
}

function folderMenuItems(stats: FolderStats) {
  return [
    { value: "start", label: "Запустить все", disabled: stats.running === stats.total },
    { value: "stop", label: "Остановить все", disabled: stats.running === 0 },
    { value: "rename", label: "Переименовать" },
    { value: "delete", label: "Удалить папку", danger: true },
  ];
}

function onFolderMenuSelect(folder: LoadJobFolder, action: string) {
  if (action === "start") return confirmStartFolder(folder);
  if (action === "stop") return stopFolder(folder);
  if (action === "rename") return renameFolder(folder);
  if (action === "delete") return confirmDeleteFolder(folder);
}

function folderLabel(folderID: number) {
  return folderID === NO_FOLDER ? "без папки" : `«${loadFolders.folderByID.value.get(folderID)?.name || folderID}»`;
}

async function moveJobTo(job: GeneratorJobSummary, folderID: number) {
  await guarded(async () => {
    await loadFolders.move(folderID, [job.id]);
    showToast(
      folderID === NO_FOLDER ? `«${job.name}» вынесена из папки` : `«${job.name}» → ${folderLabel(folderID)}`,
      "success",
      2500
    );
  });
}

function dropOnFolder(folderID: number) {
  const job = loadFolders.takeDrop(folderID);
  if (job) void moveJobTo(job, folderID);
}

function rowDropClass(folderID: number) {
  return { "load-drop-target": loadFolders.dropFolder.value === folderID };
}

const NEW_FOLDER_CHOICE = -1;
const moveDialogJob = ref<GeneratorJobSummary | null>(null);
const moveDialog = ref<HTMLElement | null>(null);
useModalDialog(moveDialog, () => (moveDialogJob.value = null));
const moveDialogTarget = ref<number>(NO_FOLDER);

const moveDialogOptions = computed(() => [
  ...loadFolders.folders.value.map((folder) => ({ value: folder.id, label: folder.name })),
  { value: NO_FOLDER, label: "Без папки" },
  { value: NEW_FOLDER_CHOICE, label: "Новая папка…" },
]);

function openMoveDialog(job: GeneratorJobSummary) {
  moveDialogJob.value = job;
  const current = loadFolders.jobFolder(job);
  const firstOther = loadFolders.folders.value.find((folder) => folder.id !== current);
  moveDialogTarget.value = current === NO_FOLDER ? (firstOther?.id ?? NEW_FOLDER_CHOICE) : current;
}

async function confirmMoveDialog() {
  const job = moveDialogJob.value;
  const target = moveDialogTarget.value;
  moveDialogJob.value = null;
  if (!job) return;
  if (target === NEW_FOLDER_CHOICE) return createFolder([job.id]);
  if (target === loadFolders.jobFolder(job)) return;
  await moveJobTo(job, target);
}

// Источники свёрнуты в аккордеон, поэтому нативная валидация required не годится:
// скрытое поле не фокусируется и сабмит блокируется без объяснения. Считаем всё сами,
// одним списком: и текст ошибки, и подсветку конкретного инпута берём из него.
const blockingIssues = computed<GeneratorIssue[]>(() => generatorFormIssues.value);

const saveBlocked = computed<GeneratorIssue | null>(() => blockingIssues.value[0] || null);

const saveBlockedReason = computed(() => {
  const issue = saveBlocked.value;
  if (!issue) return "";
  return issue.sourceIndex >= 0 ? `Источник ${issue.sourceIndex + 1}: ${issue.message}` : issue.message;
});

function issuesForSource(index: number) {
  return blockingIssues.value.filter((issue) => issue.sourceIndex === index);
}

function sourceHasIssues(index: number) {
  return issuesForSource(index).length > 0;
}

function fieldInvalid(index: number, field: string) {
  return blockingIssues.value.some((issue) => issue.sourceIndex === index && issue.field === field);
}

function formFieldInvalid(field: string) {
  return blockingIssues.value.some((issue) => issue.sourceIndex < 0 && issue.field === field);
}

function focusIssueField(issue: GeneratorIssue) {
  if (!issue.field) return;
  requestAnimationFrame(() => {
    const selector =
      issue.sourceIndex >= 0
        ? `[data-issue-field="${issue.sourceIndex}:${issue.field}"]`
        : `[data-issue-field="form:${issue.field}"]`;
    const holder = document.querySelector(selector);
    if (!holder) return;
    holder.scrollIntoView({ block: "center", behavior: "smooth" });
    const controls = "input, select, textarea, .app-select-button";
    const control = holder.matches(controls) ? (holder as HTMLElement) : holder.querySelector<HTMLElement>(controls);
    if (control && !control.hasAttribute("disabled")) control.focus({ preventScroll: true });
  });
}

function revealBlockedSource() {
  const issue = saveBlocked.value;
  if (!issue) return;
  if (issue.sourceIndex >= 0) {
    openSourceIndex.value = issue.sourceIndex;
    setSourceTab(issue.sourceIndex, issue.tab);
  }
  focusIssueField(issue);
}

function sourceCount(item: GeneratorJobSummary) {
  return item.sources || 0;
}

type SourceTab = GeneratorSourceTab;

const openSourceIndex = ref<number | null>(0);
const sourceTabs = ref<Record<number, SourceTab>>({});
const advancedOpen = ref(false);

function isSourceOpen(index: number) {
  return openSourceIndex.value === index;
}

function toggleSourceCollapse(index: number) {
  openSourceIndex.value = openSourceIndex.value === index ? null : index;
}

function sourceTabList(source: any) {
  if (sourceProtocol(source) === "netflow") return [];
  const tabs: { value: SourceTab; label: string }[] = [
    { value: "conn", label: "Подключение" },
    { value: "event", label: "Событие" },
  ];
  if (sourceProtocol(source) === "http") tabs.push({ value: "http", label: "Headers / Query" });
  if (sourceProtocol(source) === "beats") tabs.push({ value: "meta", label: "Метаданные" });
  if (sourceUsesTLS(source)) tabs.push({ value: "tls", label: "TLS" });
  return tabs;
}

function sourceTab(index: number, source: any): SourceTab {
  const tabs = sourceTabList(source);
  if (tabs.length === 0) return "conn";
  const current = sourceTabs.value[index] || "conn";
  return tabs.some((tab) => tab.value === current) ? current : "conn";
}

function setSourceTab(index: number, tab: SourceTab) {
  sourceTabs.value = { ...sourceTabs.value, [index]: tab };
}

function addGeneratorSource() {
  storeAddGeneratorSource();
  openSourceIndex.value = generatorSources.value.length - 1;
}

function removeGeneratorSource(index: number) {
  requestConfirm({
    title: `Удалить источник ${index + 1}?`,
    message: "Получатель, шаблон, переопределения и сертификаты источника пропадут из формы.",
    confirmLabel: "Удалить источник",
    danger: true,
    action: async () => dropGeneratorSource(index),
  });
}

function dropGeneratorSource(index: number) {
  storeRemoveGeneratorSource(index);
  sourceTabs.value = {};
  const open = openSourceIndex.value;
  if (generatorSources.value.length === 0 || open === null || open === index) {
    openSourceIndex.value = null;
  } else if (open > index) {
    openSourceIndex.value = open - 1;
  }
}

function sourceTemplateLabel(source: any) {
  if (sourceProtocol(source) === "netflow") return "";
  if (!isBlank(source.template_body)) return sourceProtocol(source) === "http" ? "своё тело запроса" : "своё событие";
  if (source.template_name) return exactTemplateOption(source.template_name)?.label || source.template_name;
  if (source.template_group) return `${source.template_group} (случайное)`;
  return "событие не выбрано";
}

const executorChip = computed(() => {
  switch (generatorForm.executor_host_id) {
    case 0:
      return "";
    case ALL_EXECUTORS_ID:
      return "Хосты: все";
    case EXTERNAL_EXECUTORS_ID:
      return "Хосты: все, кроме встроенного";
    case PICKED_EXECUTORS_ID: {
      const names = pickedExecutorOptions.value
        .filter((option) => generatorForm.executor_host_ids.includes(Number(option.value)))
        .map((option) => option.label);
      return names.length > 0 ? `Хосты: ${names.join(", ")}` : "Хосты: не выбраны";
    }
  }
  return `Executor: ${selectedExecutor.value?.name || `#${generatorForm.executor_host_id}`}`;
});

const advancedChips = computed(() => {
  const chips: string[] = [];
  if (executorChip.value) {
    chips.push(executorChip.value);
  }
  if (generatorForm.sla_enabled) {
    chips.push(
      `SLA: скорость ≥ ${generatorForm.sla_min_throughput_pct}%, ошибки ≤ ${generatorForm.sla_max_error_rate_pct}%, потери ≤ ${generatorForm.sla_max_drop_rate_pct}%`
    );
  }
  if (generatorForm.placeholder_cache_enabled) {
    chips.push(`Пул плейсхолдеров: ${generatorForm.placeholder_cache_pool_size}`);
  }
  if (generatorForm.schedule_enabled) {
    const count = generatorForm.schedule_windows.length;
    chips.push(count > 0 ? `Расписание: ${count} окн.` : "Расписание: окон нет");
  }
  return chips;
});

const executorOptions = ref<LoadJobExecutorOption[]>([]);

const availableExternalCount = computed(() => executorOptions.value.filter((item) => item.available).length);

const availableExecutorCount = computed(() => 1 + availableExternalCount.value);

const executorSelectOptions = computed(() => [
  { value: 0, label: "Встроенный генератор" },
  { value: ALL_EXECUTORS_ID, label: "Все хосты" },
  { value: EXTERNAL_EXECUTORS_ID, label: "Все, кроме встроенного" },
  { value: PICKED_EXECUTORS_ID, label: "Выбрать несколько…" },
  ...executorOptions.value.map((item) => ({
    value: item.id,
    label: item.available ? item.name : `${item.name} (нет связи)`,
  })),
]);

const pickedExecutorOptions = computed(() => [
  { value: "0", label: "Встроенный генератор" },
  ...executorOptions.value.map((item) => ({
    value: String(item.id),
    label: item.available ? item.name : `${item.name} (нет связи)`,
  })),
]);

const pickedExecutorValues = computed({
  get: () => generatorForm.executor_host_ids.map((id) => String(id)),
  set: (values: string[]) => {
    generatorForm.executor_host_ids = values
      .map((value) => Number(value))
      .filter((id) => Number.isFinite(id) && id >= 0);
  },
});

const picksExecutors = computed(() => generatorForm.executor_host_id === PICKED_EXECUTORS_ID);

const spreadsAcrossExecutors = computed(() => generatorForm.executor_host_id === ALL_EXECUTORS_ID);

const selectedExecutor = computed(() =>
  executorOptions.value.find((item) => item.id === generatorForm.executor_host_id)
);

const executorHint = computed(() => {
  if (spreadsAcrossExecutors.value) {
    return `Нагрузка разложится поровну между всеми доступными хостами (сейчас ${availableExecutorCount.value}): суммарный EPS остаётся тем, что задан в источниках. Хосты, потерявшие связь, пропускаются.`;
  }
  if (generatorForm.executor_host_id === EXTERNAL_EXECUTORS_ID) {
    return `Нагрузка разложится поровну между управляемыми хостами без встроенного генератора (сейчас доступно ${availableExternalCount.value}). Новые хосты подключаются к задаче сами.`;
  }
  if (picksExecutors.value) {
    return "Нагрузка разложится поровну между отмеченными хостами. Доли переезжают только внутри этого набора, новые хосты сами не добавляются.";
  }
  if (!generatorForm.executor_host_id) {
    return "Задача пойдёт на генератор, встроенный в эту инсталляцию.";
  }
  if (!selectedExecutor.value) {
    return "Выбранный executor больше не зарегистрирован: запуск не пройдёт, выберите другой.";
  }
  if (!selectedExecutor.value.available) {
    return "Executor сейчас не отвечает: запуск не пройдёт, пока он не поднимется.";
  }
  return `Нагрузку будет генерировать "${selectedExecutor.value.name}".`;
});

function executorLabel(item: GeneratorJobSummary) {
  const spreadLabels: Record<string, string> = {
    [EXECUTOR_MODE_ALL]: "все хосты",
    [EXECUTOR_MODE_EXTERNAL]: "все, кроме встроенного",
    [EXECUTOR_MODE_SET]: "выбранные хосты",
  };
  const spread = item.executor_mode ? spreadLabels[item.executor_mode] : undefined;
  if (spread) {
    const hosts = item.executor_hosts || [];
    return hosts.length > 0 ? `${spread}: ${hosts.join(", ")}` : spread;
  }
  if (!item.executor_host_id) return "";
  const known = executorOptions.value.find((option) => option.id === item.executor_host_id);
  return item.executor_host_name || known?.name || `executor #${item.executor_host_id}`;
}

async function refreshExecutors() {
  try {
    executorOptions.value = (await getLoadJobExecutors()).items;
  } catch {
    executorOptions.value = [];
  }
  knownExecutors.value = executorOptions.value;
}

async function refreshPage() {
  await Promise.all([refreshAll(), refreshExecutors(), loadFolders.reload()]);
}

useContextRefresh(() => guarded(refreshPage));

onMounted(() => {
  void refreshExecutors();
  void guarded(loadFolders.reload);
  window.addEventListener("beforeunload", warnBeforeUnload);
});

watch(loadMode, (mode) => {
  if (mode === "runtime") return;
  void refreshExecutors();
  openSourceIndex.value = generatorSources.value.length > 0 ? 0 : null;
  sourceTabs.value = {};
  advancedOpen.value = false;
});

function verdictTooltip(verdict: GeneratorVerdict) {
  if (verdict.passed) return "SLA: все пороги выдержаны";
  const lines = verdict.violations && verdict.violations.length > 0 ? verdict.violations : ["нарушение SLA"];
  return lines.join("\n");
}

const runHistoryOpen = ref(false);
const runHistoryDialog = ref<HTMLElement | null>(null);
const runHistoryLoading = ref(false);
const runHistoryError = ref<string | null>(null);
const runHistoryJob = ref<GeneratorJobSummary | null>(null);
const runHistoryItems = ref<LoadJobRun[]>([]);

type RunErrorState = {
  open: boolean;
  loading: boolean;
  error: string | null;
  items: LoadJobRunError[];
};
const runErrorState = ref<Record<number, RunErrorState>>({});

function setRunErrorState(runId: number, state: RunErrorState) {
  runErrorState.value = { ...runErrorState.value, [runId]: state };
}

async function toggleRunErrors(run: LoadJobRun) {
  const existing = runErrorState.value[run.id];
  if (existing?.open) {
    setRunErrorState(run.id, { ...existing, open: false });
    return;
  }
  if (existing && !existing.loading && !existing.error) {
    setRunErrorState(run.id, { ...existing, open: true });
    return;
  }
  const job = runHistoryJob.value;
  if (!job) return;
  setRunErrorState(run.id, { open: true, loading: true, error: null, items: [] });
  try {
    const response = await getGeneratorJobRunErrors(job.id, run.id);
    setRunErrorState(run.id, { open: true, loading: false, error: null, items: response.items || [] });
  } catch (err) {
    setRunErrorState(run.id, {
      open: true,
      loading: false,
      error: err instanceof Error ? err.message : String(err),
      items: [],
    });
  }
}

async function openRunHistory(item: GeneratorJobSummary) {
  runHistoryJob.value = item;
  runHistoryOpen.value = true;
  runHistoryLoading.value = true;
  runHistoryError.value = null;
  runHistoryItems.value = [];
  runErrorState.value = {};
  try {
    const response = await getGeneratorJobRuns(item.id, 50);
    runHistoryItems.value = response.items || [];
  } catch (err) {
    runHistoryError.value = err instanceof Error ? err.message : String(err);
  } finally {
    runHistoryLoading.value = false;
  }
}

useModalDialog(runHistoryDialog, () => closeRunHistory());

function closeRunHistory() {
  runHistoryOpen.value = false;
  runHistoryJob.value = null;
  runHistoryItems.value = [];
  runHistoryError.value = null;
  runErrorState.value = {};
}

function formatRunDuration(run: LoadJobRun) {
  const start = new Date(run.started_at).getTime();
  const stop = new Date(run.stopped_at).getTime();
  if (!Number.isFinite(start) || !Number.isFinite(stop) || stop <= start) return "—";
  const seconds = Math.round((stop - start) / 1000);
  if (seconds < 60) return `${seconds}с`;
  const minutes = Math.floor(seconds / 60);
  const rem = seconds % 60;
  return rem > 0 ? `${minutes}м ${rem}с` : `${minutes}м`;
}

function formatDelta(value: number | undefined) {
  if (value === undefined || value === null || !Number.isFinite(value) || value === 0) return "";
  const sign = value > 0 ? "+" : "";
  return `${sign}${value.toFixed(1)}%`;
}

function deltaLabel(value: number | undefined, kind: "better-up" | "better-down") {
  const text = formatDelta(value);
  if (!text) return "";
  return `${text} · ${deltaClass(value, kind) === "delta-good" ? "лучше" : "хуже"}`;
}

function deltaClass(value: number | undefined, kind: "better-up" | "better-down") {
  if (value === undefined || value === null || !Number.isFinite(value) || value === 0) return "";
  const improving = kind === "better-up" ? value > 0 : value < 0;
  return improving ? "delta-good" : "delta-bad";
}

function runtimeStateLabel(item: GeneratorJobSummary) {
  if (item.running || item.state === "running") return "запущена";
  if (item.state === "stopped") return "остановлена";
  return item.state;
}

// Тикает раз в 15 секунд, чтобы «запущена 14м» пересчитывалось: started_at сам по себе
// статичен и реактивность его не трогает.
const now = ref(Date.now());
const uptimeTimer = window.setInterval(() => {
  now.value = Date.now();
}, 15000);
onBeforeUnmount(() => {
  window.clearInterval(uptimeTimer);
  window.removeEventListener("beforeunload", warnBeforeUnload);
});

const SLICE_SUFFIX = /-[sx]\d+$/;

function jobRuntimeID(reservationID: string) {
  return reservationID.replace(SLICE_SUFFIX, "");
}

const actualEPSByRuntimeID = computed(() => {
  const totals = new Map<string, number>();
  runtimeReservations.value.forEach((item) => {
    if (!item.id) return;
    const base = jobRuntimeID(item.id);
    totals.set(base, (totals.get(base) || 0) + (item.actual_eps || 0));
  });
  return totals;
});

const runningJobsCount = computed(() => eventJobs.value.filter((item) => item.running).length);

function actualEPS(item: GeneratorJobSummary) {
  if (!item.running || !item.runtime_job_id) return 0;
  return actualEPSByRuntimeID.value.get(item.runtime_job_id) || 0;
}

function epsTooltip(item: GeneratorJobSummary) {
  const sent = `отправлено ${item.sent.toLocaleString("ru-RU")}`;
  const limit = item.max_events ? ` · ${eventProgressText(item)}` : "";
  return item.running ? `план → факт · ${sent}${limit}` : `плановый EPS · ${sent}${limit}`;
}

function eventProgressText(item: GeneratorJobSummary) {
  return `сгенерировано ${item.generated.toLocaleString("ru-RU")} из ${(item.max_events || 0).toLocaleString("ru-RU")}`;
}

function eventProgress(item: GeneratorJobSummary) {
  if (!item.running || !item.max_events) return "";
  return `${Math.min(100, Math.floor((100 * item.generated) / item.max_events))}%`;
}

function epsLagging(item: GeneratorJobSummary) {
  if (!item.running || item.planned_rate <= 0) return false;
  const actual = actualEPS(item);
  return actual > 0 && actual < item.planned_rate * 0.9;
}

function uptimeLabel(item: GeneratorJobSummary) {
  if (!item.running || !item.started_at) return "";
  const started = new Date(item.started_at).getTime();
  if (!Number.isFinite(started)) return "";
  const seconds = Math.max(0, Math.round((now.value - started) / 1000));
  if (seconds < 60) return `${seconds}с`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}м`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}ч ${String(minutes % 60).padStart(2, "0")}м`;
  return `${Math.floor(hours / 24)}д ${hours % 24}ч`;
}

// Разбивка по типам ошибок уже приходит в списке для задач с рантаймом —
// раскрываем её прямо в строке, без похода в историю запусков.
const expandedErrors = ref<Set<number>>(new Set());

function errorBreakdown(item: GeneratorJobSummary) {
  return item.error_summary || [];
}

function toggleErrorBreakdown(item: GeneratorJobSummary) {
  const next = new Set(expandedErrors.value);
  if (next.has(item.id)) next.delete(item.id);
  else next.add(item.id);
  expandedErrors.value = next;
}

function rowMenuItems(item: GeneratorJobSummary) {
  return [
    { value: "restart", label: "Перезапустить", disabled: !item.running },
    { value: "edit", label: "Редактировать" },
    { value: "duplicate", label: "Копировать" },
    { value: "move", label: "Переместить в папку…" },
    { value: "history", label: "История запусков" },
    { value: "delete", label: "Удалить", danger: true },
  ];
}

function onRowMenuSelect(item: GeneratorJobSummary, action: string) {
  if (action === "restart") return guarded(() => restartGeneratorJob(item));
  if (action === "edit") return guarded(() => editLoadJob(item));
  if (action === "duplicate") return guarded(() => copyLoadJob(item));
  if (action === "move") return openMoveDialog(item);
  if (action === "history") return openRunHistory(item);
  if (action === "delete") return confirmRemoveGeneratorJob(item.id);
}

async function copyJobValue(value: string, label: string) {
  if (await writeClipboard(value)) showToast(label, "success", 2000);
  else showToast("Не удалось скопировать в буфер обмена", "error");
}

function openLoadJobContextMenu(event: MouseEvent, item: GeneratorJobSummary) {
  setContextMenuActions(event, [
    {
      label: "Копировать ID задачи",
      run: () => copyJobValue(String(item.id), `ID задачи ${item.id} скопирован`),
    },
    {
      label: "Копировать сводку JSON",
      run: () => copyJobValue(JSON.stringify(item, null, 2), "Сводка задачи скопирована"),
    },
  ]);
}

async function editLoadJob(item: GeneratorJobSummary) {
  await pickGeneratorJob(item);
  loadMode.value = "designer";
  designerBaseline.value = designerSnapshot();
}

async function copyLoadJob(item: GeneratorJobSummary) {
  await duplicateGeneratorJob(item);
  loadMode.value = "designer";
  designerBaseline.value = designerSnapshot();
}

function createLoadJob() {
  newGeneratorJob();
  loadMode.value = "designer";
  designerBaseline.value = designerSnapshot();
}

function exactTemplateOptionsForGroup(group?: string) {
  return generatorExactTemplateOptions.value.filter((item) => !group || item.group === group);
}

function transportOptionsForSource(source: any) {
  if (sourceProtocol(source) === "beats") return [{ value: "tcp", label: "tcp" }];
  if (sourceProtocol(source) === "snmptrap") return [{ value: "udp", label: "udp" }];
  const options = [
    { value: "udp", label: "udp" },
    { value: "tcp", label: "tcp" },
  ];
  if (protocolSupportsTLS(sourceProtocol(source))) options.push({ value: "tls", label: "tls" });
  return options;
}

function sourceSupportsFraming(source: any) {
  return sourceProtocol(source) === "syslog" && transportIsStream(source.transport || "udp");
}

function sourceSupportsUDPLimit(source: any) {
  const protocol = sourceProtocol(source);
  return (protocol === "syslog" || protocol === "raw") && (source.transport || "udp").toLowerCase() === "udp";
}

function sourceUsesTLS(source: any) {
  return sourceTLSEnabled(source);
}

function sourceShowsTLSToggle(source: any) {
  return protocolSupportsTLSToggle(sourceProtocol(source));
}

function sourceTLSToggleLocked(source: any) {
  const protocol = sourceProtocol(source);
  if (protocolTLSIsAlwaysOn(protocol)) return true;
  return protocolTLSFollowsTransport(protocol) && protocol !== "http" && !transportIsStream(source.transport || "udp");
}

function kafkaSASLEnabled(source: any) {
  const mode = String(source.kafka_auth_mode || "none").toLowerCase();
  return mode !== "" && mode !== "none";
}

function kafkaSecurityProtocol(source: any) {
  const tls = sourceUsesTLS(source);
  if (kafkaSASLEnabled(source)) return tls ? "SASL_SSL" : "SASL_PLAINTEXT";
  return tls ? "SSL" : "PLAINTEXT";
}

function kafkaAuthHint(source: any) {
  return `PLAIN и SCRAM - это механизмы SASL, а не security.protocol. Протокол собирается из механизма и тогла TLS: сейчас ${kafkaSecurityProtocol(source)}.`;
}

function sourceTLSToggleHint(source: any) {
  const protocol = sourceProtocol(source);
  if (protocolTLSIsAlwaysOn(protocol)) return "beats всегда работает поверх TLS.";
  if (protocol === "http") return "Включает схему https и вкладку с сертификатами.";
  if (protocolTLSFollowsTransport(protocol)) return "Переводит источник на транспорт tls. Поверх udp TLS недоступен.";
  if (protocol === "kafka")
    return `Шифрует соединение с брокером. Вместе с механизмом SASL даёт security.protocol = ${kafkaSecurityProtocol(source)}.`;
  return "Шифрует соединение. Сертификат прикладывать не обязательно.";
}

function setSourceTLSToggle(source: any, value: boolean) {
  const protocol = sourceProtocol(source);
  if (protocolTLSIsAlwaysOn(protocol)) return;
  if (protocol === "http") {
    source.http_scheme = value ? "https" : "http";
    onSourceTransportChange(source);
    return;
  }
  if (protocolTLSFollowsTransport(protocol)) {
    source.transport = value ? "tls" : "tcp";
    onSourceTransportChange(source);
    return;
  }
  source.tls_enabled = value;
}

function sourceTLSAllowsCA(source: any) {
  if (sourceProtocol(source) !== "jdbc") return true;
  return jdbcDriverSupportsCACertificate(source.jdbc_driver);
}

function sourceTLSAllowsClientCert(source: any) {
  if (sourceProtocol(source) !== "jdbc") return true;
  return jdbcDriverSupportsClientCertificate(source.jdbc_driver);
}

function templateGroupSelectOptions() {
  return generatorTemplateOptions.value;
}

function exactTemplateSelectOptions(group?: string, current?: string) {
  const options = exactTemplateOptionsForGroup(group).map((item) => ({
    value: item.value,
    label: item.description ? `${item.label} — ${item.description}` : item.label,
  }));
  if (current && !options.some((item) => item.value === current)) {
    const known = exactTemplateOption(current);
    const suffix = known ? `не из группы ${group}` : "шаблон не найден";
    options.unshift({ value: current, label: `${known?.label || current} — ${suffix}` });
  }
  return [{ value: "", label: "случайное из группы" }, ...options];
}

function exactTemplateOption(name?: string) {
  if (!name) return null;
  return generatorExactTemplateOptions.value.find((item) => item.value === name) || null;
}

function onTemplateGroupChange(source: any) {
  if (!source.template_name || !source.template_group) return;
  if (exactTemplateOption(source.template_name)?.group !== source.template_group) source.template_name = "";
}

function sourceTargetLabel(source: any) {
  const protocol = sourceProtocol(source);
  if (protocol === "jdbc") {
    const driver = source.jdbc_driver || "postgres";
    const host = source.jdbc_host || "-";
    const port = Number(source.jdbc_port) || jdbcDefaultPort(driver);
    const database = source.jdbc_database || "-";
    const table = source.jdbc_table ? `/${source.jdbc_table}` : "";
    return `${driver} -> ${host}:${port}/${database}${table}`;
  }
  if (protocol === "http") {
    const scheme = source.http_scheme || "https";
    const method = source.http_method || "POST";
    const host = source.receiver_host || "-";
    const port = Number(source.receiver_port) || (scheme === "https" ? 443 : 80);
    const path = source.http_path || "/";
    return `${method} ${scheme}://${host}:${port}${path}`;
  }
  if (protocol === "kafka") {
    const broker = source.kafka_broker || "-";
    const topic = source.kafka_topic || "-";
    return `kafka ${broker} -> ${topic}`;
  }
  const transport = protocol === "netflow" ? "udp" : source.transport || (protocol === "beats" ? "tcp" : "udp");
  return `${transport} -> ${source.receiver_host}:${source.receiver_port}`;
}

function sourceSupportsSourceIP(source: any) {
  const protocol = sourceProtocol(source);
  if (protocol === "netflow") return true;
  if (protocol !== "syslog" && protocol !== "raw") return false;
  return (source.transport || "udp").toLowerCase() === "udp";
}

function normalizeSourceIPForTransport(source: any) {
  if (sourceSupportsSourceIP(source)) {
    if (!source.src_ip) source.src_ip = "10.20.30.40";
    return;
  }
  source.src_ip = "";
}

function onSourceTransportChange(source: any) {
  const protocol = sourceProtocol(source);
  if (isDefaultReceiverPort(source.receiver_port)) {
    source.receiver_port = defaultReceiverPortForProtocol(protocol, source.transport);
  }
  if (!sourceSupportsFraming(source)) source.syslog_framing = "lf";
  normalizeSourceIPForTransport(source);
}

function isBlank(value: unknown) {
  return String(value ?? "").trim() === "";
}

function isInvalidPort(value: unknown, min = 1) {
  const port = Number(value);
  return !Number.isFinite(port) || port < min || port > 65535;
}

function normalizeJDBCDriver(value: unknown) {
  const driver = String(value || "")
    .trim()
    .toLowerCase();
  if (!driver) return "postgres";
  if (driver === "postgresql") return "postgres";
  if (driver === "sqlserver" || driver === "ms sql" || driver === "ms-sql") return "mssql";
  if (driver === "oracle" || driver === "mssql" || driver === "mysql" || driver === "clickhouse") return driver;
  return driver;
}

function jdbcDefaultPort(driver: unknown) {
  return jdbcDefaultPorts[normalizeJDBCDriver(driver)] || 5432;
}

function onJDBCDriverChange(source: any) {
  const previousPort = Number(source.jdbc_port) || 0;
  source.jdbc_driver = normalizeJDBCDriver(source.jdbc_driver);
  if (!previousPort || Object.values(jdbcDefaultPorts).includes(previousPort)) {
    source.jdbc_port = jdbcDefaultPort(source.jdbc_driver);
  }
}

function bodyLanguage(body = "") {
  const trimmed = body.trim();
  return trimmed.startsWith("{") || trimmed.startsWith("[") ? "json" : "text";
}

function onSourceProtocolChange(source: any) {
  const protocol = sourceProtocol(source);
  if (protocol === "http") {
    if (!source.http_scheme) source.http_scheme = "https";
    source.transport = source.http_scheme;
    const port = Number(source.receiver_port) || 0;
    if (isDefaultReceiverPort(port) || port === 80) {
      source.receiver_port = source.http_scheme === "https" ? 443 : 80;
    }
    if (!source.http_path) source.http_path = "/";
    if (!source.http_method) source.http_method = "POST";
    source.src_ip = "";
    return;
  }
  if (protocol === "jdbc") {
    source.transport = "jdbc";
    if (!source.jdbc_driver) source.jdbc_driver = "postgres";
    source.jdbc_driver = normalizeJDBCDriver(source.jdbc_driver);
    if (isDefaultReceiverPort(source.jdbc_port) || Number(source.jdbc_port) === 80) {
      source.jdbc_port = jdbcDefaultPort(source.jdbc_driver);
    }
    source.src_ip = "";
    return;
  }
  if (protocol === "netflow") {
    source.transport = "udp";
    if (isDefaultReceiverPort(source.receiver_port)) {
      source.receiver_port = defaultReceiverPortForProtocol(protocol);
    }
    normalizeSourceIPForTransport(source);
    if (!source.netflow_version) source.netflow_version = 5;
    if (!source.netflow_template_interval) source.netflow_template_interval = 20;
    return;
  }
  if (protocol === "beats") {
    source.transport = "tcp";
    if (isDefaultReceiverPort(source.receiver_port)) {
      source.receiver_port = defaultReceiverPortForProtocol(protocol);
    }
    normalizeSourceIPForTransport(source);
    return;
  }
  if (protocol === "kafka") {
    source.transport = "kafka";
    if (!source.kafka_auth_mode) source.kafka_auth_mode = "none";
    if (!source.kafka_compression) source.kafka_compression = "none";
    if (!source.kafka_acks) source.kafka_acks = "all";
    if (!source.kafka_client_id) source.kafka_client_id = "epsgen";
    source.src_ip = "";
    return;
  }
  if (protocol === "snmptrap") {
    source.transport = "udp";
    if (isDefaultReceiverPort(source.receiver_port)) {
      source.receiver_port = defaultReceiverPortForProtocol(protocol);
    }
    if (!source.snmp_version) source.snmp_version = "v2c";
    if (!source.snmp_community) source.snmp_community = "public";
    if (!source.snmp_timeout_ms) source.snmp_timeout_ms = 2000;
    source.src_ip = "";
    return;
  }
  if (!transportOptionsForSource(source).some((option) => option.value === source.transport)) {
    source.transport = "udp";
  }
  if (!sourceSupportsFraming(source)) source.syslog_framing = "lf";
  if (protocol === "syslog" && isDefaultReceiverPort(source.receiver_port)) {
    source.receiver_port = defaultReceiverPortForProtocol(protocol, source.transport);
  }
  if (protocol === "raw" && !source.raw_encoding) source.raw_encoding = "text";
  normalizeSourceIPForTransport(source);
}

async function openRawTemplate(name?: string) {
  const option = exactTemplateOption(name);
  if (!option) return;
  rawTemplate.value = (await getTemplate(option.id)).item;
  rawTemplateOpen.value = true;
}

async function openGeneratorPreview() {
  await renderGeneratorPreview();
  previewOpen.value = true;
}

async function persistGeneratorJobIfValid() {
  if (saveBlockedReason.value) {
    revealBlockedSource();
    return;
  }
  await persistGeneratorJob();
  designerBaseline.value = designerSnapshot();
}
</script>

<template>
  <section class="load-page" :class="{ 'page-fill fill-stack': loadMode === 'runtime' }">
    <div v-if="loadMode === 'runtime'" class="load-runtime fill-layout">
      <AppTablePanel
        class="load-runtime-panel fill-panel"
        table-class="load-jobs-table"
        :items="loadRows"
        :total="eventJobs.length"
        :colspan="5"
        :reset-key="`${configFilter}|${loadStateFilter}`"
        unit="строк"
      >
        <template #title>
          <strong>Задачи</strong>
          <span class="list-count">{{ runningJobsCount }} активных / {{ eventJobs.length }}</span>
        </template>
        <template #filters>
          <input
            v-model="configFilter"
            class="filter-input filter-search"
            type="search"
            placeholder="Фильтр задач"
            aria-label="Фильтр задач"
          />
          <AppSelect
            v-model="loadStateFilter"
            class="filter-input"
            :options="loadStateOptions"
            aria-label="Фильтр по состоянию задач"
          />
        </template>
        <template #actions>
          <button class="text-button" type="button" @click="createFolder()"><FolderPlus :size="15" /> Папка</button>
          <button class="primary-button compact-action" type="button" @click="createLoadJob">
            <Plus :size="15" /> Новая задача
          </button>
          <button
            class="danger-button compact-action load-emergency-stop"
            type="button"
            :disabled="!hasRunningJobs"
            @click="confirmEmergencyStopGenerators"
          >
            <OctagonX :size="15" />
            Остановить всё
          </button>
        </template>
        <template #head>
          <th>Задача</th>
          <th class="load-status-col">Статус</th>
          <th class="load-numeric-heading">EPS</th>
          <th class="load-numeric-heading">Ошибки</th>
          <th class="load-actions-heading"></th>
        </template>
        <template #default="{ rows }">
          <tr
            v-if="continuedFolder(rows)"
            class="load-folder-row load-folder-continued"
            :class="rowDropClass(continuedFolder(rows)!.id)"
            @dragover="loadFolders.hoverDrop(continuedFolder(rows)!.id, $event)"
            @drop.prevent="dropOnFolder(continuedFolder(rows)!.id)"
          >
            <td :colspan="5" data-label="">
              <span class="load-folder-name">
                <Folder :size="15" />
                {{ continuedFolder(rows)!.name }}
                <span class="muted">· продолжение</span>
              </span>
            </td>
          </tr>
          <template v-for="row in rows" :key="row.key">
            <tr
              v-if="row.kind === 'folder'"
              class="load-folder-row"
              :class="[{ collapsed: !row.open }, rowDropClass(row.folder.id)]"
              @click="loadFolders.toggle(row.folder.id)"
              @dragover="loadFolders.hoverDrop(row.folder.id, $event)"
              @drop.prevent="dropOnFolder(row.folder.id)"
            >
              <td data-label="">
                <button
                  class="load-folder-name load-folder-toggle"
                  type="button"
                  :aria-expanded="row.open"
                  @click.stop="loadFolders.toggle(row.folder.id)"
                >
                  <ChevronRight :size="15" class="load-folder-chevron" />
                  <Folder :size="15" />
                  <strong>{{ row.folder.name }}</strong>
                  <span class="muted">· {{ row.stats.total }}</span>
                </button>
              </td>
              <td class="load-status-col" data-label="Активных">
                <span class="load-status-cell">
                  <span class="load-dot" :class="{ running: row.stats.running > 0 }"></span>
                  {{ folderStatusLabel(row.stats) }}
                  <span v-if="row.stats.failed > 0" class="danger-cell">· {{ row.stats.failed }} SLA fail</span>
                </span>
              </td>
              <td class="load-numeric-cell" data-label="EPS">
                <span class="muted">{{ row.stats.planned.toLocaleString("ru-RU") }}</span>
              </td>
              <td class="load-numeric-cell" data-label="Ошибки" :class="{ 'danger-cell': row.stats.errors > 0 }">
                {{ row.stats.errors.toLocaleString("ru-RU") }}
              </td>
              <td class="row-actions load-row-actions" data-label="" @click.stop>
                <div class="load-action-buttons">
                  <AppTooltip v-if="row.stats.running > 0" text="Остановить работающие задачи папки">
                    <button
                      class="icon-button"
                      type="button"
                      aria-label="Остановить папку"
                      @click="stopFolder(row.folder)"
                    >
                      <Square :size="16" />
                    </button>
                  </AppTooltip>
                  <AppTooltip v-else text="Запустить все задачи папки">
                    <button
                      class="icon-button"
                      type="button"
                      aria-label="Запустить папку"
                      :disabled="row.stats.total === 0"
                      @click="confirmStartFolder(row.folder)"
                    >
                      <Play :size="16" />
                    </button>
                  </AppTooltip>
                  <AppRowMenu
                    :items="folderMenuItems(row.stats)"
                    aria-label="Действия с папкой"
                    @select="onFolderMenuSelect(row.folder, $event)"
                  />
                </div>
              </td>
            </tr>
            <template v-else>
              <tr
                class="load-job-row"
                :class="[
                  {
                    selected: selectedGeneratorJob === row.job.id,
                    'in-folder': row.folderID !== NO_FOLDER,
                    dragging: loadFolders.draggedJob.value === row.job.id,
                  },
                  rowDropClass(row.folderID),
                ]"
                :draggable="loadFolders.folders.value.length > 0"
                @click="guarded(() => editLoadJob(row.job))"
                @contextmenu="openLoadJobContextMenu($event, row.job)"
                @dragstart="loadFolders.startDrag(row.job, $event)"
                @dragend="loadFolders.endDrag"
                @dragover="loadFolders.hoverDrop(row.folderID, $event)"
                @drop.prevent="dropOnFolder(row.folderID)"
              >
                <td data-label="Задача">
                  <div class="load-job-cell">
                    <GripVertical v-if="loadFolders.folders.value.length > 0" :size="14" class="load-drag-handle" />
                    <AppTooltip
                      :text="(row.job.target_details?.length ? row.job.target_details : [row.job.target]).join('\n')"
                    >
                      <strong class="load-job-name">{{ row.job.name }}</strong>
                    </AppTooltip>
                    <span class="load-job-meta">
                      · {{ plural(sourceCount(row.job), "источник", "источника", "источников") }}
                      <template v-if="executorLabel(row.job)"> · {{ executorLabel(row.job) }}</template>
                    </span>
                  </div>
                </td>
                <td class="load-status-col" data-label="Статус">
                  <div class="load-status-cell">
                    <span class="load-dot" :class="{ running: row.job.running }"></span>
                    <span :class="{ muted: !row.job.running }">{{ runtimeStateLabel(row.job) }}</span>
                    <span v-if="uptimeLabel(row.job)" class="muted">{{ uptimeLabel(row.job) }}</span>
                    <AppTooltip v-if="eventProgress(row.job)" :text="eventProgressText(row.job)">
                      <span class="muted">{{ eventProgress(row.job) }}</span>
                    </AppTooltip>
                    <AppTooltip
                      v-if="row.job.verdict && !row.job.verdict.passed"
                      :text="verdictTooltip(row.job.verdict)"
                    >
                      <span class="sla-badge fail">FAIL</span>
                    </AppTooltip>
                  </div>
                </td>
                <td class="load-numeric-cell" data-label="EPS">
                  <AppTooltip :text="epsTooltip(row.job)">
                    <span class="load-eps-cell">
                      <span class="muted">{{ row.job.planned_rate.toLocaleString("ru-RU") }}</span>
                      <template v-if="row.job.running">
                        <span class="load-eps-arrow">→</span>
                        <strong :class="{ 'warning-cell': epsLagging(row.job) }">
                          {{ actualEPS(row.job).toLocaleString("ru-RU") }}
                        </strong>
                      </template>
                    </span>
                  </AppTooltip>
                </td>
                <td class="load-numeric-cell" data-label="Ошибки" :class="{ 'danger-cell': row.job.errors > 0 }">
                  <button
                    v-if="row.job.errors > 0 && errorBreakdown(row.job).length > 0"
                    class="run-errors-toggle"
                    type="button"
                    :title="expandedErrors.has(row.job.id) ? 'Скрыть разбивку' : 'Показать разбивку по типам ошибок'"
                    :aria-label="`Разбивка ошибок: ${row.job.errors.toLocaleString('ru-RU')}`"
                    :aria-expanded="expandedErrors.has(row.job.id)"
                    @click.stop="toggleErrorBreakdown(row.job)"
                  >
                    {{ row.job.errors.toLocaleString("ru-RU") }}
                    <ChevronDown
                      :size="14"
                      class="run-errors-chevron"
                      :class="{ open: expandedErrors.has(row.job.id) }"
                    />
                  </button>
                  <AppTooltip v-else :text="row.job.last_error || ''">{{
                    row.job.errors.toLocaleString("ru-RU")
                  }}</AppTooltip>
                </td>
                <td class="row-actions load-row-actions" data-label="" @click.stop>
                  <div class="load-action-buttons">
                    <AppTooltip :text="row.job.running ? 'Остановить' : 'Запустить'">
                      <button
                        v-if="row.job.running"
                        class="icon-button"
                        type="button"
                        aria-label="Остановить"
                        @click="guarded(() => haltGenerator(row.job.id))"
                      >
                        <Square :size="16" />
                      </button>
                      <button
                        v-else
                        class="icon-button"
                        type="button"
                        aria-label="Запустить"
                        @click="guarded(() => startGeneratorJob(row.job))"
                      >
                        <Play :size="16" />
                      </button>
                    </AppTooltip>
                    <AppRowMenu :items="rowMenuItems(row.job)" @select="onRowMenuSelect(row.job, $event)" />
                  </div>
                </td>
              </tr>
              <tr v-if="expandedErrors.has(row.job.id)" class="run-errors-row data-table-detail-row">
                <td :colspan="5">
                  <table class="run-errors-table">
                    <thead>
                      <tr>
                        <th>Ошибка</th>
                        <th>Кол-во</th>
                        <th>Последняя</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="(err, index) in errorBreakdown(row.job)" :key="index">
                        <td class="run-error-type">{{ err.message }}</td>
                        <td class="danger-cell">{{ err.count.toLocaleString("ru-RU") }}</td>
                        <td>{{ new Date(err.last_seen).toLocaleString("ru-RU") }}</td>
                      </tr>
                    </tbody>
                  </table>
                </td>
              </tr>
            </template>
          </template>
        </template>
        <template #summary>{{ loadSummary }}</template>
        <template #empty>Задач пока нет</template>
      </AppTablePanel>
      <AppPrompt ref="promptDialog" />
      <Transition name="app-modal">
        <div v-if="moveDialogJob" class="modal-backdrop app-prompt-backdrop">
          <form
            ref="moveDialog"
            class="orchestration-config-dialog app-prompt-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="load-move-title"
            @submit.prevent="confirmMoveDialog"
          >
            <div class="preview-dialog-head">
              <h2 id="load-move-title">Переместить в папку</h2>
              <button
                class="icon-button modal-close-button"
                type="button"
                aria-label="Закрыть"
                @click="moveDialogJob = null"
              >
                <X :size="16" />
              </button>
            </div>
            <div class="app-prompt-body">
              <label>
                <span>{{ moveDialogJob.name }}</span>
                <AppSelect v-model="moveDialogTarget" :options="moveDialogOptions" aria-label="Папка" />
              </label>
            </div>
            <div class="executor-deploy-dialog-actions">
              <button class="text-button" type="button" @click="moveDialogJob = null">Отмена</button>
              <button class="primary-button" type="submit"><FolderInput :size="15" /> Переместить</button>
            </div>
          </form>
        </div>
      </Transition>
    </div>

    <div v-else class="load-designer-layout">
      <form class="editor-panel load-job-form" novalidate @submit.prevent="guarded(persistGeneratorJobIfValid)">
        <header class="load-form-bar">
          <AppTooltip text="К списку задач">
            <button class="icon-button" type="button" aria-label="К списку задач" @click="backToRuntime">
              <ArrowLeft :size="16" />
            </button>
          </AppTooltip>

          <label class="load-bar-group load-bar-name">
            <span>Имя</span>
            <input
              v-model="generatorForm.name"
              required
              placeholder="job_name"
              :class="{ 'field-invalid': formFieldInvalid('name') }"
              data-issue-field="form:name"
            />
          </label>

          <div class="load-bar-group load-bar-duration">
            <span>
              <span class="load-bar-mode" role="group" aria-label="Чем ограничить прогон">
                <button
                  type="button"
                  :class="{ active: generatorForm.limit_mode === 'duration' }"
                  :aria-pressed="generatorForm.limit_mode === 'duration'"
                  @click="generatorForm.limit_mode = 'duration'"
                >
                  Время
                </button>
                <button
                  type="button"
                  :class="{ active: generatorForm.limit_mode === 'events' }"
                  :aria-pressed="generatorForm.limit_mode === 'events'"
                  @click="generatorForm.limit_mode = 'events'"
                >
                  События
                </button>
              </span>
              <AppTooltip :text="generatorForm.limit_mode === 'events' ? eventsHint : durationHint" placement="bottom">
                <CircleHelp :size="14" />
              </AppTooltip>
            </span>
            <input
              v-if="generatorForm.limit_mode === 'events'"
              v-model.number="generatorForm.max_events"
              class="load-bar-events"
              :class="{ 'field-invalid': formFieldInvalid('max_events') }"
              data-issue-field="form:max_events"
              type="number"
              min="1"
              :max="MAX_EVENT_LIMIT"
              step="1"
              inputmode="numeric"
              :disabled="generatorForm.duration_forever"
              :required="!generatorForm.duration_forever"
              placeholder="100000"
              aria-label="Число событий"
            />
            <input
              v-else
              v-model="generatorForm.duration"
              :class="{ 'field-invalid': formFieldInvalid('duration') }"
              data-issue-field="form:duration"
              :disabled="generatorForm.duration_forever"
              :required="!generatorForm.duration_forever"
              placeholder="10m"
              aria-label="Длительность"
            />
            <button
              class="load-bar-chip"
              type="button"
              :class="{ active: generatorForm.duration_forever }"
              :aria-pressed="generatorForm.duration_forever"
              @click="generatorForm.duration_forever = !generatorForm.duration_forever"
            >
              до остановки
            </button>
          </div>

          <div class="load-bar-group load-bar-eps">
            <span>Плановый EPS</span>
            <strong>{{ generatorPlannedRate.toLocaleString("ru-RU") }}</strong>
          </div>

          <div class="load-bar-actions">
            <button
              class="text-button"
              type="button"
              :class="{ 'is-active': advancedOpen }"
              @click="advancedOpen = !advancedOpen"
            >
              <SlidersHorizontal :size="15" /> Дополнительно
              <span v-if="advancedChips.length" class="section-badge">{{ advancedChips.length }}</span>
            </button>
            <button class="text-button" type="button" @click="guarded(openGeneratorPreview)">
              <FileText :size="15" /> Превью
            </button>
            <button class="primary-button" type="submit"><Save :size="16" /> Сохранить</button>
          </div>
        </header>

        <div v-if="!advancedOpen && advancedChips.length > 0" class="load-chip-row">
          <span v-for="chip in advancedChips" :key="chip" class="load-chip">{{ chip }}</span>
        </div>

        <p v-if="saveBlockedReason" class="load-form-error">
          <span class="field-error">{{ saveBlockedReason }}</span>
          <button
            v-if="saveBlocked?.field"
            class="text-button compact-action"
            type="button"
            @click="revealBlockedSource"
          >
            Перейти
          </button>
        </p>

        <div v-show="advancedOpen" class="load-advanced">
          <section class="load-advanced-block load-advanced-wide">
            <div class="load-executor-field">
              <span class="toggle-label-with-help">
                Где генерировать
                <AppTooltip :text="executorHint" placement="bottom">
                  <CircleHelp :size="15" />
                </AppTooltip>
              </span>
              <AppSelect
                :model-value="generatorForm.executor_host_id"
                :options="executorSelectOptions"
                aria-label="Генератор, на котором выполнять задачу"
                @update:model-value="generatorForm.executor_host_id = Number($event) || 0"
              />
            </div>
            <AppTagPicker
              v-if="picksExecutors"
              v-model="pickedExecutorValues"
              :options="pickedExecutorOptions"
              add-label="Добавить хост"
              remove-label="Убрать хост"
              placeholder="Хосты не выбраны"
              aria-label="Хосты для запуска"
            />
          </section>

          <section class="load-advanced-block">
            <label class="load-toggle-field">
              <span class="toggle-label-with-help">
                SLA-проверка
                <AppTooltip text="После остановки считает вердикт «прошёл / не прошёл» по порогам." placement="bottom">
                  <CircleHelp :size="15" />
                </AppTooltip>
              </span>
              <input v-model="generatorForm.sla_enabled" type="checkbox" />
              <span class="toggle-switch"></span>
            </label>
            <div v-if="generatorForm.sla_enabled" class="load-advanced-fields">
              <label class="load-sla-field">
                Скорость отправки, мин. %
                <input v-model.number="generatorForm.sla_min_throughput_pct" type="text" inputmode="numeric" />
              </label>
              <label class="load-sla-field">
                Доля ошибок, макс. %
                <input v-model.number="generatorForm.sla_max_error_rate_pct" type="text" inputmode="decimal" />
              </label>
              <label class="load-sla-field">
                Доля потерь, макс. %
                <input v-model.number="generatorForm.sla_max_drop_rate_pct" type="text" inputmode="decimal" />
              </label>
            </div>
          </section>

          <section class="load-advanced-block">
            <label class="load-toggle-field">
              <span class="toggle-label-with-help">
                Пул плейсхолдеров
                <AppTooltip
                  text="Генератор переиспользует заранее собранные значения: меньше CPU, но события менее уникальны."
                  placement="bottom"
                >
                  <CircleHelp :size="15" />
                </AppTooltip>
              </span>
              <input v-model="generatorForm.placeholder_cache_enabled" type="checkbox" />
              <span class="toggle-switch"></span>
            </label>
            <div v-if="generatorForm.placeholder_cache_enabled" class="load-advanced-fields">
              <label class="load-pool-size">
                Размер пула
                <input
                  v-model.number="generatorForm.placeholder_cache_pool_size"
                  type="text"
                  inputmode="numeric"
                  :class="{ 'field-invalid': formFieldInvalid('placeholder_cache_pool_size') }"
                  data-issue-field="form:placeholder_cache_pool_size"
                />
              </label>
            </div>
          </section>

          <section class="load-advanced-block load-advanced-wide">
            <label class="load-toggle-field">
              <span class="toggle-label-with-help">
                Глушить EPS по времени суток
                <AppTooltip
                  text="В заданные часы общая генерация ограничена указанным EPS, доля делится между источниками пропорционально."
                  placement="bottom"
                >
                  <CircleHelp :size="15" />
                </AppTooltip>
              </span>
              <input v-model="generatorForm.schedule_enabled" type="checkbox" />
              <span class="toggle-switch"></span>
            </label>
            <div v-if="generatorForm.schedule_enabled" class="load-schedule-list">
              <div v-for="(window, index) in generatorForm.schedule_windows" :key="index" class="load-schedule-window">
                <label class="load-schedule-field">С<input v-model="window.start" type="time" /></label>
                <label class="load-schedule-field">До<input v-model="window.end" type="time" /></label>
                <label class="load-schedule-field"
                  >EPS<input v-model.number="window.target_eps" type="text" inputmode="numeric"
                /></label>
                <label class="load-schedule-field load-schedule-tz">
                  Часовой пояс
                  <AppSelect v-model="window.tz" :options="tzOptions" aria-label="Часовой пояс" />
                </label>
                <AppTooltip text="Удалить окно">
                  <button class="icon-button" type="button" @click="removeScheduleWindow(index)">
                    <Trash2 :size="15" />
                  </button>
                </AppTooltip>
              </div>
              <button class="text-button load-schedule-add" type="button" @click="addScheduleWindow">
                <Plus :size="15" /> Добавить окно
              </button>
              <p v-if="generatorForm.schedule_windows.length === 0" class="load-schedule-hint">
                Окон нет. Интервал может переходить через полночь: 19:00 → 09:00.
              </p>
            </div>
          </section>
        </div>

        <div class="source-card-list" data-issue-field="form:sources">
          <div class="panel-title compact-title">
            <span
              >Источники <span class="list-count">{{ generatorSources.length }}</span></span
            >
            <button class="text-button" type="button" @click="addGeneratorSource">
              <Plus :size="15" /> Добавить источник
            </button>
          </div>

          <article
            v-for="(source, index) in generatorSources"
            :key="index"
            class="source-card"
            :class="{ collapsed: !isSourceOpen(index), invalid: sourceHasIssues(index) }"
          >
            <div class="source-card-head">
              <button
                class="source-summary"
                type="button"
                :aria-expanded="isSourceOpen(index)"
                @click="toggleSourceCollapse(index)"
              >
                <span class="chevron"></span>
                <span class="source-index">{{ index + 1 }}</span>
                <span class="source-protocol-tag">{{ sourceProtocol(source) }}</span>
                <span class="source-summary-target">{{ sourceTargetLabel(source) }}</span>
                <span v-if="sourceTemplateLabel(source)" class="source-summary-template">
                  {{ sourceTemplateLabel(source) }}
                </span>
              </button>
              <label class="source-head-eps">
                <span class="toggle-label-with-help">
                  EPS
                  <AppTooltip
                    text="Можно задать дробный EPS меньше 1. Например, 0.05 — примерно одно событие раз в 20 секунд."
                    placement="bottom"
                  >
                    <CircleHelp :size="13" style="cursor: help" />
                  </AppTooltip>
                </span>
                <input
                  v-model.number="source.eps"
                  type="text"
                  inputmode="decimal"
                  :class="{ 'field-invalid': fieldInvalid(index, 'eps') }"
                  :data-issue-field="index + ':eps'"
                />
              </label>
              <div class="source-head-actions">
                <AppTooltip text="Отправить одиночное событие из этого источника">
                  <button
                    class="icon-button"
                    type="button"
                    :disabled="sendingSourceEvent >= 0"
                    @click="guarded(() => sendGeneratorSourceEvent(index))"
                  >
                    <Send :size="15" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Удалить источник">
                  <button class="icon-button" type="button" @click="removeGeneratorSource(index)">
                    <Trash2 :size="15" />
                  </button>
                </AppTooltip>
              </div>
            </div>

            <div v-show="isSourceOpen(index)" class="source-card-body">
              <div v-if="sourceTabList(source).length > 0" class="source-tabs">
                <button
                  v-for="tab in sourceTabList(source)"
                  :key="tab.value"
                  class="source-tab"
                  type="button"
                  :class="{ active: sourceTab(index, source) === tab.value }"
                  :aria-pressed="sourceTab(index, source) === tab.value"
                  @click="setSourceTab(index, tab.value)"
                >
                  {{ tab.label }}
                </button>
              </div>

              <div v-show="sourceTab(index, source) === 'conn'" class="source-pane">
                <label class="source-field-protocol">
                  Протокол
                  <AppSelect
                    v-model="source.protocol"
                    :options="protocolOptions"
                    aria-label="Протокол"
                    @change="onSourceProtocolChange(source)"
                  />
                </label>

                <label v-if="sourceShowsTLSToggle(source)" class="load-toggle-field source-field-toggle">
                  <span class="toggle-label-with-help">
                    TLS
                    <AppTooltip :text="sourceTLSToggleHint(source)" placement="bottom">
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <input
                    :checked="sourceUsesTLS(source)"
                    :disabled="sourceTLSToggleLocked(source)"
                    type="checkbox"
                    @change="setSourceTLSToggle(source, ($event.target as HTMLInputElement).checked)"
                  />
                  <span class="toggle-switch"></span>
                </label>

                <div
                  v-if="['syslog', 'raw', 'beats', 'snmptrap'].includes(sourceProtocol(source))"
                  class="source-network-grid"
                >
                  <label class="source-field-transport">
                    <span class="toggle-label-with-help">
                      Транспорт
                      <AppTooltip text="У UDP пакет до ~500 байт, иначе фрагментация и потери." placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect
                      v-model="source.transport"
                      :class="{ 'field-invalid': fieldInvalid(index, 'transport') }"
                      :data-issue-field="index + ':transport'"
                      :disabled="sourceProtocol(source) === 'beats'"
                      :options="transportOptionsForSource(source)"
                      aria-label="Транспорт"
                      @change="onSourceTransportChange(source)"
                    />
                  </label>
                  <label
                    class="source-field-ip"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                    :data-issue-field="index + ':receiver_host'"
                    >IP назначения<input
                      v-model="source.receiver_host"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                      :data-issue-field="index + ':receiver_host'"
                      required
                      placeholder="192.0.2.10"
                  /></label>
                  <label
                    class="source-field-port"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                    :data-issue-field="index + ':receiver_port'"
                    >Порт назначения<input
                      v-model.number="source.receiver_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                      :data-issue-field="index + ':receiver_port'"
                      type="text"
                      inputmode="numeric"
                      required
                  /></label>
                  <label v-if="sourceProtocol(source) !== 'snmptrap'" class="source-field-ip">
                    <span class="toggle-label-with-help">
                      IP источника
                      <AppTooltip text="Подставляется в пакет как source IP." placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <input
                      v-model="source.src_ip"
                      :disabled="!sourceSupportsSourceIP(source)"
                      placeholder="10.20.30.40"
                    />
                  </label>
                  <label class="source-field-hostname">
                    <span style="display: inline-flex; align-items: center; gap: 4px">
                      Имя хоста
                      <AppTooltip text="Переопределяет {hostname} в событиях." placement="top">
                        <CircleHelp :size="15" style="cursor: help" />
                      </AppTooltip>
                    </span>
                    <input v-model="source.hostname" placeholder="epsgen" />
                  </label>
                  <label class="source-field-port"
                    >Порт источника<input
                      v-model.number="source.source_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'source_port') }"
                      :data-issue-field="index + ':source_port'"
                      type="text"
                      inputmode="numeric"
                      placeholder="авто"
                  /></label>
                  <label
                    v-if="sourceSupportsUDPLimit(source)"
                    class="source-field-count"
                    :class="{ 'field-invalid': fieldInvalid(index, 'udp_max_payload_bytes') }"
                    :data-issue-field="index + ':udp_max_payload_bytes'"
                  >
                    <span class="toggle-label-with-help">
                      UDP payload, B
                      <AppTooltip
                        text="0 отключает лимит. Для syslog учитывается завершающий перевод строки, для raw — размер после декодирования hex/base64."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <input
                      v-model.number="source.udp_max_payload_bytes"
                      :class="{ 'field-invalid': fieldInvalid(index, 'udp_max_payload_bytes') }"
                      :data-issue-field="index + ':udp_max_payload_bytes'"
                      type="text"
                      inputmode="numeric"
                      placeholder="1400"
                    />
                  </label>
                  <label
                    v-if="sourceSupportsUDPLimit(source) && Number(source.udp_max_payload_bytes) > 0"
                    class="source-field-version"
                    :class="{ 'field-invalid': fieldInvalid(index, 'udp_oversize_policy') }"
                    :data-issue-field="index + ':udp_oversize_policy'"
                  >
                    <span class="toggle-label-with-help">
                      При превышении
                      <AppTooltip
                        text="Обрезать — отправить один пакет в заданном размере; ошибка — не отправлять событие; как есть — лимит только предупреждает в превью, событие уходит целиком с IP-фрагментацией."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect
                      v-model="source.udp_oversize_policy"
                      :options="udpOversizeOptions"
                      aria-label="Поведение при превышении UDP payload"
                    />
                  </label>
                  <label v-if="sourceSupportsFraming(source)" class="source-field-version">
                    <span class="toggle-label-with-help">
                      Фрейминг
                      <AppTooltip
                        text="lf — событие завершается переводом строки; octet-counting — префикс длины по RFC 6587, не рвёт многострочные события."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect
                      v-model="source.syslog_framing"
                      :class="{ 'field-invalid': fieldInvalid(index, 'syslog_framing') }"
                      :data-issue-field="index + ':syslog_framing'"
                      :options="syslogFramingOptions"
                      aria-label="Фрейминг syslog"
                    />
                  </label>
                  <label v-if="sourceProtocol(source) === 'raw'" class="source-field-version">
                    <span class="toggle-label-with-help">
                      Кодировка
                      <AppTooltip
                        text="text — байты строки как есть; hex/base64 — декодировать в бинарный payload."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect
                      v-model="source.raw_encoding"
                      :options="rawEncodingOptions"
                      aria-label="Кодировка payload"
                    />
                  </label>
                  <label
                    v-if="sourceProtocol(source) === 'raw' && source.raw_encoding === 'text'"
                    class="source-field-version"
                  >
                    <span class="toggle-label-with-help">
                      Кодек
                      <AppTooltip
                        text="как есть — байты шаблона без изменений. json_lines — валидный JSON сжимается в одну строку, каждое событие завершается переводом строки: по tcp ресивер разделит события."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect v-model="source.raw_codec" :options="rawCodecOptions" aria-label="Кодек raw" />
                  </label>
                </div>

                <div v-if="sourceProtocol(source) === 'jdbc'" class="source-jdbc-grid">
                  <label class="source-field-driver">
                    Driver
                    <AppSelect
                      v-model="source.jdbc_driver"
                      :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_driver') }"
                      :data-issue-field="index + ':jdbc_driver'"
                      :options="jdbcDriverOptions"
                      aria-label="Driver"
                      @change="onJDBCDriverChange(source)"
                    />
                  </label>
                  <label
                    class="source-field-ip"
                    :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_host') }"
                    :data-issue-field="index + ':jdbc_host'"
                    >IP назначения<input
                      v-model="source.jdbc_host"
                      :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_host') }"
                      :data-issue-field="index + ':jdbc_host'"
                      required
                      placeholder="192.0.2.10"
                  /></label>
                  <label
                    class="source-field-port"
                    :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_port') }"
                    :data-issue-field="index + ':jdbc_port'"
                    >Порт назначения<input
                      v-model.number="source.jdbc_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_port') }"
                      :data-issue-field="index + ':jdbc_port'"
                      type="text"
                      inputmode="numeric"
                      required
                  /></label>
                  <label
                    class="source-field-database"
                    :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_database') }"
                    :data-issue-field="index + ':jdbc_database'"
                    >База данных<input
                      v-model="source.jdbc_database"
                      :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_database') }"
                      :data-issue-field="index + ':jdbc_database'"
                      required
                      placeholder="security_events"
                  /></label>
                  <label class="source-field-table"
                    >Таблица<input v-model="source.jdbc_table" placeholder="public.table"
                  /></label>
                  <label
                    class="source-field-username"
                    :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_username') }"
                    :data-issue-field="index + ':jdbc_username'"
                    >Пользователь<input
                      v-model="source.jdbc_username"
                      :class="{ 'field-invalid': fieldInvalid(index, 'jdbc_username') }"
                      :data-issue-field="index + ':jdbc_username'"
                      required
                      placeholder="epsgen"
                  /></label>
                  <label class="source-field-password"
                    >Пароль<AppPasswordInput v-model="source.jdbc_password" aria-label="Пароль базы данных"
                  /></label>
                </div>

                <div v-else-if="sourceProtocol(source) === 'http'" class="source-http-settings-grid">
                  <label
                    class="source-field-ip"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                    :data-issue-field="index + ':receiver_host'"
                    >IP назначения<input
                      v-model="source.receiver_host"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                      :data-issue-field="index + ':receiver_host'"
                      required
                      placeholder="192.0.2.10"
                  /></label>
                  <label
                    class="source-field-port"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                    :data-issue-field="index + ':receiver_port'"
                    >Порт назначения<input
                      v-model.number="source.receiver_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                      :data-issue-field="index + ':receiver_port'"
                      type="text"
                      inputmode="numeric"
                      required
                  /></label>
                  <label class="source-field-scheme">
                    Схема
                    <AppSelect
                      v-model="source.http_scheme"
                      :class="{ 'field-invalid': fieldInvalid(index, 'http_scheme') }"
                      :data-issue-field="index + ':http_scheme'"
                      :options="httpSchemeOptions"
                      aria-label="Схема"
                      @change="onSourceProtocolChange(source)"
                    />
                  </label>
                  <label class="source-field-method">
                    Метод
                    <AppSelect
                      v-model="source.http_method"
                      :options="httpMethodOptions"
                      aria-label="Метод"
                      :class="{ 'field-invalid': fieldInvalid(index, 'http_method') }"
                      :data-issue-field="index + ':http_method'"
                    />
                  </label>
                  <label class="source-field-path"
                    >Путь<input v-model="source.http_path" placeholder="/api/events"
                  /></label>
                  <label class="source-field-timeout"
                    >Таймаут, мс<input
                      v-model.number="source.http_timeout_ms"
                      type="text"
                      inputmode="numeric"
                      placeholder="по умолчанию"
                  /></label>
                  <label class="load-toggle-field source-field-toggle">
                    <span>Follow redirects</span>
                    <input v-model="source.http_follow_redirects" type="checkbox" />
                    <span class="toggle-switch"></span>
                  </label>
                  <label
                    v-if="(source.http_scheme || 'https').toLowerCase() === 'https'"
                    class="load-toggle-field source-field-toggle"
                  >
                    <span>Не проверять сертификат</span>
                    <input v-model="source.http_insecure_skip_verify" type="checkbox" />
                    <span class="toggle-switch"></span>
                  </label>
                </div>

                <div v-else-if="sourceProtocol(source) === 'netflow'" class="source-netflow-grid">
                  <label
                    class="source-field-ip"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                    :data-issue-field="index + ':receiver_host'"
                    >IP назначения<input
                      v-model="source.receiver_host"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_host') }"
                      :data-issue-field="index + ':receiver_host'"
                      required
                      placeholder="192.0.2.10"
                  /></label>
                  <label
                    class="source-field-port"
                    :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                    :data-issue-field="index + ':receiver_port'"
                    >Порт назначения<input
                      v-model.number="source.receiver_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'receiver_port') }"
                      :data-issue-field="index + ':receiver_port'"
                      type="text"
                      inputmode="numeric"
                      required
                  /></label>
                  <label class="source-field-ip"
                    >IP источника<input v-model="source.src_ip" placeholder="10.20.30.40"
                  /></label>
                  <label class="source-field-port"
                    >Порт источника<input
                      v-model.number="source.source_port"
                      :class="{ 'field-invalid': fieldInvalid(index, 'source_port') }"
                      :data-issue-field="index + ':source_port'"
                      type="text"
                      inputmode="numeric"
                      placeholder="авто"
                  /></label>
                  <label class="source-field-count"
                    >Интервал шаблона<input
                      v-model.number="source.netflow_template_interval"
                      type="text"
                      inputmode="numeric"
                  /></label>
                  <label class="source-field-version"
                    >Версия NetFlow<AppSelect
                      v-model="source.netflow_version"
                      :options="netflowVersionOptions"
                      aria-label="Версия NetFlow"
                  /></label>
                  <label
                    :class="{ 'field-invalid': fieldInvalid(index, 'netflow_src_subnets') }"
                    :data-issue-field="index + ':netflow_src_subnets'"
                    >Подсети источника<input
                      v-model="source.netflow_src_subnets"
                      :class="{ 'field-invalid': fieldInvalid(index, 'netflow_src_subnets') }"
                      placeholder="10.20.0.0/16, 10.30.1.5"
                  /></label>
                  <label
                    :class="{ 'field-invalid': fieldInvalid(index, 'netflow_dst_subnets') }"
                    :data-issue-field="index + ':netflow_dst_subnets'"
                    >Подсети назначения<input
                      v-model="source.netflow_dst_subnets"
                      :class="{ 'field-invalid': fieldInvalid(index, 'netflow_dst_subnets') }"
                      placeholder="случайные частные"
                  /></label>
                  <label
                    :class="{ 'field-invalid': fieldInvalid(index, 'netflow_dst_ports') }"
                    :data-issue-field="index + ':netflow_dst_ports'"
                    >Порты назначения<input
                      v-model="source.netflow_dst_ports"
                      :class="{ 'field-invalid': fieldInvalid(index, 'netflow_dst_ports') }"
                      placeholder="53, 443, 8000-8010"
                  /></label>
                  <label
                    :class="{ 'field-invalid': fieldInvalid(index, 'netflow_protocols') }"
                    :data-issue-field="index + ':netflow_protocols'"
                    >Протоколы<input
                      v-model="source.netflow_protocols"
                      :class="{ 'field-invalid': fieldInvalid(index, 'netflow_protocols') }"
                      placeholder="tcp, udp, icmp"
                  /></label>
                  <AppTooltip text="Посмотреть превью Netflow">
                    <button class="icon-button" type="button" @click="guarded(openGeneratorPreview)">
                      <Eye :size="16" />
                    </button>
                  </AppTooltip>
                </div>

                <div v-else-if="sourceProtocol(source) === 'snmptrap'" class="source-protocol-grid">
                  <label class="source-field-driver">
                    Версия SNMP
                    <AppSelect v-model="source.snmp_version" :options="snmpVersionOptions" aria-label="Версия SNMP" />
                  </label>
                  <label class="source-field-username"
                    >Community<input v-model="source.snmp_community" placeholder="public"
                  /></label>
                  <label class="source-field-table"
                    >Trap OID<input v-model="source.snmp_trap_oid" placeholder="1.3.6.1.6.3.1.1.5.1"
                  /></label>
                  <label class="source-field-table"
                    >Message OID<input v-model="source.snmp_message_oid" placeholder="1.3.6.1.4.1.99999.1"
                  /></label>
                  <label class="source-field-table"
                    >Enterprise OID (v1)<input v-model="source.snmp_enterprise_oid" placeholder="1.3.6.1.4.1.99999"
                  /></label>
                  <label class="source-field-ip"
                    >Agent Address (v1)<input v-model="source.snmp_agent_address" placeholder="10.10.10.10"
                  /></label>
                  <label class="source-field-timeout"
                    >Таймаут, мс<input
                      v-model.number="source.snmp_timeout_ms"
                      type="text"
                      inputmode="numeric"
                      placeholder="2000"
                  /></label>
                </div>

                <div v-else-if="sourceProtocol(source) === 'kafka'" class="source-jdbc-grid">
                  <label
                    class="source-field-database"
                    :class="{ 'field-invalid': fieldInvalid(index, 'kafka_broker') }"
                    :data-issue-field="index + ':kafka_broker'"
                  >
                    <span class="toggle-label-with-help">
                      Брокер
                      <AppTooltip text="Один адрес брокера в формате host:port." placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <input
                      v-model="source.kafka_broker"
                      :class="{ 'field-invalid': fieldInvalid(index, 'kafka_broker') }"
                      :data-issue-field="index + ':kafka_broker'"
                      required
                      placeholder="kafka-1:9092"
                    />
                  </label>
                  <label
                    class="source-field-database"
                    :class="{ 'field-invalid': fieldInvalid(index, 'kafka_topic') }"
                    :data-issue-field="index + ':kafka_topic'"
                    >Топик<input
                      v-model="source.kafka_topic"
                      :class="{ 'field-invalid': fieldInvalid(index, 'kafka_topic') }"
                      :data-issue-field="index + ':kafka_topic'"
                      required
                      placeholder="epsgen"
                  /></label>
                  <label class="source-field-table"
                    >Client ID<input v-model="source.kafka_client_id" placeholder="epsgen"
                  /></label>
                  <label class="source-field-driver">
                    <span class="toggle-label-with-help">
                      Механизм SASL
                      <AppTooltip :text="kafkaAuthHint(source)" placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <AppSelect
                      v-model="source.kafka_auth_mode"
                      :options="kafkaAuthOptions"
                      aria-label="Механизм SASL"
                    />
                  </label>
                  <label
                    class="source-field-username"
                    :class="{ 'field-invalid': fieldInvalid(index, 'kafka_auth_username') }"
                    :data-issue-field="index + ':kafka_auth_username'"
                    v-if="source.kafka_auth_mode && source.kafka_auth_mode !== 'none'"
                    >Пользователь<input
                      v-model="source.kafka_auth_username"
                      :class="{ 'field-invalid': fieldInvalid(index, 'kafka_auth_username') }"
                      :data-issue-field="index + ':kafka_auth_username'"
                      required
                      placeholder="kafka-user"
                  /></label>
                  <label
                    class="source-field-password"
                    v-if="source.kafka_auth_mode && source.kafka_auth_mode !== 'none'"
                    >Пароль<AppPasswordInput v-model="source.kafka_auth_password" aria-label="Пароль Kafka"
                  /></label>
                  <label class="source-field-driver">
                    Сжатие
                    <AppSelect
                      v-model="source.kafka_compression"
                      :options="kafkaCompressionOptions"
                      aria-label="Kafka compression"
                    />
                  </label>
                  <label class="source-field-driver">
                    Acks
                    <AppSelect v-model="source.kafka_acks" :options="kafkaAcksOptions" aria-label="Kafka acks" />
                  </label>
                </div>
              </div>

              <div
                v-show="sourceTab(index, source) === 'event' && sourceProtocol(source) !== 'netflow'"
                class="source-pane source-event-pane"
              >
                <div class="source-event-column">
                  <div class="source-event-grid">
                    <label>
                      Группа событий
                      <AppSelect
                        v-model="source.template_group"
                        :class="{ 'field-invalid': fieldInvalid(index, 'template_group') }"
                        :data-issue-field="index + ':template_group'"
                        :options="templateGroupSelectOptions()"
                        aria-label="Группа событий"
                        @change="onTemplateGroupChange(source)"
                      />
                    </label>
                    <label>
                      Конкретное событие
                      <div class="exact-event-control">
                        <AppSelect
                          v-model="source.template_name"
                          :options="exactTemplateSelectOptions(source.template_group, source.template_name)"
                          aria-label="Конкретное событие"
                        />
                        <AppTooltip v-if="source.template_name" text="Показать raw-template">
                          <button
                            class="icon-button"
                            type="button"
                            @click="guarded(() => openRawTemplate(source.template_name))"
                          >
                            <Eye :size="16" />
                          </button>
                        </AppTooltip>
                      </div>
                    </label>
                  </div>
                  <label v-if="sourceProtocol(source) === 'http'" class="source-overrides">
                    Тело запроса
                    <CodeEditor
                      v-model="source.template_body"
                      :language="bodyLanguage(source.template_body)"
                      min-height="132px"
                      placeholder='{&#10;  "ts": "{timestamp}",&#10;  "message": "{message}"&#10;}&#10;&#10;Заполненное тело заменяет выбранную группу и конкретное событие. Если поле пустое, будет использован выбранный шаблон или пустой body.'
                    />
                  </label>
                  <label v-else class="source-overrides">
                    Своё событие
                    <CodeEditor
                      v-model="source.template_body"
                      :class="{ 'field-invalid': fieldInvalid(index, 'template_group') }"
                      :language="bodyLanguage(source.template_body)"
                      min-height="132px"
                      placeholder='{&#10;  "@timestamp": "{timestamp_ms}",&#10;  "host": "{hostname}",&#10;  "message": "{message}"&#10;}&#10;&#10;Текст события с плейсхолдерами, как в шаблоне. Заполненное поле заменяет выбранную группу и конкретное событие.'
                    />
                  </label>
                </div>

                <label class="source-overrides source-overrides-side">
                  Переопределения полей
                  <CodeEditor
                    v-model="source.field_overrides"
                    :class="{ 'field-invalid': fieldInvalid(index, 'field_overrides') }"
                    :data-issue-field="index + ':field_overrides'"
                    language="json"
                    min-height="104px"
                    placeholder='{&#10;  "win_host": "mn9999999",&#10;  "user": ["root", "admin", "security.bot"]&#10;}&#10;&#10;Ключи пишутся без фигурных скобок: win_host переопределит {win_host}. Значение может быть строкой или списком вариантов.'
                  />
                </label>
              </div>

              <div
                v-show="sourceTab(index, source) === 'http' && sourceProtocol(source) === 'http'"
                class="source-pane source-http-grid"
              >
                <label class="source-overrides">
                  Headers
                  <CodeEditor
                    v-model="source.http_headers"
                    :class="{ 'field-invalid': fieldInvalid(index, 'http_headers') }"
                    :data-issue-field="index + ':http_headers'"
                    language="json"
                    min-height="104px"
                    placeholder='{&#10;  "Content-Type": "application/json",&#10;  "Authorization": "Bearer token"&#10;}'
                  />
                </label>
                <label class="source-overrides">
                  Query
                  <CodeEditor
                    v-model="source.http_query"
                    :class="{ 'field-invalid': fieldInvalid(index, 'http_query') }"
                    :data-issue-field="index + ':http_query'"
                    language="json"
                    min-height="104px"
                    placeholder='{&#10;  "source": "epsgen",&#10;  "request_id": "{uuid}",&#10;  "ts": "{timestamp}"&#10;}'
                  />
                </label>
              </div>

              <div
                v-show="sourceTab(index, source) === 'meta' && sourceProtocol(source) === 'beats'"
                class="source-pane source-network-grid"
              >
                <label class="source-field-hostname">
                  <span class="toggle-label-with-help">
                    Namespace
                    <AppTooltip
                      text="Передаётся в @metadata.namespace только при явном значении. Обычно оставьте пустым: ресивер назначит namespace после разбора."
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <input
                    v-model="source.beats_namespace"
                    :class="{ 'field-invalid': fieldInvalid(index, 'beats_namespace') }"
                    :data-issue-field="index + ':beats_namespace'"
                  />
                </label>
                <label class="source-field-hostname">
                  <span class="toggle-label-with-help">
                    Beat
                    <AppTooltip
                      text="Уходит в @metadata.beat, обычно это имя индекса. Пусто — agent.type, иначе winlogbeat."
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <input
                    v-model="source.beats_beat"
                    placeholder="winlogbeat"
                    :class="{ 'field-invalid': fieldInvalid(index, 'beats_beat') }"
                    :data-issue-field="index + ':beats_beat'"
                  />
                </label>
                <label class="source-field-version">
                  <span class="toggle-label-with-help">
                    Версия
                    <AppTooltip
                      text="Уходит в @metadata.version. Пусто — agent.version, иначе 8.19.22."
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <input
                    v-model="source.beats_version"
                    placeholder="8.19.22"
                    :class="{ 'field-invalid': fieldInvalid(index, 'beats_version') }"
                    :data-issue-field="index + ':beats_version'"
                  />
                </label>
                <label class="source-field-version">
                  <span class="toggle-label-with-help">
                    Кодек
                    <AppTooltip
                      text="json — JSON-объект шаблона уходит событием, к нему добавляется @metadata. plain — весь шаблон строкой в message; многострочный JSON сжимается в одну строку."
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <AppSelect v-model="source.beats_codec" :options="beatsCodecOptions" aria-label="Кодек Beats" />
                </label>
              </div>

              <div v-show="sourceTab(index, source) === 'tls' && sourceUsesTLS(source)" class="source-pane">
                <div class="source-network-grid">
                  <label class="source-field-hostname">
                    <span class="toggle-label-with-help">
                      TLS server name
                      <AppTooltip text="SNI и имя в сертификате. Пусто — берётся хост назначения." placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <input v-model="source.tls_server_name" placeholder="collector.local" />
                  </label>
                  <label class="load-toggle-field source-field-toggle">
                    <span class="toggle-label-with-help">
                      Не проверять сертификат
                      <AppTooltip
                        text="Соединение шифруется, но сертификат сервера не проверяется. Для стендов с самоподписанным сертификатом."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <input v-model="source.tls_insecure_skip_verify" type="checkbox" />
                    <span class="toggle-switch"></span>
                  </label>
                </div>

                <p class="source-hint">
                  Сертификаты необязательны: без них соединение проверяется по системным корневым центрам.
                </p>

                <label v-if="sourceTLSAllowsCA(source)" class="source-field-full">
                  <span class="toggle-label-with-help">
                    Сертификат CA
                    <AppTooltip
                      text="PEM удостоверяющего центра, которым подписан сертификат получателя."
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <textarea
                    v-model="source.tls_ca_cert_pem"
                    :class="{ 'field-invalid': fieldInvalid(index, 'tls_ca_cert_pem') }"
                    :data-issue-field="index + ':tls_ca_cert_pem'"
                    class="source-cert-input"
                    rows="5"
                    spellcheck="false"
                    placeholder="-----BEGIN CERTIFICATE-----"
                  ></textarea>
                </label>
                <p v-else class="source-hint">Драйвер oracle не принимает собственный сертификат CA.</p>

                <template v-if="sourceTLSAllowsClientCert(source)">
                  <label class="source-field-full">
                    <span class="toggle-label-with-help">
                      Клиентский сертификат
                      <AppTooltip
                        text="PEM сертификата, которым источник авторизуется у получателя."
                        placement="bottom"
                      >
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <textarea
                      v-model="source.tls_client_cert_pem"
                      :class="{ 'field-invalid': fieldInvalid(index, 'tls_client_cert_pem') }"
                      :data-issue-field="index + ':tls_client_cert_pem'"
                      class="source-cert-input"
                      rows="5"
                      spellcheck="false"
                      placeholder="-----BEGIN CERTIFICATE-----"
                    ></textarea>
                  </label>
                  <label class="source-field-full">
                    <span class="toggle-label-with-help">
                      Приватный ключ
                      <AppTooltip text="PEM ключа к клиентскому сертификату. Наружу не отдаётся." placement="bottom">
                        <CircleHelp :size="15" />
                      </AppTooltip>
                    </span>
                    <textarea
                      v-model="source.tls_client_key_pem"
                      :class="{ 'field-invalid': fieldInvalid(index, 'tls_client_key_pem') }"
                      :data-issue-field="index + ':tls_client_key_pem'"
                      class="source-cert-input"
                      rows="5"
                      spellcheck="false"
                      placeholder="-----BEGIN PRIVATE KEY-----"
                    ></textarea>
                  </label>
                </template>
                <p v-else class="source-hint">
                  Драйвер {{ source.jdbc_driver || "postgres" }} не поддерживает клиентские сертификаты.
                </p>
              </div>
            </div>
          </article>
        </div>
      </form>

      <GeneratorPreviewModal
        v-if="previewOpen"
        :preview="generatorPreview"
        :stats="generatorPreviewStats"
        @close="previewOpen = false"
        @refresh="guarded(openGeneratorPreview)"
      />

      <Transition name="app-modal">
        <div v-if="rawTemplateOpen && rawTemplate" class="modal-backdrop">
          <div
            ref="rawTemplateDialog"
            class="raw-template-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="load-raw-template-title"
          >
            <div class="preview-dialog-head">
              <div>
                <h2 id="load-raw-template-title">Тело шаблона</h2>
                <span class="raw-template-subtitle">
                  {{ rawTemplate.name }} / {{ rawTemplate.group }}
                  <template v-if="rawTemplate.description"> — {{ rawTemplate.description }}</template>
                </span>
              </div>
              <button
                class="icon-button modal-close-button"
                type="button"
                aria-label="Закрыть"
                @click="rawTemplateOpen = false"
              >
                <X :size="18" />
              </button>
            </div>
            <div class="raw-template-body">
              <CodeEditor
                :model-value="rawTemplate.body"
                :language="
                  rawTemplate.body.trim().startsWith('{') || rawTemplate.body.trim().startsWith('[') ? 'json' : 'text'
                "
                min-height="520px"
                read-only
              />
            </div>
          </div>
        </div>
      </Transition>
    </div>

    <Transition name="app-modal">
      <div v-if="runHistoryOpen" class="modal-backdrop" @click.self="closeRunHistory">
        <div
          ref="runHistoryDialog"
          class="run-history-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="load-run-history-title"
        >
          <div class="preview-dialog-head">
            <div>
              <h2 id="load-run-history-title">История запусков</h2>
              <span class="raw-template-subtitle">{{ runHistoryJob?.name || "" }}</span>
            </div>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeRunHistory">
              <X :size="18" />
            </button>
          </div>
          <div class="run-history-body">
            <div v-if="runHistoryLoading" class="empty-state">Загрузка…</div>
            <div v-else-if="runHistoryError" class="empty-state danger-cell">{{ runHistoryError }}</div>
            <div v-else-if="runHistoryItems.length === 0" class="empty-state">Запусков нет</div>
            <table v-else class="run-history-table">
              <thead>
                <tr>
                  <th>Старт</th>
                  <th>Длительность</th>
                  <th>SLA</th>
                  <th>Отправлено</th>
                  <th>Ошибки</th>
                  <th>Потери</th>
                </tr>
              </thead>
              <tbody>
                <template v-for="run in runHistoryItems" :key="run.id">
                  <tr>
                    <td>
                      {{ new Date(run.started_at).toLocaleString("ru-RU") }}
                      <small v-if="run.hosts?.length" class="run-hosts">{{ run.hosts.join(", ") }}</small>
                    </td>
                    <td>
                      {{ formatRunDuration(run) }}
                      <span
                        v-if="run.delta && formatDelta(run.delta.duration_pct)"
                        class="delta-badge"
                        :class="deltaClass(run.delta.duration_pct, 'better-down')"
                      >
                        {{ deltaLabel(run.delta.duration_pct, "better-down") }}
                      </span>
                    </td>
                    <td>
                      <AppTooltip v-if="run.verdict" :text="verdictTooltip(run.verdict)">
                        <span class="sla-badge" :class="{ pass: run.verdict.passed, fail: !run.verdict.passed }">
                          {{ run.verdict.passed ? "OK" : "FAIL" }}
                        </span>
                      </AppTooltip>
                      <span v-else class="muted">—</span>
                    </td>
                    <td>
                      {{ run.sent.toLocaleString("ru-RU") }}
                      <span
                        v-if="run.delta && formatDelta(run.delta.sent_pct)"
                        class="delta-badge"
                        :class="deltaClass(run.delta.sent_pct, 'better-up')"
                      >
                        {{ deltaLabel(run.delta.sent_pct, "better-up") }}
                      </span>
                    </td>
                    <td :class="{ 'danger-cell': run.errors > 0 }">
                      <button
                        v-if="run.errors > 0"
                        type="button"
                        class="run-errors-toggle"
                        :aria-label="`Разбивка ошибок: ${run.errors.toLocaleString('ru-RU')}`"
                        :aria-expanded="Boolean(runErrorState[run.id]?.open)"
                        :title="
                          runErrorState[run.id]?.open ? 'Скрыть разбивку' : 'Показать разбивку по источникам и типам'
                        "
                        @click="toggleRunErrors(run)"
                      >
                        {{ run.errors.toLocaleString("ru-RU") }}
                        <ChevronDown
                          :size="14"
                          class="run-errors-chevron"
                          :class="{ open: runErrorState[run.id]?.open }"
                        />
                      </button>
                      <span v-else>{{ run.errors.toLocaleString("ru-RU") }}</span>
                      <span
                        v-if="run.delta && formatDelta(run.delta.errors_pct)"
                        class="delta-badge"
                        :class="deltaClass(run.delta.errors_pct, 'better-down')"
                      >
                        {{ deltaLabel(run.delta.errors_pct, "better-down") }}
                      </span>
                    </td>
                    <td :class="{ 'warning-cell': run.dropped > 0 }">
                      {{ run.dropped.toLocaleString("ru-RU") }}
                      <span
                        v-if="run.delta && formatDelta(run.delta.dropped_pct)"
                        class="delta-badge"
                        :class="deltaClass(run.delta.dropped_pct, 'better-down')"
                      >
                        {{ deltaLabel(run.delta.dropped_pct, "better-down") }}
                      </span>
                    </td>
                  </tr>
                  <tr v-if="runErrorState[run.id]?.open" class="run-errors-row">
                    <td :colspan="6">
                      <div v-if="runErrorState[run.id]?.loading" class="muted">Загрузка разбивки…</div>
                      <div v-else-if="runErrorState[run.id]?.error" class="danger-cell">
                        {{ runErrorState[run.id]?.error }}
                      </div>
                      <div v-else-if="(runErrorState[run.id]?.items.length ?? 0) === 0" class="muted">
                        Разбивка недоступна: прогон старше срока хранения ошибок.
                      </div>
                      <table v-else class="run-errors-table">
                        <thead>
                          <tr>
                            <th>Источник</th>
                            <th>Тип</th>
                            <th>Тип ошибки</th>
                            <th>Кол-во</th>
                            <th>Последняя</th>
                          </tr>
                        </thead>
                        <tbody>
                          <tr v-for="err in runErrorState[run.id]?.items" :key="err.id">
                            <td>{{ err.source_name || "—" }}</td>
                            <td>{{ err.source_type || "—" }}</td>
                            <td class="run-error-type">{{ err.error_type }}</td>
                            <td class="danger-cell">{{ err.count.toLocaleString("ru-RU") }}</td>
                            <td>{{ new Date(err.last_seen).toLocaleString("ru-RU") }}</td>
                          </tr>
                        </tbody>
                      </table>
                    </td>
                  </tr>
                </template>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </Transition>
  </section>
</template>
