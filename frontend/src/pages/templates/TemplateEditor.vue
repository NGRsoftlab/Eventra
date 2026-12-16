<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  AlertTriangle,
  ArrowLeft,
  ChevronDown,
  ChevronUp,
  CircleHelp,
  Download,
  RefreshCcw,
  Save,
  Send,
  X,
} from "lucide-vue-next";
import AppComboBox from "../../shared/ui/AppComboBox.vue";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import SourceTargetForm from "../../shared/ui/SourceTargetForm.vue";
import { useAppStore } from "../../app/state/store";
import {
  buildGeneratorConfig,
  generatorIssues,
  type GeneratorJobFormState,
} from "../../app/state/lib/generator-config";
import { previewGenerator, saveTemplate, sendGeneratorEvents } from "../../shared/api/client";
import { previewTemplate, templatePCAP } from "../../shared/api/templates";
import { readSessionHeader, writeSessionHeader, type SessionHeaderKey } from "./session-header";
import {
  SESSION_APP_HINT,
  SESSION_DIALECT_KEYS,
  SESSION_EXAMPLE,
  SESSION_FIELD_HINTS,
  SESSION_KEY_REFERENCE,
  SESSION_PROTO_HINT,
  SESSION_REPLICAS,
} from "./session-syntax";
import { combineCompletionSources, sessionCompletionSource } from "./session-completion";
import { getLoadJobExecutors, type LoadJobExecutorOption } from "../../shared/api/load-jobs";
import { ApiError } from "../../shared/api/http";
import {
  knownPlaceholderNames,
  placeholderCompletion,
  placeholderDecorations,
  placeholderTheme,
  summarizeMissingTokens,
  unknownPlaceholders,
} from "../../shared/ui/placeholder-syntax";

const {
  placeholders,
  templateGroups,
  templateKind,
  templateSource: source,
  editingTemplate,
  templateDraft,
  templateExecutorHostID: executorHostID,
  closeTemplateEditor,
  formatBytes,
  utf8Bytes,
  editorLanguage,
  showToast,
  guarded,
  refreshAll,
} = useAppStore();

const MAX_REPEAT = 20;

type SendResult = {
  ok: boolean;
  title: string;
  detail: string;
  code: string;
  ms: number;
  at: string;
};

// Обёртка задачи нужна только чтобы собрать конфиг источника: пробная отправка
// не читает ни длительность, ни расписание, ни SLA.
const jobForm: GeneratorJobFormState = {
  duration: "",
  duration_forever: true,
  limit_mode: "duration",
  max_events: 0,
  placeholder_cache_enabled: false,
  placeholder_cache_pool_size: 50,
  sla_enabled: false,
  sla_min_throughput_pct: 0,
  sla_max_error_rate_pct: 0,
  sla_max_drop_rate_pct: 0,
  schedule_enabled: false,
  schedule_windows: [],
};

const executorOptions = ref<LoadJobExecutorOption[]>([]);
const repeat = ref(1);
const placeholderFilter = ref("");
const placeholderCategory = ref("all");
const sendOpen = ref(false);
const saveOpen = ref(false);
const saveForm = reactive({ name: "", group: "", description: "" });
const preview = ref("");
const previewError = ref("");
const previewing = ref(false);
const sending = ref(false);
const result = ref<SendResult | null>(null);
const bodyEditor = ref<{ insertText: (text: string) => void } | null>(null);
const downloading = ref(false);
const sessionOpen = ref(true);
const syntaxOpen = ref(false);
const sendDialog = ref<HTMLElement | null>(null);
const saveDialog = ref<HTMLElement | null>(null);
const syntaxDialog = ref<HTMLElement | null>(null);
useModalDialog(sendDialog, () => (sendOpen.value = false));
useModalDialog(saveDialog, () => (saveOpen.value = false));
useModalDialog(syntaxDialog, () => (syntaxOpen.value = false));

const isTraffic = computed(() => (editingTemplate.value?.kind || templateKind.value) === "traffic");
const sessionHeader = computed(() => readSessionHeader(source.template_body));
const sessionProtoOptions = [
  { value: "", label: "по диалекту" },
  { value: "tcp", label: "tcp" },
  { value: "udp", label: "udp" },
];
const sessionAppOptions = [
  { value: "", label: "как в сценарии" },
  ...[
    "http",
    "raw",
    "smtp",
    "dns",
    "tls",
    "ssh",
    "snmp",
    "radius",
    "dhcp",
    "quic",
    "mqtt",
    "tftp",
    "ftp",
    "sip",
    "imap",
    "pop3",
    "http2",
    "ldap",
    "krb5",
    "smb2",
    "rdp",
    "dcerpc",
    "nfs",
    "ikev2",
  ].map((value) => ({
    value,
    label: value,
  })),
];
const sessionFields = SESSION_FIELD_HINTS;

function setSessionHeader(key: SessionHeaderKey, value: unknown) {
  source.template_body = writeSessionHeader(source.template_body, key, String(value ?? ""));
}

const protocol = computed(() => source.protocol.toLowerCase());
const config = computed(() => buildGeneratorConfig(jobForm, [source], { relaxed: true }));
const bodyBytes = computed(() => utf8Bytes(source.template_body));
const previewBytes = computed(() => utf8Bytes(preview.value));
const hasBody = computed(() => Boolean(source.template_body.trim()));

const knownNames = computed(() => knownPlaceholderNames(placeholders.value));
const missingTokens = computed(() => unknownPlaceholders(source.template_body, knownNames.value));
const missingSummary = computed(() => summarizeMissingTokens(missingTokens.value));

// Стабильные ссылки: и подсказка, и декорации читают каталог в момент вызова,
// поэтому редактор не пересобирается при обновлении списка плейсхолдеров.
const completionSource = computed(() =>
  isTraffic.value
    ? combineCompletionSources(
        sessionCompletionSource,
        placeholderCompletion(() => placeholders.value)
      )
    : placeholderCompletion(() => placeholders.value)
);
const editorExtensions = [placeholderTheme, placeholderDecorations(() => knownNames.value)];

const executorSelectOptions = computed(() => [
  { value: "0", label: "Встроенный" },
  ...executorOptions.value.map((item) => ({
    value: String(item.id),
    label: item.available ? item.name : `${item.name} (недоступен)`,
  })),
]);
const templateGroupOptions = computed(() => templateGroups.value.filter((group) => group !== "all"));

const placeholderCategoryOptions = computed(() => [
  { value: "all", label: "Все" },
  ...Array.from(new Set(placeholders.value.map((item) => item.category)))
    .sort()
    .map((category) => ({ value: category, label: category })),
]);

const visiblePlaceholders = computed(() => {
  const query = placeholderFilter.value.trim().toLowerCase();
  return placeholders.value.filter((item) => {
    if (placeholderCategory.value !== "all" && item.category !== placeholderCategory.value) return false;
    if (!query) return true;
    return item.name.toLowerCase().includes(query) || item.description.toLowerCase().includes(query);
  });
});

// Замечания про имя, длительность и выбор события к шаблону не относятся: здесь
// проверяется только адресат пробной отправки.
const sendIssues = computed(() =>
  generatorIssues({ ...jobForm, name: "template-editor" }, [source]).filter(
    (issue) => issue.field !== "name" && issue.field !== "duration" && issue.field !== "template_group"
  )
);
const canSend = computed(() => hasBody.value && sendIssues.value.length === 0 && !sending.value);

function insertToken(token: string) {
  if (!bodyEditor.value) {
    source.template_body += token;
    return;
  }
  bodyEditor.value.insertText(token);
}

let previewTimer: ReturnType<typeof setTimeout> | null = null;

async function renderPreview() {
  if (!hasBody.value) {
    preview.value = "";
    previewError.value = "";
    return;
  }
  previewing.value = true;
  try {
    if (isTraffic.value) {
      preview.value = (await previewTemplate({ body: source.template_body, json: false })).rendered;
    } else {
      const response = await previewGenerator(config.value, 1);
      preview.value = response.items[0]?.payload || "";
    }
    previewError.value = "";
  } catch (err) {
    preview.value = "";
    previewError.value = err instanceof Error ? err.message : String(err);
  } finally {
    previewing.value = false;
  }
}

function schedulePreview() {
  if (previewTimer) clearTimeout(previewTimer);
  previewTimer = setTimeout(() => void renderPreview(), 400);
}

async function downloadPCAP() {
  if (!hasBody.value) {
    showToast("Тело сессии пустое", "error");
    return;
  }
  downloading.value = true;
  try {
    const blob = await templatePCAP(source.template_body);
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${(editingTemplate.value?.name || templateDraft.value?.name || "template").replace(/[^\p{L}\p{N}._-]+/gu, "_")}.pcap`;
    link.click();
    URL.revokeObjectURL(url);
  } finally {
    downloading.value = false;
  }
}

function openSendDialog() {
  if (!hasBody.value) {
    showToast("Тело события пустое", "error");
    return;
  }
  sendOpen.value = true;
  void refreshExecutors();
}

async function send() {
  if (!canSend.value) return;
  const count = Math.min(MAX_REPEAT, Math.max(1, Number(repeat.value) || 1));
  const started = performance.now();
  sending.value = true;
  result.value = null;
  try {
    const response = await sendGeneratorEvents(config.value, 0, count, templateName.value, executorHostID.value);
    result.value = {
      ok: true,
      title: response.sent > 1 ? `Отправлено событий: ${response.sent}` : "Событие отправлено",
      detail: `${protocol.value}/${source.transport} → ${source.receiver_host}:${source.receiver_port}`,
      code: "",
      ms: Math.round(performance.now() - started),
      at: new Date().toLocaleTimeString("ru-RU"),
    };
  } catch (err) {
    const apiError = err instanceof ApiError ? err : null;
    result.value = {
      ok: false,
      title: "Отправка не удалась",
      detail: err instanceof Error ? err.message : String(err),
      code: apiError ? `${apiError.status}${apiError.code ? ` · ${apiError.code}` : ""}` : "",
      ms: Math.round(performance.now() - started),
      at: new Date().toLocaleTimeString("ru-RU"),
    };
  } finally {
    sending.value = false;
  }
}

const templateName = computed(() => editingTemplate.value?.name || "template-editor");

function openSaveDialog() {
  if (!hasBody.value) {
    showToast("Тело события пустое", "error");
    return;
  }
  const editing = editingTemplate.value;
  const draft = editing ? null : templateDraft.value;
  saveForm.name = editing?.name || draft?.name || "";
  saveForm.group = editing?.group || draft?.group || "";
  saveForm.description = editing?.description || draft?.description || "";
  saveOpen.value = true;
}

function detachTemplate() {
  editingTemplate.value = null;
}

async function persist() {
  const name = saveForm.name.trim();
  const group = saveForm.group.trim();
  if (!name || !group) {
    showToast("Укажите имя и группу событий", "error");
    return;
  }
  const editing = editingTemplate.value;
  const saved = (
    await saveTemplate({
      id: editing?.id || 0,
      name,
      group,
      kind: editing?.kind || templateKind.value,
      description: saveForm.description.trim(),
      body: source.template_body,
    })
  ).item;
  saveOpen.value = false;
  editingTemplate.value = saved;
  templateDraft.value = null;
  await refreshAll();
  showToast(editing ? `Шаблон "${saved.name}" сохранен` : `Шаблон "${saved.name}" создан`, "success");
}

async function refreshExecutors() {
  try {
    executorOptions.value = (await getLoadJobExecutors()).items;
  } catch {
    executorOptions.value = [];
  }
}

watch(config, schedulePreview, { deep: true });

onMounted(() => {
  void renderPreview();
});

onBeforeUnmount(() => {
  if (previewTimer) clearTimeout(previewTimer);
});
</script>
<template>
  <section class="tpl-editor page-fill fill-stack">
    <div class="tpl-editor-bar">
      <button class="text-button" type="button" @click="closeTemplateEditor"><ArrowLeft :size="15" /> Назад</button>
      <div class="tpl-editor-title">
        <strong>{{ editingTemplate ? "Шаблон" : "Новый шаблон" }}</strong>
        <AppTooltip v-if="editingTemplate" text="Открепить: тело останется, а сохранение создаст новый шаблон">
          <button class="tpl-template-badge" type="button" @click="detachTemplate">
            <span class="tpl-template-badge-name">{{ editingTemplate.name }}</span>
            <X :size="13" />
          </button>
        </AppTooltip>
        <AppTooltip v-else-if="templateDraft" text="Копия: сохранение заведет новый шаблон">
          <span class="tpl-template-badge tpl-draft-badge">
            <span class="tpl-template-badge-name">{{ templateDraft.name }}</span>
          </span>
        </AppTooltip>
      </div>
      <div class="tpl-editor-actions">
        <button
          v-if="isTraffic"
          class="text-button"
          type="button"
          :disabled="downloading"
          @click="guarded(downloadPCAP)"
        >
          <Download :size="15" /> {{ downloading ? "Сборка…" : "Скачать PCAP" }}
        </button>
        <button v-else class="text-button" type="button" @click="openSendDialog">
          <Send :size="15" /> Отправить событие
        </button>
        <button class="primary-button" type="button" @click="openSaveDialog"><Save :size="16" /> Сохранить</button>
      </div>
    </div>

    <div class="tpl-editor-layout fill-layout">
      <div class="tpl-body-panel">
        <div class="tpl-panel-head">
          <strong>{{ isTraffic ? "Сессия" : "Тело события" }}</strong>
          <div class="tpl-panel-head-actions">
            <span class="tpl-meta">{{ formatBytes(bodyBytes) }}</span>
            <template v-if="isTraffic">
              <button class="text-button tpl-syntax-trigger" type="button" @click="syntaxOpen = true">
                <CircleHelp :size="13" /> Синтаксис
              </button>
              <AppTooltip :text="sessionOpen ? 'Свернуть заголовок L2-L4' : 'Развернуть заголовок L2-L4'">
                <button
                  class="tpl-session-toggle"
                  type="button"
                  :aria-label="sessionOpen ? 'Свернуть заголовок сессии' : 'Развернуть заголовок сессии'"
                  @click="sessionOpen = !sessionOpen"
                >
                  <ChevronUp v-if="sessionOpen" :size="14" />
                  <ChevronDown v-else :size="14" />
                </button>
              </AppTooltip>
            </template>
          </div>
        </div>
        <div v-if="isTraffic && sessionOpen" class="tpl-session-grid">
          <label class="tpl-field">
            <span>
              <AppTooltip :text="SESSION_PROTO_HINT" placement="bottom">
                <span class="tpl-field-label">L4 <CircleHelp :size="11" /></span>
              </AppTooltip>
            </span>
            <AppSelect
              :model-value="sessionHeader.proto"
              :options="sessionProtoOptions"
              aria-label="Протокол L4"
              @update:model-value="setSessionHeader('proto', $event)"
            />
          </label>
          <label class="tpl-field">
            <span>
              <AppTooltip :text="SESSION_APP_HINT" placement="bottom">
                <span class="tpl-field-label">Диалект <CircleHelp :size="11" /></span>
              </AppTooltip>
            </span>
            <AppSelect
              :model-value="sessionHeader.app"
              :options="sessionAppOptions"
              aria-label="Диалект"
              @update:model-value="setSessionHeader('app', $event)"
            />
          </label>
          <label v-for="field in sessionFields" :key="field.key" class="tpl-field">
            <span>
              <AppTooltip :text="field.hint" placement="bottom">
                <span class="tpl-field-label">{{ field.label }} <CircleHelp :size="11" /></span>
              </AppTooltip>
            </span>
            <input
              class="mono"
              :value="sessionHeader[field.key]"
              :placeholder="field.placeholder"
              spellcheck="false"
              @change="setSessionHeader(field.key, ($event.target as HTMLInputElement).value)"
            />
          </label>
        </div>
        <CodeEditor
          ref="bodyEditor"
          v-model="source.template_body"
          class="tpl-body-editor"
          :language="editorLanguage(source.template_body)"
          :completion-source="completionSource"
          :extra-extensions="editorExtensions"
          min-height="320px"
          :placeholder="
            isTraffic
              ? 'Строки @ключ: значение, затем реплики >>> (клиент) и <<< (сервер)'
              : 'Событие с плейсхолдерами: {timestamp} {source_ip} {full_name}'
          "
        />
        <p v-if="missingTokens.length" class="tpl-warning">
          <AlertTriangle :size="14" />
          <span>
            Нет в каталоге: <span class="mono">{{ missingSummary.inline }}</span>
            <AppTooltip v-if="missingSummary.rest" :text="missingSummary.tooltip">
              <span class="tpl-warning-more" tabindex="0">и ещё {{ missingSummary.rest }}</span>
            </AppTooltip>
            — генератор подставит сам текст токена.
          </span>
        </p>
      </div>

      <div class="tpl-render-panel">
        <div class="tpl-panel-head">
          <strong>Рендер</strong>
          <div class="tpl-panel-head-actions">
            <span class="tpl-meta">{{ previewing ? "обновление…" : formatBytes(previewBytes) }}</span>
            <button class="icon-button" type="button" aria-label="Обновить рендер" @click="renderPreview">
              <RefreshCcw :size="15" />
            </button>
          </div>
        </div>
        <pre class="tpl-preview">{{ previewError || preview || "Напиши событие — рендер появится здесь." }}</pre>
      </div>

      <div class="tpl-placeholder-panel">
        <div class="tpl-panel-head">
          <strong>Плейсхолдеры</strong>
          <span class="tpl-meta">{{ visiblePlaceholders.length }}</span>
        </div>
        <div class="tpl-placeholder-filters">
          <AppSelect
            v-model="placeholderCategory"
            :options="placeholderCategoryOptions"
            aria-label="Категория плейсхолдеров"
          />
          <input v-model="placeholderFilter" placeholder="Поиск" aria-label="Поиск плейсхолдеров" />
        </div>
        <div class="tpl-placeholder-list">
          <button
            v-for="item in visiblePlaceholders"
            :key="item.name"
            class="placeholder-insert"
            type="button"
            @click="insertToken(item.token)"
          >
            <AppTooltip :text="item.description" placement="bottom">
              <span class="mono placeholder-token">{{ item.token }}</span>
              <small>{{ item.example }}</small>
            </AppTooltip>
          </button>
        </div>
      </div>
    </div>

    <Transition name="app-modal">
      <div v-if="sendOpen" class="modal-backdrop">
        <form
          ref="sendDialog"
          class="orchestration-config-dialog tpl-send-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="template-send-title"
          @submit.prevent="send"
        >
          <div class="preview-dialog-head">
            <h2 id="template-send-title">Пробная отправка</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="sendOpen = false">
              <X :size="16" />
            </button>
          </div>

          <SourceTargetForm :source="source">
            <template #conn-extra>
              <label class="tpl-field">
                <span>Executor</span>
                <AppSelect
                  :model-value="String(executorHostID)"
                  :options="executorSelectOptions"
                  aria-label="Executor"
                  @change="executorHostID = Number($event) || 0"
                />
              </label>
              <label class="tpl-field">
                <span>Событий</span>
                <input v-model.number="repeat" type="number" min="1" :max="MAX_REPEAT" aria-label="Сколько событий" />
              </label>
            </template>
          </SourceTargetForm>

          <ul v-if="sendIssues.length" class="tpl-issues">
            <li v-for="issue in sendIssues" :key="`${issue.field}-${issue.message}`">{{ issue.message }}</li>
          </ul>

          <div v-if="result" class="tpl-response" :class="result.ok ? 'ok' : 'failed'">
            <div class="tpl-response-head">
              <strong>{{ result.title }}</strong>
              <span class="tpl-meta">{{ result.at }} · {{ result.ms }} мс</span>
            </div>
            <p class="tpl-response-detail">
              <span v-if="result.code" class="mono tpl-response-code">{{ result.code }}</span>
              {{ result.detail }}
            </p>
          </div>

          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="sendOpen = false">Закрыть</button>
            <button class="primary-button" type="submit" :disabled="!canSend">
              <Send :size="16" /> {{ sending ? "Отправка…" : "Отправить" }}
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="saveOpen" class="modal-backdrop">
        <form
          ref="saveDialog"
          class="orchestration-config-dialog tpl-save-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="template-save-title"
          @submit.prevent="guarded(persist)"
        >
          <div class="preview-dialog-head">
            <h2 id="template-save-title">{{ editingTemplate ? "Сохранить шаблон" : "Новый шаблон" }}</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="saveOpen = false">
              <X :size="16" />
            </button>
          </div>
          <div class="tpl-save-dialog-body">
            <label>
              <span>Имя</span>
              <input v-model="saveForm.name" required autofocus spellcheck="false" />
            </label>
            <label>
              <span>{{ isTraffic ? "Группа" : "Группа событий" }}</span>
              <AppComboBox
                v-model="saveForm.group"
                :options="templateGroupOptions"
                placeholder="Выбрать или ввести новую"
                :aria-label="isTraffic ? 'Группа' : 'Группа событий'"
              />
            </label>
            <label>
              <span>Описание</span>
              <input
                v-model="saveForm.description"
                :maxlength="500"
                :placeholder="isTraffic ? 'Чем эта сессия отличается' : 'Чем это событие отличается'"
              />
            </label>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="saveOpen = false">Отмена</button>
            <button class="primary-button" type="submit">Сохранить</button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="syntaxOpen" class="modal-backdrop">
        <div
          ref="syntaxDialog"
          class="tpl-syntax-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="template-syntax-title"
        >
          <div class="preview-dialog-head">
            <h2 id="template-syntax-title">Как писать сессию</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="syntaxOpen = false"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="tpl-syntax-body">
            <p class="tpl-hint">
              Строки <span class="mono">@ключ: значение</span> идут подряд с первой строки, конверт кончается на первой
              строке без <span class="mono">@</span>. Дальше реплики <span class="mono">&gt;&gt;&gt;</span> и
              <span class="mono">&lt;&lt;&lt;</span>. Поля над телом пишут эти же строки: пустое поле строку убирает, а
              значение подставит генератор.
            </p>
            <table class="tpl-syntax-table">
              <thead>
                <tr>
                  <th>Ключ</th>
                  <th>Значение</th>
                  <th>Если не задан</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="row in SESSION_KEY_REFERENCE" :key="row.key">
                  <td class="mono">{{ row.key }}</td>
                  <td>{{ row.value }}</td>
                  <td class="tpl-meta">{{ row.fallback }}</td>
                </tr>
              </tbody>
            </table>
            <h3>Ключи диалектов</h3>
            <table class="tpl-syntax-table">
              <tbody>
                <tr v-for="row in SESSION_DIALECT_KEYS" :key="row.dialect">
                  <td class="mono tpl-nowrap">@app: {{ row.dialect }}</td>
                  <td>{{ row.keys }}</td>
                </tr>
              </tbody>
            </table>
            <h3>Реплики</h3>
            <table class="tpl-syntax-table">
              <tbody>
                <tr v-for="row in SESSION_REPLICAS" :key="row.marker">
                  <td class="mono tpl-nowrap">{{ row.marker }}</td>
                  <td>{{ row.text }}</td>
                </tr>
              </tbody>
            </table>
            <p class="tpl-hint">
              Реплики понимает только <span class="mono">@app: raw</span>: <span class="mono">http</span>,
              <span class="mono">smtp</span>, <span class="mono">dns</span> и <span class="mono">tls</span> строят обмен
              сами, в теле у них полезная нагрузка. Опечатка в ключе и текст до первого маркера — ошибка события.
            </p>
            <h3>Пример</h3>
            <pre class="tpl-syntax-example">{{ SESSION_EXAMPLE }}</pre>
          </div>
        </div>
      </div>
    </Transition>
  </section>
</template>
