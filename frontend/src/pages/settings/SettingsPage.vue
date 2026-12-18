<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  ArrowUpCircle,
  Database,
  MessageCircle,
  PlugZap,
  RefreshCw,
  RotateCcw,
  Save,
  Server,
  ShieldCheck,
  Undo2,
  Zap,
} from "lucide-vue-next";
import { useAppStore } from "../../app/state/store";
import AppSelect from "../../shared/ui/AppSelect.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import {
  applyUpdate,
  checkUpdates,
  getUpdateSnapshots,
  getUpdateStatus,
  restoreSnapshot,
} from "../../shared/api/updates";
import { formatBytes } from "../../app/state/lib/format";
import type {
  LdapSettings,
  LdapSettingsPayload,
  LdapTlsMode,
  PlatformSettings,
  RetentionPolicy,
  UpdateSnapshot,
  UpdateStatus,
} from "../../shared/api/types";

const {
  platformSettings,
  platformSettingsDefaults,
  loadPlatformSettings,
  savePlatformSettings,
  ldapSettings,
  loadLdapSettings,
  saveLdapSettings,
  checkLdapSettings,
  guarded,
  shortDate,
} = useAppStore();

type RetentionKey = keyof PlatformSettings["retention"];

type RetentionRow = {
  key: RetentionKey;
  label: string;
  hint: string;
};

const retentionRows: RetentionRow[] = [
  { key: "audit", label: "Аудит", hint: "события в журнале аудита" },
  { key: "script_runs", label: "Запуски скриптов", hint: "история запусков и логи" },
  { key: "load_job_runs", label: "Запуски нагрузки", hint: "история прогонов задач" },
  { key: "load_job_run_errors", label: "Ошибки нагрузки", hint: "строки ошибок прогонов" },
  { key: "http_client_history", label: "История Getman", hint: "сохраненные запросы и ответы" },
  { key: "gitlab_runs", label: "Запуски GitLab", hint: "история пайплайнов" },
];

// Оглавление страницы: и в боковом списке, и якорями секций ниже. Порядок
// массива задаёт порядок секций на странице.
const sections = [
  { id: "settings-update", label: "Обновление", icon: ArrowUpCircle },
  { id: "settings-generation", label: "Генерация", icon: Zap },
  { id: "settings-retention", label: "Хранение данных", icon: Database },
  { id: "settings-ssh", label: "SSH", icon: Server },
  { id: "settings-chat", label: "Чат", icon: MessageCircle },
  { id: "settings-ldap", label: "LDAP", icon: PlugZap },
];

const SCROLL_OFFSET = 88;
const ACTIVE_OFFSET = 104;

const activeSection = ref(sections[0].id);

function refreshSettings() {
  return guarded(async () => {
    await Promise.all([loadPlatformSettings(), loadLdapSettings(), loadUpdateStatus(), loadSnapshots()]);
  });
}

useContextRefresh(refreshSettings);

const form = reactive({
  smooth_start: true,
  ramp_up_seconds: "",
  adaptive_pacing: true,
  lease_ttl_seconds: "",
  lease_renew_seconds: "",
  retention: {} as Record<RetentionKey, { days: string; minutes: string }>,
  ssh_connect_timeout_seconds: "",
  ssh_idle_timeout_minutes: "",
  ssh_max_sessions_per_user: "",
  ssh_max_upload_mb: "",
  chat_max_file_mb: "",
  chat_max_attachments_per_message: "",
  chat_user_quota_mb: "",
  chat_pending_ttl_minutes: "",
});

const ldapForm = reactive({
  enabled: false,
  domain: "",
  servers: "",
  bind_dn: "",
  bind_password: "",
  user_base: "",
  username_attribute: "sAMAccountName",
  tls: "none" as LdapTlsMode,
  insecure_skip_verify: false,
  connect_timeout_seconds: "5",
});

const saving = ref(false);
const ldapChecking = ref(false);
const ldapPasswordStored = ref(false);
const platformBaseline = ref("");
const ldapBaseline = ref("");
const updateStatus = ref<UpdateStatus | null>(null);
const updateSnapshots = ref<UpdateSnapshot[]>([]);
const selectedSnapshotID = ref("");
const snapshotsError = ref("");
const updateChecking = ref(false);
const updateConfirmAction = ref<"update" | "restore" | null>(null);
const updatePassword = ref("");
const updateSubmitting = ref(false);
let updatePollTimer: number | undefined;

const updateRunning = computed(() =>
  ["pending", "downloading", "snapshotting", "installing", "checking", "restoring", "rolling_back"].includes(
    updateStatus.value?.operation.state || ""
  )
);

const tlsModes: { value: LdapTlsMode; label: string }[] = [
  { value: "none", label: "Без шифрования (389)" },
  { value: "starttls", label: "StartTLS (389)" },
  { value: "ldaps", label: "LDAPS (636)" },
];

const updatedNote = computed(() => {
  const settings = platformSettings.value;
  if (!settings?.updated_at) return "";
  const who = settings.updated_by ? ` (${settings.updated_by})` : "";
  return `Изменено ${shortDate(settings.updated_at)}${who}`;
});

// Подсказка о несохранённых правках сравнивает форму со снимком, снятым при
// загрузке: перевод в payload и обратно округляет секунды, и по нему подсказка
// залипала бы, например, на сроке хранения в 1 час. Кнопка «Сохранить»
// остаётся доступной всегда.
const platformDirty = computed(
  () => Boolean(platformSettings.value) && JSON.stringify(form) !== platformBaseline.value
);

const ldapDirty = computed(() => Boolean(ldapSettings.value) && JSON.stringify(ldapForm) !== ldapBaseline.value);

const hasChanges = computed(() => platformDirty.value || ldapDirty.value);

// The fields are plain text inputs on purpose: number inputs bring spinners and
// browser-side range checks that silently block the form instead of letting the
// backend answer with its own message.
function text(value: number, digits = 3) {
  const factor = 10 ** digits;
  return String(Math.round((Number(value) || 0) * factor) / factor);
}

function numeric(value: string) {
  return Number(String(value).replace(",", ".").trim()) || 0;
}

function policyToForm(policy: RetentionPolicy) {
  return { days: text(policy.ttl_seconds / 86400), minutes: text(policy.interval_seconds / 60) };
}

function applyToForm(settings: PlatformSettings) {
  form.smooth_start = settings.generation.smooth_start;
  form.ramp_up_seconds = text(settings.generation.ramp_up_seconds, 0);
  form.adaptive_pacing = settings.generation.adaptive_pacing;
  form.lease_ttl_seconds = text(settings.generation.lease_ttl_seconds, 0);
  form.lease_renew_seconds = text(settings.generation.lease_renew_seconds, 0);
  for (const row of retentionRows) {
    form.retention[row.key] = policyToForm(settings.retention[row.key]);
  }
  form.ssh_connect_timeout_seconds = text(settings.ssh.connect_timeout_seconds, 0);
  form.ssh_idle_timeout_minutes = text(settings.ssh.idle_timeout_seconds / 60, 2);
  form.ssh_max_sessions_per_user = text(settings.ssh.max_sessions_per_user, 0);
  form.ssh_max_upload_mb = text(settings.ssh.max_upload_bytes / (1024 * 1024), 2);
  form.chat_max_file_mb = text(settings.chat.max_file_bytes / (1024 * 1024), 2);
  form.chat_max_attachments_per_message = text(settings.chat.max_attachments_per_message, 0);
  form.chat_user_quota_mb = text(settings.chat.user_quota_bytes / (1024 * 1024), 2);
  form.chat_pending_ttl_minutes = text(settings.chat.pending_ttl_seconds / 60, 0);
  platformBaseline.value = JSON.stringify(form);
}

function formToPayload(): PlatformSettings {
  const retention = {} as PlatformSettings["retention"];
  for (const row of retentionRows) {
    const draft = form.retention[row.key];
    retention[row.key] = {
      ttl_seconds: Math.round(numeric(draft?.days || "") * 86400),
      interval_seconds: Math.round(numeric(draft?.minutes || "") * 60),
    };
  }
  return {
    generation: {
      smooth_start: form.smooth_start,
      ramp_up_seconds: Math.round(numeric(form.ramp_up_seconds)),
      adaptive_pacing: form.adaptive_pacing,
      lease_ttl_seconds: Math.round(numeric(form.lease_ttl_seconds)),
      lease_renew_seconds: Math.round(numeric(form.lease_renew_seconds)),
    },
    retention,
    ssh: {
      connect_timeout_seconds: Math.round(numeric(form.ssh_connect_timeout_seconds)),
      idle_timeout_seconds: Math.round(numeric(form.ssh_idle_timeout_minutes) * 60),
      max_sessions_per_user: Math.trunc(numeric(form.ssh_max_sessions_per_user)),
      max_upload_bytes: Math.round(numeric(form.ssh_max_upload_mb) * 1024 * 1024),
    },
    chat: {
      max_file_bytes: Math.round(numeric(form.chat_max_file_mb) * 1024 * 1024),
      max_attachments_per_message: Math.trunc(numeric(form.chat_max_attachments_per_message)),
      user_quota_bytes: Math.round(numeric(form.chat_user_quota_mb) * 1024 * 1024),
      pending_ttl_seconds: Math.round(numeric(form.chat_pending_ttl_minutes) * 60),
    },
  };
}

function applyLdapToForm(settings: LdapSettings) {
  ldapForm.enabled = settings.enabled;
  ldapForm.domain = settings.domain;
  ldapForm.servers = settings.servers.join("\n");
  ldapForm.bind_dn = settings.bind_dn;
  ldapForm.bind_password = "";
  ldapForm.user_base = settings.user_base;
  ldapForm.username_attribute = settings.username_attribute;
  ldapForm.tls = settings.tls;
  ldapForm.insecure_skip_verify = settings.insecure_skip_verify;
  ldapForm.connect_timeout_seconds = text(settings.connect_timeout_seconds, 0);
  ldapPasswordStored.value = settings.has_bind_password;
  ldapBaseline.value = JSON.stringify(ldapForm);
}

function ldapPayload(): LdapSettingsPayload {
  const payload: LdapSettingsPayload = {
    enabled: ldapForm.enabled,
    domain: ldapForm.domain.trim(),
    servers: ldapForm.servers
      .split(/[\n,;]/)
      .map((item) => item.trim())
      .filter(Boolean),
    bind_dn: ldapForm.bind_dn.trim(),
    user_base: ldapForm.user_base.trim(),
    username_attribute: ldapForm.username_attribute.trim(),
    tls: ldapForm.tls,
    insecure_skip_verify: ldapForm.insecure_skip_verify,
    connect_timeout_seconds: Math.round(numeric(ldapForm.connect_timeout_seconds)),
  };
  if (ldapForm.bind_password) payload.bind_password = ldapForm.bind_password;
  return payload;
}

async function submit() {
  saving.value = true;
  try {
    // Отправляем только те разделы, которые правили: лишний PUT добавляет
    // запись в аудит, а пустой пароль сервисной учётки и так означает «оставить
    // прежний». Когда правок нет вообще, сохраняем платформу — чтобы нажатие
    // «Сохранить» не осталось без ответа.
    if (platformDirty.value || !ldapDirty.value) await savePlatformSettings(formToPayload());
    if (ldapDirty.value) await saveLdapSettings(ldapPayload());
  } finally {
    saving.value = false;
  }
}

function restoreDefaults() {
  if (platformSettingsDefaults.value) applyToForm(platformSettingsDefaults.value);
}

function discardChanges() {
  if (platformSettings.value) applyToForm(platformSettings.value);
  if (ldapSettings.value) applyLdapToForm(ldapSettings.value);
}

async function probeLdap() {
  ldapChecking.value = true;
  try {
    await checkLdapSettings(ldapPayload());
  } finally {
    ldapChecking.value = false;
  }
}

watch(platformSettings, (settings) => {
  if (settings) applyToForm(settings);
});

watch(ldapSettings, (settings) => {
  if (settings) applyLdapToForm(settings);
});

async function loadUpdateStatus(silent = false) {
  const wasRunning = updateRunning.value;
  try {
    updateStatus.value = await getUpdateStatus();
    if (updateRunning.value) ensureUpdatePolling();
    else {
      stopUpdatePolling();
      if (wasRunning) await loadSnapshots();
    }
  } catch (error) {
    if (!silent) throw error;
  }
}

async function loadSnapshots() {
  try {
    const response = await getUpdateSnapshots();
    updateSnapshots.value = response.items;
    snapshotsError.value = "";
    if (!response.items.some((item) => item.id === selectedSnapshotID.value)) {
      const preferred = updateStatus.value?.operation.snapshot_id;
      selectedSnapshotID.value =
        response.items.find((item) => item.id === preferred)?.id || response.items[0]?.id || "";
    }
  } catch (error) {
    updateSnapshots.value = [];
    selectedSnapshotID.value = "";
    snapshotsError.value = error instanceof Error ? error.message : String(error);
  }
}

function snapshotReason(reason: string) {
  switch (reason) {
    case "daily":
      return "Ежедневный";
    case "pre-update":
      return "Перед обновлением";
    case "pre-restore":
      return "Перед восстановлением";
    default:
      return "Ручной";
  }
}

function snapshotOption(item: UpdateSnapshot) {
  return `${shortDate(item.created_at)} · v${item.version} · ${snapshotReason(item.reason)} · ${formatBytes(item.size)}`;
}

const snapshotOptions = computed(() =>
  updateSnapshots.value.map((item) => ({ value: item.id, label: snapshotOption(item) }))
);

async function checkForUpdate() {
  updateChecking.value = true;
  try {
    const state = await checkUpdates();
    updateStatus.value = updateStatus.value
      ? { ...updateStatus.value, ...state }
      : { ...state, updater_available: false, operation: { state: "idle", updated_at: new Date().toISOString() } };
  } finally {
    updateChecking.value = false;
  }
}

function openUpdateConfirmation(action: "update" | "restore") {
  updateConfirmAction.value = action;
  updatePassword.value = "";
}

async function submitUpdateAction() {
  if (!updateConfirmAction.value || !updatePassword.value || updateSubmitting.value) return;
  updateSubmitting.value = true;
  try {
    const operation =
      updateConfirmAction.value === "update"
        ? await applyUpdate(updatePassword.value)
        : await restoreSnapshot(selectedSnapshotID.value, updatePassword.value);
    if (updateStatus.value) updateStatus.value.operation = operation;
    updateConfirmAction.value = null;
    updatePassword.value = "";
    ensureUpdatePolling();
  } finally {
    updateSubmitting.value = false;
  }
}

function ensureUpdatePolling() {
  if (updatePollTimer) return;
  updatePollTimer = window.setInterval(() => void loadUpdateStatus(true), 2000);
}

function stopUpdatePolling() {
  if (updatePollTimer) window.clearInterval(updatePollTimer);
  updatePollTimer = undefined;
}

function scrollToSection(id: string) {
  const target = document.getElementById(id);
  if (!target) return;
  activeSection.value = id;
  window.scrollTo({ top: target.getBoundingClientRect().top + window.scrollY - SCROLL_OFFSET, behavior: "smooth" });
}

// Подсветка оглавления: активна последняя секция, чей заголовок уже прошёл
// отметку под шапкой. Короткая нижняя секция до отметки не доезжает, поэтому
// у самого низа страницы подсвечиваем её принудительно.
function syncActiveSection() {
  const last = sections[sections.length - 1].id;
  const scrolled = document.documentElement.scrollHeight > window.innerHeight + 8;
  if (scrolled && window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 4) {
    activeSection.value = last;
    return;
  }
  let current = sections[0].id;
  for (const section of sections) {
    const element = document.getElementById(section.id);
    if (!element) continue;
    if (element.getBoundingClientRect().top - ACTIVE_OFFSET > 0) break;
    current = section.id;
  }
  activeSection.value = current;
}

onMounted(() => {
  window.addEventListener("scroll", syncActiveSection, { passive: true });
  window.addEventListener("resize", syncActiveSection);
  if (platformSettings.value) applyToForm(platformSettings.value);
  if (ldapSettings.value) applyLdapToForm(ldapSettings.value);
  syncActiveSection();
  void refreshSettings();
});

onBeforeUnmount(() => {
  window.removeEventListener("scroll", syncActiveSection);
  window.removeEventListener("resize", syncActiveSection);
  stopUpdatePolling();
});
</script>

<template>
  <form class="settings-layout" @submit.prevent="guarded(submit)">
    <aside class="settings-nav table-panel">
      <div class="settings-nav-head">
        <strong>Настройки платформы</strong>
        <small v-if="updatedNote" class="settings-note">{{ updatedNote }}</small>
      </div>

      <nav class="settings-nav-list" aria-label="Разделы настроек">
        <button
          v-for="section in sections"
          :key="section.id"
          class="settings-nav-item"
          :class="{ active: activeSection === section.id }"
          type="button"
          @click="scrollToSection(section.id)"
        >
          <component :is="section.icon" :size="15" />
          <span>{{ section.label }}</span>
        </button>
      </nav>

      <div class="settings-nav-foot">
        <small class="settings-note">Применяется сразу, без перезапуска.</small>
        <small v-if="hasChanges" class="settings-dirty">Есть несохранённые правки</small>
        <button class="primary-button settings-save" type="submit" :disabled="saving">
          <Save :size="16" />
          Сохранить
        </button>
        <div class="settings-nav-actions">
          <button
            class="text-button compact-action"
            type="button"
            title="Заводские значения генерации, аудита, хранения, SSH и чата"
            @click="restoreDefaults"
          >
            <RotateCcw :size="16" />
            По умолчанию
          </button>
          <button class="text-button compact-action" type="button" @click="discardChanges">
            <Undo2 :size="16" />
            Отменить правки
          </button>
        </div>
      </div>
    </aside>

    <div class="settings-sections">
      <section id="settings-update" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><ArrowUpCircle :size="15" /> Обновление платформы</h2>
          <p>Подписанный релиз, полный snapshot перед установкой и автоматический откат при ошибке запуска.</p>
        </div>
        <div class="settings-card-body update-body">
          <div class="update-summary">
            <div class="update-metric">
              <span>Текущая версия</span>
              <strong>{{ updateStatus?.current_version || "—" }}</strong>
            </div>
            <div class="update-metric">
              <span>Последняя проверка</span>
              <strong>{{
                updateStatus?.last_checked_at ? shortDate(updateStatus.last_checked_at) : "ещё не выполнялась"
              }}</strong>
            </div>
          </div>
          <small v-if="updateStatus?.last_error" class="settings-dirty">{{ updateStatus.last_error }}</small>
          <small v-if="updateStatus?.updater_error" class="settings-note"
            >Служба обновления: {{ updateStatus.updater_error }}</small
          >

          <div v-if="updateStatus?.available" class="settings-card table-panel update-detail">
            <div class="settings-card-body">
              <h3 class="settings-subhead">
                {{ updateStatus.available.title || `Eventra ${updateStatus.available.version}` }}
              </h3>
              <p>{{ updateStatus.available.notes || "Описание релиза не указано." }}</p>
              <a
                v-if="updateStatus.available.page_url"
                :href="updateStatus.available.page_url"
                target="_blank"
                rel="noopener noreferrer"
              >
                Открыть страницу релиза
              </a>
            </div>
          </div>
          <p v-else class="settings-note">Новая версия не найдена.</p>

          <div
            v-if="updateStatus?.operation.state && updateStatus.operation.state !== 'idle'"
            class="settings-card table-panel update-detail"
          >
            <div class="settings-card-body">
              <strong>{{ updateStatus.operation.message || updateStatus.operation.state }}</strong>
              <p v-if="updateStatus.operation.snapshot_id" class="settings-note">
                Snapshot: {{ updateStatus.operation.snapshot_id }}
              </p>
              <small v-if="updateStatus.operation.error" class="settings-dirty">{{
                updateStatus.operation.error
              }}</small>
              <small v-if="updateStatus.operation.rolled_back" class="settings-note"
                >Предыдущая версия восстановлена автоматически.</small
              >
            </div>
          </div>

          <div class="update-restore">
            <h3 class="settings-subhead">Восстановление</h3>
            <p class="settings-note">
              Выберите snapshot по дате и версии. Перед откатом текущее состояние будет сохранено.
            </p>
            <label v-if="updateSnapshots.length > 0">
              <span>Доступные snapshot</span>
              <AppSelect
                v-model="selectedSnapshotID"
                :options="snapshotOptions"
                :disabled="updateRunning"
                aria-label="Доступные snapshot"
              />
              <small class="snapshot-id">{{ selectedSnapshotID }}</small>
            </label>
            <small v-else-if="snapshotsError" class="settings-dirty">{{ snapshotsError }}</small>
            <small v-else class="settings-note">Доступных snapshot пока нет.</small>
            <div>
              <button
                class="text-button compact-action"
                type="button"
                :disabled="!selectedSnapshotID || !updateStatus?.updater_available || updateRunning"
                @click="openUpdateConfirmation('restore')"
              >
                <ShieldCheck :size="16" />
                Восстановление
              </button>
            </div>
          </div>

          <div v-if="updateConfirmAction" class="settings-card table-panel update-detail update-confirm">
            <div class="settings-card-body">
              <small v-if="updateConfirmAction === 'restore'" class="snapshot-id"
                >Snapshot: {{ selectedSnapshotID }}</small
              >
              <label>
                <span>Пароль системного администратора</span>
                <input
                  v-model="updatePassword"
                  type="password"
                  autocomplete="current-password"
                  @keydown.enter.prevent="guarded(submitUpdateAction)"
                />
                <small>
                  {{
                    updateConfirmAction === "update"
                      ? "Активные задачи будут остановлены. Сначала создаётся полный snapshot."
                      : "Текущее состояние будет сохранено в защитный snapshot перед откатом."
                  }}
                </small>
              </label>
              <div class="settings-nav-actions">
                <button
                  class="primary-button"
                  type="button"
                  :disabled="!updatePassword || updateSubmitting"
                  @click="guarded(submitUpdateAction)"
                >
                  {{ updateConfirmAction === "update" ? "Начать обновление" : "Начать откат" }}
                </button>
                <button class="text-button" type="button" @click="updateConfirmAction = null">Отмена</button>
              </div>
            </div>
          </div>
        </div>
        <div class="settings-card-foot">
          <button
            class="text-button compact-action"
            type="button"
            :disabled="updateChecking || updateRunning"
            @click="guarded(checkForUpdate)"
          >
            <RefreshCw :size="16" />
            {{ updateChecking ? "Проверяем…" : "Проверить обновления" }}
          </button>
          <button
            v-if="updateStatus?.available"
            class="primary-button"
            type="button"
            :disabled="!updateStatus.updater_available || updateRunning"
            @click="openUpdateConfirmation('update')"
          >
            <ArrowUpCircle :size="16" />
            Обновить до {{ updateStatus.available.version }}
          </button>
        </div>
      </section>

      <section id="settings-generation" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><Zap :size="15" /> Генерация</h2>
          <p>Как задача выходит на целевой темп и когда генератор гасит нагрузку без связи с платформой.</p>
        </div>
        <div class="settings-card-body">
          <div class="settings-fields">
            <div class="settings-toggle-field settings-field-wide">
              <label class="toggle-row">
                <span>Плавный старт</span>
                <input v-model="form.smooth_start" type="checkbox" />
                <span class="toggle-switch"></span>
              </label>
              <small>Задача набирает EPS постепенно, а не рывком.</small>
            </div>
            <label>
              <span>Время разгона, секунд</span>
              <input
                v-model="form.ramp_up_seconds"
                type="text"
                inputmode="numeric"
                autocomplete="off"
                :disabled="!form.smooth_start"
              />
              <small>Выход на целевой EPS: 1 — 3600 с.</small>
            </label>
            <div class="settings-toggle-field settings-field-wide">
              <label class="toggle-row">
                <span>Адаптивный пейсер</span>
                <input v-model="form.adaptive_pacing" type="checkbox" />
                <span class="toggle-switch"></span>
              </label>
              <small>Замедляет выдачу, если приёмник не справляется; выключен — всегда полный темп.</small>
            </div>
            <label>
              <span>Аренда генератора, секунд</span>
              <input v-model="form.lease_ttl_seconds" type="text" inputmode="numeric" autocomplete="off" />
              <small
                >Сколько генератор шлёт без связи с платформой, потом сам останавливает нагрузку: 10 — 600 с.</small
              >
            </label>
            <label>
              <span>Продление аренды, секунд</span>
              <input v-model="form.lease_renew_seconds" type="text" inputmode="numeric" autocomplete="off" />
              <small>Как часто платформа продлевает аренду: 1 — 60 с, аренда не короче трёх продлений.</small>
            </label>
          </div>
        </div>
      </section>

      <section id="settings-retention" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><Database :size="15" /> Хранение данных</h2>
          <p>Срок жизни каждой истории и частота её очистки.</p>
        </div>
        <div class="settings-card-body">
          <div class="settings-table-scroll">
            <table>
              <thead>
                <tr>
                  <th>Данные</th>
                  <th>Хранить, дней</th>
                  <th>Очистка каждые, минут</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="row in retentionRows" :key="row.key">
                  <td data-label="Данные">
                    <strong>{{ row.label }}</strong>
                    <small>{{ row.hint }}</small>
                  </td>
                  <td data-label="Хранить, дней">
                    <input
                      v-if="form.retention[row.key]"
                      v-model="form.retention[row.key].days"
                      type="text"
                      inputmode="decimal"
                      autocomplete="off"
                    />
                  </td>
                  <td data-label="Очистка каждые, минут">
                    <input
                      v-if="form.retention[row.key]"
                      v-model="form.retention[row.key].minutes"
                      type="text"
                      inputmode="decimal"
                      autocomplete="off"
                    />
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <small class="settings-note">Хранение: 1 час — 365 дней. Очистка: 1 минута — сутки.</small>
        </div>
      </section>

      <section id="settings-ssh" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><Server :size="15" /> SSH</h2>
          <p>Таймауты, число одновременных сессий и предел загрузки файлов.</p>
        </div>
        <div class="settings-card-body">
          <div class="settings-fields">
            <label>
              <span>Таймаут подключения, сек</span>
              <input v-model="form.ssh_connect_timeout_seconds" type="text" inputmode="numeric" autocomplete="off" />
              <small>От 1 секунды до 5 минут.</small>
            </label>
            <label>
              <span>Простой сессии, мин</span>
              <input v-model="form.ssh_idle_timeout_minutes" type="text" inputmode="decimal" autocomplete="off" />
              <small>От 1 минуты до суток.</small>
            </label>
            <label>
              <span>Сессий на пользователя</span>
              <input v-model="form.ssh_max_sessions_per_user" type="text" inputmode="numeric" autocomplete="off" />
              <small>От 1 до 1000.</small>
            </label>
            <label>
              <span>Предел загрузки файла, МБ</span>
              <input v-model="form.ssh_max_upload_mb" type="text" inputmode="decimal" autocomplete="off" />
              <small>0 — без ограничения.</small>
            </label>
          </div>
        </div>
      </section>

      <section id="settings-chat" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><MessageCircle :size="15" /> Чат</h2>
          <p>Лимиты вложений в личной переписке.</p>
        </div>
        <div class="settings-card-body">
          <div class="settings-fields">
            <label>
              <span>Максимальный размер файла, МиБ</span>
              <input v-model="form.chat_max_file_mb" type="text" inputmode="decimal" autocomplete="off" />
              <small>От 1 КиБ до 1 ГиБ.</small>
            </label>
            <label>
              <span>Вложений в сообщении</span>
              <input
                v-model="form.chat_max_attachments_per_message"
                type="text"
                inputmode="numeric"
                autocomplete="off"
              />
              <small>От 1 до 20.</small>
            </label>
            <label>
              <span>Квота на пользователя, МиБ</span>
              <input v-model="form.chat_user_quota_mb" type="text" inputmode="decimal" autocomplete="off" />
              <small>От 1 МиБ до 1 ТиБ.</small>
            </label>
            <label>
              <span>Срок хранения неотправленного, мин</span>
              <input v-model="form.chat_pending_ttl_minutes" type="text" inputmode="numeric" autocomplete="off" />
              <small>От 5 до 1440 минут.</small>
            </label>
          </div>
        </div>
      </section>

      <section id="settings-ldap" class="settings-card table-panel">
        <div class="settings-card-head">
          <h2><PlugZap :size="15" /> LDAP</h2>
          <p>Вход по доменным учётным записям каталога. Роли всё равно остаются локальными.</p>
        </div>
        <div class="settings-card-body">
          <div class="settings-fields">
            <div class="settings-toggle-field settings-field-wide">
              <label class="toggle-row">
                <span>Разрешить вход по доменным учётным записям</span>
                <input v-model="ldapForm.enabled" type="checkbox" />
                <span class="toggle-switch"></span>
              </label>
              <small>Пока выключено, доменные записи войти не могут, локальные работают как обычно.</small>
            </div>

            <h3 class="settings-subhead">Подключение</h3>
            <label>
              <span>Домен</span>
              <input v-model="ldapForm.domain" type="text" autocomplete="off" placeholder="testldap.ru" />
              <small>Нужен для поиска по короткому имени и по user@домен.</small>
            </label>
            <label>
              <span>Шифрование</span>
              <select v-model="ldapForm.tls">
                <option v-for="mode in tlsModes" :key="mode.value" :value="mode.value">{{ mode.label }}</option>
              </select>
              <small>Порт подставляется сам: 389 или 636.</small>
            </label>
            <label>
              <span>Таймаут подключения, сек</span>
              <input v-model="ldapForm.connect_timeout_seconds" type="text" inputmode="numeric" autocomplete="off" />
              <small>От 1 до 30 секунд.</small>
            </label>
            <label class="settings-field-wide">
              <span>Серверы LDAP</span>
              <textarea
                v-model="ldapForm.servers"
                rows="3"
                autocomplete="off"
                placeholder="dc1.testldap.ru&#10;dc2.testldap.ru:3268"
              ></textarea>
              <small>По одному в строке, до 8 штук. Порт можно не указывать — подставится по шифрованию.</small>
            </label>
            <div class="settings-toggle-field settings-field-wide">
              <label class="toggle-row">
                <span>Не проверять сертификат сервера</span>
                <input v-model="ldapForm.insecure_skip_verify" type="checkbox" :disabled="ldapForm.tls === 'none'" />
                <span class="toggle-switch"></span>
              </label>
              <small>Для внутренних CA. Без шифрования недоступно.</small>
            </div>

            <h3 class="settings-subhead">Поиск пользователей</h3>
            <label>
              <span>Bind DN</span>
              <input
                v-model="ldapForm.bind_dn"
                type="text"
                autocomplete="off"
                placeholder="CN=svc,OU=service,DC=testldap,DC=ru"
              />
              <small>Сервисная учётная запись, под которой ищутся люди.</small>
            </label>
            <label>
              <span>Пароль для Bind DN</span>
              <input
                v-model="ldapForm.bind_password"
                type="password"
                autocomplete="new-password"
                :placeholder="ldapPasswordStored ? '•••••• сохранён' : ''"
              />
              <small>В браузер не возвращается. Пустое поле оставляет прежний пароль.</small>
            </label>
            <label>
              <span>User Base</span>
              <input
                v-model="ldapForm.user_base"
                type="text"
                autocomplete="off"
                placeholder="OU=people,DC=testldap,DC=ru"
              />
              <small>Ветка каталога, в которой искать пользователей.</small>
            </label>
            <label>
              <span>Username attribute</span>
              <input
                v-model="ldapForm.username_attribute"
                type="text"
                autocomplete="off"
                placeholder="sAMAccountName"
              />
              <small>Атрибут, по которому сопоставляется логин.</small>
            </label>
          </div>
        </div>
        <div class="settings-card-foot">
          <small class="settings-note"
            >Проверка делает настоящий bind и поиск, настройки при этом не сохраняются.</small
          >
          <button class="text-button compact-action" type="button" :disabled="ldapChecking" @click="guarded(probeLdap)">
            <PlugZap :size="16" />
            Проверить подключение
          </button>
        </div>
      </section>
    </div>
  </form>
</template>
