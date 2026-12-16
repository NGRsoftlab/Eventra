<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  ArrowDownToLine,
  ArrowLeftRight,
  Activity,
  ChevronLeft,
  ChevronRight,
  Cpu,
  HardDrive,
  History,
  KeyRound,
  MemoryStick,
  Network,
  Plus,
  Save,
  Server,
  Square,
  Terminal,
  X,
} from "lucide-vue-next";
import AppRowMenu, { type RowMenuItem } from "../../shared/ui/AppRowMenu.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { getPlacement, placementLine, type PlacementNode, type PlacementOverview } from "../../shared/api/placement";
import { useAppStore } from "../../app/state/store";
import { executorMetricsStreamURL, executorStateStreamURL, placementStreamURL } from "../../shared/api/http";
import { openLiveFeed, type LiveFeed } from "../../shared/api/live-feed";
import { deleteSshKnownHost, listSshKnownHosts, type SshKnownHost } from "../../shared/api/ssh";
import {
  checkExecutor,
  createExecutor,
  deleteExecutor,
  executorRunStreamURL,
  getExecutorRun,
  listExecutorHealth,
  listExecutorMetrics,
  listExecutorRuns,
  listExecutors,
  runExecutorAction,
  stopExecutorRun,
  updateExecutor,
  type ExecutorAction,
  type ExecutorHealth,
  type ExecutorHost,
  type ExecutorHostPayload,
  type ExecutorMetrics,
  type ExecutorMetricsList,
  type ExecutorHostList,
  type ExecutorRun,
  type ExecutorLiveState,
} from "../../shared/api/executors";

const { guarded, requestConfirm, showToast, shortDate } = useAppStore();

const hosts = ref<ExecutorHost[]>([]);
const hostSearch = ref("");
const visibleHosts = computed(() => {
  const needle = hostSearch.value.trim().toLowerCase();
  if (!needle) return hosts.value;
  return hosts.value.filter((host) => `${host.name} ${host.host} ${host.username}`.toLowerCase().includes(needle));
});
const health = ref<Record<number, ExecutorHealth>>({});
const placementNodes = ref<Record<number, PlacementNode>>({});
const metrics = ref<Record<number, ExecutorMetrics>>({});
const metricsLive = ref(false);
const runs = ref<ExecutorRun[]>([]);
const runSearch = ref("");
const visibleRuns = computed(() => {
  const needle = runSearch.value.trim().toLowerCase();
  if (!needle) return runs.value;
  return runs.value.filter((run) =>
    `${run.host_name} ${run.started_by_username ?? ""} ${run.id}`.toLowerCase().includes(needle)
  );
});
const knownHosts = ref<SshKnownHost[]>([]);
const binaryAvailable = ref(true);
const binaryPath = ref("");
const binaryDigest = ref("");
const outdatedCount = ref(0);
const scriptRunnerBinaryAvailable = ref(true);
const probingHost = ref<number | null>(null);
const launching = ref<Set<string>>(new Set());

const STATE_LABELS: Record<string, string> = {
  new: "не установлен",
  installing: "устанавливается",
  installed: "установлен",
  failed: "ошибка",
};

const ACTION_LABELS: Record<string, string> = {
  install: "установка",
  upgrade: "обновление",
  start: "запуск",
  stop: "остановка",
  restart: "перезапуск",
  uninstall: "удаление",
};

const STATUS_LABELS: Record<string, string> = {
  queued: "в очереди",
  running: "идёт",
  succeeded: "успешно",
  failed: "ошибка",
  cancelled: "остановлено",
  skipped: "пропущен",
};

const SERVICE_COMPONENTS = [
  { value: "generator", label: "Генератор", description: "Генерация и отправка нагрузки" },
  { value: "script_runner", label: "Раннер", description: "Запуск Python-скриптов" },
] as const;

type ServiceComponent = (typeof SERVICE_COMPONENTS)[number]["value"];

function stateClass(state: string) {
  if (state === "installed") return "succeeded";
  if (state === "failed") return "failed";
  if (state === "installing") return "running";
  return "unknown";
}

function visibleServiceState(state: string, binarySHA256?: string) {
  return state === "failed" && !binarySHA256 ? "new" : state;
}

function visibleServiceError(state: string, binarySHA256?: string, error?: string) {
  return visibleServiceState(state, binarySHA256) === "failed" ? error || "" : "";
}

function statusClass(status: string) {
  if (status === "succeeded") return "succeeded";
  if (status === "failed") return "failed";
  if (status === "cancelled") return "offline";
  if (status === "skipped") return "unknown";
  return "running";
}

const activeRuns = computed(() => runs.value.filter((run) => run.status === "queued" || run.status === "running"));

const hostsInFlight = computed(() =>
  hosts.value.some((host) => host.state === "installing" || host.script_runner_state === "installing")
);

function launchKey(hostId: number, component: string) {
  return `${hostId}:${component}`;
}

function componentBusy(host: ExecutorHost, component: ServiceComponent) {
  return (
    launching.value.has(launchKey(host.id, component)) ||
    componentState(host, component) === "installing" ||
    activeRuns.value.some((run) => run.host_id === host.id && (run.component || "generator") === component)
  );
}

function applyHosts(response: ExecutorHostList) {
  hosts.value = response.items;
  binaryAvailable.value = response.binary_available;
  binaryPath.value = response.binary_path || "";
  binaryDigest.value = response.binary_sha256 || "";
  outdatedCount.value = response.outdated;
  scriptRunnerBinaryAvailable.value = response.script_runner_binary_available;
}

async function refreshHosts() {
  applyHosts(await listExecutors());
}

function applyHealth(items: ExecutorHealth[]) {
  const next: Record<number, ExecutorHealth> = {};
  for (const item of items) next[item.host_id] = item;
  health.value = next;
}

async function refreshHealth() {
  applyHealth((await listExecutorHealth()).items);
}

function applyPlacement(overview: PlacementOverview) {
  const next: Record<number, PlacementNode> = {};
  for (const node of overview.nodes) next[node.host_id] = node;
  placementNodes.value = next;
}

async function refreshPlacement() {
  try {
    applyPlacement(await getPlacement());
  } catch {
    placementNodes.value = {};
  }
}

let placementFeed: LiveFeed | undefined;

function startPlacementFeed() {
  void refreshPlacement();
  placementFeed = openLiveFeed(placementStreamURL(), {
    onMessage: (data) => {
      try {
        applyPlacement(JSON.parse(data) as PlacementOverview);
      } catch {
        return;
      }
    },
  });
}

function stopPlacementFeed() {
  placementFeed?.close();
  placementFeed = undefined;
}

function applyMetrics(items: ExecutorMetrics[]) {
  const next: Record<number, ExecutorMetrics> = {};
  for (const item of items) next[item.host_id] = item;
  metrics.value = next;
}

async function refreshMetrics() {
  const response = await listExecutorMetrics();
  applyMetrics(response.items);
}

async function refreshRuns() {
  const response = await listExecutorRuns(50);
  runs.value = response.items;
}

function applyLiveRuns(items: ExecutorRun[]) {
  const tails = new Map(runs.value.map((run) => [run.id, run.log_tail]));
  runs.value = items.map((run) => ({ ...run, log_tail: run.log_tail || tails.get(run.id) }));
  const viewed = runView.value;
  if (!viewed) return;
  const live = items.find((run) => run.id === viewed.id);
  if (live) runView.value = { ...live, log_tail: viewed.log_tail };
}

const stateLive = ref(false);
let stateFeed: LiveFeed | undefined;

function startStateFeed() {
  if (!("WebSocket" in window)) return;
  stateFeed = openLiveFeed(executorStateStreamURL(), {
    onOpen: () => {
      stateLive.value = true;
    },
    onDown: () => {
      stateLive.value = false;
    },
    onMessage: (data) => {
      try {
        const state = JSON.parse(data) as ExecutorLiveState;
        applyHosts(state.hosts);
        applyHealth(state.health.items || []);
        applyLiveRuns(state.runs.items || []);
        stateLive.value = true;
      } catch {
        return;
      }
    },
  });
}

function stopStateFeed() {
  stateFeed?.close();
  stateFeed = undefined;
  stateLive.value = false;
}

async function refreshKnownHosts() {
  const response = await listSshKnownHosts();
  knownHosts.value = response.items;
}

async function refreshAll() {
  await Promise.all([refreshHosts(), refreshKnownHosts()]);
  await Promise.all([refreshHealth(), refreshRuns()]);
}

useContextRefresh(() => guarded(refreshAll));

let metricsFeed: LiveFeed | undefined;
let metricsFallbackTimer: ReturnType<typeof setInterval> | null = null;

function startMetricsFallback() {
  metricsLive.value = false;
  if (metricsFallbackTimer) return;
  metricsFallbackTimer = setInterval(() => {
    void refreshMetrics().catch(() => {});
  }, 5000);
}

function stopMetricsFallback() {
  if (metricsFallbackTimer) {
    clearInterval(metricsFallbackTimer);
    metricsFallbackTimer = null;
  }
}

function startMetricsFeed() {
  if (!("WebSocket" in window)) {
    void refreshMetrics().catch(() => {});
    startMetricsFallback();
    return;
  }
  metricsFeed = openLiveFeed(executorMetricsStreamURL(), {
    onOpen: () => {
      stopMetricsFallback();
      metricsLive.value = true;
    },
    onDown: startMetricsFallback,
    onMessage: (data) => {
      try {
        applyMetrics((JSON.parse(data) as ExecutorMetricsList).items || []);
        stopMetricsFallback();
        metricsLive.value = true;
      } catch {
        // Кадр битый — ждём следующий, соединение живо.
      }
    },
  });
}

function stopMetricsFeed() {
  metricsFeed?.close();
  metricsFeed = undefined;
  stopMetricsFallback();
  metricsLive.value = false;
}

function loadClass(percent: number) {
  if (percent >= 90) return "critical";
  if (percent >= 70) return "warning";
  return "normal";
}

function barWidth(percent: number) {
  const value = Number.isFinite(percent) ? Math.min(100, Math.max(0, percent)) : 0;
  return `${value.toFixed(1)}%`;
}

function formatPercent(percent?: number) {
  if (percent === undefined || !Number.isFinite(percent)) return "-";
  return `${percent.toFixed(percent >= 10 ? 0 : 1)}%`;
}

function formatSize(bytes?: number) {
  if (!bytes || bytes <= 0) return "-";
  const units = ["Б", "КиБ", "МиБ", "ГиБ", "ТиБ"];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value.toFixed(value >= 100 || index === 0 ? 0 : 1)} ${units[index]}`;
}

function formatUptime(seconds?: number) {
  if (!seconds || seconds <= 0) return "-";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days} д ${hours} ч`;
  if (hours > 0) return `${hours} ч ${minutes} мин`;
  return `${minutes} мин`;
}

const metricsHostId = ref<number | null>(null);
const metricsHost = computed(() => hosts.value.find((item) => item.id === metricsHostId.value) || null);
const metricsView = computed(() => (metricsHostId.value === null ? null : metrics.value[metricsHostId.value] || null));

function openMetrics(host: ExecutorHost) {
  metricsHostId.value = host.id;
}

function closeMetrics() {
  metricsHostId.value = null;
}

type ExecutorForm = Required<Omit<ExecutorHostPayload, "password" | "wire_interfaces">> & {
  password: string;
  wire_interfaces: string;
};

const emptyForm = (): ExecutorForm => ({
  name: "",
  host: "",
  ssh_port: 22,
  username: "root",
  password: "",
  wire_interfaces: "",
});

const modalOpen = ref(false);
const editing = ref<ExecutorHost | null>(null);
const passwordTouched = ref(false);
const form = reactive(emptyForm());

function openCreateModal() {
  Object.assign(form, emptyForm());
  editing.value = null;
  passwordTouched.value = false;
  modalOpen.value = true;
}

function openEditModal(host: ExecutorHost) {
  Object.assign(form, {
    name: host.name,
    host: host.host,
    ssh_port: host.ssh_port,
    username: host.username,
    password: "",
    wire_interfaces: (host.wire_interfaces || []).join(", "),
  });
  editing.value = host;
  passwordTouched.value = false;
  modalOpen.value = true;
}

function closeModal() {
  modalOpen.value = false;
  editing.value = null;
}

async function submitHost() {
  const payload: ExecutorHostPayload = {
    name: form.name.trim(),
    host: form.host.trim(),
    ssh_port: Number(form.ssh_port) || 22,
    username: form.username.trim(),
    wire_interfaces: form.wire_interfaces
      .split(/[\s,]+/)
      .map((item) => item.trim())
      .filter(Boolean),
  };
  if (!editing.value || passwordTouched.value) {
    payload.password = form.password;
  }
  if (editing.value) {
    await updateExecutor(editing.value.id, payload);
    showToast(`Executor "${payload.name}" сохранён`, "success");
  } else {
    await createExecutor(payload);
    showToast(`Executor "${payload.name}" зарегистрирован`, "success");
  }
  await refreshAll();
  closeModal();
}

function binaryTooltip(host: ExecutorHost) {
  if (!host.outdated) return "";
  return `Нужно обновить: на хосте старая версия epsgen-generator.
На хосте: ${host.binary_sha256}
В этой инсталляции: ${binaryDigest.value}`;
}

async function probeHost(host: ExecutorHost) {
  probingHost.value = host.id;
  try {
    const info = await checkExecutor(host.id);
    if (!info.reachable) {
      showToast(`${host.name}: ${info.error || "хост недоступен"}`, "error");
      return;
    }
    const privilege = info.root ? "root" : info.sudo ? "sudo" : "без прав";
    const systemd = info.systemd ? "systemd есть" : "systemd НЕТ";
    showToast(`${host.name}: ${info.os} ${info.arch}, ${systemd}, ${privilege}`, info.systemd ? "success" : "error");
  } finally {
    probingHost.value = null;
  }
}

async function launch(
  host: ExecutorHost,
  action: ExecutorAction,
  component: "generator" | "script_runner" = "generator"
) {
  const key = launchKey(host.id, component);
  launching.value = new Set(launching.value).add(key);
  try {
    await runExecutorAction(host.id, action, component);
    showToast(
      `Операция «${ACTION_LABELS[action]}» для ${component === "generator" ? "генератора" : "раннера"} на «${host.name}» запущена`,
      "success"
    );
    await refreshAll();
  } finally {
    const next = new Set(launching.value);
    next.delete(key);
    launching.value = next;
  }
}

function confirmAction(host: ExecutorHost, action: ExecutorAction, component: ServiceComponent = "generator") {
  if (action === "install" || action === "upgrade") {
    openInstallModal(host, component);
    return;
  }
  if (action === "start" || action === "restart") {
    closeServicesModal();
    return guarded(() => launch(host, action, component));
  }
  const danger = action === "uninstall";
  closeServicesModal();
  requestConfirm({
    title: action === "stop" ? "Остановить сервис" : "Удалить сервис",
    message:
      action === "stop"
        ? `Остановить ${component === "generator" ? "epsgen-generator" : "epsgen-script-runner"} на "${host.name}"?`
        : `Удалить ${component === "generator" ? "генератор" : "раннер"} с "${host.name}"?`,
    confirmLabel: action === "stop" ? "Остановить" : "Удалить",
    danger,
    action: () => launch(host, action, component),
  });
}

const installHostId = ref<number | null>(null);
const installHost = computed(() => hosts.value.find((item) => item.id === installHostId.value) || null);
const installEditing = ref(false);
const installForm = reactive({
  component: "generator" as ServiceComponent,
});
const installIsUpgrade = computed(() => {
  if (!installHost.value) return false;
  return installForm.component === "script_runner"
    ? installHost.value.script_runner_state === "installed"
    : installHost.value.state === "installed";
});
const installBusy = computed(() =>
  installHost.value ? componentBusy(installHost.value, installForm.component) : false
);
const installBinaryAvailable = computed(() =>
  installForm.component === "script_runner" ? scriptRunnerBinaryAvailable.value : binaryAvailable.value
);

function openInstallModal(host: ExecutorHost, component: ServiceComponent = "generator") {
  installHostId.value = host.id;
  installForm.component = component;
  installEditing.value = true;
}

function openServicesModal(host: ExecutorHost) {
  installHostId.value = host.id;
  installEditing.value = false;
}

function closeServicesModal() {
  installHostId.value = null;
  installEditing.value = false;
}

function componentState(host: ExecutorHost, component: ServiceComponent) {
  return component === "script_runner" ? host.script_runner_state : host.state;
}

function componentBinary(host: ExecutorHost, component: ServiceComponent) {
  return component === "script_runner" ? host.script_runner_binary_sha256 || "" : host.binary_sha256 || "";
}

function componentError(host: ExecutorHost, component: ServiceComponent) {
  return component === "script_runner" ? host.script_runner_last_error || "" : host.last_error || "";
}

function componentOutdated(host: ExecutorHost, component: ServiceComponent) {
  return component === "script_runner" ? host.script_runner_outdated : host.outdated;
}

function componentBinaryAvailable(component: ServiceComponent) {
  return component === "script_runner" ? scriptRunnerBinaryAvailable.value : binaryAvailable.value;
}

function serviceMenuItems(host: ExecutorHost, component: ServiceComponent): RowMenuItem[] {
  const installed = componentState(host, component) === "installed";
  const busy = componentBusy(host, component);
  const items: RowMenuItem[] = [
    {
      value: installed ? "upgrade" : "install",
      label: installed ? "Обновить" : "Установить",
      disabled: busy || !componentBinaryAvailable(component),
    },
  ];
  if (!installed) return items;
  return [
    ...items,
    { value: "start", label: "Запустить", disabled: busy },
    { value: "restart", label: "Перезапустить", disabled: busy },
    { value: "stop", label: "Остановить", disabled: busy },
    { value: "uninstall", label: "Удалить", disabled: busy, danger: true },
  ];
}

function onServiceMenuSelect(component: ServiceComponent, action: string) {
  if (!installHost.value) return;
  confirmAction(installHost.value, action as ExecutorAction, component);
}

async function submitInstall() {
  const host = installHost.value;
  if (!host) return;
  const runner = installForm.component === "script_runner";
  const installed = runner ? host.script_runner_state === "installed" : host.state === "installed";
  const component = installForm.component;
  closeServicesModal();
  await launch(host, installed ? "upgrade" : "install", component);
}

function confirmDelete(host: ExecutorHost) {
  const installed = host.state === "installed" || host.script_runner_state === "installed";
  requestConfirm({
    title: "Удалить запись",
    message: installed
      ? `На "${host.name}" ещё установлен сервис. Запись будет удалена вместе с сохранёнными паролем и токенами, но сам сервис останется работать на хосте — сначала лучше удалить сервис.`
      : `Удалить "${host.name}" (${host.username}@${host.host}:${host.ssh_port})? Сохранённые пароль и токены будут стёрты.`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteExecutor(host.id, installed);
      await refreshAll();
      showToast(`Запись "${host.name}" удалена`, "success");
    },
  });
}

function knownHostFor(host: ExecutorHost) {
  return knownHosts.value.find((entry) => entry.host === host.host && entry.port === host.ssh_port);
}

function requestForgetSSHKey(host: ExecutorHost) {
  const entry = knownHostFor(host);
  if (!entry) return;
  requestConfirm({
    title: "Забыть ключ хоста",
    message: `Забыть запомненный SSH-ключ ${entry.host}:${entry.port} (${entry.fingerprint})? Следующее подключение запомнит новый ключ, который предъявит сервер. Делайте это только после подтверждённой переустановки хоста.`,
    confirmLabel: "Забыть",
    danger: true,
    action: async () => {
      await deleteSshKnownHost(entry.id);
      await refreshKnownHosts();
      showToast(
        `SSH-ключ ${entry.host}:${entry.port} забыт. Запустите проверку хоста, чтобы сохранить новый.`,
        "success"
      );
    },
  });
}

function rowMenuItems(host: ExecutorHost): RowMenuItem[] {
  if (host.local) return [{ value: "metrics", label: "Метрики хоста" }];
  const busy = probingHost.value === host.id;
  return [
    { value: "metrics", label: "Метрики хоста" },
    { value: "check", label: "Проверить хост", disabled: busy },
    { value: "forget_ssh_key", label: "Забыть SSH-ключ", disabled: busy || !knownHostFor(host), danger: true },
    { value: "edit", label: "Изменить" },
    { value: "delete", label: "Удалить запись", danger: true },
  ];
}

function onRowMenuSelect(host: ExecutorHost, action: string) {
  if (action === "metrics") return openMetrics(host);
  if (action === "check") return guarded(() => probeHost(host));
  if (action === "forget_ssh_key") return requestForgetSSHKey(host);
  if (action === "edit") return openEditModal(host);
  if (action === "delete") return confirmDelete(host);
}

const runsOpen = ref(false);
const runView = ref<ExecutorRun | null>(null);
const runsDialog = ref<HTMLElement | null>(null);
const hostDialog = ref<HTMLElement | null>(null);
const servicesDialog = ref<HTMLElement | null>(null);
const metricsDialog = ref<HTMLElement | null>(null);
const runDialog = ref<HTMLElement | null>(null);

const METRICS_DETAILS_KEY = "epsgen-host-metrics-details";
const detailsOpen = ref(readDetailsFlag());

function readDetailsFlag() {
  try {
    return localStorage.getItem(METRICS_DETAILS_KEY) === "true";
  } catch {
    return false;
  }
}

function toggleDetails() {
  detailsOpen.value = !detailsOpen.value;
  try {
    localStorage.setItem(METRICS_DETAILS_KEY, String(detailsOpen.value));
  } catch {}
}
useModalDialog(runsDialog, closeRuns);
useModalDialog(hostDialog, closeModal);
useModalDialog(servicesDialog, closeServicesModal);
useModalDialog(metricsDialog, closeMetrics);
useModalDialog(runDialog, closeRunView);
const runFromHistory = ref(false);
const runLog = ref("");
const streamState = ref<"connecting" | "live" | "ended" | "error">("connecting");
let logSource: EventSource | null = null;
let pollTimer: ReturnType<typeof setInterval> | null = null;

function streamBadgeClass(state: typeof streamState.value) {
  if (state === "live") return "running";
  if (state === "ended") return "succeeded";
  if (state === "error") return "failed";
  return "unknown";
}

function streamBadgeLabel(state: typeof streamState.value) {
  if (state === "live") return "live";
  if (state === "ended") return "завершён";
  if (state === "error") return "нет связи";
  return "подключение…";
}

function openRuns() {
  runsOpen.value = true;
  void guarded(refreshRuns);
}

function closeRuns() {
  runsOpen.value = false;
}

function openRunView(run: ExecutorRun, fromHistory = false) {
  runFromHistory.value = fromHistory;
  if (fromHistory) runsOpen.value = false;
  runView.value = run;
  runLog.value = run.log_tail || "";
  streamState.value = "connecting";
  attachStream(run.id);
  startPolling(run.id);
}

function closeRunView() {
  detachStream();
  stopPolling();
  runView.value = null;
  runLog.value = "";
  if (runFromHistory.value) runsOpen.value = true;
  runFromHistory.value = false;
}

function attachStream(runId: string) {
  detachStream();
  const source = new EventSource(executorRunStreamURL(runId), { withCredentials: true });
  logSource = source;
  let buffer = "";

  source.addEventListener("tail", (event) => {
    const data = (event as MessageEvent).data ?? "";
    buffer = data + (data.endsWith("\n") || data === "" ? "" : "\n");
    runLog.value = buffer;
  });
  source.onmessage = (event) => {
    buffer += event.data + "\n";
    if (buffer.length > 512 * 1024) buffer = buffer.slice(-256 * 1024);
    runLog.value = buffer;
  };
  source.addEventListener("status", () => {
    streamState.value = "live";
  });
  source.addEventListener("end", () => {
    streamState.value = "ended";
    source.close();
    if (logSource === source) logSource = null;
    void syncRun(runId);
    void refreshHosts();
    void refreshHealth();
    void refreshRuns();
    stopPolling();
  });
  source.onerror = () => {
    if (streamState.value !== "ended") streamState.value = "error";
    source.close();
    if (logSource === source) logSource = null;
  };
}

function detachStream() {
  if (logSource) {
    logSource.close();
    logSource = null;
  }
}

function startPolling(runId: string) {
  stopPolling();
  pollTimer = setInterval(() => {
    if (!stateLive.value) void syncRun(runId);
  }, 4000);
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

async function syncRun(runId: string) {
  try {
    const response = await getExecutorRun(runId);
    if (runView.value?.id === runId) runView.value = response.run;
    const index = runs.value.findIndex((item) => item.id === runId);
    if (index !== -1) runs.value[index] = response.run;
  } catch {
    // Запуск мог быть вычищен по ретенции — молчим, стрим и так закроется.
  }
}

async function haltRun(run: ExecutorRun) {
  const response = await stopExecutorRun(run.id);
  if (runView.value?.id === run.id) runView.value = response.run;
  await refreshAll();
  showToast(`Операция на "${run.host_name}" остановлена`, "success");
}

let healthTimer: ReturnType<typeof setInterval> | null = null;
let liveTimer: ReturnType<typeof setInterval> | null = null;
let liveTick = false;

async function refreshInFlight() {
  if (liveTick) return;
  liveTick = true;
  const before = new Set(activeRuns.value.map((run) => run.id));
  try {
    await Promise.all([refreshRuns(), refreshHosts()]);
    if ([...before].some((id) => !activeRuns.value.some((run) => run.id === id))) {
      await refreshHealth();
    }
  } catch {
    // Следующий тик повторит запрос.
  } finally {
    liveTick = false;
  }
}

function syncFallbackTimers() {
  const inFlight = !stateLive.value && (activeRuns.value.length > 0 || hostsInFlight.value);
  if (inFlight && !liveTimer) {
    liveTimer = setInterval(() => void refreshInFlight(), 3000);
  } else if (!inFlight && liveTimer) {
    clearInterval(liveTimer);
    liveTimer = null;
    if (!stateLive.value) void refreshHealth().catch(() => {});
  }
  if (!stateLive.value && !healthTimer) {
    healthTimer = setInterval(() => {
      void refreshHealth().catch(() => {});
      if (!liveTimer) void refreshHosts().catch(() => {});
    }, 15000);
  } else if (stateLive.value && healthTimer) {
    clearInterval(healthTimer);
    healthTimer = null;
  }
}

watch([() => activeRuns.value.length > 0 || hostsInFlight.value, stateLive], syncFallbackTimers);

onMounted(() => {
  void guarded(refreshAll);
  startMetricsFeed();
  startPlacementFeed();
  startStateFeed();
  syncFallbackTimers();
});

onBeforeUnmount(() => {
  detachStream();
  stopPolling();
  stopMetricsFeed();
  stopPlacementFeed();
  stopStateFeed();
  if (healthTimer) clearInterval(healthTimer);
  if (liveTimer) clearInterval(liveTimer);
});
</script>

<template>
  <section class="view-grid users-grid page-fill fill-stack">
    <AppTablePanel
      class="wide users-table-panel executor-nodes-panel fill-panel"
      :items="visibleHosts"
      :colspan="5"
      table-class="executor-hosts-table"
      unit="хостов"
      :reset-key="hostSearch"
    >
      <template #title>
        <strong>Управляемые хосты</strong>
        <span class="list-count">{{ hosts.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="hostSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск хостов"
          aria-label="Поиск хостов"
        />
      </template>
      <template #actions>
        <button class="text-button compact-action" type="button" @click="openRuns">
          <History :size="16" />
          История операций
          <span v-if="runs.length" class="list-count">{{ runs.length }}</span>
        </button>
        <button class="primary-button compact-action" type="button" @click="openCreateModal">
          <Plus :size="16" />
          Добавить хост
        </button>
      </template>
      <template #toolbar>
        <p v-if="binaryAvailable && outdatedCount > 0" class="executor-outdated-banner">
          <ArrowDownToLine :size="15" />
          На {{ outdatedCount }} {{ outdatedCount === 1 ? "хосте" : "хостах" }} старая версия epsgen-generator —
          доставьте {{ binaryDigest.slice(0, 12) }}.
        </p>

        <p v-if="!binaryAvailable" class="executor-task-error">
          Бинарь epsgen-generator не найден: {{ binaryPath || "не задан" }}. Пересоберите образ epsgen или задайте
          EPSGEN_GENERATOR_BINARY.
        </p>
      </template>
      <template #head>
        <th>Хост</th>
        <th>Сервисы</th>
        <th>Нагрузка</th>
        <th>Связь</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Хост">
            <div class="executor-host-cell">
              <strong>{{ item.name }}</strong>
              <small v-if="item.local">{{ item.host }} · этот сервер</small>
              <small v-else>{{ item.username }}@{{ item.host }}:{{ item.ssh_port }} · ID {{ item.id }}</small>
            </div>
          </td>
          <td data-label="Сервисы">
            <div class="executor-services-cell">
              <div class="executor-service-row">
                <div class="executor-service-heading">
                  <strong>Генератор</strong>
                  <span v-if="item.local" class="inline-status succeeded">встроенный</span>
                  <AppTooltip v-else :text="visibleServiceError(item.state, item.binary_sha256, item.last_error)">
                    <span
                      class="inline-status"
                      :class="stateClass(visibleServiceState(item.state, item.binary_sha256))"
                    >
                      {{ STATE_LABELS[visibleServiceState(item.state, item.binary_sha256)] || item.state }}
                    </span>
                  </AppTooltip>
                </div>
                <div class="executor-service-meta">
                  <code>{{ item.local ? "локальный" : item.host }}</code>
                  <AppTooltip v-if="item.binary_sha256" :text="binaryTooltip(item)">
                    <span class="binary-cell">
                      <span v-if="item.outdated" class="binary-lamp" />
                      <code :class="{ outdated: item.outdated }">{{ item.binary_sha256.slice(0, 8) }}</code>
                    </span>
                  </AppTooltip>
                </div>
              </div>
              <div class="executor-service-row">
                <div class="executor-service-heading">
                  <strong>Раннер</strong>
                  <span v-if="item.local" class="inline-status succeeded">встроенный</span>
                  <AppTooltip
                    v-else
                    :text="
                      visibleServiceError(
                        item.script_runner_state,
                        item.script_runner_binary_sha256,
                        item.script_runner_last_error
                      )
                    "
                  >
                    <span
                      class="inline-status"
                      :class="
                        stateClass(visibleServiceState(item.script_runner_state, item.script_runner_binary_sha256))
                      "
                    >
                      {{
                        STATE_LABELS[visibleServiceState(item.script_runner_state, item.script_runner_binary_sha256)] ||
                        item.script_runner_state
                      }}
                    </span>
                  </AppTooltip>
                </div>
                <div class="executor-service-meta">
                  <code>{{ item.local ? "локальный" : item.host }}</code>
                  <code v-if="item.script_runner_binary_sha256">
                    {{ item.script_runner_binary_sha256.slice(0, 8) }}
                  </code>
                </div>
              </div>
            </div>
          </td>
          <td data-label="Нагрузка">
            <button
              v-if="metrics[item.id]?.available"
              class="host-load-cell"
              type="button"
              title="Показать метрики хоста"
              @click.stop="openMetrics(item)"
            >
              <span class="host-load-row">
                <span class="host-load-label">ЦПУ</span>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="loadClass(metrics[item.id].cpu_percent)"
                    :style="{ width: barWidth(metrics[item.id].cpu_percent) }"
                  />
                </span>
                <span class="host-load-value">{{ formatPercent(metrics[item.id].cpu_percent) }}</span>
              </span>
              <span class="host-load-row">
                <span class="host-load-label">ОЗУ</span>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="loadClass(metrics[item.id].mem_used_percent)"
                    :style="{ width: barWidth(metrics[item.id].mem_used_percent) }"
                  />
                </span>
                <span class="host-load-value">{{ formatPercent(metrics[item.id].mem_used_percent) }}</span>
              </span>
            </button>
            <span v-else class="inline-hint">нет данных</span>
          </td>
          <td data-label="Связь">
            <div class="executor-connection-cell">
              <span v-if="item.local" class="executor-status-line">
                <span class="executor-status-dot" />
                подключён
              </span>
              <AppTooltip v-else-if="item.state === 'installed'" :text="health[item.id]?.error || ''">
                <span class="executor-status-line" :class="{ offline: !health[item.id]?.reachable }">
                  <span class="executor-status-dot" />
                  {{ health[item.id]?.reachable ? "подключён" : "не подключён" }}
                </span>
              </AppTooltip>
              <span v-else class="inline-hint">
                {{ item.state === "installing" ? "устанавливается" : "генератор не установлен" }}
              </span>
              <small v-if="placementNodes[item.id]" class="executor-placement-line">
                {{ placementLine(placementNodes[item.id]) }}
              </small>
              <small v-if="item.local">основной</small>
              <small v-else-if="item.state === 'installed'">
                {{ shortDate(item.last_seen_at) || "ещё не подключался" }}
              </small>
            </div>
          </td>
          <td class="row-actions load-row-actions" data-label="" @click.stop>
            <div class="load-action-buttons">
              <AppTooltip v-if="item.local" text="Метрики хоста">
                <button class="icon-button" type="button" aria-label="Метрики хоста" @click="openMetrics(item)">
                  <Activity :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-else text="Управление сервисами">
                <button
                  class="text-button compact-action executor-service-action"
                  :class="{ 'is-outdated': item.outdated || item.script_runner_outdated }"
                  type="button"
                  @click="openServicesModal(item)"
                >
                  <Server :size="16" />
                  Сервисы
                </button>
              </AppTooltip>
              <AppRowMenu :items="rowMenuItems(item)" @select="onRowMenuSelect(item, $event)" />
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Хостов пока нет</template>
    </AppTablePanel>

    <Transition name="app-modal">
      <div v-if="runsOpen" class="modal-backdrop">
        <div
          ref="runsDialog"
          class="executor-runs-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="executor-runs-title"
        >
          <AppTablePanel
            class="executor-runs-table"
            :items="visibleRuns"
            :colspan="7"
            :rows="8"
            unit="операций"
            :reset-key="runSearch"
          >
            <template #title>
              <h2 id="executor-runs-title">История операций</h2>
              <span class="list-count">{{ runs.length }}</span>
            </template>
            <template #filters>
              <input
                v-model="runSearch"
                class="filter-input filter-search"
                type="search"
                placeholder="Поиск операций"
                aria-label="Поиск операций"
              />
            </template>
            <template #actions>
              <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeRuns">
                <X :size="16" />
              </button>
            </template>
            <template #head>
              <th>Хост</th>
              <th>Операция</th>
              <th>Статус</th>
              <th>Кто</th>
              <th>Начало</th>
              <th>Конец</th>
              <th class="load-actions-heading">Действия</th>
            </template>
            <template #default="{ rows }">
              <tr v-for="run in rows" :key="run.id">
                <td data-label="Хост">
                  <strong>{{ run.host_name }}</strong>
                  <small>{{ run.id.slice(0, 12) }}</small>
                </td>
                <td data-label="Операция">
                  {{ ACTION_LABELS[run.action] || run.action }}
                  <small>{{ run.component === "script_runner" ? "script runner" : "generator" }}</small>
                </td>
                <td data-label="Статус">
                  <AppTooltip :text="run.error || ''">
                    <span class="inline-status" :class="statusClass(run.status)">
                      {{ STATUS_LABELS[run.status] || run.status }}
                    </span>
                  </AppTooltip>
                </td>
                <td data-label="Кто">{{ run.started_by_username || "-" }}</td>
                <td data-label="Начало">{{ shortDate(run.started_at) || "-" }}</td>
                <td data-label="Конец">{{ shortDate(run.finished_at) || "-" }}</td>
                <td class="row-actions load-row-actions" data-label="" @click.stop>
                  <div class="load-action-buttons">
                    <AppTooltip text="Показать лог">
                      <button
                        class="icon-button"
                        type="button"
                        aria-label="Показать лог"
                        @click="openRunView(run, true)"
                      >
                        <History :size="16" />
                      </button>
                    </AppTooltip>
                    <AppTooltip v-if="run.status === 'queued' || run.status === 'running'" text="Остановить">
                      <button
                        class="icon-button"
                        type="button"
                        aria-label="Остановить"
                        @click="guarded(() => haltRun(run))"
                      >
                        <Square :size="16" />
                      </button>
                    </AppTooltip>
                  </div>
                </td>
              </tr>
            </template>
            <template #empty>Операций пока нет</template>
          </AppTablePanel>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="modalOpen" class="modal-backdrop">
        <form
          ref="hostDialog"
          class="orchestration-config-dialog auth-user-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="executor-host-title"
          @submit.prevent="guarded(submitHost)"
        >
          <div class="preview-dialog-head">
            <h2 id="executor-host-title">{{ editing ? "Изменить хост" : "Новый хост" }}</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeModal">
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Название</span>
              <input v-model="form.name" autocomplete="off" placeholder="gen-01" />
            </label>
            <label>
              <span>Адрес хоста</span>
              <input v-model="form.host" autocomplete="off" placeholder="10.0.0.21" />
            </label>
            <label>
              <span>SSH-порт</span>
              <input v-model.number="form.ssh_port" min="1" max="65535" type="number" />
            </label>
            <label>
              <span>Пользователь</span>
              <input v-model="form.username" autocomplete="off" placeholder="root" />
            </label>
            <label>
              <span>Пароль</span>
              <input
                v-model="form.password"
                autocomplete="new-password"
                type="password"
                :placeholder="editing && editing.has_secret ? 'Оставьте пустым, чтобы не менять' : ''"
                @input="passwordTouched = true"
              />
            </label>
            <label>
              <span>Интерфейсы для зеркала</span>
              <input v-model="form.wire_interfaces" autocomplete="off" placeholder="ens224, ens256" />
            </label>
            <p class="auth-roles-hint">
              <Network :size="14" />
              Карты, в которые генератор может писать синтетический трафик из раздела «Трафик». Пусто — на этом хосте
              такой трафик выключен. Берите отдельную карту без IP-адреса, подключённую к сенсору. Применяется при
              установке или обновлении генератора.
            </p>
            <p class="auth-roles-hint">
              <KeyRound :size="14" />
              Здесь сохраняется только SSH-подключение. Сервис, его адрес и порт выбираются при установке.
            </p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!form.name || !form.host || !form.username">
              <Save :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="installHost" class="modal-backdrop">
        <form
          ref="servicesDialog"
          class="orchestration-config-dialog auth-user-dialog executor-services-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="executor-services-title"
          @submit.prevent="guarded(submitInstall)"
        >
          <div class="preview-dialog-head">
            <h2 v-if="installEditing" id="executor-services-title">
              {{ installIsUpgrade ? "Обновление" : "Установка" }}:
              {{ installForm.component === "generator" ? "генератор" : "раннер" }}
            </h2>
            <h2 v-else id="executor-services-title">Сервисы: {{ installHost.name }}</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closeServicesModal"
            >
              <X :size="16" />
            </button>
          </div>
          <template v-if="!installEditing">
            <div class="executor-service-manager-list">
              <article v-for="service in SERVICE_COMPONENTS" :key="service.value" class="executor-service-manager-row">
                <div class="executor-service-manager-body">
                  <div class="executor-service-manager-heading">
                    <strong>{{ service.label }}</strong>
                    <AppTooltip
                      :text="
                        visibleServiceError(
                          componentState(installHost, service.value),
                          componentBinary(installHost, service.value),
                          componentError(installHost, service.value)
                        )
                      "
                    >
                      <span
                        class="inline-status"
                        :class="
                          stateClass(
                            visibleServiceState(
                              componentState(installHost, service.value),
                              componentBinary(installHost, service.value)
                            )
                          )
                        "
                      >
                        {{
                          STATE_LABELS[
                            visibleServiceState(
                              componentState(installHost, service.value),
                              componentBinary(installHost, service.value)
                            )
                          ] || componentState(installHost, service.value)
                        }}
                      </span>
                    </AppTooltip>
                    <span v-if="componentOutdated(installHost, service.value)" class="executor-service-update-hint">
                      доступно обновление
                    </span>
                  </div>
                  <span class="executor-service-manager-description">{{ service.description }}</span>
                  <div class="executor-service-manager-meta">
                    <code>{{ installHost.host }}</code>
                    <code v-if="componentBinary(installHost, service.value)">
                      {{ componentBinary(installHost, service.value).slice(0, 8) }}
                    </code>
                  </div>
                </div>
                <AppRowMenu
                  :items="serviceMenuItems(installHost, service.value)"
                  :aria-label="`Действия: ${service.label}`"
                  @select="onServiceMenuSelect(service.value, $event)"
                />
              </article>
            </div>
            <div class="executor-deploy-dialog-actions">
              <button class="primary-button" type="button" @click="closeServicesModal">Закрыть</button>
            </div>
          </template>
          <template v-else>
            <div class="orchestration-config-form">
              <p class="executor-service-config-target">
                Хост: <code>{{ installHost.host }}</code>
              </p>
              <p class="inline-hint">Хост должен доставать до консоли по адресу из EPSGEN_AGENT_PUBLIC_URL.</p>
            </div>
            <div class="executor-deploy-dialog-actions">
              <button class="text-button" type="button" @click="installEditing = false">Назад</button>
              <button class="primary-button" type="submit" :disabled="!installBinaryAvailable || installBusy">
                <ArrowDownToLine :size="16" />
                {{ installIsUpgrade ? "Обновить" : "Установить" }}
              </button>
            </div>
          </template>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="metricsHost" class="modal-backdrop">
        <div
          ref="metricsDialog"
          class="host-metrics-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="executor-metrics-title"
        >
          <div class="preview-dialog-head">
            <h2 id="executor-metrics-title">Метрики хоста: {{ metricsHost.name }}</h2>
            <span class="inline-status" :class="metricsLive ? 'running' : 'unknown'">
              {{ metricsLive ? "live" : "нет связи"
              }}<template v-if="metricsView?.available"> · {{ shortDate(metricsView.collected_at) || "—" }}</template>
            </span>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeMetrics">
              <X :size="16" />
            </button>
          </div>

          <div v-if="metricsView?.available" class="host-metrics-body">
            <p class="host-metrics-head">
              <strong>{{ metricsView.hostname || metricsHost.host }}</strong>
              <span>
                {{ metricsView.distribution || metricsView.os }}
                <template v-if="metricsView.kernel"> · {{ metricsView.kernel }}</template>
                <template v-if="metricsView.arch"> · {{ metricsView.arch }}</template>
              </span>
            </p>

            <div class="host-metrics-gauges">
              <div class="host-metrics-gauge">
                <span class="host-metrics-gauge-title"><Cpu :size="13" /> ЦПУ</span>
                <strong :class="loadClass(metricsView.cpu_percent)">{{
                  formatPercent(metricsView.cpu_percent)
                }}</strong>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="loadClass(metricsView.cpu_percent)"
                    :style="{ width: barWidth(metricsView.cpu_percent) }"
                  />
                </span>
                <small>
                  {{ metricsView.cpu_cores || "?" }} ядер · load {{ metricsView.load1.toFixed(2) }} /
                  {{ metricsView.load5.toFixed(2) }} / {{ metricsView.load15.toFixed(2) }} · user
                  {{ formatPercent(metricsView.cpu_user_percent) }} · sys
                  {{ formatPercent(metricsView.cpu_system_percent) }}
                </small>
              </div>

              <div class="host-metrics-gauge">
                <span class="host-metrics-gauge-title"><MemoryStick :size="13" /> ОЗУ</span>
                <strong :class="loadClass(metricsView.mem_used_percent)">
                  {{ formatPercent(metricsView.mem_used_percent) }}
                </strong>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="loadClass(metricsView.mem_used_percent)"
                    :style="{ width: barWidth(metricsView.mem_used_percent) }"
                  />
                </span>
                <small>
                  {{ formatSize(metricsView.mem_used_bytes) }} из {{ formatSize(metricsView.mem_total_bytes) }} ·
                  свободно
                  {{ formatSize(metricsView.mem_available_bytes) }}
                </small>
              </div>

              <div class="host-metrics-gauge">
                <span class="host-metrics-gauge-title"
                  ><HardDrive :size="13" /> Диск {{ metricsView.disk_path || "/" }}</span
                >
                <strong :class="loadClass(metricsView.disk_used_percent)">
                  {{ formatPercent(metricsView.disk_used_percent) }}
                </strong>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="loadClass(metricsView.disk_used_percent)"
                    :style="{ width: barWidth(metricsView.disk_used_percent) }"
                  />
                </span>
                <small
                  >свободно {{ formatSize(metricsView.disk_free_bytes) }} из
                  {{ formatSize(metricsView.disk_total_bytes) }}</small
                >
              </div>

              <div class="host-metrics-gauge">
                <span class="host-metrics-gauge-title"><ArrowLeftRight :size="13" /> Swap</span>
                <strong>{{ metricsView.swap_total_bytes ? formatSize(metricsView.swap_used_bytes) : "нет" }}</strong>
                <span class="host-load-track">
                  <span
                    class="host-load-fill"
                    :class="
                      loadClass(
                        metricsView.swap_total_bytes
                          ? ((metricsView.swap_used_bytes || 0) / metricsView.swap_total_bytes) * 100
                          : 0
                      )
                    "
                    :style="{
                      width: barWidth(
                        metricsView.swap_total_bytes
                          ? ((metricsView.swap_used_bytes || 0) / metricsView.swap_total_bytes) * 100
                          : 0
                      ),
                    }"
                  />
                </span>
                <small>всего {{ formatSize(metricsView.swap_total_bytes) }}</small>
              </div>
            </div>

            <div class="host-metrics-gauge host-metrics-process">
              <span class="host-metrics-gauge-title"><Terminal :size="13" /> epsgen-generator</span>
              <strong>RSS {{ formatSize(metricsView.process.rss_bytes) }}</strong>
              <span class="host-load-track">
                <span
                  class="host-load-fill"
                  :class="loadClass(metricsView.process.cpu_percent)"
                  :style="{ width: barWidth(metricsView.process.cpu_percent) }"
                />
              </span>
              <small>
                ЦПУ {{ formatPercent(metricsView.process.cpu_percent) }} · heap
                {{ formatSize(metricsView.process.heap_bytes) }} · горутин {{ metricsView.process.goroutines ?? "-" }} ·
                потоков {{ metricsView.process.threads ?? "-" }} · PID {{ metricsView.process.pid ?? "-" }}
              </small>
            </div>

            <div class="host-metrics-details">
              <button
                class="host-metrics-details-toggle"
                type="button"
                :aria-expanded="detailsOpen"
                @click="toggleDetails"
              >
                <ChevronRight :size="14" class="host-metrics-chevron" :class="{ open: detailsOpen }" />
                Подробности
              </button>
              <div v-show="detailsOpen" class="detail-grid compact">
                <div>
                  <span>Аптайм</span>
                  <strong>{{ formatUptime(metricsView.uptime_seconds) }}</strong>
                </div>
                <div>
                  <span>iowait / steal</span>
                  <strong>
                    {{ formatPercent(metricsView.cpu_iowait_percent) }} /
                    {{ formatPercent(metricsView.cpu_steal_percent) }}
                  </strong>
                </div>
                <div>
                  <span>Кэш и буферы</span>
                  <strong>{{ formatSize(metricsView.mem_cached_bytes) }}</strong>
                </div>
              </div>
            </div>

            <p v-if="metricsView.partial" class="executor-outdated-banner">
              <Activity :size="15" />
              {{ metricsView.detail || "Часть метрик недоступна на этом хосте." }}
            </p>
          </div>

          <div v-else class="host-metrics-body">
            <p class="executor-task-error">
              Метрики недоступны: executor не установлен, не отвечает или на нём старая версия epsgen-generator без
              отправки метрик.
            </p>
          </div>

          <div class="executor-deploy-dialog-actions">
            <button class="primary-button" type="button" @click="closeMetrics">Закрыть</button>
          </div>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="runView" class="modal-backdrop">
        <div
          ref="runDialog"
          class="executor-task-dialog executor-log-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="executor-run-title"
        >
          <div class="preview-dialog-head">
            <div class="executor-task-title">
              <button v-if="runFromHistory" class="text-button compact-action" type="button" @click="closeRunView">
                <ChevronLeft :size="16" />
                К истории
              </button>
              <h2 id="executor-run-title">
                {{ ACTION_LABELS[runView.action] || runView.action }}: {{ runView.host_name }}
              </h2>
            </div>
            <span class="inline-status" :class="streamBadgeClass(streamState)">
              {{ streamBadgeLabel(streamState) }}
            </span>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeRunView">
              <X :size="16" />
            </button>
          </div>
          <div class="executor-run-log">
            <pre class="executor-task-output executor-run-log-output">{{
              runLog || runView.error || "Лог пока пуст."
            }}</pre>
            <div class="executor-deploy-dialog-actions">
              <button
                v-if="runView.status === 'queued' || runView.status === 'running'"
                class="text-button"
                type="button"
                @click="guarded(() => haltRun(runView!))"
              >
                <Square :size="16" />
                Остановить
              </button>
              <button class="primary-button" type="button" @click="closeRunView">Закрыть</button>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </section>
</template>
