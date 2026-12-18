import { computed, inject, onBeforeUnmount, onMounted, provide, reactive, ref, watch, type InjectionKey } from "vue";
import {
  ApiError,
  isBackendOutage,
  isUnauthorized,
  keepFatal,
  changeOwnPassword,
  createUser,
  deleteUser as apiDeleteUser,
  deleteTemplate,
  deleteGeneratorJob,
  getAuditEvents,
  getAuditSummary,
  getHealth,
  getGeneratorJob,
  getGeneratorJobs,
  getMe,
  getNotifications,
  markNotificationRead,
  getOrchestrationStatus,
  getPlaceholders,
  getTemplate,
  getTemplates,
  getUpdateStatus,
  getUsers,
  login,
  logout,
  openLiveFeed,
  previewSavedTemplate,
  previewGenerator,
  restartSavedGeneratorJob,
  runtimeStreamURL,
  runtimeMonitorStreamURL,
  notificationStreamURL,
  presenceStreamURL,
  placementAlertsStreamURL,
  broadcastMessage,
  listChatUsers,
  listChatConversations,
  fetchChatMessages,
  sendChatMessage as apiSendChatMessage,
  markChatRead,
  clearChatConversation,
  deleteChatAttachment,
  uploadChatAttachment,
  saveGeneratorJob,
  ALL_EXECUTORS_ID,
  EXTERNAL_EXECUTORS_ID,
  PICKED_EXECUTORS_ID,
  EXECUTOR_MODE_ALL,
  EXECUTOR_MODE_EXTERNAL,
  EXECUTOR_MODE_SET,
  EXECUTOR_MODE_SINGLE,
  type LoadJobExecutorOption,
  sendGeneratorEvent,
  setUserActive,
  setUserPassword,
  setUserRoles,
  startSavedGeneratorJob,
  stopAllGenerators,
  stopSavedGeneratorJob,
  getPlatformSettings,
  updatePlatformSettings,
  getLdapSettings,
  updateLdapSettings,
  testLdapSettings,
  uploadAvatar,
  deleteAvatar,
} from "../../shared/api/client";
import type {
  AuditEvent,
  AuditSummary,
  AuthUser,
  GeneratorJob,
  GeneratorJobSummary,
  GeneratorPreviewResponse,
  GeneratorScheduleWindow,
  OrchestrationStatus,
  NotificationMessage,
  LdapProbeResult,
  LdapSettings,
  LdapSettingsPayload,
  OverviewErrorRow,
  PlatformSettings,
  PresenceSnapshot,
  PlaceholderRecord,
  RuntimeOverview,
  RuntimeState,
  TemplateKind,
  TemplateRecord,
  TemplateSummaryRecord,
  UpdateStatus,
  UserRole,
  UserSource,
} from "../../shared/api/types";
import type { LiveFeed } from "../../shared/api/live-feed";
import type { PlacementAlerts } from "../../shared/api/placement";
import type { ChatAttachment, ChatConversation, ChatMessage, ChatStreamMessage, ChatUser } from "../../shared/api/chat";
import {
  editorLanguage,
  formatBytes,
  isForeverDuration,
  isRecord,
  jsonBlock,
  numberValue,
  shortDate,
  utf8Bytes,
} from "./lib/format";
import {
  actualEPSForExecutor,
  actualEPSForReservation,
  DEFAULT_HOSTNAME,
  UDP_SAFE_PAYLOAD_BYTES,
  defaultReceiverPortForProtocol,
  defaultTransportForProtocol,
  isUDPRisk,
  normalizeJDBCDriver,
  plannedRate,
  previewSizeTitle,
  sourceEPSRate,
  udpLimitEnforced,
  sourceProtocol,
  sourceTransport,
} from "./lib/protocol";
import {
  buildGeneratorConfig as buildGeneratorConfigPure,
  generatorIssues,
  defaultGeneratorSource,
  defaultScheduleWindow,
  generatorJobFormFromConfig,
  generatorSourcesFromConfig,
  DEFAULT_EVENT_LIMIT,
  type GeneratorLimitMode,
  type GeneratorSourceForm,
} from "./lib/generator-config";
import { initialView, syncViewURL, viewsForRoles, VIEW_STORAGE_KEY, type ViewName } from "./lib/view";

export type { ViewName } from "./lib/view";

const TRAFFIC_TEMPLATE_DEFAULT_BODY =
  "@app: raw\n@server: 192.0.2.10:110\n<<<\n+OK ready\n>>>\nUSER {faker.username}\n<<<\n+OK\n";

const TEMPLATE_DEFAULT_BODY =
  "<134>1 {timestamp} {domain_name} epsgen - - - user={full_name} src={source_ip} dst={destination_ip} action=login";

export type RuntimeSample = {
  time: number;
  planned: number;
  actual: number;
  workers: number;
  running: number;
  generated: number;
  sent: number;
  dropped: number;
  errors: number;
};

const RUNTIME_SERIES_LIMIT = 900;
const RUNTIME_SERIES_INTERVAL = 1000;
const UPDATE_STATUS_INTERVAL = 3_600_000;

type ConfirmState = {
  open: boolean;
  title: string;
  message: string;
  confirmLabel: string;
  danger: boolean;
  action: (() => Promise<void>) | null;
};

type GeneratorConfigBuildOptions = {
  relaxed?: boolean;
};

function generatorPreviewPayloadBytes(payload: string, source?: GeneratorSourceForm) {
  const renderedBytes = utf8Bytes(payload);
  if (!source || sourceTransport(source) !== "udp") return renderedBytes;

  const protocol = sourceProtocol(source);
  if (protocol === "syslog") return renderedBytes + (payload.endsWith("\n") ? 0 : 1);
  if (protocol !== "raw") return renderedBytes;

  const compact = payload.replace(/[\t\n\r ]/g, "");
  if (source.raw_encoding === "hex" && compact.length % 2 === 0 && /^[0-9a-f]*$/i.test(compact)) {
    return compact.length / 2;
  }
  if (source.raw_encoding === "base64" && compact.length % 4 === 0 && /^[A-Za-z0-9+/]*={0,2}$/.test(compact)) {
    const padding = compact.endsWith("==") ? 2 : compact.endsWith("=") ? 1 : 0;
    return (compact.length / 4) * 3 - padding;
  }
  return renderedBytes;
}

function previewSizingKey(source: GeneratorSourceForm) {
  return `${sourceProtocol(source)}|${sourceTransport(source)}|${source.raw_encoding || ""}`;
}

function previewSizingSource(sources: GeneratorSourceForm[]) {
  const first = sources[0];
  if (!first) return undefined;
  const key = previewSizingKey(first);
  return sources.every((source) => previewSizingKey(source) === key) ? first : undefined;
}

export function createAppStore() {
  const activeView = ref<ViewName>(initialView());
  const loading = ref(false);
  const error = ref("");
  const toast = ref<{ message: string; kind: "info" | "success" | "error"; notificationId?: number } | null>(null);
  const health = ref("unknown");
  const authChecked = ref(false);
  // Страница истории совпадает с серверной (domainchat.DefaultHistoryLimit):
  // по её размеру видно, что история кончилась.
  const chatHistoryPage = 50;
  const authRequired = ref(false);
  const backendAvailable = ref(true);
  const backendError = ref("");
  let backendRetryTimer: number | null = null;
  const currentUser = ref<AuthUser | null>(null);
  const users = ref<AuthUser[]>([]);
  const onlineUserIds = ref<Set<number>>(new Set());
  const placementAlerts = ref<PlacementAlerts | null>(null);
  const updateStatus = ref<UpdateStatus | null>(null);
  const chatUsers = ref<ChatUser[]>([]);
  const chatConversations = ref<ChatConversation[]>([]);
  const chatMessages = ref<ChatMessage[]>([]);
  const chatActivePartnerId = ref<number | null>(null);
  const chatLoadingMessages = ref(false);
  const chatLoadingOlder = ref(false);
  const chatHistoryStart = ref(false);
  const chatHistoryPaged = ref(false);
  const chatDraft = ref("");
  const chatPendingAttachments = ref<ChatAttachment[]>([]);
  const chatUploading = ref(false);
  const chatUploadProgress = ref(0);
  const auditEvents = ref<AuditEvent[]>([]);
  const auditFilter = ref("");
  const auditSummary = ref<AuditSummary | null>(null);
  const auditHasMore = ref(false);
  const auditNextId = ref(0);
  const auditLoadingMore = ref(false);
  const loginForm = reactive({
    username: "",
    password: "",
  });
  const createUserForm = reactive({
    username: "",
    password: "",
    roles: ["operator"] as UserRole[],
    active: true,
    source: "local" as UserSource,
  });
  const passwordForm = reactive({
    current_password: "",
    new_password: "",
  });
  const userPasswordDrafts = reactive<Record<number, string>>({});
  const generatorJobs = ref<GeneratorJobSummary[]>([]);
  const templates = ref<TemplateSummaryRecord[]>([]);
  const placeholders = ref<PlaceholderRecord[]>([]);
  const orchestration = ref<OrchestrationStatus | null>(null);
  const runtimeAggregates = ref<RuntimeOverview | null>(null);
  const overviewErrors = ref<OverviewErrorRow[]>([]);
  const runtimeSeries = ref<RuntimeSample[]>([]);
  const platformSettings = ref<PlatformSettings | null>(null);
  const platformSettingsDefaults = ref<PlatformSettings | null>(null);
  const platformSettingsLoading = ref(false);
  const ldapSettings = ref<LdapSettings | null>(null);
  const ldapSettingsDefaults = ref<LdapSettings | null>(null);
  const ldapSettingsLoading = ref(false);
  const liveUpdating = ref(false);
  const runtimeUpdatedAt = ref("");
  const selectedTemplate = ref<number | null>(null);
  const selectedTemplateRecord = ref<TemplateRecord | null>(null);
  const selectedPlaceholderCategory = ref("all");
  const templateFilter = ref("");
  const templateGroupFilter = ref("all");
  const templateKind = ref<TemplateKind>("event");
  const templateMode = ref<"browse" | "edit">("browse");
  const loadMode = ref<"runtime" | "designer">("runtime");
  const selectedGeneratorJob = ref<number | null>(null);
  const selectedGeneratorJobRecord = ref<GeneratorJob | null>(null);
  const configFilter = ref("");
  const placeholderPage = ref(1);
  const templatePreview = ref("");
  const generatorPreview = ref<GeneratorPreviewResponse | null>(null);
  const sendingSourceEvent = ref(-1);

  // Черновик редактора живёт в сторе, а не на странице: страницы пересоздаются
  // при переключении вкладок, а недописанный шаблон терять нельзя. Источник
  // держит и тело шаблона, и настройки пробной отправки; editingTemplate - та
  // запись, которую правят, null означает новый шаблон.
  const templateSource = reactive(
    defaultGeneratorSource({
      protocol: "syslog",
      transport: "udp",
      receiver_port: 514,
      eps: 1,
      hostname: DEFAULT_HOSTNAME,
      template_body: TEMPLATE_DEFAULT_BODY,
    })
  );
  const editingTemplate = ref<TemplateRecord | null>(null);
  const templateDraft = ref<{ name: string; group: string; description: string } | null>(null);
  const templateExecutorHostID = ref(0);

  let runtimeStream: LiveFeed | undefined;
  let runtimeFallbackTimer: number | undefined;
  let runtimeSamplerTimer: number | undefined;
  let monitorStream: LiveFeed | undefined;
  let monitorFallbackTimer: number | undefined;
  let notificationStream: LiveFeed | undefined;
  let presenceStream: LiveFeed | undefined;
  let placementAlertsStream: LiveFeed | undefined;
  let updateStatusTimer: number | undefined;
  let toastTimer: number | undefined;

  const generatorForm = reactive({
    id: null as number | null,
    name: "",
    executor_host_id: 0,
    executor_host_ids: [] as number[],
    duration: "forever",
    duration_forever: true,
    limit_mode: "duration" as GeneratorLimitMode,
    max_events: DEFAULT_EVENT_LIMIT,
    placeholder_cache_enabled: false,
    placeholder_cache_pool_size: 50,
    sla_enabled: false,
    sla_min_throughput_pct: 90,
    sla_max_error_rate_pct: 1,
    sla_max_drop_rate_pct: 1,
    schedule_enabled: false,
    schedule_windows: [] as GeneratorScheduleWindow[],
  });

  const generatorSources = ref<GeneratorSourceForm[]>([defaultGeneratorSource()]);

  function addScheduleWindow() {
    generatorForm.schedule_windows.push(defaultScheduleWindow());
  }

  function removeScheduleWindow(index: number) {
    generatorForm.schedule_windows.splice(index, 1);
  }

  const confirmState = reactive<ConfirmState>({
    open: false,
    title: "",
    message: "",
    confirmLabel: "Подтвердить",
    danger: false,
    action: null,
  });

  const isSystemAdmin = computed(() => Boolean(currentUser.value?.is_system));
  const allowedViews = computed(() => viewsForRoles(currentUser.value?.roles, isSystemAdmin.value));
  const currentUserRoles = computed<UserRole[]>(() => currentUser.value?.roles || []);
  const isAdmin = computed(() => currentUserRoles.value.includes("admin"));
  const canUseRuntime = computed(
    () => currentUserRoles.value.includes("admin") || currentUserRoles.value.includes("operator")
  );

  const totals = computed(() => {
    return generatorJobs.value.reduce(
      (acc, item) => {
        acc.generated += item.generated || 0;
        acc.sent += item.sent || 0;
        acc.dropped += item.dropped || 0;
        acc.errors += item.errors || 0;
        return acc;
      },
      { generated: 0, sent: 0, dropped: 0, errors: 0 }
    );
  });

  const runtimeReservations = computed(() =>
    [...(orchestration.value?.reservations || [])].sort((left, right) => {
      const nameCompare = (left.name || "").localeCompare(right.name || "", undefined, {
        numeric: true,
        sensitivity: "base",
      });
      if (nameCompare !== 0) return nameCompare;
      const kindCompare = (left.kind || "").localeCompare(right.kind || "", undefined, {
        numeric: true,
        sensitivity: "base",
      });
      if (kindCompare !== 0) return kindCompare;
      return (left.id || "").localeCompare(right.id || "", undefined, { numeric: true, sensitivity: "base" });
    })
  );
  const runningCount = computed(() => runtimeReservations.value.length);
  const runtimePlannedRate = computed(() => orchestration.value?.usage.total_rate || 0);
  const runtimeActualEPS = computed(() => orchestration.value?.usage.actual_eps || 0);

  const overviewPlannedRate = computed(() => runtimeAggregates.value?.runtime.planned_rate ?? 0);
  const overviewActualEPS = computed(() => runtimeAggregates.value?.runtime.actual_eps ?? 0);
  const overviewWorkers = computed(() => runtimeAggregates.value?.runtime.workers ?? 0);
  const overviewTotals = computed(
    () =>
      runtimeAggregates.value?.totals ?? {
        generated: 0,
        sent: 0,
        dropped: 0,
        errors: 0,
        total_jobs: 0,
        running_jobs: 0,
        sources: 0,
      }
  );

  const generatorPlannedRate = computed(() => {
    return generatorSources.value.reduce((sum, source) => sum + Math.max(0, Number(source.eps) || 0), 0);
  });

  const templatePreviewBytes = computed(() => utf8Bytes(templatePreview.value));

  const generatorPreviewStats = computed(() => {
    const items = generatorPreview.value?.items || [];
    const sizingSource = previewSizingSource(generatorSources.value);
    const sizes = items.map((item) => item.wire_bytes || generatorPreviewPayloadBytes(item.payload, sizingSource));
    const total = sizes.reduce((sum, size) => sum + size, 0);
    const max = sizes.length > 0 ? Math.max(...sizes) : 0;
    const average = sizes.length > 0 ? Math.round(total / sizes.length) : 0;
    const udpSources = generatorSources.value.filter((source) => {
      const protocol = sourceProtocol(source);
      return (protocol === "syslog" || protocol === "raw") && sourceTransport(source) === "udp";
    });
    const limited = udpSources.filter((source) => Number(source.udp_max_payload_bytes) > 0);
    const limitConfigured = limited.length > 0 && limited.length === udpSources.length;
    const limitEnforced = limitConfigured && limited.every((source) => udpLimitEnforced(source));
    const limit =
      limited.length > 0
        ? Math.min(...limited.map((source) => Number(source.udp_max_payload_bytes)))
        : udpSources.length > 0
          ? UDP_SAFE_PAYLOAD_BYTES
          : 0;
    const oversized = limit > 0 ? sizes.filter((size) => size > limit).length : 0;
    return { sizes, total, max, average, oversized, limit, limitConfigured, limitEnforced };
  });

  const eventTemplates = computed(() => templatesOfKind("event"));
  const kindTemplates = computed(() => templatesOfKind(templateKind.value));

  function templatesOfKind(kind: TemplateKind) {
    return templates.value.filter((item) => (item.kind || "event") === kind);
  }

  const generatorTemplateOptions = computed(() => {
    const seen = new Set<string>();
    return eventTemplates.value
      .filter((item) => {
        const key = item.group.toLowerCase();
        if (!item.group || seen.has(key)) return false;
        seen.add(key);
        return true;
      })
      .map((item) => ({ value: item.group, label: item.group }))
      .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: "base" }));
  });

  const generatorExactTemplateOptions = computed(() => {
    return [...eventTemplates.value]
      .map((item) => ({
        id: item.id,
        value: item.name,
        label: item.group === item.name ? item.name : `${item.name} (${item.group})`,
        group: item.group,
        description: item.description || "",
      }))
      .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: "base" }));
  });

  const generatorFormIssues = computed(() => generatorIssues(generatorForm, generatorSources.value));

  const placeholderCategories = computed(() => {
    return ["all", ...Array.from(new Set(placeholders.value.map((item) => item.category))).sort()];
  });

  const visiblePlaceholders = computed(() => {
    if (selectedPlaceholderCategory.value === "all") {
      return placeholders.value;
    }
    return placeholders.value.filter((item) => item.category === selectedPlaceholderCategory.value);
  });

  const visibleTemplates = computed(() => {
    const needle = templateFilter.value.trim().toLowerCase();
    return kindTemplates.value.filter(
      (item) =>
        (templateGroupFilter.value === "all" || item.group === templateGroupFilter.value) &&
        (!needle ||
          [item.name, item.group, item.description || ""].some((value) => value.toLowerCase().includes(needle)))
    );
  });

  const templateGroups = computed(() => {
    const values = kindTemplates.value.map((item) => item.group).filter(Boolean);
    return ["all", ...Array.from(new Set(values)).sort()];
  });

  function showTemplateKind(kind: TemplateKind) {
    if (templateKind.value === kind) return;
    templateKind.value = kind;
    templateGroupFilter.value = "all";
    templateMode.value = "browse";
  }

  watch(selectedPlaceholderCategory, () => {
    placeholderPage.value = 1;
  });

  watch(
    activeView,
    (view) => {
      try {
        window.localStorage.setItem(VIEW_STORAGE_KEY, view);
      } catch {}
      syncViewURL(view);
    },
    { immediate: true }
  );

  watch(allowedViews, (views) => {
    if (views.length > 0 && !views.includes(activeView.value)) {
      activeView.value = views[0];
    }
  });

  function requestConfirm(options: Omit<ConfirmState, "open">) {
    confirmState.title = options.title;
    confirmState.message = options.message;
    confirmState.confirmLabel = options.confirmLabel;
    confirmState.danger = options.danger;
    confirmState.action = options.action;
    confirmState.open = true;
  }

  function closeConfirm() {
    confirmState.open = false;
    confirmState.action = null;
  }

  async function runConfirmed() {
    const action = confirmState.action;
    closeConfirm();
    if (action) {
      await guarded(action);
    }
  }

  function isAuthenticated() {
    return !authRequired.value || Boolean(currentUser.value);
  }

  async function checkAuth() {
    try {
      const response = await getMe();
      currentUser.value = response.user;
      authRequired.value = true;
      backendAvailable.value = true;
      backendError.value = "";
      stopBackendRetry();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        currentUser.value = null;
        authRequired.value = true;
        backendAvailable.value = true;
        backendError.value = "";
        stopBackendRetry();
        return;
      }
      markBackendOutage(err);
      return;
    } finally {
      authChecked.value = true;
    }
  }

  function markBackendOutage(err: unknown) {
    backendAvailable.value = false;
    backendError.value = formatBackendOutage(err);
    startBackendRetry();
  }

  function formatBackendOutage(err: unknown): string {
    if (err instanceof ApiError) {
      if (err.status === 0) return "Сеть недоступна";
      if (err.status >= 500) return `HTTP ${err.status}`;
      return `HTTP ${err.status}`;
    }
    return "Неизвестная ошибка соединения";
  }

  function startBackendRetry() {
    if (backendRetryTimer !== null || typeof window === "undefined") return;
    backendRetryTimer = window.setInterval(() => {
      void retryBackendCheck();
    }, 3000);
  }

  function stopBackendRetry() {
    if (backendRetryTimer === null || typeof window === "undefined") return;
    window.clearInterval(backendRetryTimer);
    backendRetryTimer = null;
  }

  async function retryBackendCheck() {
    await checkAuth();
    if (backendAvailable.value && isAuthenticated()) {
      await refreshAll();
      startRuntimeStream();
      syncMonitorStream();
      startNotificationStream();
      void loadPersistentNotifications();
      startAdminStreams();
    }
  }

  function handleUnauthorized() {
    if (!currentUser.value && authRequired.value) return false;
    currentUser.value = null;
    authRequired.value = true;
    users.value = [];
    auditEvents.value = [];
    stopRuntimeStream();
    stopMonitorStream();
    stopNotificationStream();
    stopAdminStreams();
    clearChatState();
    error.value = "";
    showToast("Сессия истекла, войдите снова", "info");
    return true;
  }

  async function submitLogin() {
    const response = await login(loginForm.username, loginForm.password);
    currentUser.value = response.user;
    authRequired.value = true;
    loginForm.password = "";
    await refreshAll();
    startRuntimeStream();
    syncMonitorStream();
    startNotificationStream();
    void loadPersistentNotifications();
    startAdminStreams();
    void refreshChatConversations();
    showToast(`Вход выполнен: ${response.user.username}`, "success");
  }

  async function submitLogout() {
    await logout();
    currentUser.value = null;
    users.value = [];
    auditEvents.value = [];
    stopRuntimeStream();
    stopMonitorStream();
    stopNotificationStream();
    stopAdminStreams();
    clearChatState();
    showToast("Сессия завершена", "info");
  }

  function resetCreateUserForm() {
    createUserForm.username = "";
    createUserForm.password = "";
    createUserForm.roles = ["operator"];
    createUserForm.active = true;
    createUserForm.source = "local";
  }

  async function refreshUsers() {
    if (!isAdmin.value) {
      users.value = [];
      return;
    }
    const response = await getUsers();
    users.value = response.items;
    onlineUserIds.value = new Set(response.items.filter((item) => item.online).map((item) => item.id));
  }

  async function addUser() {
    const domainAccount = createUserForm.source === "ldap";
    const response = await createUser({
      username: createUserForm.username,
      password: domainAccount ? "" : createUserForm.password,
      roles: createUserForm.roles,
      active: createUserForm.active,
      source: createUserForm.source,
    });
    resetCreateUserForm();
    await refreshUsers();
    showToast(`Пользователь "${response.user.username}" создан`, "success");
  }

  async function changePassword() {
    const response = await changeOwnPassword({
      current_password: passwordForm.current_password,
      new_password: passwordForm.new_password,
    });
    currentUser.value = response.user;
    passwordForm.current_password = "";
    passwordForm.new_password = "";
    showToast("Пароль изменен", "success");
  }

  // Аватарка живет отдельным ресурсом, поэтому после загрузки обновляем только
  // метку версии: по ней AppAvatar перезапрашивает картинку у бэкенда.
  async function saveOwnAvatar(file: Blob) {
    const response = await uploadAvatar(file);
    applyOwnAvatarVersion(response.avatar_updated_at);
    showToast("Аватар обновлен", "success");
  }

  async function removeOwnAvatar() {
    await deleteAvatar();
    applyOwnAvatarVersion("");
    showToast("Аватар удален", "info");
  }

  function applyOwnAvatarVersion(version: string) {
    const me = currentUser.value;
    if (!me) return;
    currentUser.value = { ...me, avatar_updated_at: version || undefined };
    const listed = users.value.find((item) => item.id === me.id);
    if (listed) listed.avatar_updated_at = version || undefined;
  }

  async function setPasswordForUser(user: AuthUser) {
    const password = userPasswordDrafts[user.id] || "";
    const response = await setUserPassword(user.id, password);
    userPasswordDrafts[user.id] = "";
    await refreshUsers();
    showToast(`Пароль пользователя "${response.user.username}" изменен`, "success");
  }

  function canDeleteUser(target: AuthUser) {
    const actor = currentUser.value;
    if (!actor) return false;
    if (!actor.roles.includes("admin")) return false;
    if (actor.id === target.id) return false;
    if (target.is_system) return false;
    if (target.roles.includes("admin") && !actor.is_system) return false;
    return true;
  }

  function canToggleUserActive(target: AuthUser) {
    return canDeleteUser(target);
  }

  function canEditUserRoles(target: AuthUser) {
    return canDeleteUser(target);
  }

  function canSetUserPassword(target: AuthUser) {
    return target.source !== "ldap" && canDeleteUser(target);
  }

  async function updateUserRoles(user: AuthUser, roles: UserRole[]) {
    const response = await setUserRoles(user.id, roles);
    await refreshUsers();
    showToast(`Роли "${response.user.username}": ${response.user.roles.join(", ")}`, "success");
  }

  async function toggleUserActive(user: AuthUser) {
    const response = await setUserActive(user.id, !user.active);
    await refreshUsers();
    const label = response.user.active ? "включён" : "выключен";
    showToast(`Пользователь "${response.user.username}" ${label}`, "success");
  }

  function requestDeleteUser(user: AuthUser) {
    requestConfirm({
      title: "Удалить пользователя",
      message: `Удалить пользователя "${user.username}" (${user.roles.join(", ")})? Действие необратимо.`,
      confirmLabel: "Удалить",
      danger: true,
      action: async () => {
        await apiDeleteUser(user.id);
        await refreshUsers();
        showToast(`Пользователь "${user.username}" удалён`, "success");
      },
    });
  }

  async function refreshAuditEvents() {
    if (!isAdmin.value) {
      auditEvents.value = [];
      auditSummary.value = null;
      auditHasMore.value = false;
      auditNextId.value = 0;
      return;
    }
    const search = auditFilter.value.trim();
    const [page, summary] = await Promise.all([getAuditEvents({ search }), getAuditSummary(search)]);
    auditEvents.value = page.items;
    auditNextId.value = page.next_id ?? 0;
    auditHasMore.value = page.has_more;
    auditSummary.value = summary;
  }

  async function loadMoreAuditEvents() {
    if (!isAdmin.value || !auditHasMore.value || auditLoadingMore.value || !auditNextId.value) return;
    auditLoadingMore.value = true;
    try {
      const page = await getAuditEvents({ search: auditFilter.value.trim(), beforeId: auditNextId.value });
      auditEvents.value = [...auditEvents.value, ...page.items];
      auditNextId.value = page.next_id ?? 0;
      auditHasMore.value = page.has_more;
    } finally {
      auditLoadingMore.value = false;
    }
  }

  async function refreshAll() {
    if (!isAuthenticated()) {
      loading.value = false;
      return;
    }
    loading.value = true;
    error.value = "";
    try {
      if (!canUseRuntime.value) {
        health.value = (await getHealth()).status;
        return;
      }
      const [healthData, generatorData, orchestrationData, placeholderData, templateData] = await Promise.all([
        getHealth(),
        getGeneratorJobs().catch(keepFatal({ items: [] })),
        getOrchestrationStatus().catch(keepFatal(null)),
        getPlaceholders(),
        getTemplates().catch(keepFatal({ items: [] })),
      ]);
      health.value = healthData.status;
      generatorJobs.value = generatorData.items;
      orchestration.value = orchestrationData;
      runtimeUpdatedAt.value = new Date().toISOString();
      placeholders.value = placeholderData.items;
      templates.value = templateData.items;
      if (selectedGeneratorJob.value && !generatorJobs.value.some((item) => item.id === selectedGeneratorJob.value)) {
        selectedGeneratorJob.value = null;
        selectedGeneratorJobRecord.value = null;
      }
      if (selectedTemplate.value && !templates.value.some((item) => item.id === selectedTemplate.value)) {
        selectedTemplate.value = null;
        selectedTemplateRecord.value = null;
      }
    } catch (err) {
      if (isUnauthorized(err)) {
        if (!handleUnauthorized()) reportFailure(err);
      } else if (isBackendOutage(err)) {
        markBackendOutage(err);
      } else {
        reportFailure(err);
      }
    } finally {
      loading.value = false;
    }
  }

  async function refreshRuntime() {
    if (!isAuthenticated()) return;
    if (!canUseRuntime.value) return;
    if (liveUpdating.value) return;
    liveUpdating.value = true;
    try {
      const [healthData, generatorData, orchestrationData] = await Promise.all([
        getHealth(),
        getGeneratorJobs().catch(keepFatal({ items: [] })),
        getOrchestrationStatus().catch(keepFatal(null)),
      ]);
      health.value = healthData.status;
      generatorJobs.value = generatorData.items;
      orchestration.value = orchestrationData;
      runtimeUpdatedAt.value = new Date().toISOString();
    } catch (err) {
      health.value = "unknown";
      if (isUnauthorized(err)) {
        if (!handleUnauthorized()) reportFailure(err);
      } else if (isBackendOutage(err)) {
        markBackendOutage(err);
      } else {
        reportFailure(err);
      }
    } finally {
      liveUpdating.value = false;
    }
  }

  async function loadPlatformSettings() {
    if (!isSystemAdmin.value) return;
    platformSettingsLoading.value = true;
    try {
      const response = await getPlatformSettings();
      platformSettings.value = response.settings;
      platformSettingsDefaults.value = response.defaults;
    } finally {
      platformSettingsLoading.value = false;
    }
  }

  async function savePlatformSettings(payload: PlatformSettings) {
    const response = await updatePlatformSettings(payload);
    platformSettings.value = response.settings;
    platformSettingsDefaults.value = response.defaults;
    showToast("Настройки платформы сохранены", "success");
  }

  async function loadLdapSettings() {
    if (!isSystemAdmin.value) return;
    ldapSettingsLoading.value = true;
    try {
      const response = await getLdapSettings();
      ldapSettings.value = response.settings;
      ldapSettingsDefaults.value = response.defaults;
    } finally {
      ldapSettingsLoading.value = false;
    }
  }

  async function saveLdapSettings(payload: LdapSettingsPayload) {
    const response = await updateLdapSettings(payload);
    ldapSettings.value = response.settings;
    ldapSettingsDefaults.value = response.defaults;
    showToast("Настройки LDAP сохранены", "success");
  }

  async function checkLdapSettings(payload: LdapSettingsPayload): Promise<LdapProbeResult> {
    const result = await testLdapSettings(payload);
    showToast(
      `Каталог ответил: ${result.server}, найдено записей: ${result.entries}, за ${result.elapsed_ms} мс`,
      "success"
    );
    return result;
  }

  function showToast(
    message: string,
    kind: "info" | "success" | "error" = "info",
    durationMs = kind === "error" ? 0 : 5000
  ) {
    toast.value = { message, kind };
    if (toastTimer) {
      window.clearTimeout(toastTimer);
    }
    toastTimer = undefined;
    if (durationMs <= 0) return;
    toastTimer = window.setTimeout(() => {
      toast.value = null;
      toastTimer = undefined;
    }, durationMs);
  }

  function reportFailure(err: unknown) {
    error.value = err instanceof Error ? err.message : String(err);
    showToast(error.value, "error");
  }

  function closeToast() {
    const notificationId = toast.value?.notificationId;
    toast.value = null;
    if (notificationId) void markNotificationRead(notificationId).catch(() => {});
    if (toastTimer) {
      window.clearTimeout(toastTimer);
      toastTimer = undefined;
    }
  }

  function navigateToView(view: ViewName) {
    if (!allowedViews.value.includes(view)) return;
    templateMode.value = "browse";
    loadMode.value = "runtime";
    activeView.value = view;
  }

  async function emergencyStopGenerators() {
    const result = await stopAllGenerators();
    await refreshRuntime();
    if (result.errors?.length) {
      throw new Error(result.errors.join("; "));
    }
    showToast(`Остановлено задач: ${result.stopped}`, "success");
  }

  function confirmEmergencyStopGenerators() {
    requestConfirm({
      title: "Аварийная остановка",
      message: "Остановить все запущенные генераторы и назначения на нодах?",
      confirmLabel: "Остановить всё",
      danger: true,
      action: emergencyStopGenerators,
    });
  }

  function applyRuntimeOverview(overview: RuntimeOverview) {
    health.value = overview.status || "ok";
    runtimeAggregates.value = overview;
    overviewErrors.value = overview.errors || [];
    runtimeUpdatedAt.value = overview.updated_at || new Date().toISOString();
  }

  function applyRuntimeState(state: RuntimeState) {
    health.value = state.status || "ok";
    generatorJobs.value = state.load_jobs || [];
    orchestration.value = state.orchestration || null;
    runtimeUpdatedAt.value = state.updated_at || new Date().toISOString();
  }

  function recomputeOverviewFromDetailed() {
    const jobs = generatorJobs.value;
    const orch = orchestration.value;
    const totals = jobs.reduce(
      (acc, job) => {
        acc.generated += job.generated || 0;
        acc.sent += job.sent || 0;
        acc.dropped += job.dropped || 0;
        acc.errors += job.errors || 0;
        acc.sources += job.sources || 0;
        if (job.running) acc.running_jobs += 1;
        return acc;
      },
      { generated: 0, sent: 0, dropped: 0, errors: 0, total_jobs: jobs.length, running_jobs: 0, sources: 0 }
    );
    const errors: OverviewErrorRow[] = jobs
      .filter((job) => (job.error_summary?.length || 0) > 0 || (job.errors || 0) > 0 || job.last_error)
      .map((job) => ({
        job_id: job.id,
        job_name: job.name,
        state: job.state,
        target: job.target,
        target_details: job.target_details,
        total_errors: job.errors || 0,
        last_error: job.last_error,
        updated_at: job.updated_at,
        error_summary: job.error_summary,
      }));
    runtimeAggregates.value = {
      status: health.value,
      updated_at: runtimeUpdatedAt.value,
      runtime: {
        planned_rate: orch?.usage.total_rate ?? 0,
        actual_eps: orch?.usage.actual_eps ?? 0,
        workers: orch?.usage.workers ?? 0,
      },
      totals,
      errors,
    };
    overviewErrors.value = errors;
  }

  function pushRuntimeSample() {
    const overview = runtimeAggregates.value;
    if (!overview) return;
    const series = runtimeSeries.value;
    const last = series[series.length - 1];
    const time = Date.now();
    if (last && time - last.time < RUNTIME_SERIES_INTERVAL / 2) return;
    series.push({
      time,
      planned: overview.runtime.planned_rate || 0,
      actual: overview.runtime.actual_eps || 0,
      workers: overview.runtime.workers || 0,
      running: overview.totals.running_jobs || 0,
      generated: overview.totals.generated || 0,
      sent: overview.totals.sent || 0,
      dropped: overview.totals.dropped || 0,
      errors: overview.totals.errors || 0,
    });
    if (series.length > RUNTIME_SERIES_LIMIT) series.splice(0, series.length - RUNTIME_SERIES_LIMIT);
  }

  function startRuntimeSampler() {
    if (runtimeSamplerTimer !== undefined) return;
    runtimeSamplerTimer = window.setInterval(pushRuntimeSample, RUNTIME_SERIES_INTERVAL);
  }

  function stopRuntimeSampler() {
    if (runtimeSamplerTimer !== undefined) {
      window.clearInterval(runtimeSamplerTimer);
      runtimeSamplerTimer = undefined;
    }
  }

  function startOverviewFallback() {
    if (runtimeFallbackTimer !== undefined) return;
    runtimeFallbackTimer = window.setInterval(() => {
      void refreshRuntime().then(recomputeOverviewFromDetailed);
    }, 5000);
  }

  function stopOverviewFallback() {
    if (runtimeFallbackTimer !== undefined) {
      window.clearInterval(runtimeFallbackTimer);
      runtimeFallbackTimer = undefined;
    }
  }

  function startMonitorFallback() {
    if (monitorFallbackTimer !== undefined) return;
    monitorFallbackTimer = window.setInterval(() => {
      void refreshRuntime();
    }, 5000);
  }

  function stopMonitorFallback() {
    if (monitorFallbackTimer !== undefined) {
      window.clearInterval(monitorFallbackTimer);
      monitorFallbackTimer = undefined;
    }
  }

  function startRuntimeStream() {
    if (runtimeStream) return;
    if (!canUseRuntime.value) return;
    startRuntimeSampler();
    if (!("WebSocket" in window)) {
      startOverviewFallback();
      return;
    }
    runtimeStream = openLiveFeed(runtimeStreamURL(), {
      onOpen: stopOverviewFallback,
      onDown: startOverviewFallback,
      onMessage: (data) => {
        stopOverviewFallback();
        try {
          applyRuntimeOverview(JSON.parse(data) as RuntimeOverview);
        } catch (err) {
          reportFailure(err);
        }
      },
    });
  }

  function stopRuntimeStream() {
    runtimeStream?.close();
    runtimeStream = undefined;
    stopOverviewFallback();
    stopRuntimeSampler();
  }

  function startMonitorStream() {
    if (monitorStream) return;
    if (!("WebSocket" in window)) {
      startMonitorFallback();
      return;
    }
    monitorStream = openLiveFeed(runtimeMonitorStreamURL(), {
      onOpen: stopMonitorFallback,
      onDown: startMonitorFallback,
      onMessage: (data) => {
        stopMonitorFallback();
        try {
          applyRuntimeState(JSON.parse(data) as RuntimeState);
        } catch (err) {
          reportFailure(err);
        }
      },
    });
  }

  function stopMonitorStream() {
    monitorStream?.close();
    monitorStream = undefined;
    stopMonitorFallback();
  }

  function startNotificationStream() {
    if (notificationStream) return;
    if (!("WebSocket" in window)) return;
    notificationStream = openLiveFeed(notificationStreamURL(), {
      onMessage: (data) => {
        try {
          const frame = JSON.parse(data) as {
            type?: string;
            chat?: ChatStreamMessage;
            reader_id?: number;
            read_at?: string;
            user_id?: number;
            online?: boolean;
            partner_id?: number;
          };
          if (frame.type === "chat_message" && frame.chat) {
            handleIncomingChat(frame.chat);
            return;
          }
          if (frame.type === "chat_read") {
            handleChatRead(frame.reader_id, frame.read_at);
            return;
          }
          if (frame.type === "chat_cleared") {
            handleChatCleared(frame.partner_id);
            return;
          }
          if (frame.type === "presence") {
            handleChatPresence(frame.user_id, frame.online);
            return;
          }
          handleNotification(frame as NotificationMessage);
        } catch {}
      },
    });
  }

  function stopNotificationStream() {
    notificationStream?.close();
    notificationStream = undefined;
  }

  function handleNotification(notification: NotificationMessage) {
    if (!notification || typeof notification.message !== "string") return;
    if (notification.type === "admin_broadcast") {
      const from = notification.from ? ` от ${notification.from}` : "";
      showToast(`Объявление${from}: ${notification.message}`, "info", 0);
      return;
    }
    if (notification.type === "update_available") {
      void refreshUpdateStatus().catch(() => {});
      if (toastTimer) {
        window.clearTimeout(toastTimer);
        toastTimer = undefined;
      }
      const title = notification.title ? `${notification.title}. ` : "";
      toast.value = { message: `${title}${notification.message}`, kind: "info", notificationId: notification.id };
    }
  }

  async function loadPersistentNotifications() {
    try {
      const response = await getNotifications(20);
      const unread = response.items.filter((item) => !item.read_at && item.type !== "update_available");
      if (unread.length > 0) handleNotification(unread[0]);
    } catch {}
  }

  const chatUnreadTotal = computed(() =>
    chatConversations.value.reduce((sum, conversation) => sum + conversation.unread, 0)
  );

  function chatAttachmentLabel(kind?: "file" | "image") {
    if (kind === "image") return "Изображение";
    if (kind === "file") return "Файл";
    return "";
  }

  const chatActivePartner = computed(() => {
    const id = chatActivePartnerId.value;
    if (id === null) return null;
    return chatUsers.value.find((user) => user.id === id) || null;
  });

  const chatRoster = computed(() => {
    const conversationByPartner = new Map(chatConversations.value.map((item) => [item.partner_id, item]));
    return chatUsers.value
      .map((user) => {
        const conversation = conversationByPartner.get(user.id);
        return {
          id: user.id,
          username: user.username,
          online: user.online || Boolean(conversation?.partner_online),
          avatarUpdatedAt: user.avatar_updated_at || conversation?.partner_avatar_updated_at || "",
          unread: conversation?.unread ?? 0,
          lastBody: conversation?.last_body || chatAttachmentLabel(conversation?.last_attachment),
          lastMessageId: conversation?.last_message_id ?? 0,
          lastCreatedAt: conversation?.last_created_at ?? "",
        };
      })
      .sort((a, b) => {
        if (a.lastMessageId !== b.lastMessageId) return b.lastMessageId - a.lastMessageId;
        return a.username.localeCompare(b.username);
      });
  });

  function streamToChatMessage(message: ChatStreamMessage, read: boolean): ChatMessage {
    return {
      id: message.id,
      sender_id: message.sender_id,
      recipient_id: message.recipient_id,
      body: message.body,
      attachments: message.attachments ?? [],
      read,
      created_at: message.created_at,
    };
  }

  function handleIncomingChat(message: ChatStreamMessage) {
    const me = currentUser.value?.id ?? -1;
    const fromMe = message.sender_id === me;
    const partnerId = fromMe ? message.recipient_id : message.sender_id;
    const isActive = activeView.value === "chat" && chatActivePartnerId.value === partnerId;
    if (isActive) {
      // Our own frame is only "delivered": the double tick has to wait for the
      // partner's read receipt, while their message is read the moment it lands
      // in the thread we are looking at.
      if (!chatMessages.value.some((existing) => existing.id === message.id)) {
        chatMessages.value.push(streamToChatMessage(message, !fromMe));
      }
      if (!fromMe) void markChatRead(partnerId).catch(() => {});
    } else if (!fromMe) {
      const preview = message.body.length > 80 ? `${message.body.slice(0, 80)}…` : message.body;
      showToast(`💬 ${message.sender_name}: ${preview}`, "info", 8000);
    }
    updateConversationFromMessage(message, { partnerId, fromMe, isActive });
  }

  // Fold a delivered message into the roster in place instead of refetching the
  // whole conversation list on every frame. last_message_id drives the roster
  // sort; unread only grows for a partner's message we are not reading right now.
  function updateConversationFromMessage(
    message: {
      id: number;
      sender_id: number;
      recipient_id: number;
      body: string;
      created_at: string;
      sender_name?: string;
      attachments?: ChatAttachment[];
    },
    meta: { partnerId: number; fromMe: boolean; isActive: boolean }
  ) {
    const attachmentKind = message.attachments?.[0]?.kind;
    const existing = chatConversations.value.find((item) => item.partner_id === meta.partnerId);
    if (existing) {
      existing.last_message_id = message.id;
      existing.last_sender_id = message.sender_id;
      existing.last_body = message.body;
      existing.last_attachment = attachmentKind;
      existing.last_created_at = message.created_at;
      if (!meta.fromMe && meta.isActive) existing.unread = 0;
      else if (!meta.fromMe) existing.unread += 1;
      return;
    }
    const partnerUser = chatUsers.value.find((item) => item.id === meta.partnerId);
    chatConversations.value = [
      ...chatConversations.value,
      {
        partner_id: meta.partnerId,
        partner_name: meta.fromMe ? (partnerUser?.username ?? String(meta.partnerId)) : (message.sender_name ?? ""),
        partner_online: partnerUser?.online ?? false,
        last_message_id: message.id,
        last_sender_id: message.sender_id,
        last_body: message.body,
        last_attachment: attachmentKind,
        last_created_at: message.created_at,
        unread: !meta.fromMe && !meta.isActive ? 1 : 0,
      },
    ];
  }

  // The reader flipped our sent messages to read. Only the open thread with
  // that partner shows ticks, so nothing else needs touching.
  function handleChatRead(readerId?: number, readAt?: string) {
    if (typeof readerId !== "number") return;
    if (chatActivePartnerId.value !== readerId) return;
    const me = currentUser.value?.id ?? -1;
    const stamp = readAt || new Date().toISOString();
    for (const message of chatMessages.value) {
      if (message.sender_id === me && !message.read) {
        message.read = true;
        message.read_at = stamp;
      }
    }
  }

  // The thread was wiped for both sides: drop it locally instead of refetching,
  // the frame already says which partner it was.
  function handleChatCleared(partnerId?: number) {
    if (typeof partnerId !== "number") return;
    chatConversations.value = chatConversations.value.filter((item) => item.partner_id !== partnerId);
    if (chatActivePartnerId.value === partnerId) {
      chatMessages.value = [];
      chatHistoryStart.value = false;
      chatHistoryPaged.value = false;
      chatLoadingOlder.value = false;
    }
  }

  // Live presence delta from the shared notification stream. The initial roster
  // snapshot comes from listChatUsers; this keeps it fresh without a refetch.
  function handleChatPresence(userId?: number, online?: boolean) {
    if (typeof userId !== "number" || typeof online !== "boolean") return;
    const user = chatUsers.value.find((item) => item.id === userId);
    if (user) user.online = online;
    const conversation = chatConversations.value.find((item) => item.partner_id === userId);
    if (conversation) conversation.partner_online = online;
  }

  async function loadChatUsers() {
    try {
      const response = await listChatUsers();
      chatUsers.value = response.items;
    } catch {}
  }

  async function refreshChatConversations() {
    try {
      const response = await listChatConversations();
      chatConversations.value = response.items;
    } catch {}
  }

  async function enterChat() {
    await Promise.all([loadChatUsers(), refreshChatConversations()]);
  }

  function leaveChat() {
    chatActivePartnerId.value = null;
    chatMessages.value = [];
    chatHistoryStart.value = false;
    chatHistoryPaged.value = false;
    chatLoadingOlder.value = false;
    chatDraft.value = "";
    resetChatAttachments();
  }

  function clearChatState() {
    chatUsers.value = [];
    chatConversations.value = [];
    chatMessages.value = [];
    chatActivePartnerId.value = null;
    chatHistoryStart.value = false;
    chatHistoryPaged.value = false;
    chatLoadingOlder.value = false;
    chatDraft.value = "";
    resetChatAttachments();
  }

  function resetChatAttachments() {
    chatPendingAttachments.value = [];
    chatUploading.value = false;
    chatUploadProgress.value = 0;
  }

  async function attachChatFiles(files: File[]) {
    const target = files.filter((file) => file.size > 0);
    if (target.length === 0) return;
    chatUploading.value = true;
    try {
      for (const file of target) {
        chatUploadProgress.value = 0;
        const attachment = await uploadChatAttachment(file, (percent) => {
          chatUploadProgress.value = percent;
        });
        chatPendingAttachments.value = [...chatPendingAttachments.value, attachment];
      }
    } catch (err) {
      reportFailure(err);
    } finally {
      chatUploading.value = false;
      chatUploadProgress.value = 0;
    }
  }

  async function detachChatAttachment(attachmentId: number) {
    chatPendingAttachments.value = chatPendingAttachments.value.filter((item) => item.id !== attachmentId);
    try {
      await deleteChatAttachment(attachmentId);
    } catch {}
  }

  async function openConversation(partnerId: number) {
    chatActivePartnerId.value = partnerId;
    chatMessages.value = [];
    chatHistoryStart.value = false;
    chatHistoryPaged.value = false;
    chatLoadingOlder.value = false;
    chatLoadingMessages.value = true;
    try {
      const response = await fetchChatMessages(partnerId, 0, chatHistoryPage);
      if (chatActivePartnerId.value !== partnerId) return;
      chatMessages.value = response.items;
      chatHistoryStart.value = response.items.length < chatHistoryPage;
      chatHistoryPaged.value = !chatHistoryStart.value;
      const conversation = chatConversations.value.find((item) => item.partner_id === partnerId);
      if (conversation) conversation.unread = 0;
    } catch (err) {
      reportFailure(err);
    } finally {
      // Ответ устаревшего запроса не должен гасить индикатор нового диалога.
      if (chatActivePartnerId.value === partnerId) chatLoadingMessages.value = false;
    }
  }

  async function sendChat() {
    const partnerId = chatActivePartnerId.value;
    const text = chatDraft.value.trim();
    const attachments = chatPendingAttachments.value.map((item) => item.id);
    if (partnerId === null || (!text && attachments.length === 0)) return;
    try {
      const response = await apiSendChatMessage(partnerId, text, attachments);
      if (!chatMessages.value.some((existing) => existing.id === response.message.id)) {
        chatMessages.value.push(response.message);
      }
      chatDraft.value = "";
      resetChatAttachments();
      updateConversationFromMessage(response.message, { partnerId, fromMe: true, isActive: true });
    } catch (err) {
      reportFailure(err);
    }
  }

  // История догружается только одним запросом за раз: иначе прокрутка у самого
  // верха отправляет несколько одинаковых страниц и сообщения в списке двоятся.
  async function loadOlderChatMessages() {
    const partnerId = chatActivePartnerId.value;
    if (partnerId === null || chatMessages.value.length === 0) return;
    if (chatLoadingOlder.value || chatHistoryStart.value) return;
    const oldest = chatMessages.value[0];
    chatLoadingOlder.value = true;
    try {
      const response = await fetchChatMessages(partnerId, oldest.id, chatHistoryPage);
      if (chatActivePartnerId.value !== partnerId) return;
      const known = new Set(chatMessages.value.map((item) => item.id));
      const older = response.items.filter((item) => item.id < oldest.id && !known.has(item.id));
      if (older.length > 0) {
        chatMessages.value = [...older, ...chatMessages.value];
        chatHistoryPaged.value = true;
      }
      if (response.items.length < chatHistoryPage) chatHistoryStart.value = true;
    } catch (err) {
      reportFailure(err);
    } finally {
      chatLoadingOlder.value = false;
    }
  }

  function confirmClearConversation(partnerId: number) {
    const partner = chatUsers.value.find((item) => item.id === partnerId);
    requestConfirm({
      title: "Очистить переписку",
      message: `Удалить всю переписку с "${partner?.username || "пользователем"}"? История пропадёт у обоих собеседников, восстановить её нельзя.`,
      confirmLabel: "Очистить",
      danger: true,
      action: () => clearConversation(partnerId),
    });
  }

  async function clearConversation(partnerId: number) {
    const response = await clearChatConversation(partnerId);
    handleChatCleared(partnerId);
    showToast(
      response.deleted > 0 ? `Переписка очищена, удалено сообщений: ${response.deleted}` : "Переписка уже пуста",
      "success"
    );
  }

  async function broadcastToOnline(message: string) {
    const text = message.trim();
    if (!text) return;
    const response = await broadcastMessage(text);
    if (response.users > 0) {
      showToast(`Уведомление доставлено пользователям в сети: ${response.users}`, "success");
    } else {
      showToast("Кроме вас в сети никого нет, уведомление не доставлено", "info");
    }
  }

  function startPresenceStream() {
    if (presenceStream) return;
    if (!isAdmin.value) return;
    if (!("WebSocket" in window)) return;
    presenceStream = openLiveFeed(presenceStreamURL(), {
      onMessage: (data) => {
        try {
          const snapshot = JSON.parse(data) as PresenceSnapshot;
          onlineUserIds.value = new Set(snapshot.online || []);
        } catch {}
      },
    });
  }

  function stopPresenceStream() {
    presenceStream?.close();
    presenceStream = undefined;
    onlineUserIds.value = new Set();
  }

  function startPlacementAlertsStream() {
    if (placementAlertsStream) return;
    if (!isAdmin.value) return;
    if (!("WebSocket" in window)) return;
    placementAlertsStream = openLiveFeed(placementAlertsStreamURL(), {
      onMessage: (data) => {
        try {
          placementAlerts.value = JSON.parse(data) as PlacementAlerts;
        } catch {}
      },
    });
  }

  function stopPlacementAlertsStream() {
    placementAlertsStream?.close();
    placementAlertsStream = undefined;
    placementAlerts.value = null;
  }

  async function refreshUpdateStatus() {
    if (!isAdmin.value) {
      updateStatus.value = null;
      return;
    }
    updateStatus.value = await getUpdateStatus();
  }

  function startUpdateStatusPolling() {
    if (updateStatusTimer !== undefined || !isAdmin.value) return;
    void refreshUpdateStatus().catch(() => {});
    updateStatusTimer = window.setInterval(() => {
      void refreshUpdateStatus().catch(() => {});
    }, UPDATE_STATUS_INTERVAL);
  }

  function stopUpdateStatusPolling() {
    if (updateStatusTimer !== undefined) window.clearInterval(updateStatusTimer);
    updateStatusTimer = undefined;
    updateStatus.value = null;
  }

  function startAdminStreams() {
    startPresenceStream();
    startPlacementAlertsStream();
    startUpdateStatusPolling();
  }

  function stopAdminStreams() {
    stopPresenceStream();
    stopPlacementAlertsStream();
    stopUpdateStatusPolling();
  }

  function isUserOnline(user: AuthUser) {
    return onlineUserIds.value.has(user.id);
  }

  function viewNeedsMonitorStream(view: ViewName) {
    return view === "load" || view === "overview";
  }

  function syncMonitorStream() {
    if (isAuthenticated() && canUseRuntime.value && viewNeedsMonitorStream(activeView.value)) {
      startMonitorStream();
    } else {
      stopMonitorStream();
    }
  }

  watch(activeView, syncMonitorStream);

  async function pickTemplate(item: TemplateSummaryRecord | TemplateRecord) {
    selectedTemplate.value = item.id;
    const full = "body" in item ? item : (await getTemplate(item.id)).item;
    if (selectedTemplate.value !== item.id) {
      return;
    }
    selectedTemplateRecord.value = full;
    templatePreview.value = "";
  }

  // Открыть редактор: без аргумента - чистый лист, с шаблоном - его тело и
  // метаданные, чтобы сохранение обновило существующую запись.
  async function openTemplateEditor(item?: TemplateSummaryRecord | TemplateRecord | null) {
    templateDraft.value = null;
    if (!item) {
      editingTemplate.value = null;
      templateSource.template_body = templateKind.value === "traffic" ? TRAFFIC_TEMPLATE_DEFAULT_BODY : "";
    } else {
      const full = "body" in item ? item : (await getTemplate(item.id)).item;
      editingTemplate.value = full;
      templateSource.template_body = full.body;
    }
    templateMode.value = "edit";
  }

  function templateCopyName(name: string) {
    const base = (name || "").trim() || "Шаблон";
    const taken = new Set(templates.value.map((item) => item.name));
    let candidate = `${base} (копия)`;
    let index = 2;
    while (taken.has(candidate)) {
      candidate = `${base} (копия ${index})`;
      index += 1;
    }
    return candidate;
  }

  // Копия - это новый шаблон: тело и метаданные переезжают в редактор, а
  // сохранение заводит вторую запись и оригинал не трогает.
  async function copyTemplate(item: TemplateSummaryRecord | TemplateRecord) {
    const full = "body" in item ? item : (await getTemplate(item.id)).item;
    editingTemplate.value = null;
    templateDraft.value = {
      name: templateCopyName(full.name),
      group: full.group,
      description: full.description,
    };
    templateSource.template_body = full.body;
    templatePreview.value = "";
    templateMode.value = "edit";
  }

  function closeTemplateEditor() {
    templateMode.value = "browse";
  }

  async function renderTemplatePreview() {
    if (!selectedTemplateRecord.value) return;
    templatePreview.value = (
      await previewSavedTemplate(selectedTemplateRecord.value.id, {
        json: editorLanguage(selectedTemplateRecord.value.body) === "json",
      })
    ).rendered;
  }

  function buildGeneratorConfig(options: GeneratorConfigBuildOptions = {}) {
    return buildGeneratorConfigPure(generatorForm, generatorSources.value, options);
  }

  function buildGeneratorConfigUnchecked(options: GeneratorConfigBuildOptions = {}) {
    return buildGeneratorConfigPure(generatorForm, generatorSources.value, options);
  }

  function applyGeneratorConfig(config: ReturnType<typeof buildGeneratorConfigPure>) {
    const formValues = generatorJobFormFromConfig(config);
    generatorForm.duration = formValues.duration;
    generatorForm.duration_forever = formValues.duration_forever;
    generatorForm.limit_mode = formValues.limit_mode;
    generatorForm.max_events = formValues.max_events;
    generatorForm.placeholder_cache_enabled = formValues.placeholder_cache_enabled;
    generatorForm.placeholder_cache_pool_size = formValues.placeholder_cache_pool_size;
    generatorForm.sla_enabled = formValues.sla_enabled;
    generatorForm.sla_min_throughput_pct = formValues.sla_min_throughput_pct;
    generatorForm.sla_max_error_rate_pct = formValues.sla_max_error_rate_pct;
    generatorForm.sla_max_drop_rate_pct = formValues.sla_max_drop_rate_pct;
    generatorForm.schedule_enabled = formValues.schedule_enabled;
    generatorForm.schedule_windows = formValues.schedule_windows;
    generatorSources.value = generatorSourcesFromConfig(config);
  }

  const knownExecutors = ref<LoadJobExecutorOption[]>([]);

  function formExecutorMode() {
    switch (generatorForm.executor_host_id) {
      case ALL_EXECUTORS_ID:
        return EXECUTOR_MODE_ALL;
      case EXTERNAL_EXECUTORS_ID:
        return EXECUTOR_MODE_EXTERNAL;
      case PICKED_EXECUTORS_ID:
        return EXECUTOR_MODE_SET;
    }
    return EXECUTOR_MODE_SINGLE;
  }

  function draftExecutorHostID() {
    switch (generatorForm.executor_host_id) {
      case PICKED_EXECUTORS_ID:
        return generatorForm.executor_host_ids[0] || 0;
      case EXTERNAL_EXECUTORS_ID: {
        const external = knownExecutors.value.find((item) => item.available) || knownExecutors.value[0];
        return external?.id || 0;
      }
    }
    return Math.max(0, generatorForm.executor_host_id || 0);
  }

  function formExecutorHostID(job: GeneratorJob | GeneratorJobSummary) {
    switch (job.executor_mode) {
      case EXECUTOR_MODE_ALL:
        return ALL_EXECUTORS_ID;
      case EXECUTOR_MODE_EXTERNAL:
        return EXTERNAL_EXECUTORS_ID;
      case EXECUTOR_MODE_SET:
        return PICKED_EXECUTORS_ID;
    }
    return job.executor_host_id || 0;
  }

  function applyExecutorChoice(job: GeneratorJob | GeneratorJobSummary) {
    generatorForm.executor_host_id = formExecutorHostID(job);
    generatorForm.executor_host_ids = job.executor_mode === EXECUTOR_MODE_SET ? [...(job.executor_host_ids || [])] : [];
  }

  async function pickGeneratorJob(item: GeneratorJobSummary | GeneratorJob) {
    selectedGeneratorJob.value = item.id;
    const full = item.config ? (item as GeneratorJob) : (await getGeneratorJob(item.id)).item;
    if (selectedGeneratorJob.value !== item.id) {
      return;
    }
    selectedGeneratorJobRecord.value = full;
    generatorForm.id = full.id;
    generatorForm.name = full.name || "";
    applyExecutorChoice(full);
    applyGeneratorConfig(full.config || buildGeneratorConfigUnchecked());
    generatorPreview.value = null;
  }

  function generatorCopyName(name: string) {
    const base = (name || "").trim() || "Задача";
    const taken = new Set(generatorJobs.value.map((job) => job.name));
    let candidate = `${base} (копия)`;
    let index = 2;
    while (taken.has(candidate)) {
      candidate = `${base} (копия ${index})`;
      index += 1;
    }
    return candidate;
  }

  async function duplicateGeneratorJob(item: GeneratorJobSummary | GeneratorJob) {
    const full = item.config ? (item as GeneratorJob) : (await getGeneratorJob(item.id)).item;
    selectedGeneratorJob.value = null;
    selectedGeneratorJobRecord.value = null;
    generatorForm.id = null;
    generatorForm.name = generatorCopyName(full.name || "");
    applyExecutorChoice(full);
    applyGeneratorConfig(full.config || buildGeneratorConfigUnchecked());
    generatorPreview.value = null;
  }

  function newGeneratorJob() {
    selectedGeneratorJob.value = null;
    selectedGeneratorJobRecord.value = null;
    generatorForm.id = null;
    generatorForm.name = "";
    generatorForm.executor_host_id = 0;
    generatorForm.executor_host_ids = [];
    generatorForm.duration = "forever";
    generatorForm.duration_forever = true;
    generatorForm.limit_mode = "duration";
    generatorForm.max_events = DEFAULT_EVENT_LIMIT;
    generatorForm.placeholder_cache_enabled = false;
    generatorForm.placeholder_cache_pool_size = 50;
    generatorForm.sla_enabled = false;
    generatorForm.sla_min_throughput_pct = 90;
    generatorForm.sla_max_error_rate_pct = 1;
    generatorForm.sla_max_drop_rate_pct = 1;
    generatorForm.schedule_enabled = false;
    generatorForm.schedule_windows = [];
    generatorSources.value = [defaultGeneratorSource()];
    generatorPreview.value = null;
  }

  function addGeneratorSource() {
    const last = generatorSources.value[generatorSources.value.length - 1];
    generatorSources.value.push(
      defaultGeneratorSource({
        protocol: last?.protocol || "syslog",
        receiver_port: defaultReceiverPortForProtocol(last?.protocol || "syslog"),
        transport: defaultTransportForProtocol(last?.protocol || "syslog"),
        udp_max_payload_bytes: Number(last?.udp_max_payload_bytes) || 0,
        udp_oversize_policy: last?.udp_oversize_policy || "allow",
        jdbc_driver: normalizeJDBCDriver(last?.jdbc_driver),
        jdbc_host: "",
        jdbc_port: Number(last?.jdbc_port) || 0,
        jdbc_database: last?.jdbc_database || "",
        jdbc_table: last?.jdbc_table || "",
        jdbc_username: last?.jdbc_username || "",
        jdbc_password: last?.jdbc_password || "",
        jdbc_max_open_conns: Number(last?.jdbc_max_open_conns) || 0,
        jdbc_max_idle_conns: Number(last?.jdbc_max_idle_conns) || 0,
        http_scheme: last?.http_scheme || "https",
        http_method: last?.http_method || "POST",
        http_path: last?.http_path || "/",
        http_headers: last?.http_headers || '{\n  "Content-Type": "application/json"\n}',
        http_query: last?.http_query || "{}",
        http_follow_redirects: Boolean(last?.http_follow_redirects),
        http_insecure_skip_verify: Boolean(last?.http_insecure_skip_verify),
        http_timeout_ms: Number(last?.http_timeout_ms) || 0,
        snmp_version: last?.snmp_version || "v2c",
        snmp_community: last?.snmp_community || "public",
        snmp_trap_oid: last?.snmp_trap_oid || "",
        snmp_message_oid: last?.snmp_message_oid || "",
        snmp_enterprise_oid: last?.snmp_enterprise_oid || "",
        snmp_agent_address: last?.snmp_agent_address || "",
        snmp_timeout_ms: Number(last?.snmp_timeout_ms) || 2000,
      })
    );
  }

  function removeGeneratorSource(index: number) {
    generatorSources.value.splice(index, 1);
  }

  async function renderGeneratorPreview() {
    generatorPreview.value = await previewGenerator(buildGeneratorConfig({ relaxed: true }), 3);
  }

  async function sendGeneratorSourceEvent(index: number) {
    const source = generatorSources.value[index];
    if (!source || sendingSourceEvent.value >= 0) return;
    const config = buildGeneratorConfigPure(generatorForm, [source], {});
    sendingSourceEvent.value = index;
    try {
      await sendGeneratorEvent(config, 0, generatorForm.name, draftExecutorHostID());
      showToast(`Событие отправлено: источник ${index + 1}`, "success");
    } finally {
      sendingSourceEvent.value = -1;
    }
  }

  async function persistGeneratorJob(stopRunning = false) {
    const config = buildGeneratorConfig();
    const jobID = Number(generatorForm.id) || 0;
    const isNew = jobID <= 0;
    const runningJob =
      jobID > 0
        ? generatorJobs.value.find((item) => item.id === jobID && item.running)
        : generatorJobs.value.find((item) => item.name === generatorForm.name && item.running);
    if (runningJob && !stopRunning) {
      requestConfirm({
        title: "Сохранить запущенную задачу",
        message: `Сохранение "${generatorForm.name}" остановит текущий запуск перед применением нового конфига.`,
        confirmLabel: "Остановить и сохранить",
        danger: true,
        action: () => persistGeneratorJob(true),
      });
      return;
    }
    const saved = (
      await saveGeneratorJob(
        {
          id: generatorForm.id,
          name: generatorForm.name,
          config,
          executor_host_id: Math.max(0, generatorForm.executor_host_id || 0),
          executor_mode: formExecutorMode(),
          executor_host_ids: formExecutorMode() === EXECUTOR_MODE_SET ? generatorForm.executor_host_ids : undefined,
        },
        { stopRunning }
      )
    ).item;
    generatorForm.id = saved.id;
    selectedGeneratorJob.value = saved.id;
    selectedGeneratorJobRecord.value = saved;
    generatorPreview.value = null;
    await refreshAll();
    showToast(isNew ? `Задача "${saved.name}" создана` : `Задача "${saved.name}" сохранена`, "success");
  }

  async function startGeneratorJob(item: GeneratorJobSummary) {
    const response = await startSavedGeneratorJob(item.id);
    await refreshAll();
    showToast(`Задача "${response.name || item.name}" запущена`, "success");
  }

  async function restartGeneratorJob(item: GeneratorJobSummary) {
    const response = await restartSavedGeneratorJob(item.id);
    await refreshAll();
    showToast(`Задача "${response.name || item.name}" перезапущена`, "success");
  }

  async function haltGenerator(id: number) {
    const item = generatorJobs.value.find((record) => record.id === id);
    const response = await stopSavedGeneratorJob(id);
    await refreshAll();
    showToast(`Задача "${response.name || item?.name || id}" остановлена`, "success");
  }

  async function removeGeneratorJob(id: number) {
    const item = generatorJobs.value.find((record) => record.id === id);
    await deleteGeneratorJob(id);
    if (selectedGeneratorJob.value === id || generatorForm.id === id) {
      newGeneratorJob();
    }
    await refreshAll();
    showToast(`Задача "${item?.name || id}" удалена`, "success");
  }

  async function removeTemplate(id: number) {
    const item = templates.value.find((template) => template.id === id);
    await deleteTemplate(id);
    if (selectedTemplate.value === id) {
      selectedTemplate.value = null;
      selectedTemplateRecord.value = null;
    }
    if (editingTemplate.value?.id === id) {
      editingTemplate.value = null;
    }
    await refreshAll();
    showToast(`Шаблон "${item?.name || id}" удален`, "success");
  }

  function confirmRemoveGeneratorJob(id: number) {
    const item = generatorJobs.value.find((record) => record.id === id);
    requestConfirm({
      title: "Удалить задачу",
      message: `Удалить задачу "${item?.name || id}" из БД?`,
      confirmLabel: "Удалить",
      danger: true,
      action: () => removeGeneratorJob(id),
    });
  }

  function confirmRemoveTemplate(id: number) {
    const item = templates.value.find((template) => template.id === id);
    requestConfirm({
      title: "Удалить шаблон",
      message: `Удалить шаблон "${item?.name || id}" из БД?`,
      confirmLabel: "Удалить",
      danger: true,
      action: () => removeTemplate(id),
    });
  }

  async function guarded(action: () => Promise<void>) {
    loading.value = true;
    error.value = "";
    try {
      await action();
    } catch (err) {
      if (isUnauthorized(err)) {
        if (!handleUnauthorized()) reportFailure(err);
      } else if (isBackendOutage(err)) {
        markBackendOutage(err);
      } else {
        reportFailure(err);
      }
    } finally {
      loading.value = false;
    }
  }

  onMounted(() => {
    void (async () => {
      await checkAuth();
      if (isAuthenticated()) {
        await refreshAll();
        startRuntimeStream();
        syncMonitorStream();
        startNotificationStream();
        void loadPersistentNotifications();
        startAdminStreams();
        void refreshChatConversations();
      }
    })();
  });

  onBeforeUnmount(() => {
    stopRuntimeStream();
    stopMonitorStream();
    stopNotificationStream();
    stopAdminStreams();
    clearChatState();
    stopBackendRetry();
    if (toastTimer) {
      window.clearTimeout(toastTimer);
    }
  });

  return {
    activeView,
    allowedViews,
    canUseRuntime,
    isAdmin,
    isSystemAdmin,
    loading,
    error,
    toast,
    navigateToView,
    health,
    authChecked,
    authRequired,
    backendAvailable,
    backendError,
    currentUser,
    users,
    auditEvents,
    auditFilter,
    auditSummary,
    auditHasMore,
    auditLoadingMore,
    loginForm,
    createUserForm,
    passwordForm,
    userPasswordDrafts,
    generatorJobs,
    templates,
    placeholders,
    orchestration,
    runtimeAggregates,
    overviewErrors,
    runtimeSeries,
    overviewPlannedRate,
    overviewActualEPS,
    overviewWorkers,
    overviewTotals,
    platformSettings,
    platformSettingsDefaults,
    platformSettingsLoading,
    ldapSettings,
    ldapSettingsDefaults,
    ldapSettingsLoading,
    liveUpdating,
    runtimeUpdatedAt,
    selectedTemplate,
    selectedPlaceholderCategory,
    templateFilter,
    templateGroupFilter,
    templateKind,
    kindTemplates,
    templatesOfKind,
    showTemplateKind,
    loadMode,
    selectedGeneratorJob,
    configFilter,
    placeholderPage,
    templatePreview,
    generatorPreview,
    sendingSourceEvent,
    templateMode,
    templateSource,
    editingTemplate,
    templateDraft,
    templateExecutorHostID,
    generatorForm,
    knownExecutors,
    generatorSources,
    confirmState,
    totals,
    runtimeReservations,
    runningCount,
    runtimePlannedRate,
    runtimeActualEPS,
    generatorPlannedRate,
    templatePreviewBytes,
    generatorPreviewStats,
    generatorTemplateOptions,
    generatorExactTemplateOptions,
    generatorFormIssues,
    placeholderCategories,
    visiblePlaceholders,
    visibleTemplates,
    selectedTemplateRecord,
    templateGroups,
    plannedRate,
    sourceEPSRate,
    actualEPSForExecutor,
    actualEPSForReservation,
    utf8Bytes,
    formatBytes,
    isUDPRisk,
    sourceProtocol,
    previewSizeTitle,
    editorLanguage,
    jsonBlock,
    shortDate,
    isRecord,
    numberValue,
    isForeverDuration,
    requestConfirm,
    closeConfirm,
    runConfirmed,
    refreshAll,
    refreshRuntime,
    refreshUpdateStatus,
    checkAuth,
    retryBackendCheck,
    submitLogin,
    submitLogout,
    refreshUsers,
    addUser,
    changePassword,
    saveOwnAvatar,
    removeOwnAvatar,
    setPasswordForUser,
    canDeleteUser,
    canToggleUserActive,
    canEditUserRoles,
    canSetUserPassword,
    updateUserRoles,
    toggleUserActive,
    requestDeleteUser,
    broadcastToOnline,
    isUserOnline,
    chatMessages,
    chatActivePartnerId,
    chatLoadingMessages,
    chatLoadingOlder,
    chatHistoryStart,
    chatHistoryPaged,
    chatDraft,
    chatPendingAttachments,
    chatUploading,
    chatUploadProgress,
    chatUnreadTotal,
    placementAlerts,
    updateStatus,
    chatActivePartner,
    chatRoster,
    enterChat,
    leaveChat,
    openConversation,
    sendChat,
    attachChatFiles,
    detachChatAttachment,
    loadOlderChatMessages,
    confirmClearConversation,
    refreshChatConversations,
    refreshAuditEvents,
    loadMoreAuditEvents,
    closeToast,
    showToast,
    loadPlatformSettings,
    savePlatformSettings,
    loadLdapSettings,
    saveLdapSettings,
    checkLdapSettings,
    confirmEmergencyStopGenerators,
    pickTemplate,
    openTemplateEditor,
    copyTemplate,
    closeTemplateEditor,
    renderTemplatePreview,
    buildGeneratorConfig,
    buildGeneratorConfigUnchecked,
    applyGeneratorConfig,
    pickGeneratorJob,
    newGeneratorJob,
    duplicateGeneratorJob,
    addGeneratorSource,
    removeGeneratorSource,
    addScheduleWindow,
    removeScheduleWindow,
    renderGeneratorPreview,
    sendGeneratorSourceEvent,
    persistGeneratorJob,
    startGeneratorJob,
    restartGeneratorJob,
    haltGenerator,
    removeGeneratorJob,
    removeTemplate,
    confirmRemoveGeneratorJob,
    confirmRemoveTemplate,
    guarded,
  };
}

export type AppStore = ReturnType<typeof createAppStore>;

const appStoreKey: InjectionKey<AppStore> = Symbol("app-store");

export function provideAppStore(store: AppStore) {
  provide(appStoreKey, store);
}

export function useAppStore() {
  const store = inject(appStoreKey);
  if (!store) {
    throw new Error("App store is not provided.");
  }
  return store;
}
