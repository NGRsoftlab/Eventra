<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  ArrowLeft,
  KeyRound,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plug,
  Plus,
  Power,
  RotateCw,
  Save,
  Terminal as TerminalIcon,
  Trash2,
  X,
} from "lucide-vue-next";
import AppRowMenu, { type RowMenuItem } from "../../shared/ui/AppRowMenu.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useViewportHeight } from "../../shared/ui/useViewportHeight";
import FileBrowser, { type EditRequest } from "./FileBrowser.vue";
import SshFileEditor from "./SshFileEditor.vue";
import SshMonitorBar from "./SshMonitorBar.vue";
import TerminalPane, { type ConnectionStatus } from "./TerminalPane.vue";
import { useSshMonitor } from "./useSshMonitor";
import { useAppStore } from "../../app/state/store";
import { ApiError } from "../../shared/api/http";
import {
  closeSshSession,
  createSshHost,
  deleteSshHost,
  deleteSshKnownHost,
  listSshHosts,
  listSshKnownHosts,
  listSshSessions,
  openSshSession,
  testSshHost,
  updateSshHost,
  type SshHost,
  type SshHostPayload,
  type SshKnownHost,
  type SshSession,
} from "../../shared/api/ssh";

const { currentUser, guarded, requestConfirm, showToast, shortDate } = useAppStore();

const hosts = ref<SshHost[]>([]);
const hostSearch = ref("");
const visibleHosts = computed(() => {
  const needle = hostSearch.value.trim().toLowerCase();
  if (!needle) return hosts.value;
  return hosts.value.filter((host) => `${host.name} ${host.host} ${host.username}`.toLowerCase().includes(needle));
});
const knownHosts = ref<SshKnownHost[]>([]);
const sessions = ref<SshSession[]>([]);
const activeSessionID = ref<string | null>(null);
const testing = ref<number | null>(null);
const connecting = ref<number | null>(null);
const reconnecting = ref(false);
const terminalStatus = ref<ConnectionStatus>("connecting");
const modalOpen = ref(false);
const modalDialog = ref<HTMLElement | null>(null);
useModalDialog(modalDialog, closeModal);
const editing = ref<SshHost | null>(null);

const activeSession = computed(() => sessions.value.find((item) => item.id === activeSessionID.value) || null);
const terminalLost = computed(() => terminalStatus.value === "closed" || terminalStatus.value === "reconnecting");

const WORKSPACE_BOTTOM_GAP = 28;
const WORKSPACE_MOBILE_BOTTOM_GAP = 96;
const WORKSPACE_MIN_HEIGHT = 320;

const compactNavigation = ref(false);
let compactQuery: MediaQueryList | null = null;

function handleCompactChange() {
  compactNavigation.value = Boolean(compactQuery?.matches);
}

type PageMode = "hosts" | "session";
const mode = ref<PageMode>("hosts");
const filesCollapsed = ref(false);

const MONITOR_STORAGE_KEY = "epsgen-ssh-monitor";
const FOLLOW_STORAGE_KEY = "epsgen-ssh-follow-terminal";

function readFlag(key: string, fallback: boolean) {
  try {
    const stored = window.localStorage.getItem(key);
    return stored === null ? fallback : stored === "true";
  } catch {
    return fallback;
  }
}

function storeFlag(key: string, value: boolean) {
  try {
    window.localStorage.setItem(key, String(value));
  } catch {
    return;
  }
}

const monitorEnabled = ref(readFlag(MONITOR_STORAGE_KEY, true));
const followTerminal = ref(readFlag(FOLLOW_STORAGE_KEY, false));
watch(monitorEnabled, (value) => storeFlag(MONITOR_STORAGE_KEY, value));
watch(followTerminal, (value) => storeFlag(FOLLOW_STORAGE_KEY, value));

const probeSessionID = computed(() => (mode.value === "session" ? (activeSessionID.value ?? null) : null));
const probeEnabled = computed(() => monitorEnabled.value || followTerminal.value);
const { monitor, failure: monitorFailure, cpuHistory } = useSshMonitor(probeSessionID, probeEnabled);
const terminalCwd = computed(() => monitor.value?.cwd ?? "");

const terminalPane = ref<InstanceType<typeof TerminalPane> | null>(null);
const fileBrowser = ref<InstanceType<typeof FileBrowser> | null>(null);
const editingFile = ref<(EditRequest & { sessionID: string }) | null>(null);

function shellQuote(value: string) {
  return `'${value.split("'").join(`'"'"'`)}'`;
}

function sendToTerminal(text: string) {
  if (!terminalPane.value?.send(text)) {
    showToast("Терминал не подключён", "error");
  }
}

function terminalChangeDirectory(path: string) {
  sendToTerminal(`cd ${shellQuote(path)}\r`);
}

function terminalPastePath(path: string) {
  sendToTerminal(`${shellQuote(path)} `);
}

function openEditor(request: EditRequest) {
  if (!activeSessionID.value) return;
  editingFile.value = { ...request, sessionID: activeSessionID.value };
}

function handleEditorSaved(path: string) {
  const browser = fileBrowser.value;
  if (!browser) return;
  const directory = path.slice(0, path.lastIndexOf("/")) || "/";
  if (browser.currentPath === directory) void guarded(() => browser.refresh());
}

function openMountInFiles(path: string) {
  filesCollapsed.value = false;
  void nextTick(() => fileBrowser.value?.navigate(path));
}

function enterWorkspace(sessionID: string) {
  activeSessionID.value = sessionID;
  mode.value = "session";
}

function backToHosts() {
  mode.value = "hosts";
}

const isAdmin = computed(() => Boolean(currentUser.value?.roles.includes("admin")));

const workspaceEl = ref<HTMLElement | null>(null);
const viewportHeight = useViewportHeight();
const workspaceTop = ref(0);

const workspaceStyle = computed(() => {
  const gap = compactNavigation.value ? WORKSPACE_MOBILE_BOTTOM_GAP : WORKSPACE_BOTTOM_GAP;
  const available = viewportHeight.value - workspaceTop.value - gap;
  return { height: `${Math.max(WORKSPACE_MIN_HEIGHT, Math.round(available))}px` };
});

function measureWorkspace() {
  if (!workspaceEl.value) return;
  workspaceTop.value = workspaceEl.value.getBoundingClientRect().top + window.scrollY;
}

watch([mode, viewportHeight], () => void nextTick(measureWorkspace), { immediate: true });

onMounted(() => {
  if (!window.matchMedia) return;
  compactQuery = window.matchMedia("(max-width: 900px)");
  compactNavigation.value = compactQuery.matches;
  compactQuery.addEventListener("change", handleCompactChange);
});

onBeforeUnmount(() => {
  compactQuery?.removeEventListener("change", handleCompactChange);
});

const keysByEndpoint = computed(() => {
  const index = new Map<string, SshKnownHost>();
  for (const entry of knownHosts.value) index.set(`${entry.host}:${entry.port}`, entry);
  return index;
});

function knownHostFor(host: SshHost) {
  return keysByEndpoint.value.get(`${host.host}:${host.port}`);
}

function shortFingerprint(fingerprint: string) {
  const value = fingerprint.startsWith("SHA256:") ? fingerprint.slice(7) : fingerprint;
  if (value.length <= 20) return value;
  return `${value.slice(0, 8)}…${value.slice(-8)}`;
}

function keyTooltip(entry: SshKnownHost) {
  return `${entry.fingerprint}\n${entry.key_type}, запомнен ${shortDate(entry.created_at) || ""}`.trim();
}

const form = reactive({
  name: "",
  host: "",
  port: 22,
  username: "",
  password: "",
});

const passwordTouched = ref(false);

async function refreshHosts() {
  const [hostList, keyList, sessionList] = await Promise.all([listSshHosts(), listSshKnownHosts(), listSshSessions()]);
  hosts.value = hostList.items;
  knownHosts.value = keyList.items;
  adoptSessions(sessionList.items);
}

async function refreshPage() {
  await refreshHosts();
  if (mode.value === "session" && fileBrowser.value) await fileBrowser.value.refresh();
}

useContextRefresh(() => guarded(refreshPage));

function adoptSessions(items: SshSession[]) {
  sessions.value = items.filter((item) => !item.closed);
  if (!sessions.value.some((item) => item.id === activeSessionID.value)) {
    activeSessionID.value = sessions.value[0]?.id ?? null;
  }
  if (sessions.value.length === 0) mode.value = "hosts";
}

async function openHostSession(hostID: number, name: string) {
  try {
    return await openSshSession({ host_id: hostID, cols: 100, rows: 30 });
  } catch (err) {
    if (err instanceof ApiError && err.code === "ssh_host_key_mismatch") {
      showToast(`"${name}": ключ хоста изменился, подключение отклонено. ${err.message}`, "error");
      return null;
    }
    if (err instanceof ApiError && err.code === "ssh_auth_failed") {
      showToast(`"${name}": сервер отклонил логин или пароль`, "error");
      return null;
    }
    throw err;
  }
}

async function connectHost(host: SshHost) {
  connecting.value = host.id;
  try {
    const session = await openHostSession(host.id, host.name);
    if (!session) return;
    sessions.value = [...sessions.value.filter((item) => item.id !== session.id), session];
    enterWorkspace(session.id);
    await nextTick();
  } finally {
    connecting.value = null;
  }
}

const newSessionItems = computed<RowMenuItem[]>(() => {
  const currentHostID = activeSession.value?.host_id;
  const ordered = [...hosts.value].sort((a, b) => Number(b.id === currentHostID) - Number(a.id === currentHostID));
  return ordered.map((host) => ({
    value: String(host.id),
    label: host.name,
    disabled: !host.has_secret || connecting.value !== null,
  }));
});

function openNewSession(value: string) {
  const host = hosts.value.find((item) => String(item.id) === value);
  if (host) void guarded(() => connectHost(host));
}

async function reconnectSession(session: SshSession) {
  if (reconnecting.value) return;
  reconnecting.value = true;
  try {
    const live = await listSshSessions();
    if (live.items.some((item) => item.id === session.id && !item.closed)) {
      terminalPane.value?.reconnect();
      return;
    }
    const fresh = await openHostSession(session.host_id, session.host_name || session.address);
    if (!fresh) return;
    sessions.value = sessions.value.map((item) => (item.id === session.id ? fresh : item));
    if (activeSessionID.value === session.id) activeSessionID.value = fresh.id;
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      showToast(`Хост "${session.host_name || session.address}" удалён, переподключиться некуда`, "error");
      return;
    }
    throw err;
  } finally {
    reconnecting.value = false;
  }
}

// Closing the last session leaves the workspace with nothing to render, so the
// page falls back to the host list instead of an empty screen.
function dropSession(session: SshSession) {
  sessions.value = sessions.value.filter((item) => item.id !== session.id);
  if (activeSessionID.value === session.id) {
    activeSessionID.value = sessions.value[0]?.id ?? null;
  }
  if (sessions.value.length === 0) backToHosts();
}

async function disconnectSession(session: SshSession) {
  try {
    await closeSshSession(session.id);
  } catch (err) {
    if (!(err instanceof ApiError && err.status === 404)) throw err;
  }
  dropSession(session);
}

async function checkHost(host: SshHost) {
  testing.value = host.id;
  try {
    const result = await testSshHost(host.id);
    await refreshHosts();
    showToast(
      result.pinned
        ? `"${host.name}": подключение есть, ключ хоста запомнен (${result.fingerprint})`
        : `"${host.name}": подключение есть, ключ хоста совпадает`,
      "success"
    );
  } catch (err) {
    if (err instanceof ApiError && err.code === "ssh_host_key_mismatch") {
      showToast(
        `"${host.name}": ключ хоста изменился. Если сервер переустанавливали — попросите администратора забыть старый ключ. ${err.message}`,
        "error"
      );
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_auth_failed") {
      showToast(`"${host.name}": сервер отклонил логин или пароль`, "error");
      return;
    }
    throw err;
  } finally {
    testing.value = null;
  }
}

function requestForgetKey(entry: SshKnownHost | undefined) {
  if (!entry) return;
  requestConfirm({
    title: "Забыть ключ хоста",
    message: `Забыть запомненный ключ ${entry.host}:${entry.port} (${entry.fingerprint})? Следующее подключение запомнит тот ключ, который предъявит сервер, — делайте это только если точно знаете, почему ключ сменился.`,
    confirmLabel: "Забыть",
    danger: true,
    action: async () => {
      await deleteSshKnownHost(entry.id);
      await refreshHosts();
      showToast(`Ключ ${entry.host}:${entry.port} забыт`, "success");
    },
  });
}

function openCreateModal() {
  editing.value = null;
  form.name = "";
  form.host = "";
  form.port = 22;
  form.username = "";
  form.password = "";
  passwordTouched.value = false;
  modalOpen.value = true;
}

function openEditModal(host: SshHost) {
  editing.value = host;
  form.name = host.name;
  form.host = host.host;
  form.port = host.port;
  form.username = host.username;
  form.password = "";
  passwordTouched.value = false;
  modalOpen.value = true;
}

function closeModal() {
  modalOpen.value = false;
  editing.value = null;
  form.password = "";
  passwordTouched.value = false;
}

async function submitHost() {
  const payload: SshHostPayload = {
    name: form.name.trim(),
    host: form.host.trim(),
    port: Number(form.port) || 22,
    username: form.username.trim(),
  };
  if (!editing.value || passwordTouched.value) {
    payload.password = form.password;
  }
  if (editing.value) {
    await updateSshHost(editing.value.id, payload);
    showToast(`Хост "${payload.name}" сохранён`, "success");
  } else {
    await createSshHost(payload);
    showToast(`Хост "${payload.name}" создан`, "success");
  }
  await refreshHosts();
  closeModal();
}

function requestDeleteHost(host: SshHost) {
  requestConfirm({
    title: "Удалить хост",
    message: `Удалить SSH-хост "${host.name}" (${host.username}@${host.host}:${host.port})? Сохранённый пароль будет стёрт.`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteSshHost(host.id);
      await refreshHosts();
      showToast(`Хост "${host.name}" удалён`, "success");
    },
  });
}

onMounted(() => {
  void guarded(refreshHosts);
});
</script>

<template>
  <section v-if="mode === 'hosts'" class="view-grid users-grid page-fill fill-stack">
    <div v-if="sessions.length > 0" class="ssh-session-strip">
      <span class="inline-label">Открытые сессии</span>
      <button
        v-for="session in sessions"
        :key="session.id"
        class="ssh-session-chip"
        type="button"
        @click="enterWorkspace(session.id)"
      >
        <TerminalIcon :size="14" />
        <span>{{ session.host_name || session.address }}</span>
      </button>
    </div>

    <AppTablePanel
      class="wide users-table-panel fill-panel"
      :items="visibleHosts"
      :colspan="7"
      unit="хостов"
      :reset-key="hostSearch"
    >
      <template #title>
        <strong>SSH-хосты</strong>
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
        <button class="primary-button compact-action" type="button" @click="openCreateModal">
          <Plus :size="16" />
          Добавить хост
        </button>
      </template>
      <template #head>
        <th>Название</th>
        <th>Адрес</th>
        <th>Пользователь</th>
        <th>Пароль</th>
        <th>Ключ хоста</th>
        <th>Обновлен</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Название">
            <strong>{{ item.name }}</strong>
            <small>ID {{ item.id }}</small>
          </td>
          <td data-label="Адрес">{{ item.host }}:{{ item.port }}</td>
          <td data-label="Пользователь">{{ item.username }}</td>
          <td data-label="Пароль">
            <span class="inline-status" :class="item.has_secret ? 'succeeded' : 'offline'">
              {{ item.has_secret ? "сохранён" : "не задан" }}
            </span>
          </td>
          <td data-label="Ключ хоста">
            <AppTooltip v-if="knownHostFor(item)" :text="keyTooltip(knownHostFor(item)!)">
              <code class="ssh-fingerprint">{{ shortFingerprint(knownHostFor(item)!.fingerprint) }}</code>
            </AppTooltip>
            <span v-else class="inline-hint">не запомнен</span>
          </td>
          <td data-label="Обновлен">{{ shortDate(item.updated_at) || "-" }}</td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip text="Подключиться">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Подключиться"
                  :disabled="connecting === item.id || !item.has_secret"
                  @click="guarded(() => connectHost(item))"
                >
                  <TerminalIcon :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Проверить подключение">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Проверить подключение"
                  :disabled="testing === item.id || !item.has_secret"
                  @click="guarded(() => checkHost(item))"
                >
                  <Plug :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Изменить">
                <button class="icon-button" type="button" aria-label="Изменить хост" @click="openEditModal(item)">
                  <Pencil :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip
                v-if="knownHostFor(item)"
                :text="isAdmin ? 'Забыть ключ хоста' : 'Забыть ключ хоста может только администратор'"
              >
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Забыть ключ хоста"
                  :disabled="!isAdmin"
                  @click="requestForgetKey(knownHostFor(item))"
                >
                  <KeyRound :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button class="icon-button" type="button" aria-label="Удалить хост" @click="requestDeleteHost(item)">
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Хостов пока нет</template>
    </AppTablePanel>

    <Transition name="app-modal">
      <div v-if="modalOpen" class="modal-backdrop">
        <form
          ref="modalDialog"
          class="orchestration-config-dialog auth-user-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="ssh-host-title"
          @submit.prevent="guarded(submitHost)"
        >
          <div class="preview-dialog-head">
            <h2 id="ssh-host-title">{{ editing ? "Изменить хост" : "Новый хост" }}</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeModal">
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Название</span>
              <input v-model="form.name" autocomplete="off" placeholder="stand-01" />
            </label>
            <label>
              <span>Адрес</span>
              <input v-model="form.host" autocomplete="off" placeholder="10.0.0.5" />
            </label>
            <label>
              <span>Порт</span>
              <input v-model.number="form.port" min="1" max="65535" type="number" />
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
  </section>

  <section v-else ref="workspaceEl" class="ssh-workspace" :style="workspaceStyle">
    <header class="ssh-workspace-head">
      <button class="text-button compact-action" type="button" @click="backToHosts">
        <ArrowLeft :size="16" />
        К хостам
      </button>
      <div class="ssh-session-tabs">
        <div
          v-for="session in sessions"
          :key="session.id"
          class="ssh-session-tab"
          :class="{ active: session.id === activeSessionID }"
          role="button"
          tabindex="0"
          @click="activeSessionID = session.id"
          @keydown.enter.prevent="activeSessionID = session.id"
          @keydown.space.prevent="activeSessionID = session.id"
        >
          <TerminalIcon :size="14" />
          <span>{{ session.host_name || session.address }}</span>
          <button
            class="ssh-session-close"
            type="button"
            aria-label="Закрыть сессию"
            @click.stop="guarded(() => disconnectSession(session))"
            @keydown.enter.stop
            @keydown.space.stop
          >
            <X :size="12" />
          </button>
        </div>
        <AppTooltip text="Новая сессия">
          <AppRowMenu
            class="ssh-new-session"
            :items="newSessionItems"
            :icon="Plus"
            aria-label="Новая сессия"
            @select="openNewSession"
          />
        </AppTooltip>
      </div>
      <div v-if="activeSession" class="ssh-workspace-meta">
        <span class="inline-label">{{ activeSession.username }}@{{ activeSession.address }}</span>
        <AppTooltip :text="activeSession.fingerprint">
          <code class="ssh-fingerprint">{{ shortFingerprint(activeSession.fingerprint) }}</code>
        </AppTooltip>
        <button
          v-if="terminalLost"
          class="primary-button compact-action"
          type="button"
          :disabled="reconnecting"
          @click="guarded(() => reconnectSession(activeSession!))"
        >
          <RotateCw :size="16" />
          Переподключиться
        </button>
        <button
          class="text-button compact-action"
          type="button"
          @click="guarded(() => disconnectSession(activeSession!))"
        >
          <Power :size="16" />
          Отключиться
        </button>
      </div>
    </header>

    <div class="ssh-workspace-body" :class="{ 'files-collapsed': filesCollapsed }">
      <aside class="ssh-files-panel">
        <AppTooltip v-if="filesCollapsed" text="Показать файлы">
          <button
            class="icon-button tiny-action"
            type="button"
            aria-label="Показать файлы"
            @click="filesCollapsed = false"
          >
            <PanelLeftOpen :size="15" />
          </button>
        </AppTooltip>
        <FileBrowser
          v-else-if="activeSession"
          ref="fileBrowser"
          :key="activeSession.id"
          v-model:follow="followTerminal"
          v-model:monitor-enabled="monitorEnabled"
          :session-id="activeSession.id"
          :follow-path="terminalCwd"
          @collapse="filesCollapsed = true"
          @edit="openEditor"
          @terminal-cd="terminalChangeDirectory"
          @terminal-paste="terminalPastePath"
        />
      </aside>

      <div class="ssh-terminal-column">
        <TerminalPane
          v-if="activeSession"
          ref="terminalPane"
          :key="activeSession.id"
          :session="activeSession"
          @status="(status: ConnectionStatus) => (terminalStatus = status)"
          @reconnect="guarded(() => reconnectSession(activeSession!))"
        />
        <SshMonitorBar
          v-if="activeSession && monitorEnabled"
          :monitor="monitor"
          :failure="monitorFailure"
          :cpu-history="cpuHistory"
          @open-path="openMountInFiles"
        />
      </div>
    </div>

    <SshFileEditor
      v-if="editingFile"
      :key="`${editingFile.sessionID}:${editingFile.path}`"
      :session-id="editingFile.sessionID"
      :path="editingFile.path"
      :download-fallback="editingFile.downloadFallback"
      @close="editingFile = null"
      @saved="handleEditorSaved"
    />
  </section>
</template>
