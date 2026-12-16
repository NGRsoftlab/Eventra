<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from "vue";
import { Prec, type Extension } from "@codemirror/state";
import { keymap } from "@codemirror/view";
import { RefreshCcw, Save, X } from "lucide-vue-next";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useAppStore } from "../../app/state/store";
import { ApiError } from "../../shared/api/http";
import { readSshFileContent, sshDownloadURL, writeSshFileContent } from "../../shared/api/ssh";
import { languageFor } from "./editor-languages";

const props = defineProps<{ sessionId: string; path: string; downloadFallback?: boolean }>();
const emit = defineEmits<{ (event: "close"): void; (event: "saved", path: string): void }>();
const { guarded, requestConfirm, showToast } = useAppStore();

const ready = ref(false);
const saving = ref(false);
const draft = ref("");
const original = ref("");
const crlf = ref(false);
const languageLabel = ref("Текст");
const mode = ref("");
const version = ref<{ mod_time: string; size: number } | null>(null);
const extensions = shallowRef<Extension[]>([]);
const editorKey = ref(0);
const dialog = ref<HTMLElement | null>(null);
useModalDialog(dialog, requestClose);

const fileName = computed(() => props.path.split("/").pop() || props.path);
const dirty = computed(() => draft.value.length !== original.value.length || draft.value !== original.value);

async function load() {
  ready.value = false;
  try {
    const file = await readSshFileContent(props.sessionId, props.path);
    const normalized = file.content.replace(/\r\n/g, "\n");
    crlf.value = normalized.length !== file.content.length;
    original.value = normalized;
    draft.value = normalized;
    mode.value = file.mode;
    version.value = { mod_time: file.mod_time, size: file.size };
    const language = await languageFor(file.path, normalized);
    languageLabel.value = language.label;
    const saveKey = Prec.highest(
      keymap.of([
        {
          key: "Mod-s",
          preventDefault: true,
          run: () => {
            void guarded(() => save(false));
            return true;
          },
        },
      ])
    );
    extensions.value = language.extension ? [saveKey, language.extension] : [saveKey];
    editorKey.value += 1;
    ready.value = true;
  } catch (err) {
    emit("close");
    const unsupported =
      err instanceof ApiError && (err.code === "ssh_file_not_text" || err.code === "ssh_file_too_large");
    if (unsupported && props.downloadFallback) {
      downloadInstead();
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_file_not_text") {
      showToast(`"${fileName.value}" не текстовый файл — его можно только скачать`, "error");
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_file_too_large") {
      showToast(`"${fileName.value}" слишком большой для редактора (до 2 МБ) — скачайте его`, "error");
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_permission_denied") {
      showToast(`"${fileName.value}": нет прав на чтение`, "error");
      return;
    }
    throw err;
  }
}

function downloadInstead() {
  const link = document.createElement("a");
  link.href = sshDownloadURL(props.sessionId, props.path);
  link.download = fileName.value;
  document.body.appendChild(link);
  link.click();
  link.remove();
  showToast(`"${fileName.value}" не открывается в редакторе, файл скачивается`, "info");
}

async function save(force: boolean) {
  if (saving.value || (!dirty.value && !force)) return;
  saving.value = true;
  const snapshot = draft.value;
  const payload = crlf.value ? snapshot.replace(/\n/g, "\r\n") : snapshot;
  try {
    const saved = await writeSshFileContent(
      props.sessionId,
      props.path,
      payload,
      force ? undefined : version.value || undefined
    );
    version.value = { mod_time: saved.mod_time, size: saved.size };
    original.value = snapshot;
    emit("saved", props.path);
    showToast(`"${fileName.value}" сохранён`, "success");
  } catch (err) {
    if (err instanceof ApiError && err.code === "ssh_file_changed") {
      requestConfirm({
        title: "Файл изменился на хосте",
        message: `"${props.path}" изменили после того, как он был открыт. Перезаписать его вашей версией? Чужие правки будут потеряны.`,
        confirmLabel: "Перезаписать",
        danger: true,
        action: async () => {
          await save(true);
        },
      });
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_permission_denied") {
      showToast(`"${fileName.value}": нет прав на запись`, "error");
      return;
    }
    if (err instanceof ApiError && err.code === "ssh_file_too_large") {
      showToast(`"${fileName.value}": больше 2 МБ, редактор такое не сохраняет`, "error");
      return;
    }
    throw err;
  } finally {
    saving.value = false;
  }
}

function reload() {
  if (!dirty.value) {
    void guarded(load);
    return;
  }
  requestConfirm({
    title: "Перечитать файл",
    message: `Несохранённые правки в "${fileName.value}" будут потеряны. Перечитать файл с хоста?`,
    confirmLabel: "Перечитать",
    danger: true,
    action: load,
  });
}

function requestClose() {
  if (!dirty.value) {
    emit("close");
    return;
  }
  requestConfirm({
    title: "Закрыть редактор",
    message: `В "${fileName.value}" есть несохранённые правки. Закрыть без сохранения?`,
    confirmLabel: "Закрыть",
    danger: true,
    action: async () => emit("close"),
  });
}

function handleBeforeUnload(event: BeforeUnloadEvent) {
  if (!dirty.value) return;
  event.preventDefault();
}

onMounted(() => {
  window.addEventListener("beforeunload", handleBeforeUnload);
  void guarded(load);
});

onBeforeUnmount(() => window.removeEventListener("beforeunload", handleBeforeUnload));

defineExpose({ requestClose, dirty });
</script>

<template>
  <Transition name="app-modal" appear>
    <div class="modal-backdrop ssh-editor-backdrop">
      <section ref="dialog" class="ssh-editor-dialog" role="dialog" aria-modal="true" :aria-label="`Редактор ${path}`">
        <header class="ssh-editor-head">
          <div class="ssh-editor-title">
            <strong
              >{{ fileName
              }}<span v-if="dirty" class="ssh-editor-dirty" aria-label="есть несохранённые правки">●</span></strong
            >
            <code :title="path">{{ path }}</code>
          </div>
          <span class="ssh-editor-meta"
            >{{ languageLabel }} · {{ crlf ? "CRLF" : "LF" }}<template v-if="mode"> · {{ mode }}</template></span
          >
          <button class="text-button compact-action" type="button" :disabled="!ready" @click="reload">
            <RefreshCcw :size="15" />
            Перечитать
          </button>
          <button
            class="primary-button compact-action"
            type="button"
            :disabled="!ready || !dirty || saving"
            @click="guarded(() => save(false))"
          >
            <Save :size="15" />
            {{ saving ? "Сохраняем…" : "Сохранить" }}
          </button>
          <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="requestClose">
            <X :size="16" />
          </button>
        </header>
        <div class="ssh-editor-body">
          <CodeEditor
            v-if="ready"
            :key="editorKey"
            v-model="draft"
            class="ssh-editor-surface"
            min-height="100%"
            max-height="100%"
            :extra-extensions="extensions"
          />
          <div v-else class="ssh-editor-loading">Открываем файл…</div>
        </div>
        <footer class="ssh-editor-foot">
          Ctrl+S — сохранить · Ctrl+F — поиск · файл перезаписывается на месте, владелец и права сохраняются
        </footer>
      </section>
    </div>
  </Transition>
</template>
