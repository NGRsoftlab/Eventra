<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import {
  Activity,
  CornerLeftUp,
  File as FileIcon,
  Folder,
  FolderPlus,
  Link2,
  PanelLeftClose,
  Upload,
} from "lucide-vue-next";
import AppContextMenu, { type ContextMenuItem } from "../../shared/ui/AppContextMenu.vue";
import AppPrompt from "../../shared/ui/AppPrompt.vue";
import AppRowMenu, { type RowMenuItem } from "../../shared/ui/AppRowMenu.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useAppStore } from "../../app/state/store";
import { ApiError } from "../../shared/api/http";
import {
  chmodSshFile,
  deleteSshFile,
  listSshFiles,
  makeSshDirectory,
  renameSshFile,
  sshArchiveURL,
  sshDownloadURL,
  uploadSshFile,
  type SshFileEntry,
  type SshListing,
} from "../../shared/api/ssh";

export type EditRequest = { path: string; size: number; downloadFallback: boolean };

const EDITOR_LIMIT_BYTES = 2 << 20;

type UploadBatch = {
  files: Array<{ file: File; path: string }>;
  directories: string[];
};

const props = defineProps<{
  sessionId: string;
  followPath: string;
  follow: boolean;
  monitorEnabled: boolean;
}>();
const emit = defineEmits<{
  (event: "collapse"): void;
  (event: "update:follow", value: boolean): void;
  (event: "update:monitorEnabled", value: boolean): void;
  (event: "edit", request: EditRequest): void;
  (event: "terminal-cd", path: string): void;
  (event: "terminal-paste", path: string): void;
}>();
const { guarded, requestConfirm, showToast } = useAppStore();
const promptDialog = ref<InstanceType<typeof AppPrompt> | null>(null);
const contextMenu = ref<InstanceType<typeof AppContextMenu> | null>(null);
const listEl = ref<HTMLElement | null>(null);

const listing = ref<SshListing | null>(null);
const loading = ref(false);
const uploading = ref<{ name: string; percent: number } | null>(null);
const dragging = ref(false);
const fileInput = ref<HTMLInputElement | null>(null);
const selected = ref<string | null>(null);

const entries = computed(() => listing.value?.entries ?? []);
const currentPath = computed(() => listing.value?.path ?? "");
const selectedEntry = computed(() => entries.value.find((entry) => entry.name === selected.value) || null);

const pathDraft = ref("");
let lastFollowed = "";

async function load(target: string) {
  loading.value = true;
  try {
    const next = await listSshFiles(props.sessionId, target);
    if (next.path !== listing.value?.path) selected.value = null;
    listing.value = next;
    pathDraft.value = next.path;
  } finally {
    loading.value = false;
  }
}

function joinPath(base: string, name: string) {
  return base.endsWith("/") ? `${base}${name}` : `${base}/${name}`;
}

function entryPath(entry: SshFileEntry) {
  return joinPath(currentPath.value, entry.name);
}

function entryItems(entry: SshFileEntry): ContextMenuItem[] {
  const items: ContextMenuItem[] = [];
  if (entry.is_dir) {
    items.push({ value: "open", label: "Открыть", hint: "Enter" });
    items.push({ value: "terminal-cd", label: "Перейти в терминале" });
    items.push({ value: "archive", label: "Скачать архивом" });
  } else if (entry.is_link) {
    items.push({ value: "open", label: "Открыть как каталог" });
    items.push({ value: "edit", label: "Открыть в редакторе" });
    items.push({ value: "download", label: "Скачать" });
  } else {
    items.push({
      value: "edit",
      label: "Открыть в редакторе",
      hint: "Enter",
      disabled: entry.size > EDITOR_LIMIT_BYTES,
    });
    items.push({ value: "download", label: "Скачать" });
  }
  items.push({ value: "", label: "", divider: true });
  items.push({ value: "copy-path", label: "Копировать путь" });
  items.push({ value: "terminal-paste", label: "Вставить путь в терминал" });
  items.push({ value: "", label: "", divider: true });
  items.push({ value: "rename", label: "Переименовать", hint: "F2" });
  items.push({ value: "chmod", label: "Права доступа" });
  items.push({ value: "", label: "", divider: true });
  items.push({ value: "delete", label: "Удалить", hint: "Del", danger: true });
  return items;
}

function rowMenuItems(entry: SshFileEntry): RowMenuItem[] {
  return entryItems(entry)
    .filter((item) => !item.divider)
    .map(({ value, label, disabled, danger }) => ({ value, label, disabled, danger }));
}

const backgroundItems = computed<ContextMenuItem[]>(() => [
  { value: "refresh", label: "Обновить" },
  { value: "new-file", label: "Новый файл" },
  { value: "new-dir", label: "Новый каталог" },
  { value: "upload", label: "Загрузить файлы" },
  { value: "", label: "", divider: true },
  { value: "cwd-terminal-cd", label: "Перейти сюда в терминале" },
  { value: "cwd-copy-path", label: "Копировать путь" },
]);

let menuTarget: SshFileEntry | null = null;

function openEntryMenu(event: MouseEvent, entry: SshFileEntry) {
  selected.value = entry.name;
  menuTarget = entry;
  contextMenu.value?.show(event, entryItems(entry));
}

function openBackgroundMenu(event: MouseEvent) {
  selected.value = null;
  menuTarget = null;
  contextMenu.value?.show(event, backgroundItems.value);
}

function openBrowserMenu(event: MouseEvent) {
  const target = event.target instanceof Element ? event.target : null;
  if (target?.closest("input, textarea, select")) return;
  openBackgroundMenu(event);
}

function onMenuSelect(action: string) {
  if (menuTarget) {
    onRowAction(menuTarget, action);
    return;
  }
  switch (action) {
    case "refresh":
      void guarded(() => load(currentPath.value));
      return;
    case "new-file":
      void guarded(createFile);
      return;
    case "new-dir":
      void guarded(createDirectory);
      return;
    case "upload":
      pickFiles();
      return;
    case "cwd-terminal-cd":
      emit("terminal-cd", currentPath.value);
      return;
    case "cwd-copy-path":
      void copyPath(currentPath.value);
  }
}

function onRowAction(entry: SshFileEntry, action: string) {
  selected.value = entry.name;
  switch (action) {
    case "open":
      void guarded(() => load(entryPath(entry)));
      return;
    case "edit":
      emit("edit", { path: entryPath(entry), size: entry.size, downloadFallback: false });
      return;
    case "download":
      download(entry);
      return;
    case "archive":
      downloadArchive(entry);
      return;
    case "terminal-cd":
      emit("terminal-cd", entryPath(entry));
      return;
    case "terminal-paste":
      emit("terminal-paste", entryPath(entry));
      return;
    case "copy-path":
      void copyPath(entryPath(entry));
      return;
    case "rename":
      void guarded(() => rename(entry));
      return;
    case "chmod":
      void guarded(() => changeMode(entry));
      return;
    case "delete":
      requestDelete(entry);
  }
}

function openEntry(entry: SshFileEntry) {
  selected.value = entry.name;
  if (entry.is_dir) {
    void guarded(() => load(entryPath(entry)));
    return;
  }
  if (entry.size > EDITOR_LIMIT_BYTES) {
    download(entry);
    return;
  }
  emit("edit", { path: entryPath(entry), size: entry.size, downloadFallback: true });
}

function moveSelection(delta: number) {
  if (entries.value.length === 0) return;
  const index = entries.value.findIndex((entry) => entry.name === selected.value);
  const next = index < 0 ? (delta > 0 ? 0 : entries.value.length - 1) : index + delta;
  const clamped = Math.max(0, Math.min(entries.value.length - 1, next));
  selected.value = entries.value[clamped].name;
  void nextTick(() => listEl.value?.querySelector(".ssh-file-row.selected")?.scrollIntoView({ block: "nearest" }));
}

function handleListKeydown(event: KeyboardEvent) {
  const entry = selectedEntry.value;
  switch (event.key) {
    case "ArrowDown":
      event.preventDefault();
      moveSelection(1);
      return;
    case "ArrowUp":
      event.preventDefault();
      moveSelection(-1);
      return;
    case "Backspace":
      event.preventDefault();
      if (listing.value?.parent) void guarded(() => load(listing.value!.parent));
      return;
    case "Enter":
      if (!entry) return;
      event.preventDefault();
      openEntry(entry);
      return;
    case "F2":
      if (!entry) return;
      event.preventDefault();
      void guarded(() => rename(entry));
      return;
    case "Delete":
      if (!entry) return;
      event.preventDefault();
      requestDelete(entry);
  }
}

async function copyPath(value: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(value);
    } else {
      const field = document.createElement("textarea");
      field.value = value;
      field.style.position = "fixed";
      field.style.opacity = "0";
      document.body.appendChild(field);
      field.select();
      document.execCommand("copy");
      field.remove();
    }
    showToast(`Путь скопирован: ${value}`, "success");
  } catch {
    showToast("Браузер не дал доступ к буферу обмена", "error");
  }
}

function saveViaBrowser(url: string, filename: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
}

function downloadArchive(entry: SshFileEntry) {
  saveViaBrowser(sshArchiveURL(props.sessionId, entryPath(entry)), `${entry.name}.tar.gz`);
  showToast(`"${entry.name}" упаковывается в tar.gz, скачивание начнётся сразу`, "info");
}

function download(entry: SshFileEntry) {
  saveViaBrowser(sshDownloadURL(props.sessionId, entryPath(entry)), entry.name);
}

async function uploadFiles(files: File[]) {
  await uploadBatch({ files: files.map((file) => ({ file, path: file.name })), directories: [] });
}

async function uploadBatch(batch: UploadBatch) {
  const roots = new Set([
    ...batch.files.map((upload) => upload.path.split("/", 1)[0]),
    ...batch.directories.map((directory) => directory.split("/", 1)[0]),
  ]);
  const clashes = Array.from(roots).filter((name) => entries.value.some((entry) => entry.name === name));
  if (clashes.length === 0) {
    await runUploads(batch);
    return;
  }
  const withDirectories = batch.directories.length > 0;
  requestConfirm({
    title: withDirectories ? "Загрузить с перезаписью" : "Перезаписать файлы",
    message: withDirectories
      ? `На хосте уже есть: ${clashes.join(", ")}. Каталоги будут объединены, совпадающие файлы перезаписаны. Продолжить?`
      : `На хосте уже есть: ${clashes.join(", ")}. Перезаписать?`,
    confirmLabel: withDirectories ? "Продолжить" : "Перезаписать",
    danger: true,
    action: async () => {
      await runUploads(batch);
    },
  });
}

async function ensureDirectory(target: string) {
  try {
    await makeSshDirectory(props.sessionId, target);
  } catch (err) {
    if (!(err instanceof ApiError)) throw err;
    try {
      await listSshFiles(props.sessionId, target);
    } catch {
      throw err;
    }
  }
}

async function runUploads(batch: UploadBatch) {
  const base = currentPath.value;
  for (const directory of batch.directories) {
    await ensureDirectory(joinPath(base, directory));
  }
  if (batch.files.length === 0 && batch.directories.length > 0) {
    showToast(`Загружено каталогов: ${batch.directories.length}`, "success");
  }
  for (const { file, path } of batch.files) {
    const target = joinPath(base, path);
    uploading.value = { name: path, percent: 0 };
    try {
      await uploadSshFile(props.sessionId, target, file, (sent, total) => {
        uploading.value = { name: path, percent: total ? Math.round((sent / total) * 100) : 0 };
      });
      showToast(`"${path}" загружен`, "success");
    } catch (err) {
      if (err instanceof ApiError && err.code === "ssh_upload_too_large") {
        showToast(`"${path}": файл больше разрешённого размера`, "error");
      } else if (err instanceof ApiError && err.code === "ssh_permission_denied") {
        showToast(`"${path}": нет прав на запись в этот каталог`, "error");
      } else {
        throw err;
      }
    } finally {
      uploading.value = null;
    }
  }
  await load(currentPath.value);
}

function droppedEntryPath(entry: FileSystemEntry) {
  return entry.fullPath.replace(/^\/+/, "") || entry.name;
}

function readDirectoryEntries(directory: FileSystemDirectoryEntry) {
  const reader = directory.createReader();
  return new Promise<FileSystemEntry[]>((resolve, reject) => {
    const entries: FileSystemEntry[] = [];
    const read = () => {
      reader.readEntries(
        (batch) => {
          if (!batch.length) {
            resolve(entries);
            return;
          }
          entries.push(...batch);
          read();
        },
        () => reject(new Error(`Не удалось прочитать каталог ${droppedEntryPath(directory)}`))
      );
    };
    read();
  });
}

async function collectDroppedEntry(entry: FileSystemEntry, prefix: string, batch: UploadBatch) {
  if (entry.isFile) {
    const file = await new Promise<File>((resolve, reject) => {
      (entry as FileSystemFileEntry).file(resolve, () =>
        reject(new Error(`Не удалось прочитать файл ${droppedEntryPath(entry)}`))
      );
    });
    batch.files.push({ file, path: joinPath(prefix, file.name) });
    return;
  }
  if (!entry.isDirectory) return;
  const directory = joinPath(prefix, entry.name);
  batch.directories.push(directory);
  const children = await readDirectoryEntries(entry as FileSystemDirectoryEntry);
  for (const child of children) await collectDroppedEntry(child, directory, batch);
}

async function droppedUploads(event: DragEvent): Promise<UploadBatch> {
  const batch: UploadBatch = { files: [], directories: [] };
  const transfer = event.dataTransfer;
  if (!transfer) return batch;
  const entries = Array.from(transfer.items ?? [])
    .filter((item) => item.kind === "file")
    .map((item) => item.webkitGetAsEntry())
    .filter((entry): entry is FileSystemEntry => entry !== null);
  if (entries.length) {
    for (const entry of entries) await collectDroppedEntry(entry, "", batch);
  } else {
    for (const file of Array.from(transfer.files ?? [])) batch.files.push({ file, path: file.name });
  }
  return batch;
}

function handleDrop(event: DragEvent) {
  dragging.value = false;
  void guarded(async () => {
    const batch = await droppedUploads(event);
    if (batch.files.length > 0 || batch.directories.length > 0) await uploadBatch(batch);
  });
}

function pickFiles() {
  fileInput.value?.click();
}

function handlePicked(event: Event) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  if (files.length > 0) void guarded(() => uploadFiles(files));
}

async function createDirectory() {
  const name = await promptDialog.value?.show({
    title: "Новый каталог",
    label: `Имя каталога в ${currentPath.value}`,
    confirmLabel: "Создать",
  });
  if (!name) return;
  await makeSshDirectory(props.sessionId, joinPath(currentPath.value, name));
  await load(currentPath.value);
  selected.value = name;
  showToast(`Каталог "${name}" создан`, "success");
}

async function createFile() {
  const name = (
    await promptDialog.value?.show({
      title: "Новый файл",
      label: `Имя файла в ${currentPath.value}`,
      confirmLabel: "Создать",
    })
  )?.trim();
  if (!name) return;
  if (name.includes("/")) {
    showToast("Имя файла не должно содержать /", "error");
    return;
  }
  if (entries.value.some((entry) => entry.name === name)) {
    showToast(`"${name}" уже есть в этом каталоге`, "error");
    return;
  }
  const target = joinPath(currentPath.value, name);
  try {
    await uploadSshFile(props.sessionId, target, new File([], name));
  } catch (err) {
    if (err instanceof ApiError && err.code === "ssh_permission_denied") {
      showToast(`Нет прав на запись в ${currentPath.value}`, "error");
      return;
    }
    throw err;
  }
  await load(currentPath.value);
  selected.value = name;
  emit("edit", { path: target, size: 0, downloadFallback: false });
}

async function rename(entry: SshFileEntry) {
  const name = await promptDialog.value?.show({
    title: "Переименовать",
    label: `Новое имя для "${entry.name}"`,
    confirmLabel: "Переименовать",
    value: entry.name,
  });
  if (!name || name === entry.name) return;
  await renameSshFile(props.sessionId, entryPath(entry), joinPath(currentPath.value, name));
  await load(currentPath.value);
  selected.value = name;
  showToast(`Переименован в "${name}"`, "success");
}

async function changeMode(entry: SshFileEntry) {
  const mode = await promptDialog.value?.show({
    title: "Права доступа",
    label: `Восьмеричные права для "${entry.name}"`,
    confirmLabel: "Применить",
    value: (entry.mode_bits & 0o777).toString(8).padStart(3, "0"),
  });
  if (!mode) return;
  await chmodSshFile(props.sessionId, entryPath(entry), mode);
  await load(currentPath.value);
  showToast(`Права "${entry.name}" изменены на ${mode}`, "success");
}

function requestDelete(entry: SshFileEntry) {
  requestConfirm({
    title: entry.is_dir ? "Удалить каталог" : "Удалить файл",
    message: entry.is_dir
      ? `Удалить каталог "${entry.name}"? Он должен быть пустым — рекурсивное удаление из панели не выполняется.`
      : `Удалить файл "${entry.name}" на ${currentPath.value}? Действие необратимо.`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteSshFile(props.sessionId, entryPath(entry));
      await load(currentPath.value);
      showToast(`"${entry.name}" удалён`, "success");
    },
  });
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} Б`;
  const units = ["КБ", "МБ", "ГБ", "ТБ"];
  let value = bytes / 1024;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value < 10 ? value.toFixed(1) : Math.round(value)} ${units[index]}`;
}

async function followTerminal() {
  const target = props.followPath;
  if (!props.follow || !target || target === lastFollowed) return;
  lastFollowed = target;
  if (target === currentPath.value) return;
  try {
    await load(target);
  } catch {
    return;
  }
}

watch(
  () => props.sessionId,
  () => {
    lastFollowed = "";
    void guarded(() => load(""));
  },
  { immediate: true }
);

watch(() => props.followPath, followTerminal);

watch(
  () => props.follow,
  (enabled) => {
    lastFollowed = "";
    if (enabled) void followTerminal();
  }
);

defineExpose({
  navigate: (target: string) => guarded(() => load(target)),
  refresh: () => (currentPath.value ? load(currentPath.value) : Promise.resolve()),
  currentPath,
});
</script>

<template>
  <div
    class="ssh-file-browser"
    :class="{ dragging }"
    @dragover.prevent="dragging = true"
    @dragleave.prevent="dragging = false"
    @drop.prevent="handleDrop"
    @contextmenu="openBrowserMenu"
  >
    <div class="ssh-file-toolbar">
      <AppTooltip text="Свернуть файлы">
        <button class="icon-button tiny-action" type="button" aria-label="Свернуть файлы" @click="emit('collapse')">
          <PanelLeftClose :size="14" />
        </button>
      </AppTooltip>
      <strong class="ssh-file-title">Файлы</strong>
      <AppTooltip text="Новый каталог">
        <button
          class="icon-button tiny-action"
          type="button"
          aria-label="Новый каталог"
          @click="guarded(createDirectory)"
        >
          <FolderPlus :size="14" />
        </button>
      </AppTooltip>
      <AppTooltip text="Загрузить файл">
        <button class="icon-button tiny-action" type="button" aria-label="Загрузить файл" @click="pickFiles">
          <Upload :size="14" />
        </button>
      </AppTooltip>
      <input ref="fileInput" class="ssh-file-input" type="file" multiple @change="handlePicked" />
    </div>

    <div class="ssh-file-path">
      <AppTooltip text="На уровень выше">
        <button
          class="icon-button tiny-action"
          type="button"
          aria-label="На уровень выше"
          :disabled="!listing?.parent"
          @click="guarded(() => load(listing!.parent))"
        >
          <CornerLeftUp :size="14" />
        </button>
      </AppTooltip>
      <input
        v-model="pathDraft"
        class="ssh-path-input"
        spellcheck="false"
        aria-label="Путь на удалённом хосте"
        placeholder="/var/log"
        @keydown.enter.prevent="guarded(() => load(pathDraft))"
        @keydown.esc="pathDraft = currentPath"
      />
    </div>

    <div v-if="uploading" class="ssh-upload-progress">
      <span>{{ uploading.name }}</span>
      <div class="ssh-upload-bar"><div :style="{ width: uploading.percent + '%' }"></div></div>
      <span>{{ uploading.percent }}%</span>
    </div>

    <ul
      ref="listEl"
      class="ssh-file-list"
      tabindex="0"
      aria-label="Содержимое каталога"
      @keydown="handleListKeydown"
      @contextmenu.self.stop="openBackgroundMenu"
    >
      <li
        v-for="entry in entries"
        :key="entry.name"
        class="ssh-file-row"
        :class="{ selected: entry.name === selected }"
        @click="selected = entry.name"
        @contextmenu.stop="openEntryMenu($event, entry)"
      >
        <button class="ssh-file-name" type="button" tabindex="-1" :title="entry.name" @dblclick="openEntry(entry)">
          <Folder v-if="entry.is_dir" :size="13" />
          <Link2 v-else-if="entry.is_link" :size="13" />
          <FileIcon v-else :size="13" />
          <span>{{ entry.name }}</span>
        </button>
        <span class="ssh-file-meta">
          <span v-if="!entry.is_dir">{{ formatSize(entry.size) }}</span>
          <AppTooltip :text="`${entry.mode}, uid ${entry.uid}, gid ${entry.gid}`">
            <code>{{ (entry.mode_bits & 0o777).toString(8) }}</code>
          </AppTooltip>
        </span>
        <AppRowMenu :items="rowMenuItems(entry)" @select="onRowAction(entry, $event)" />
      </li>
      <li v-if="!loading && entries.length === 0" class="ssh-file-empty" @contextmenu.stop="openBackgroundMenu">
        Каталог пуст
      </li>
    </ul>

    <footer class="ssh-file-footer">
      <button
        class="ssh-file-footer-toggle"
        :class="{ active: monitorEnabled }"
        type="button"
        :aria-pressed="monitorEnabled"
        @click="emit('update:monitorEnabled', !monitorEnabled)"
      >
        <Activity :size="14" />
        Мониторинг хоста
      </button>
      <label class="ssh-file-footer-check">
        <input
          type="checkbox"
          :checked="follow"
          @change="emit('update:follow', ($event.target as HTMLInputElement).checked)"
        />
        Следить за папкой терминала
      </label>
      <p class="ssh-file-hint">Двойной клик — открыть, ПКМ — действия. Файлы и каталоги можно перетащить сюда.</p>
    </footer>

    <AppPrompt ref="promptDialog" />
    <AppContextMenu ref="contextMenu" @select="onMenuSelect" />
  </div>
</template>
