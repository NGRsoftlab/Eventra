<script setup lang="ts">
import { computed, ref } from "vue";
import { CircleHelp, FileUp, X } from "lucide-vue-next";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useAppStore } from "../../app/state/store";
import { importTemplatePCAP } from "../../shared/api/templates";
import type { PcapImportResponse } from "../../shared/api/types";
import { STEP_BODY_LIMIT, fileStem, flowOffsets, skippedSummary, type PcapImportSelection } from "./pcap-import";

const props = defineProps<{ mode: "steps" | "templates"; limit?: number; busy?: boolean }>();
const emit = defineEmits<{ close: []; import: [selection: PcapImportSelection] }>();

const { formatBytes, guarded } = useAppStore();

const fileInput = ref<HTMLInputElement | null>(null);
const fileName = ref("");
const loading = ref(false);
const result = ref<PcapImportResponse | null>(null);
const selected = ref<Set<number>>(new Set());
const group = ref("");
const prefix = ref("");
const keepPauses = ref(true);
const dialog = ref<HTMLElement | null>(null);
useModalDialog(dialog, () => emit("close"));

const forSteps = computed(() => props.mode === "steps");
const flows = computed(() => result.value?.flows || []);
const offsets = computed(() => flowOffsets(flows.value));
const skipped = computed(() => (result.value ? skippedSummary(result.value) : ""));
const limit = computed(() => props.limit ?? Infinity);
const overLimit = computed(() => selected.value.size > limit.value);
const allSelected = computed(
  () => flows.value.length > 0 && flows.value.every((flow, index) => !tooLarge(index) && selected.value.has(index))
);

function tooLarge(index: number) {
  return forSteps.value && flows.value[index].body.length > STEP_BODY_LIMIT;
}

function toggle(index: number) {
  const next = new Set(selected.value);
  if (next.has(index)) next.delete(index);
  else next.add(index);
  selected.value = next;
}

function toggleAll() {
  selected.value = allSelected.value
    ? new Set()
    : new Set(flows.value.map((_, index) => index).filter((index) => !tooLarge(index)));
}

function formatOffset(ms: number | null) {
  if (ms === null) return "—";
  return `+${(ms / 1000).toFixed(3)} с`;
}

async function pickFile(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  loading.value = true;
  try {
    result.value = await importTemplatePCAP(file);
    fileName.value = file.name;
    group.value = fileStem(file.name);
    prefix.value = fileStem(file.name);
    selected.value = new Set(
      result.value.flows
        .map((_, index) => index)
        .filter((index) => !tooLarge(index))
        .slice(0, Number.isFinite(limit.value) ? limit.value : undefined)
    );
  } finally {
    loading.value = false;
  }
}

function submit() {
  if (!selected.value.size || overLimit.value || props.busy) return;
  emit("import", {
    flows: flows.value.filter((_, index) => selected.value.has(index)),
    fileName: fileName.value,
    group: group.value.trim() || fileStem(fileName.value),
    prefix: prefix.value.trim() || fileStem(fileName.value),
    keepPauses: keepPauses.value,
  });
}
</script>

<template>
  <Transition name="app-modal" appear>
    <div class="modal-backdrop">
      <div
        ref="dialog"
        class="orchestration-config-dialog pcap-import-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="pcap-import-title"
      >
        <div class="preview-dialog-head">
          <h2 id="pcap-import-title">Импорт PCAP</h2>
          <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="emit('close')">
            <X :size="16" />
          </button>
        </div>
        <div class="pcap-import-body">
          <div class="pcap-import-file">
            <input
              ref="fileInput"
              class="hidden-file-input"
              type="file"
              accept=".pcap,.pcapng,.cap,application/vnd.tcpdump.pcap"
              @change="guarded(() => pickFile($event))"
            />
            <button class="text-button" type="button" :disabled="loading" @click="fileInput?.click()">
              <FileUp :size="15" /> {{ loading ? "Разбор…" : fileName ? "Другой файл" : "Выбрать файл" }}
            </button>
            <span v-if="fileName" class="mono">{{ fileName }}</span>
          </div>
          <p class="tpl-hint">
            Файл pcap или pcapng до 64 МиБ. Каждая TCP- или UDP-сессия IPv4 станет
            {{ forSteps ? "шагом со своим телом" : "шаблоном трафика" }}: адреса клиента и сервера, TTL и окно TCP
            уходят в заголовок, данные сторон — в реплики <span class="mono">&gt;&gt;&gt;</span> и
            <span class="mono">&lt;&lt;&lt;</span>, текстом или hex. Рукопожатие, seq/ack и нарезку по MSS генератор
            построит заново.
          </p>

          <template v-if="result">
            <p class="muted small">
              Пакетов: {{ result.packets }} · сессий: {{ flows.length }}
              <template v-if="skipped"> · пропущено — {{ skipped }}</template>
            </p>
            <div v-if="flows.length" class="pcap-import-flows">
              <table>
                <thead>
                  <tr>
                    <th class="pcap-import-check">
                      <input type="checkbox" :checked="allSelected" aria-label="Выбрать все" @change="toggleAll" />
                    </th>
                    <th>L4</th>
                    <th>Клиент → сервер</th>
                    <th>Начало</th>
                    <th>Пакетов</th>
                    <th>Данных</th>
                    <th>Реплик</th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="(flow, index) in flows"
                    :key="index"
                    :class="{ selected: selected.has(index), disabled: tooLarge(index) }"
                    @click="!tooLarge(index) && toggle(index)"
                  >
                    <td class="pcap-import-check" @click.stop>
                      <input
                        type="checkbox"
                        :checked="selected.has(index)"
                        :disabled="tooLarge(index)"
                        :aria-label="`Сессия ${index + 1}`"
                        @change="toggle(index)"
                      />
                    </td>
                    <td class="mono">{{ flow.proto }}</td>
                    <td class="mono">
                      {{ flow.client }} → {{ flow.server }}
                      <AppTooltip
                        v-if="flow.gaps"
                        text="В записи не хватает части данных: потерянные или обрезанные пакеты. Пропуск склеен как есть."
                      >
                        <span class="run-badge warn">пропуски</span>
                      </AppTooltip>
                      <AppTooltip
                        v-if="tooLarge(index)"
                        text="Слишком большая для шага: импортируйте её в шаблоны трафика"
                      >
                        <span class="run-badge warn">велика для шага</span>
                      </AppTooltip>
                    </td>
                    <td class="mono">{{ formatOffset(offsets[index]) }}</td>
                    <td>{{ flow.packets }}</td>
                    <td>{{ formatBytes(flow.bytes) }}</td>
                    <td>{{ flow.turns }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <p v-else class="empty-state">В файле нет TCP- или UDP-сессий IPv4 с данными</p>

            <div v-if="flows.length" class="pcap-import-options">
              <template v-if="forSteps">
                <label class="load-toggle-field">
                  <span class="toggle-label-with-help">
                    Паузы как в записи
                    <AppTooltip
                      text="Пауза после шага — время от начала этой сессии до начала следующей в файле, не больше часа"
                      placement="bottom"
                    >
                      <CircleHelp :size="15" />
                    </AppTooltip>
                  </span>
                  <input v-model="keepPauses" type="checkbox" />
                  <span class="toggle-switch"></span>
                </label>
              </template>
              <template v-else>
                <label class="tpl-field">
                  <span>Группа</span>
                  <input v-model="group" placeholder="Группа шаблонов" />
                </label>
                <label class="tpl-field">
                  <span>Имя шаблона</span>
                  <input v-model="prefix" placeholder="Префикс, к нему добавится номер" />
                </label>
              </template>
            </div>
            <p v-if="overLimit" class="corr-warning small">
              В сценарий поместится ещё {{ limit }} {{ limit === 1 ? "шаг" : "шагов" }}, снимите лишние сессии
            </p>
          </template>
        </div>
        <div class="executor-deploy-dialog-actions">
          <button class="text-button" type="button" @click="emit('close')">Отмена</button>
          <button class="primary-button" type="button" :disabled="!selected.size || overLimit || busy" @click="submit">
            <template v-if="busy">Сохранение…</template>
            <template v-else>
              {{ forSteps ? `Добавить шаги: ${selected.size}` : `Создать шаблоны: ${selected.size}` }}
            </template>
          </button>
        </div>
      </div>
    </div>
  </Transition>
</template>
