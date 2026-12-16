<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from "vue";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  CircleHelp,
  Copy,
  Download,
  Eye,
  FileUp,
  Play,
  Plus,
  Save,
  Settings2,
  Trash2,
  X,
} from "lucide-vue-next";
import AppComboBox from "../../shared/ui/AppComboBox.vue";
import AppSelect, { type AppSelectValue } from "../../shared/ui/AppSelect.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import SourceTargetForm from "../../shared/ui/SourceTargetForm.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import {
  knownPlaceholderNames,
  placeholderCompletion,
  placeholderDecorations,
  placeholderTheme,
  summarizeMissingTokens,
  unknownPlaceholders,
  type PlaceholderHint,
} from "../../shared/ui/placeholder-syntax";
import { useAppStore } from "../../app/state/store";
import { plural } from "../../app/state/lib/format";
import {
  getCorrelationScenario,
  previewCorrelationScenario,
  saveCorrelationScenario,
  startCorrelationRun,
  trafficScenarioPCAP,
} from "../../shared/api/correlation";
import { getLoadJobExecutors, type LoadJobExecutorOption } from "../../shared/api/load-jobs";
import { getTemplate } from "../../shared/api/templates";
import type { CorrelationKind, CorrelationPreview, CorrelationScenario } from "../../shared/api/types";
import {
  CORRELATION_PROTOCOLS,
  MAX_STEPS,
  SYSTEM_VARIABLES,
  copyName,
  defaultTarget,
  emptyForm,
  formFromScenario,
  formatDuration,
  highlightSegments,
  isTrafficSampleStep,
  newStep,
  newVariable,
  scenarioPayload,
  scenarioTotals,
  targetIssues as collectTargetIssues,
  type StepForm,
  type StepKind,
} from "./scenario-form";
import RunsDialog from "./RunsDialog.vue";
import PcapImportDialog from "../traffic/PcapImportDialog.vue";
import { flowLabel, flowPauses, type PcapImportSelection } from "../traffic/pcap-import";
import { combineCompletionSources, sessionCompletionSource } from "../templates/session-completion";

const props = defineProps<{
  scenarioId: number | null;
  copy?: boolean;
  takenNames?: string[];
  kind?: CorrelationKind;
}>();
const emit = defineEmits<{ close: [saved: CorrelationScenario | null] }>();

const { templatesOfKind, placeholders, editorLanguage, showToast, guarded, requestConfirm } = useAppStore();

const form = reactive(emptyForm(props.kind));
const target = reactive(defaultTarget(props.kind));
const isTraffic = computed(() => form.kind === "traffic");
const downloading = ref(false);
const wireDialectPorts: Record<string, number> = {
  http: 80,
  raw: 80,
  smtp: 25,
  dns: 53,
  tls: 443,
  ssh: 22,
  snmp: 161,
  radius: 1812,
  dhcp: 67,
  quic: 443,
  mqtt: 1883,
  tftp: 69,
  ftp: 21,
  sip: 5060,
  imap: 143,
  pop3: 110,
  http2: 80,
  ldap: 389,
  krb5: 88,
  smb2: 445,
  rdp: 3389,
  dcerpc: 135,
  nfs: 2049,
  ikev2: 500,
};
const wireDialectOptions = Object.keys(wireDialectPorts).map((value) => ({ value, label: value }));
function changeWireDialect(value: AppSelectValue) {
  const dialect = String(value);
  if (Number(target.receiver_port) === wireDialectPorts[target.wire_dialect || "http"]) {
    target.receiver_port = wireDialectPorts[dialect] ?? 80;
  }
  target.wire_dialect = dialect;
}
const loaded = ref(props.scenarioId === null);
const saving = ref(false);
const baseline = ref("");
const targetOpen = ref(false);
const previewOpen = ref(false);
const previewing = ref(false);
const preview = ref<CorrelationPreview | null>(null);
const executors = ref<LoadJobExecutorOption[]>([]);
const starting = ref(false);
const runsFor = ref<{ id: number; name: string; expected: string; runId: string | null } | null>(null);
const lastSaved = ref<CorrelationScenario | null>(null);
const targetDialog = ref<HTMLElement | null>(null);
const previewDialog = ref<HTMLElement | null>(null);

useModalDialog(targetDialog, () => (targetOpen.value = false));
useModalDialog(previewDialog, () => (previewOpen.value = false));

const kindOptions: { value: StepKind; label: string }[] = [
  { value: "template", label: "Шаблон" },
  { value: "group", label: "Группа" },
  { value: "body", label: "Своё событие" },
];

const templates = computed(() => templatesOfKind(isTraffic.value ? "traffic" : "event"));
const templateNames = computed(() => templates.value.map((item) => item.name));
const groupNames = computed(() =>
  Array.from(new Set(templates.value.map((item) => item.group).filter(Boolean))).sort()
);
const executorOptions = computed(() => {
  const external = executors.value
    .filter((item) => !isTraffic.value || (item.wire_interfaces || []).length > 0 || item.id === form.executor_host_id)
    .map((item) => ({
      value: String(item.id),
      label: item.available ? item.name : `${item.name} (недоступен)`,
    }));
  return isTraffic.value ? external : [{ value: "0", label: "Встроенный" }, ...external];
});
const wireInterfaceOptions = computed(() => {
  const names = executors.value.find((item) => item.id === form.executor_host_id)?.wire_interfaces || [];
  const options = names.map((name) => ({ value: name, label: name }));
  if (target.wire_interface && !names.includes(target.wire_interface))
    options.unshift({ value: target.wire_interface, label: `${target.wire_interface} (не разрешена на генераторе)` });
  return options;
});

function optionalNumber(event: Event) {
  return Number((event.target as HTMLInputElement).value) || 0;
}

function selectExecutor(value: unknown) {
  form.executor_host_id = Number(value) || 0;
  if (!isTraffic.value) return;
  const names = executors.value.find((item) => item.id === form.executor_host_id)?.wire_interfaces || [];
  if (!names.includes(target.wire_interface)) target.wire_interface = names[0] || "";
}

const variableHints = computed<PlaceholderHint[]>(() => [
  ...form.variables
    .filter((variable) => variable.name.trim())
    .map((variable) => ({
      token: `{${variable.name.trim()}}`,
      name: variable.name.trim(),
      description: "Переменная сценария: одно значение на весь повтор.",
      example: variable.values.split("\n")[0] || "",
    })),
  ...SYSTEM_VARIABLES,
]);
const hints = computed<PlaceholderHint[]>(() => [...variableHints.value, ...placeholders.value]);
const knownNames = computed(() => knownPlaceholderNames(hints.value));
const placeholderSource = placeholderCompletion(() => hints.value);
// В шагах трафика к подсказкам плейсхолдеров добавляем синтаксис сессий:
// @ключи конверта, ключи диалектов и маркеры реплик.
const completionSource = computed(() =>
  isTraffic.value ? combineCompletionSources(sessionCompletionSource, placeholderSource) : placeholderSource
);
const editorExtensions = [placeholderTheme, placeholderDecorations(() => knownNames.value)];

const totals = computed(() => scenarioTotals(form));
const targetIssues = computed(() => collectTargetIssues(target));
const targetSummary = computed(() => {
  const protocol = target.protocol;
  if (protocol === "wire")
    return `${target.wire_dialect || "http"} ${target.wire_interface || "?"} → ${target.receiver_host || "?"}:${target.receiver_port}`;
  if (protocol === "jdbc") return `jdbc → ${target.jdbc_host || "?"}:${target.jdbc_port}`;
  if (protocol === "kafka") return `kafka → ${target.kafka_broker || "?"} / ${target.kafka_topic || "?"}`;
  if (protocol === "http")
    return `${target.http_scheme}://${target.receiver_host || "?"}:${target.receiver_port}${target.http_path}`;
  return `${protocol}/${target.transport} → ${target.receiver_host || "?"}:${target.receiver_port}`;
});
const executorLabel = computed(
  () =>
    executorOptions.value.find((option) => option.value === String(form.executor_host_id))?.label ||
    (isTraffic.value ? "не выбран" : "Встроенный")
);

function stepMissingTokens(step: StepForm) {
  return unknownPlaceholders(step.body, knownNames.value);
}

function missingSummary(step: StepForm) {
  return summarizeMissingTokens(stepMissingTokens(step));
}

function addStep() {
  const last = form.steps[form.steps.length - 1];
  form.steps.push(newStep({ kind: last?.kind || "template", interval_s: last?.interval_s ?? 0.1 }));
}

const pcapOpen = ref(false);
const replacesSample = computed(() => form.steps.length === 1 && isTrafficSampleStep(form.steps[0]));
const pcapLimit = computed(() => MAX_STEPS - form.steps.length + (replacesSample.value ? 1 : 0));

function importPCAP(selection: PcapImportSelection) {
  const pauses = flowPauses(selection.flows);
  const steps = selection.flows.map((flow, index) =>
    newStep({
      kind: "body",
      name: flowLabel(flow),
      body: flow.body,
      delay_after_s: selection.keepPauses ? pauses[index] : 0,
    })
  );
  form.steps.splice(replacesSample.value ? 0 : form.steps.length, replacesSample.value ? 1 : 0, ...steps);
  pcapOpen.value = false;
  showToast(`Из ${selection.fileName} добавлено шагов: ${steps.length}`, "success");
}

function moveStep(index: number, delta: number) {
  const next = index + delta;
  if (next < 0 || next >= form.steps.length) return;
  const [step] = form.steps.splice(index, 1);
  form.steps.splice(next, 0, step);
}

function removeStep(index: number) {
  if (form.steps.length <= 1) return;
  const step = form.steps[index];
  const drop = async () => {
    const at = form.steps.indexOf(step);
    if (at >= 0 && form.steps.length > 1) form.steps.splice(at, 1);
  };
  if (!step.body.trim() && !step.overrides.trim() && !step.name.trim()) {
    void drop();
    return;
  }
  const title = step.name.trim() ? `«${step.name.trim()}»` : `${index + 1}`;
  requestConfirm({
    title: `Удалить шаг ${title}?`,
    message: "Название, тело события и переопределения шага пропадут из формы.",
    confirmLabel: "Удалить шаг",
    danger: true,
    action: drop,
  });
}

function addVariable() {
  form.variables.push(newVariable());
}

function removeVariable(index: number) {
  const variable = form.variables[index];
  const drop = async () => {
    const at = form.variables.indexOf(variable);
    if (at >= 0) form.variables.splice(at, 1);
  };
  if (!variable.name.trim() && !variable.values.trim()) {
    void drop();
    return;
  }
  requestConfirm({
    title: variable.name.trim() ? `Удалить переменную «${variable.name.trim()}»?` : "Удалить переменную?",
    message: "Имя и значения переменной пропадут из формы.",
    confirmLabel: "Удалить переменную",
    danger: true,
    action: drop,
  });
}

async function copyTemplateBody(step: StepForm) {
  const summary = templates.value.find((item) => item.name === step.template.trim());
  if (!summary) {
    showToast(`Шаблон «${step.template}» не найден: выберите другой в списке`, "error");
    return;
  }
  const record = (await getTemplate(summary.id)).item;
  step.body = record.body;
  step.kind = "body";
  if (!step.name.trim()) step.name = record.name;
}

function snapshot() {
  return JSON.stringify({ form, target });
}

const dirty = computed(() => loaded.value && snapshot() !== baseline.value);

function attemptClose() {
  if (!dirty.value) {
    emit("close", lastSaved.value);
    return;
  }
  requestConfirm({
    title: "Несохранённые изменения",
    message: "Изменения сценария не сохранены. Выйти без сохранения?",
    confirmLabel: "Выйти",
    danger: true,
    action: async () => emit("close", lastSaved.value),
  });
}

function warnBeforeUnload(event: BeforeUnloadEvent) {
  if (!dirty.value) return;
  event.preventDefault();
  event.returnValue = "";
}

async function save() {
  saving.value = true;
  try {
    const response = await saveCorrelationScenario(form.id, scenarioPayload(form, target));
    form.id = response.item.id;
    baseline.value = snapshot();
    lastSaved.value = response.item;
    return response.item;
  } finally {
    saving.value = false;
  }
}

async function persist() {
  if (saving.value) return;
  const item = await save();
  showToast(`Сценарий «${item.name}» сохранён`, "success");
  emit("close", item);
}

async function runNow() {
  if (saving.value || starting.value) return;
  starting.value = true;
  try {
    const item = dirty.value || !form.id ? await save() : null;
    const id = item?.id ?? form.id!;
    const started = (await startCorrelationRun(id)).run;
    showToast(
      `Сценарий «${form.name}» запущен: ${
        isTraffic.value
          ? plural(started.total_events, "сессия", "сессии", "сессий")
          : plural(started.total_events, "событие", "события", "событий")
      }`,
      "success"
    );
    runsFor.value = { id, name: form.name, expected: form.expected, runId: started.id };
  } finally {
    starting.value = false;
  }
}

async function renderPreview() {
  previewing.value = true;
  try {
    preview.value = await previewCorrelationScenario(scenarioPayload(form, target));
    previewOpen.value = true;
  } finally {
    previewing.value = false;
  }
}

async function downloadPCAP() {
  downloading.value = true;
  try {
    const blob = await trafficScenarioPCAP(scenarioPayload(form, target));
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${(form.name.trim() || "traffic").replace(/[^\p{L}\p{N}._-]+/gu, "_")}.pcap`;
    link.click();
    URL.revokeObjectURL(url);
  } finally {
    downloading.value = false;
  }
}

function eventSegments(body: string) {
  return highlightSegments(body, preview.value?.values || []);
}

async function load() {
  try {
    executors.value = (await getLoadJobExecutors()).items;
  } catch {
    executors.value = [];
  }
  if (props.scenarioId === null) {
    if (isTraffic.value && !form.executor_host_id && executorOptions.value.length)
      selectExecutor(executorOptions.value[0].value);
    return;
  }
  const response = await getCorrelationScenario(props.scenarioId);
  const next = formFromScenario(response.item);
  Object.assign(form, next.form);
  Object.assign(target, next.target);
  if (props.copy) {
    form.id = null;
    form.name = copyName(next.form.name, props.takenNames || []);
  }
  loaded.value = true;
}

onMounted(() => {
  window.addEventListener("beforeunload", warnBeforeUnload);
  guarded(async () => {
    await load();
    baseline.value = snapshot();
  });
});

onBeforeUnmount(() => window.removeEventListener("beforeunload", warnBeforeUnload));
</script>

<template>
  <section class="corr-editor">
    <form class="editor-panel" @submit.prevent="guarded(persist)">
      <div class="template-edit-control-row">
        <button class="text-button" type="button" @click="attemptClose"><ArrowLeft :size="15" /> Назад</button>
        <div class="panel-actions">
          <span class="corr-totals">
            {{
              isTraffic
                ? plural(totals.events, "сессия", "сессии", "сессий")
                : plural(totals.events, "событие", "события", "событий")
            }}
            ·
            {{ formatDuration(totals.durationMs) }}
          </span>
          <button class="text-button" type="button" :disabled="previewing || !loaded" @click="guarded(renderPreview)">
            <Eye :size="15" /> {{ previewing ? "Рендер…" : "Предпросмотр" }}
          </button>
          <AppTooltip v-if="isTraffic" text="Первый повтор кадрами: открывается в Wireshark, ничего не отправляет">
            <button class="text-button" type="button" :disabled="downloading || !loaded" @click="guarded(downloadPCAP)">
              <Download :size="15" /> {{ downloading ? "Сборка…" : "Скачать PCAP" }}
            </button>
          </AppTooltip>
          <button class="text-button" type="button" :disabled="saving || starting || !loaded" @click="guarded(runNow)">
            <Play :size="15" /> {{ dirty || !form.id ? "Сохранить и запустить" : "Запустить" }}
          </button>
          <button class="primary-button" type="submit" :disabled="saving || !loaded">
            <Save :size="16" /> {{ form.id ? "Сохранить" : "Создать" }}
          </button>
        </div>
      </div>

      <section class="corr-section">
        <div class="corr-grid">
          <label>
            Имя
            <input
              v-model="form.name"
              required
              :placeholder="isTraffic ? 'Выгрузка паспортных данных на файлообменник' : 'Подбор пароля и успешный вход'"
            />
          </label>
          <label>
            Описание
            <input v-model="form.description" placeholder="Что проверяет сценарий" />
          </label>
        </div>
        <label>
          Ожидаемый результат
          <textarea
            v-model="form.expected"
            rows="2"
            :placeholder="
              isTraffic
                ? 'Сенсор опознаёт выгрузку и отдаёт в SIEM событие с IP пользователя'
                : 'Правило «Brute force → успешный вход» создаёт инцидент по IP атакующего'
            "
          ></textarea>
        </label>
      </section>

      <section class="corr-section">
        <div class="corr-section-head">
          <h2>{{ isTraffic ? "Генератор и сервер" : "Получатель" }}</h2>
          <button class="text-button compact-action" type="button" @click="targetOpen = true">
            <Settings2 :size="14" /> Настроить
          </button>
        </div>
        <div class="corr-target-line">
          <span class="mono">{{ targetSummary }}</span>
          <span class="muted small">Генератор: {{ executorLabel }}</span>
          <span v-if="targetIssues.length" class="corr-warning small">{{ targetIssues[0].message }}</span>
        </div>
      </section>

      <section class="corr-section">
        <div class="corr-section-head">
          <h2>Переменные</h2>
          <button class="text-button compact-action" type="button" @click="addVariable">
            <Plus :size="14" /> Переменная
          </button>
        </div>
        <p class="tpl-hint">
          Значение переменной вычисляется один раз на повтор и одинаково подставляется во все события, поэтому
          {{ isTraffic ? "сенсор и SIEM видят" : "коррелятор видит" }} общий IP, пользователя или хост. Можно писать
          плейсхолдеры: <span class="mono">{public_ip}</span>, <span class="mono">CORP\{full_name}</span>. Несколько
          строк — случайный выбор одной из них. Переменная с именем системного плейсхолдера закрепляет его во всём
          сценарии. Всегда доступны <span class="mono">{run_id}</span> и <span class="mono">{iteration}</span>.
        </p>
        <div v-if="form.variables.length" class="corr-variables">
          <div v-for="(variable, index) in form.variables" :key="variable.key" class="corr-variable">
            <input v-model="variable.name" class="mono" placeholder="attacker_ip" aria-label="Имя переменной" />
            <textarea
              v-model="variable.values"
              class="mono"
              rows="1"
              spellcheck="false"
              placeholder="{public_ip}"
              aria-label="Значения переменной"
            ></textarea>
            <button class="icon-button" type="button" aria-label="Удалить переменную" @click="removeVariable(index)">
              <X :size="15" />
            </button>
          </div>
        </div>
      </section>

      <section class="corr-section">
        <div class="corr-section-head">
          <h2>Шаги</h2>
          <div class="panel-actions">
            <AppTooltip v-if="isTraffic" text="Сессии из записанного pcap или pcapng становятся шагами">
              <button
                class="text-button compact-action"
                type="button"
                :disabled="pcapLimit <= 0"
                @click="pcapOpen = true"
              >
                <FileUp :size="14" /> Из PCAP
              </button>
            </AppTooltip>
            <button class="text-button compact-action" type="button" @click="addStep"><Plus :size="14" /> Шаг</button>
          </div>
        </div>
        <ol class="corr-steps">
          <li v-for="(step, index) in form.steps" :key="step.key" class="corr-step">
            <div class="corr-step-head">
              <span class="corr-step-number">{{ index + 1 }}</span>
              <input
                v-model="step.name"
                class="corr-step-name"
                placeholder="Название шага"
                aria-label="Название шага"
              />
              <div class="corr-kind" role="group" aria-label="Источник события">
                <button
                  v-for="option in kindOptions"
                  :key="option.value"
                  class="source-tab"
                  type="button"
                  :class="{ active: step.kind === option.value }"
                  :aria-pressed="step.kind === option.value"
                  @click="step.kind = option.value"
                >
                  {{ option.label }}
                </button>
              </div>
              <div class="corr-step-actions">
                <AppTooltip text="Выше">
                  <button class="icon-button" type="button" :disabled="index === 0" @click="moveStep(index, -1)">
                    <ArrowUp :size="15" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Ниже">
                  <button
                    class="icon-button"
                    type="button"
                    :disabled="index === form.steps.length - 1"
                    @click="moveStep(index, 1)"
                  >
                    <ArrowDown :size="15" />
                  </button>
                </AppTooltip>
                <AppTooltip text="Удалить шаг">
                  <button
                    class="icon-button"
                    type="button"
                    :disabled="form.steps.length <= 1"
                    @click="removeStep(index)"
                  >
                    <Trash2 :size="15" />
                  </button>
                </AppTooltip>
              </div>
            </div>

            <div v-if="step.kind === 'template'" class="corr-step-source">
              <AppComboBox
                v-model="step.template"
                :options="templateNames"
                :allow-create="false"
                placeholder="Выберите шаблон"
                aria-label="Шаблон"
              />
              <AppTooltip text="Скопировать тело шаблона в шаг, чтобы править его здесь">
                <button
                  class="text-button compact-action"
                  type="button"
                  :disabled="!step.template.trim()"
                  @click="guarded(() => copyTemplateBody(step))"
                >
                  <Copy :size="14" /> Скопировать тело
                </button>
              </AppTooltip>
            </div>
            <div v-else-if="step.kind === 'group'" class="corr-step-source">
              <AppComboBox
                v-model="step.group"
                :options="groupNames"
                :allow-create="false"
                placeholder="Выберите группу"
                aria-label="Группа шаблонов"
              />
              <span class="muted small">на каждое событие — случайный шаблон группы</span>
            </div>
            <div v-else class="corr-step-body">
              <CodeEditor
                v-model="step.body"
                :language="editorLanguage(step.body)"
                :completion-source="completionSource"
                :extra-extensions="editorExtensions"
                min-height="90px"
                max-height="280px"
                placeholder="<13>{syslog_timestamp} {hostname} sshd: Failed password for {victim} from {attacker_ip}"
              />
              <p v-if="stepMissingTokens(step).length" class="tpl-warning">
                <span>
                  Нет в каталоге и переменных:
                  <span class="mono">{{ missingSummary(step).inline }}</span>
                  <AppTooltip v-if="missingSummary(step).rest" :text="missingSummary(step).tooltip">
                    <span class="tpl-warning-more" tabindex="0">и ещё {{ missingSummary(step).rest }}</span>
                  </AppTooltip>
                </span>
              </p>
            </div>

            <div class="corr-step-timing">
              <label>
                Событий
                <input v-model.number="step.count" type="text" inputmode="numeric" />
              </label>
              <label>
                Интервал, с
                <input v-model.number="step.interval_s" type="text" inputmode="decimal" :disabled="step.count <= 1" />
              </label>
              <label>
                Пауза после шага, с
                <input v-model.number="step.delay_after_s" type="text" inputmode="decimal" />
              </label>
              <button
                class="text-button compact-action corr-overrides-toggle"
                type="button"
                @click="step.overridesOpen = !step.overridesOpen"
              >
                {{ step.overridesOpen ? "Скрыть переопределения" : "Переопределения полей" }}
              </button>
            </div>
            <div v-if="isTraffic" class="corr-step-timing">
              <button
                class="text-button compact-action corr-overrides-toggle"
                type="button"
                @click="step.sessionOpen = !step.sessionOpen"
              >
                {{ step.sessionOpen ? "Скрыть параметры сессии" : "Параметры сессии" }}
              </button>
            </div>
            <div v-if="isTraffic && step.sessionOpen" class="corr-step-timing">
              <label>
                <span class="toggle-label-with-help">
                  Клиент
                  <AppTooltip
                    text="IP клиента, можно ip:порт и переменные: {user_ip}. Пусто — из подсетей клиентов."
                    placement="bottom"
                  >
                    <CircleHelp :size="14" />
                  </AppTooltip>
                </span>
                <input v-model="step.session_client" class="mono" placeholder="{user_ip}" />
              </label>
              <label>
                <span class="toggle-label-with-help">
                  Сервер
                  <AppTooltip text="ip:порт сервера этой сессии. Пусто — сервер сценария." placement="bottom">
                    <CircleHelp :size="14" />
                  </AppTooltip>
                </span>
                <input v-model="step.session_server" class="mono" placeholder="203.0.113.5:8080" />
              </label>
              <label>
                <span class="toggle-label-with-help">
                  VLAN
                  <AppTooltip text="Тег 802.1Q, 0…4094. Пусто — тег сценария." placement="bottom">
                    <CircleHelp :size="14" />
                  </AppTooltip>
                </span>
                <input
                  :value="step.session_vlan || ''"
                  @input="step.session_vlan = optionalNumber($event)"
                  type="text"
                  inputmode="numeric"
                  placeholder="как в сценарии"
                />
              </label>
              <label>
                <span class="toggle-label-with-help">
                  MSS
                  <AppTooltip
                    text="Размер TCP-сегмента, 64…9176 и не больше MTU карты минус 40. Пусто — MSS сценария."
                    placement="bottom"
                  >
                    <CircleHelp :size="14" />
                  </AppTooltip>
                </span>
                <input
                  :value="step.session_mss || ''"
                  @input="step.session_mss = optionalNumber($event)"
                  type="text"
                  inputmode="numeric"
                  placeholder="как в сценарии"
                />
              </label>
              <label>
                <span class="toggle-label-with-help">
                  MAC шлюза
                  <AppTooltip
                    text="MAC, который уходит в @server-mac, пока его нет в конверте. Пусто — MAC шлюза сценария."
                    placement="bottom"
                  >
                    <CircleHelp :size="14" />
                  </AppTooltip>
                </span>
                <input v-model="step.session_gateway_mac" class="mono" placeholder="как в сценарии" />
              </label>
            </div>
            <div v-if="step.overridesOpen" class="corr-step-overrides">
              <CodeEditor
                v-model="step.overrides"
                language="json"
                :completion-source="placeholderSource"
                :extra-extensions="editorExtensions"
                min-height="70px"
                max-height="220px"
                placeholder='{ "event_result": "success" }'
              />
            </div>
          </li>
        </ol>
      </section>

      <section class="corr-section">
        <div class="corr-grid corr-grid-narrow">
          <label>
            Повторов сценария
            <input v-model.number="form.iterations" type="text" inputmode="numeric" />
          </label>
          <label>
            Пауза между повторами, с
            <input
              v-model.number="form.iteration_pause_s"
              type="text"
              inputmode="decimal"
              :disabled="form.iterations <= 1"
            />
          </label>
        </div>
      </section>
    </form>

    <Transition name="app-modal">
      <div v-if="targetOpen" class="modal-backdrop">
        <div
          ref="targetDialog"
          class="orchestration-config-dialog tpl-send-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="corr-target-title"
        >
          <div class="preview-dialog-head">
            <h2 id="corr-target-title">{{ isTraffic ? "Генератор и сервер сессий" : "Получатель событий" }}</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="targetOpen = false"
            >
              <X :size="16" />
            </button>
          </div>
          <div v-if="isTraffic" class="tpl-send-dialog-body">
            <label class="tpl-field">
              <span>Генератор</span>
              <AppSelect
                :model-value="String(form.executor_host_id)"
                :options="executorOptions"
                :placeholder="executorOptions.length ? 'Выберите' : 'Нет генераторов с картами'"
                aria-label="Генератор"
                @change="selectExecutor($event)"
              />
            </label>
            <label class="tpl-field">
              <span>Интерфейс</span>
              <AppSelect
                v-model="target.wire_interface"
                :options="wireInterfaceOptions"
                placeholder="Выберите"
                aria-label="Интерфейс"
              />
            </label>
            <label class="tpl-field">
              <span>Диалект</span>
              <AppSelect
                :model-value="target.wire_dialect"
                :options="wireDialectOptions"
                aria-label="Диалект"
                @update:model-value="changeWireDialect"
              />
            </label>
            <label class="tpl-field">
              <span>IP сервера</span>
              <input v-model="target.receiver_host" class="mono" placeholder="93.184.216.34" />
            </label>
            <label class="tpl-field">
              <span>Порт сервера</span>
              <input v-model.number="target.receiver_port" type="text" inputmode="numeric" />
            </label>
            <label class="tpl-field">
              <span>Подсети клиентов</span>
              <input v-model="target.wire_client_subnets" class="mono" placeholder="10.0.0.0/8" />
            </label>
            <label class="tpl-field">
              <span>MAC шлюза</span>
              <input v-model="target.wire_gateway_mac" class="mono" placeholder="02:00:00:00:00:01" />
            </label>
            <label class="tpl-field">
              <span>VLAN</span>
              <input
                :value="target.wire_vlan || ''"
                @input="target.wire_vlan = optionalNumber($event)"
                type="text"
                inputmode="numeric"
                placeholder="без тега"
              />
            </label>
            <label class="tpl-field">
              <span>MSS</span>
              <input
                :value="target.wire_mss || ''"
                @input="target.wire_mss = optionalNumber($event)"
                type="text"
                inputmode="numeric"
                placeholder="по MTU карты"
              />
            </label>
            <p class="tpl-hint tpl-field-wide">
              Генератор сам строит обе стороны TCP-сессии и пишет кадры в выбранную карту. Сервера в сети быть не
              должно. Карты для генератора разрешает администратор в «Управляемых хостах».
            </p>
          </div>
          <SourceTargetForm v-else :source="target" :protocols="CORRELATION_PROTOCOLS">
            <template #conn-extra>
              <label class="tpl-field">
                <span>Генератор</span>
                <AppSelect
                  :model-value="String(form.executor_host_id)"
                  :options="executorOptions"
                  aria-label="Генератор"
                  @change="form.executor_host_id = Number($event) || 0"
                />
              </label>
            </template>
          </SourceTargetForm>
          <ul v-if="targetIssues.length" class="tpl-issues">
            <li v-for="issue in targetIssues" :key="`${issue.field}-${issue.message}`">{{ issue.message }}</li>
          </ul>
          <div class="executor-deploy-dialog-actions">
            <button class="primary-button" type="button" @click="targetOpen = false">Готово</button>
          </div>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="previewOpen && preview" class="modal-backdrop" @click.self="previewOpen = false">
        <div
          ref="previewDialog"
          class="preview-dialog corr-preview-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="corr-preview-title"
        >
          <div class="preview-dialog-head">
            <h2 id="corr-preview-title">{{ isTraffic ? "Сессии первого повтора" : "Предпросмотр первого повтора" }}</h2>
            <div class="preview-dialog-actions">
              <button
                class="text-button compact-action"
                type="button"
                :disabled="previewing"
                @click="guarded(renderPreview)"
              >
                Перегенерировать
              </button>
              <button
                class="icon-button modal-close-button"
                type="button"
                aria-label="Закрыть"
                @click="previewOpen = false"
              >
                <X :size="18" />
              </button>
            </div>
          </div>
          <div class="preview-dialog-stats">
            <span>Всего событий: {{ preview.total_events }}</span>
            <span>Длительность: {{ formatDuration(preview.duration_ms) }}</span>
            <span v-for="value in preview.values" :key="value.name">
              <span class="mono corr-var">{{ value.name }}</span> = <span class="mono">{{ value.value }}</span>
            </span>
          </div>
          <div class="preview-dialog-body">
            <div v-for="(event, index) in preview.events" :key="index" class="preview-dialog-item">
              <div class="corr-event-meta">
                <span class="mono">+{{ formatDuration(event.offset_ms) }}</span>
                <strong>{{ event.step + 1 }}. {{ event.step_name || "Шаг" }}</strong>
                <span class="muted small">событие {{ event.index + 1 }}</span>
                <span v-if="event.template" class="muted small mono">{{ event.template }}</span>
              </div>
              <pre><template v-for="(segment, segmentIndex) in eventSegments(event.body)" :key="segmentIndex"><mark v-if="segment.variable" class="corr-var" :title="segment.variable">{{ segment.text }}</mark><template v-else>{{ segment.text }}</template></template></pre>
            </div>
          </div>
        </div>
      </div>
    </Transition>

    <PcapImportDialog v-if="pcapOpen" mode="steps" :limit="pcapLimit" @close="pcapOpen = false" @import="importPCAP" />

    <RunsDialog
      v-if="runsFor"
      :key="`${runsFor.id}-${runsFor.runId}`"
      :scenario-id="runsFor.id"
      :scenario-name="runsFor.name"
      :expected="runsFor.expected"
      :run-id="runsFor.runId"
      :traffic="isTraffic"
      @close="runsFor = null"
    />
  </section>
</template>
