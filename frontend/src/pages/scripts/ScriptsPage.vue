<script setup lang="ts">
import type { Extension } from "@codemirror/state";
import { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } from "vue";
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  Download,
  File as FileIcon,
  FileClock,
  Folder,
  FolderDown,
  FolderOpen,
  FolderPlus,
  Package,
  Pencil,
  Play,
  Plus,
  Save,
  Settings2,
  SlidersHorizontal,
  Square,
  Terminal as TerminalIcon,
  Trash2,
  X,
} from "lucide-vue-next";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppContextMenu, { type ContextMenuItem } from "../../shared/ui/AppContextMenu.vue";
import AppPrompt from "../../shared/ui/AppPrompt.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useAppStore } from "../../app/state/store";
import { openLiveFeed, type LiveFeed } from "../../shared/api/live-feed";
import {
  activeScriptRunsStreamURL,
  deleteScript as apiDeleteScript,
  deleteScriptFile,
  getScript as apiGetScript,
  getScriptRun,
  listScriptRunners,
  listScripts,
  listScriptRuns,
  readScriptFile,
  renameScriptDirectory,
  renameScriptFile,
  saveScript as apiSaveScript,
  scriptFileDownloadURL,
  startScript as apiStartScript,
  stopScriptRun as apiStopScriptRun,
  uploadScriptFiles,
  type ScriptPayload,
  type ScriptRunnerOption,
  type ScriptUpload,
} from "../../shared/api/scripts";
import type { ScriptEnvironmentVariable, ScriptFile, ScriptRecord, ScriptRunRecord } from "../../shared/api/types";
import { languageFor } from "../ssh/editor-languages";
import ScriptTerminal from "./ScriptTerminal.vue";

const { guarded, error, showToast, requestConfirm } = useAppStore();

const PYTHON_VERSIONS = ["3.11", "3.12", "3.13", "3.14"];
const DEFAULT_ENTRYPOINT = "main.py";
const MAX_FILE_BYTES = 16 * 1024 * 1024;
const MAX_TOTAL_BYTES = 64 * 1024 * 1024;
const IGNORED_IMPORT_DIRECTORIES = new Set([
  "__pycache__",
  ".git",
  ".venv",
  "venv",
  "node_modules",
  ".mypy_cache",
  ".pytest_cache",
  ".ruff_cache",
]);
const DEFAULT_FILE_BODY =
  'import sys\n\n\ndef main() -> int:\n    print("hello from script")\n    return 0\n\n\nif __name__ == "__main__":\n    sys.exit(main())\n';

type Mode = "list" | "edit";

type EditorFile = ScriptFile & {
  content?: string;
  loaded: boolean;
  dirty: boolean;
  local: boolean;
  persistedName: string | null;
};

type PendingRename = { kind: "file" | "directory"; from: string; to: string };

type TreeRow =
  | { kind: "directory"; path: string; name: string; depth: number; expanded: boolean }
  | { kind: "file"; path: string; name: string; depth: number; fileIndex: number };

type FormState = Omit<ScriptPayload, "files"> & { id: number | null; files: EditorFile[] };

const scripts = ref<ScriptRecord[]>([]);
const runnerHosts = ref<ScriptRunnerOption[]>([]);
const loadingList = ref(false);
const saving = ref(false);
const mode = ref<Mode>("list");
const activeFileIndex = ref(0);
const form = reactive<FormState>(emptyForm());
const fileInput = ref<HTMLInputElement | null>(null);
const folderInput = ref<HTMLInputElement | null>(null);
const pendingUploads = ref<ScriptUpload[]>([]);
const pendingDeletes = ref<string[]>([]);
const pendingRenames = ref<PendingRename[]>([]);
const formDirty = ref(false);
const promptDialog = ref<InstanceType<typeof AppPrompt> | null>(null);
const contextMenu = ref<InstanceType<typeof AppContextMenu> | null>(null);
const draftDirectories = ref<string[]>([]);
const expandedDirectories = ref<Record<string, boolean>>({});
const selectedDirectory = ref("");
const draggingFilePath = ref<string | null>(null);
const dropDirectory = ref<string | null>(null);
const importing = ref(false);
const editorExtensions = shallowRef<Extension[]>([]);
const editorKey = ref(0);
const configurationOpen = ref(false);
const dependenciesOpen = ref(false);
const launchParametersOpen = ref(false);
let fileOpenRevision = 0;

const pythonVersionOptions = computed(() => PYTHON_VERSIONS.map((v) => ({ value: v, label: `Python ${v}` })));
const runnerHostOptions = computed(() =>
  runnerHosts.value.map((host) => ({ value: host.id, label: host.local ? "Основной хост" : host.name }))
);

const activeScriptsCount = computed(() =>
  scripts.value.reduce((acc, item) => {
    const run = activeRunByScript.value[item.id];
    return acc + (run && !isTerminal(run.status) ? 1 : 0);
  }, 0)
);
const scriptSearch = ref("");
const visibleScripts = computed(() => {
  const needle = scriptSearch.value.trim().toLowerCase();
  if (!needle) return scripts.value;
  return scripts.value.filter((item) => `${item.name} ${item.description ?? ""}`.toLowerCase().includes(needle));
});
const activeFile = computed(() => form.files[activeFileIndex.value] ?? null);
const activeFileParts = computed(() => activeFile.value?.name.split("/") ?? []);
const rootRequirementsIndex = computed(() => form.files.findIndex((file) => file.name === "requirements.txt"));
const enabledEnvironmentCount = computed(
  () => form.environment.filter((variable) => variable.enabled && variable.name.trim()).length
);

function emptyEnvironmentVariable(): ScriptEnvironmentVariable {
  return { enabled: true, name: "", value: "" };
}

function environmentRows(variables: ScriptEnvironmentVariable[] | undefined) {
  const rows = (variables ?? []).map((variable) => ({ ...variable }));
  rows.push(emptyEnvironmentVariable());
  return rows;
}

function onEnvironmentInput() {
  const last = form.environment[form.environment.length - 1];
  if (!last || last.name.trim() || last.value) form.environment.push(emptyEnvironmentVariable());
  formDirty.value = true;
}

function removeEnvironmentVariable(index: number) {
  form.environment.splice(index, 1);
  if (!form.environment.length) form.environment.push(emptyEnvironmentVariable());
  onEnvironmentInput();
}

function baseName(value: string) {
  return value.slice(value.lastIndexOf("/") + 1);
}

function parentPath(value: string) {
  const index = value.lastIndexOf("/");
  return index < 0 ? "" : value.slice(0, index);
}

function joinPath(directory: string, name: string) {
  return directory ? `${directory}/${name}` : name;
}

function pathInDirectory(value: string, directory: string) {
  return value.startsWith(`${directory}/`);
}

function addDirectoryAndParents(target: Set<string>, directory: string) {
  for (let current = directory; current; current = parentPath(current)) target.add(current);
}

const treeRows = computed<TreeRow[]>(() => {
  const directories = new Set<string>();
  for (const directory of draftDirectories.value) addDirectoryAndParents(directories, directory);
  for (const file of form.files) addDirectoryAndParents(directories, parentPath(file.name));

  const directoryChildren = new Map<string, string[]>();
  for (const directory of directories) {
    const parent = parentPath(directory);
    const children = directoryChildren.get(parent) ?? [];
    children.push(directory);
    directoryChildren.set(parent, children);
  }
  for (const children of directoryChildren.values()) children.sort((a, b) => baseName(a).localeCompare(baseName(b)));

  const fileChildren = new Map<string, Array<{ file: EditorFile; index: number }>>();
  form.files.forEach((file, index) => {
    const parent = parentPath(file.name);
    const children = fileChildren.get(parent) ?? [];
    children.push({ file, index });
    fileChildren.set(parent, children);
  });
  for (const children of fileChildren.values())
    children.sort((a, b) => baseName(a.file.name).localeCompare(baseName(b.file.name)));

  const result: TreeRow[] = [];
  const append = (directory: string, depth: number) => {
    for (const child of directoryChildren.get(directory) ?? []) {
      const expanded = expandedDirectories.value[child] !== false;
      result.push({ kind: "directory", path: child, name: baseName(child), depth, expanded });
      if (expanded) append(child, depth + 1);
    }
    for (const child of fileChildren.get(directory) ?? []) {
      result.push({
        kind: "file",
        path: child.file.name,
        name: baseName(child.file.name),
        depth,
        fileIndex: child.index,
      });
    }
  };
  append("", 0);
  return result;
});

function emptyForm(): FormState {
  return {
    id: null,
    name: "",
    description: "",
    python_version: "3.12",
    cpu_cores: 1,
    mem_mb: 256,
    timeout_minutes: 0,
    entrypoint: DEFAULT_ENTRYPOINT,
    files: [
      {
        name: DEFAULT_ENTRYPOINT,
        size: new TextEncoder().encode(DEFAULT_FILE_BODY).length,
        editable: true,
        content: DEFAULT_FILE_BODY,
        loaded: true,
        dirty: true,
        local: true,
        persistedName: null,
      },
    ],
    requirements: "",
    environment: environmentRows([]),
    arguments: "",
    runner_host_id: 0,
  };
}

function resetForm(record?: ScriptRecord) {
  const next = record
    ? {
        id: record.id,
        name: record.name,
        description: record.description ?? "",
        python_version: record.python_version,
        cpu_cores: record.cpu_cores,
        mem_mb: record.mem_mb,
        timeout_minutes: record.timeout_minutes,
        entrypoint: record.entrypoint,
        files: record.files.map((f) => ({
          ...f,
          loaded: false,
          dirty: false,
          local: false,
          persistedName: f.name,
        })),
        requirements: record.requirements ?? "",
        environment: environmentRows(record.environment),
        arguments: record.arguments ?? "",
        runner_host_id: record.runner_host_id ?? 0,
      }
    : emptyForm();
  Object.assign(form, next);
  configurationOpen.value = false;
  dependenciesOpen.value = false;
  launchParametersOpen.value = false;
  activeFileIndex.value = Math.max(
    0,
    form.files.findIndex((file) => file.name === form.entrypoint)
  );
  pendingUploads.value = [];
  pendingDeletes.value = [];
  pendingRenames.value = [];
  formDirty.value = !record;
  draftDirectories.value = [];
  expandedDirectories.value = {};
  selectedDirectory.value = parentPath(form.entrypoint);
}

async function refreshScripts() {
  loadingList.value = true;
  try {
    const response = await listScripts();
    scripts.value = response.items;
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось загрузить скрипты";
  } finally {
    loadingList.value = false;
  }
}

function startCreate() {
  resetForm();
  mode.value = "edit";
  void openFile(0);
}

async function startEdit(id: number) {
  try {
    const response = await apiGetScript(id);
    resetForm(response.item);
    mode.value = "edit";
    await openFile(activeFileIndex.value);
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось открыть скрипт";
  }
}

function closeEditor() {
  configurationOpen.value = false;
  dependenciesOpen.value = false;
  launchParametersOpen.value = false;
  mode.value = "list";
}

function backToList() {
  if (!formDirty.value) {
    closeEditor();
    return;
  }
  requestConfirm({
    title: "Несохранённые изменения",
    message: "Изменения скрипта не сохранены. Выйти без сохранения?",
    confirmLabel: "Выйти",
    danger: true,
    action: async () => closeEditor(),
  });
}

async function openRootRequirements() {
  const index = rootRequirementsIndex.value;
  if (index < 0) return;
  dependenciesOpen.value = false;
  await openFile(index);
}

function canBeEntrypoint(file: EditorFile) {
  return file.editable && file.name.toLowerCase().endsWith(".py");
}

function toggleActiveEntrypoint(checked: boolean) {
  const file = activeFile.value;
  if (!file || !canBeEntrypoint(file)) return;
  if (checked) {
    form.entrypoint = file.name;
    formDirty.value = true;
  } else if (form.entrypoint === file.name) {
    form.entrypoint = "";
    formDirty.value = true;
  }
}

function validateSegment(value: string, label: string) {
  const name = value.trim();
  if (!name || name === "." || name === ".." || name.includes("/") || name.includes("\\")) {
    throw new Error(`${label}: укажите одно имя без / и \\`);
  }
  return name;
}

function assertFilePathAvailable(next: string, previous = "") {
  for (const file of form.files) {
    if (file.name === previous) continue;
    if (file.name === next || pathInDirectory(file.name, next) || pathInDirectory(next, file.name)) {
      throw new Error(`Путь ${next} конфликтует с ${file.name}`);
    }
  }
}

async function addFile(directory = selectedDirectory.value) {
  const suggested = nextFreeFileName(directory);
  const value = await promptDialog.value?.show({
    title: "Новый файл",
    label: directory ? `Имя файла в ${directory}` : "Имя файла в корне",
    value: suggested,
    confirmLabel: "Создать",
  });
  if (value === null || value === undefined) return;
  const name = joinPath(directory, validateSegment(value, "Имя файла"));
  assertFilePathAvailable(name);
  pendingDeletes.value = pendingDeletes.value.filter((path) => path !== name);
  form.files.push({
    name,
    size: 0,
    editable: true,
    content: "",
    loaded: true,
    dirty: true,
    local: true,
    persistedName: null,
  });
  formDirty.value = true;
  expandedDirectories.value = { ...expandedDirectories.value, [directory]: true };
  selectedDirectory.value = directory;
  await openFile(form.files.length - 1);
}

async function addDirectory(parent = selectedDirectory.value) {
  const value = await promptDialog.value?.show({
    title: "Новая папка",
    label: parent ? `Имя папки в ${parent}` : "Имя папки в корне",
    confirmLabel: "Создать",
  });
  if (value === null || value === undefined) return;
  const directory = joinPath(parent, validateSegment(value, "Имя папки"));
  if (
    draftDirectories.value.includes(directory) ||
    treeRows.value.some((row) => row.kind === "directory" && row.path === directory)
  ) {
    throw new Error(`Папка ${directory} уже существует`);
  }
  assertFilePathAvailable(`${directory}/placeholder`, `${directory}/placeholder`);
  draftDirectories.value = [...draftDirectories.value, directory];
  formDirty.value = true;
  expandedDirectories.value = { ...expandedDirectories.value, [parent]: true, [directory]: true };
  selectedDirectory.value = directory;
}

function nextFreeFileName(directory: string): string {
  for (let i = 1; ; i++) {
    const name = `module${i}.py`;
    if (!form.files.some((f) => f.name === joinPath(directory, name))) return name;
  }
}

function toggleDirectory(directory: string) {
  selectedDirectory.value = directory;
  expandedDirectories.value = {
    ...expandedDirectories.value,
    [directory]: expandedDirectories.value[directory] === false,
  };
}

async function removeFile(index: number) {
  const removed = form.files[index];
  if (!removed) return;
  const lastFile = form.files.length <= 1;
  if (form.entrypoint === removed.name && !lastFile) {
    error.value = "Сначала выберите другой entrypoint";
    return;
  }
  if (form.entrypoint === removed.name) form.entrypoint = "";
  if (form.id && !removed.local && !pendingDeletes.value.includes(removed.name))
    pendingDeletes.value.push(removed.name);
  form.files.splice(index, 1);
  pendingUploads.value = pendingUploads.value.filter((upload) => upload.path !== removed.name);
  formDirty.value = true;
  if (activeFileIndex.value >= form.files.length) {
    activeFileIndex.value = Math.max(0, form.files.length - 1);
  }
  await openFile(activeFileIndex.value);
}

async function renameActiveFile(value: string) {
  if (!activeFile.value) return;
  const previous = activeFile.value.name;
  const next = joinPath(parentPath(previous), validateSegment(value, "Имя файла"));
  if (next === previous) return;
  if (form.entrypoint === previous && !next.toLowerCase().endsWith(".py")) {
    error.value = "Entrypoint должен оставаться Python-файлом";
    return;
  }
  assertFilePathAvailable(next, previous);
  if (form.id && !activeFile.value.local) pendingRenames.value.push({ kind: "file", from: previous, to: next });
  const pendingIndex = pendingUploads.value.findIndex((upload) => upload.path === previous);
  if (pendingIndex >= 0) {
    const pending = pendingUploads.value[pendingIndex];
    pendingUploads.value[pendingIndex] = { ...pending, path: next };
  }
  activeFile.value.name = next;
  formDirty.value = true;
  if (form.entrypoint === previous) {
    form.entrypoint = next;
  }
  await openFile(activeFileIndex.value);
}

async function moveFile(previous: string, directory: string) {
  const index = form.files.findIndex((file) => file.name === previous);
  if (index < 0) return;
  const next = joinPath(directory, baseName(previous));
  if (next === previous) return;
  assertFilePathAvailable(next, previous);
  const file = form.files[index];
  if (form.id && !file.local) pendingRenames.value.push({ kind: "file", from: previous, to: next });
  const pending = pendingUploads.value.find((upload) => upload.path === previous);
  if (pending) pending.path = next;
  file.name = next;
  formDirty.value = true;
  if (form.entrypoint === previous) form.entrypoint = next;
  selectedDirectory.value = directory;
  expandedDirectories.value = { ...expandedDirectories.value, [directory]: true };
  await openFile(index);
}

function transformedDirectoryPath(value: string, previous: string, next: string) {
  return value === previous || pathInDirectory(value, previous) ? next + value.slice(previous.length) : value;
}

async function renameDirectoryPath(previous: string) {
  const value = await promptDialog.value?.show({
    title: "Переименовать папку",
    label: "Новое имя",
    value: baseName(previous),
    confirmLabel: "Переименовать",
  });
  if (value === null || value === undefined) return;
  const next = joinPath(parentPath(previous), validateSegment(value, "Имя папки"));
  if (next === previous) return;
  const renamed = form.files.map((file) => transformedDirectoryPath(file.name, previous, next));
  if (new Set(renamed).size !== renamed.length) throw new Error(`Папка ${next} уже существует`);
  for (let index = 0; index < renamed.length; index++) {
    for (let other = 0; other < renamed.length; other++) {
      if (index !== other && pathInDirectory(renamed[index], renamed[other])) {
        throw new Error(`Путь ${renamed[index]} конфликтует с файлом ${renamed[other]}`);
      }
    }
  }
  const persisted = form.files.some((file) => !file.local && pathInDirectory(file.name, previous));
  const pendingDelete = pendingDeletes.value.some((path) => pathInDirectory(path, previous));
  if (form.id && (persisted || pendingDelete)) {
    pendingRenames.value.push({ kind: "directory", from: previous, to: next });
  }
  for (const file of form.files) file.name = transformedDirectoryPath(file.name, previous, next);
  for (const upload of pendingUploads.value) upload.path = transformedDirectoryPath(upload.path, previous, next);
  pendingDeletes.value = pendingDeletes.value.map((path) => transformedDirectoryPath(path, previous, next));
  draftDirectories.value = draftDirectories.value.map((directory) =>
    transformedDirectoryPath(directory, previous, next)
  );
  form.entrypoint = transformedDirectoryPath(form.entrypoint, previous, next);
  selectedDirectory.value = transformedDirectoryPath(selectedDirectory.value, previous, next);
  const expanded = { ...expandedDirectories.value };
  for (const [path, state] of Object.entries(expandedDirectories.value)) {
    if (path === previous || pathInDirectory(path, previous)) {
      delete expanded[path];
      expanded[transformedDirectoryPath(path, previous, next)] = state;
    }
  }
  expandedDirectories.value = expanded;
  formDirty.value = true;
}

function confirmRemoveDirectory(directory: string) {
  const files = form.files.filter((file) => pathInDirectory(file.name, directory));
  requestConfirm({
    title: "Удалить папку",
    message: files.length
      ? `Удалить папку "${directory}" и файлов: ${files.length}?`
      : `Удалить пустую папку "${directory}"?`,
    confirmLabel: "Удалить",
    danger: true,
    action: () => removeDirectory(directory),
  });
}

async function removeDirectory(directory: string) {
  const files = form.files.filter((file) => pathInDirectory(file.name, directory));
  const lastFiles = files.length === form.files.length;
  if (!lastFiles && files.some((file) => file.name === form.entrypoint)) {
    throw new Error("Сначала выберите entrypoint вне этой папки");
  }
  if (lastFiles) form.entrypoint = "";
  for (const file of files) {
    if (form.id && !file.local && !pendingDeletes.value.includes(file.name)) pendingDeletes.value.push(file.name);
  }
  const removed = new Set(files.map((file) => file.name));
  form.files = form.files.filter((file) => !removed.has(file.name));
  pendingUploads.value = pendingUploads.value.filter((upload) => !removed.has(upload.path));
  draftDirectories.value = draftDirectories.value.filter(
    (path) => path !== directory && !pathInDirectory(path, directory)
  );
  selectedDirectory.value = parentPath(directory);
  activeFileIndex.value = Math.max(0, Math.min(activeFileIndex.value, form.files.length - 1));
  formDirty.value = true;
  await openFile(activeFileIndex.value);
}

function updateActiveFileContent(value: string) {
  if (activeFile.value) {
    activeFile.value.content = value;
    activeFile.value.size = new TextEncoder().encode(value).length;
    activeFile.value.dirty = true;
    formDirty.value = true;
  }
}

async function openFile(index: number) {
  const revision = ++fileOpenRevision;
  activeFileIndex.value = index;
  const file = form.files[index];
  if (!file || !file.editable) {
    editorExtensions.value = [];
    editorKey.value += 1;
    return;
  }
  if (!file.loaded && form.id) {
    const content = await readScriptFile(form.id, file.persistedName ?? file.name);
    file.content = new TextDecoder().decode(content);
    file.loaded = true;
  }
  if (file.loaded) {
    const language = await languageFor(file.name, file.content ?? "");
    if (revision !== fileOpenRevision) return;
    editorExtensions.value = language.extension ? [language.extension] : [];
    editorKey.value += 1;
  }
}

function pickFiles(directory = selectedDirectory.value) {
  selectedDirectory.value = directory;
  fileInput.value?.click();
}

function pickFolder(directory = selectedDirectory.value) {
  selectedDirectory.value = directory;
  folderInput.value?.click();
}

function importRelativePath(file: File, pickContents: boolean) {
  const relative = pickContents && file.webkitRelativePath ? file.webkitRelativePath : file.name;
  const slash = relative.indexOf("/");
  return pickContents && slash >= 0 ? relative.slice(slash + 1) : relative;
}

function ignoredImportDirectory(name: string) {
  return IGNORED_IMPORT_DIRECTORIES.has(name.toLowerCase());
}

function ignoredImportPath(path: string) {
  return path.split("/").slice(0, -1).some(ignoredImportDirectory);
}

function uploadsFor(entries: Array<{ file: File; relative: string }>, directory: string): ScriptUpload[] {
  return entries
    .filter((entry) => entry.relative && !ignoredImportPath(entry.relative))
    .map((entry) => ({ file: entry.file, path: joinPath(directory, entry.relative) }));
}

function ensureEntrypoint() {
  if (form.files.some((file) => file.name === form.entrypoint)) return;
  const candidates = form.files
    .filter(canBeEntrypoint)
    .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const preferred =
    candidates.find((file) => file.name === DEFAULT_ENTRYPOINT) ??
    candidates.find((file) => baseName(file.name) === DEFAULT_ENTRYPOINT) ??
    candidates[0];
  form.entrypoint = preferred?.name ?? "";
}

function assertUploadsFit(uploads: ScriptUpload[]) {
  const uploadedPaths = new Set(uploads.map((upload) => upload.path));
  let total = 0;
  for (const file of form.files) {
    if (!uploadedPaths.has(file.name)) total += file.size;
  }
  for (const upload of uploads) {
    if (upload.file.size > MAX_FILE_BYTES) throw new Error(`Файл ${upload.path} больше 16 МиБ`);
    assertFilePathAvailable(upload.path, upload.path);
    total += upload.file.size;
  }
  if (total > MAX_TOTAL_BYTES) throw new Error("Файлы скрипта не должны превышать 64 МиБ");
}

async function addUploads(uploads: ScriptUpload[]) {
  if (!uploads.length) return;
  assertUploadsFit(uploads);
  const uploadedPaths = new Set(uploads.map((upload) => upload.path));
  pendingDeletes.value = pendingDeletes.value.filter((path) => !uploadedPaths.has(path));
  formDirty.value = true;
  for (const upload of uploads) {
    const { file, path } = upload;
    const raw = new Uint8Array(await file.arrayBuffer());
    let content: string | null = null;
    if (file.size <= 2 * 1024 * 1024 && !raw.includes(0)) {
      try {
        content = new TextDecoder("utf-8", { fatal: true }).decode(raw);
      } catch {
        content = null;
      }
    }
    if (content === null && path === form.entrypoint) {
      error.value = "Entrypoint должен быть текстовым Python-файлом";
      continue;
    }
    const duplicate = form.files.findIndex((item) => item.name === path);
    if (duplicate >= 0) form.files.splice(duplicate, 1);
    pendingUploads.value = pendingUploads.value.filter((pending) => pending.path !== path);
    if (content !== null) {
      form.files.push({
        name: path,
        size: file.size,
        editable: true,
        content,
        loaded: true,
        dirty: true,
        local: true,
        persistedName: null,
      });
    } else {
      pendingUploads.value.push(upload);
      form.files.push({
        name: path,
        size: file.size,
        editable: false,
        loaded: false,
        dirty: false,
        local: true,
        persistedName: null,
      });
    }
  }
  const needsEntrypoint = !form.files.some((file) => file.name === form.entrypoint);
  if (needsEntrypoint) ensureEntrypoint();
  const entrypointIndex = form.files.findIndex((file) => file.name === form.entrypoint);
  await openFile(needsEntrypoint && entrypointIndex >= 0 ? entrypointIndex : form.files.length - 1);
}

async function importPickedFiles(uploads: ScriptUpload[]) {
  importing.value = true;
  try {
    await addUploads(uploads);
  } finally {
    importing.value = false;
  }
}

async function onFilesPicked(event: Event, pickContents = false) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  if (!files.length) return;
  await importPickedFiles(
    uploadsFor(
      files.map((file) => ({ file, relative: importRelativePath(file, pickContents) })),
      selectedDirectory.value
    )
  );
}

let menuTarget: TreeRow | null = null;

function fileMenuItems(row: Extract<TreeRow, { kind: "file" }>): ContextMenuItem[] {
  const file = form.files[row.fileIndex];
  return [
    { value: "open", label: "Открыть" },
    { value: "rename", label: "Переименовать", hint: "F2" },
    {
      value: "download",
      label: "Скачать",
      disabled: !form.id || file.local || file.persistedName !== file.name,
    },
    { value: "", label: "", divider: true },
    {
      value: "delete",
      label: "Удалить",
      hint: "Del",
      danger: true,
      disabled: form.entrypoint === file.name && form.files.length > 1,
    },
  ];
}

function directoryMenuItems(root = false): ContextMenuItem[] {
  const items: ContextMenuItem[] = [
    { value: "new-file", label: "Новый файл" },
    { value: "new-directory", label: "Новая папка" },
    { value: "upload-files", label: "Загрузить файлы" },
    { value: "upload-directory", label: "Загрузить папку" },
  ];
  if (!root) {
    items.push({ value: "", label: "", divider: true });
    items.push({ value: "rename-directory", label: "Переименовать", hint: "F2" });
    items.push({ value: "delete-directory", label: "Удалить", hint: "Del", danger: true });
  }
  return items;
}

function openTreeMenu(event: MouseEvent, row: TreeRow) {
  menuTarget = row;
  selectedDirectory.value = row.kind === "directory" ? row.path : parentPath(row.path);
  contextMenu.value?.show(event, row.kind === "file" ? fileMenuItems(row) : directoryMenuItems());
}

function openRootMenu(event: MouseEvent) {
  menuTarget = null;
  selectedDirectory.value = "";
  contextMenu.value?.show(event, directoryMenuItems(true));
}

function openFilePanelMenu(event: MouseEvent) {
  const target = event.target instanceof Element ? event.target.closest<HTMLElement>(".script-file-row") : null;
  const row = target
    ? treeRows.value.find((item) => item.kind === target.dataset.treeKind && item.path === target.dataset.treePath)
    : undefined;
  if (row) {
    openTreeMenu(event, row);
    return;
  }
  openRootMenu(event);
}

async function promptRenameFile(row: Extract<TreeRow, { kind: "file" }>) {
  await openFile(row.fileIndex);
  const value = await promptDialog.value?.show({
    title: "Переименовать файл",
    label: parentPath(row.path) ? `Имя файла в ${parentPath(row.path)}` : "Имя файла в корне",
    value: row.name,
    confirmLabel: "Переименовать",
  });
  if (value !== null && value !== undefined) await renameActiveFile(value);
}

function downloadFile(row: Extract<TreeRow, { kind: "file" }>) {
  if (!form.id) return;
  const link = document.createElement("a");
  link.href = scriptFileDownloadURL(form.id, row.path);
  link.download = row.name;
  document.body.appendChild(link);
  link.click();
  link.remove();
}

function onTreeMenuSelect(action: string) {
  const target = menuTarget;
  const directory = target?.kind === "directory" ? target.path : target?.kind === "file" ? parentPath(target.path) : "";
  switch (action) {
    case "open":
      if (target?.kind === "file") void guarded(() => openFile(target.fileIndex));
      return;
    case "rename":
      if (target?.kind === "file") void guarded(() => promptRenameFile(target));
      return;
    case "download":
      if (target?.kind === "file") downloadFile(target);
      return;
    case "delete":
      if (target?.kind === "file") void guarded(() => removeFile(target.fileIndex));
      return;
    case "new-file":
      void guarded(() => addFile(directory));
      return;
    case "new-directory":
      void guarded(() => addDirectory(directory));
      return;
    case "upload-files":
      pickFiles(directory);
      return;
    case "upload-directory":
      pickFolder(directory);
      return;
    case "rename-directory":
      if (target?.kind === "directory") void guarded(() => renameDirectoryPath(target.path));
      return;
    case "delete-directory":
      if (target?.kind === "directory") confirmRemoveDirectory(target.path);
  }
}

function startFileDrag(event: DragEvent, row: Extract<TreeRow, { kind: "file" }>) {
  draggingFilePath.value = row.path;
  event.dataTransfer?.setData("text/plain", row.path);
  if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
}

function finishFileDrag() {
  draggingFilePath.value = null;
  dropDirectory.value = null;
}

function markDropDirectory(event: DragEvent, directory: string) {
  if (draggingFilePath.value || dragsFromSystem(event)) dropDirectory.value = directory;
}

function dragsFromSystem(event: DragEvent) {
  return Array.from(event.dataTransfer?.types ?? []).includes("Files");
}

async function dropFile(directory: string) {
  const file = draggingFilePath.value;
  finishFileDrag();
  if (file) await moveFile(file, directory);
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
        () => reject(new Error(`Не удалось прочитать папку ${droppedEntryPath(directory)}`))
      );
    };
    read();
  });
}

async function collectDroppedEntry(
  entry: FileSystemEntry,
  prefix: string,
  collected: Array<{ file: File; relative: string }>
) {
  if (entry.isFile) {
    const file = await new Promise<File>((resolve, reject) => {
      (entry as FileSystemFileEntry).file(resolve, () =>
        reject(new Error(`Не удалось прочитать файл ${droppedEntryPath(entry)}`))
      );
    });
    collected.push({ file, relative: joinPath(prefix, file.name) });
    return;
  }
  if (!entry.isDirectory || ignoredImportDirectory(entry.name)) return;
  const children = await readDirectoryEntries(entry as FileSystemDirectoryEntry);
  for (const child of children) await collectDroppedEntry(child, joinPath(prefix, entry.name), collected);
}

async function droppedUploads(event: DragEvent, directory: string) {
  const transfer = event.dataTransfer;
  if (!transfer) return [];
  const entries = Array.from(transfer.items ?? [])
    .filter((item) => item.kind === "file")
    .map((item) => item.webkitGetAsEntry())
    .filter((entry): entry is FileSystemEntry => entry !== null);
  const collected: Array<{ file: File; relative: string }> = [];
  if (entries.length) {
    for (const entry of entries) await collectDroppedEntry(entry, "", collected);
  } else {
    for (const file of Array.from(transfer.files ?? [])) collected.push({ file, relative: file.name });
  }
  return uploadsFor(collected, directory);
}

async function dropOn(event: DragEvent, directory: string) {
  if (draggingFilePath.value) {
    await dropFile(directory);
    return;
  }
  const uploads = await droppedUploads(event, directory);
  dropDirectory.value = null;
  if (!uploads.length) return;
  selectedDirectory.value = directory;
  await importPickedFiles(uploads);
}

function fileSize(bytes: number) {
  if (bytes < 1024) return `${bytes} Б`;
  if (bytes < 1024 * 1024) return `${Math.ceil(bytes / 1024)} КБ`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} МБ`;
}

function applyPersistedRename(operation: PendingRename) {
  for (const file of form.files) {
    if (!file.persistedName) continue;
    file.persistedName =
      operation.kind === "directory"
        ? transformedDirectoryPath(file.persistedName, operation.from, operation.to)
        : file.persistedName === operation.from
          ? operation.to
          : file.persistedName;
  }
}

async function persistScript() {
  if (saving.value) return;
  saving.value = true;
  try {
    if (!form.name.trim()) {
      throw new Error("Укажите имя скрипта");
    }
    const entrypoint = form.files.find((file) => file.name === form.entrypoint);
    const needsEntrypoint = Boolean(form.entrypoint) || form.files.some(canBeEntrypoint);
    if (needsEntrypoint && (!entrypoint || !canBeEntrypoint(entrypoint))) {
      throw new Error("Выберите текстовый Python-файл как entrypoint");
    }
    const wasNew = !form.id;
    if (!wasNew) {
      while (pendingRenames.value.length) {
        const operation = pendingRenames.value[0];
        if (operation.kind === "directory") {
          await renameScriptDirectory(form.id!, operation.from, operation.to);
        } else {
          await renameScriptFile(form.id!, operation.from, operation.to);
        }
        applyPersistedRename(operation);
        pendingRenames.value.shift();
      }
      const editedFiles = form.files.filter((file) => file.editable && file.loaded && file.dirty);
      const uploads = [
        ...pendingUploads.value,
        ...editedFiles.map((file) => ({ file: new File([file.content ?? ""], baseName(file.name)), path: file.name })),
      ];
      if (uploads.length) {
        await uploadScriptFiles(form.id!, uploads);
        pendingUploads.value = [];
        for (const file of editedFiles) file.dirty = false;
      }
    }
    const payload: ScriptPayload = {
      name: form.name.trim(),
      description: form.description.trim(),
      python_version: form.python_version,
      cpu_cores: Number(form.cpu_cores) || 0,
      mem_mb: Math.round(Number(form.mem_mb) || 0),
      timeout_minutes: Math.max(0, Math.round(Number(form.timeout_minutes) || 0)),
      entrypoint: form.entrypoint,
      requirements: form.requirements,
      environment: form.environment
        .filter((variable) => variable.name.trim() || variable.value)
        .map((variable) => ({ ...variable, name: variable.name.trim() })),
      arguments: form.arguments,
      runner_host_id: Number(form.runner_host_id) || 0,
    };
    if (wasNew) {
      payload.files = form.files
        .filter((file) => file.editable && file.loaded)
        .map((file) => ({ name: file.name.trim(), content: file.content ?? "" }));
    }
    let response = await apiSaveScript(form.id, payload);
    if (wasNew) {
      form.id = response.item.id;
    }
    if (wasNew && pendingUploads.value.length) {
      response = await uploadScriptFiles(response.item.id, pendingUploads.value);
      pendingUploads.value = [];
    }
    if (!wasNew) {
      const savedEntrypoint = response.item.entrypoint;
      pendingDeletes.value = [
        ...pendingDeletes.value.filter((path) => path !== savedEntrypoint),
        ...pendingDeletes.value.filter((path) => path === savedEntrypoint),
      ];
      while (pendingDeletes.value.length) {
        response = await deleteScriptFile(form.id!, pendingDeletes.value[0]);
        pendingDeletes.value.shift();
      }
    }
    formDirty.value = false;
    showToast(`Скрипт "${response.item.name}" сохранен`, "success");
    await refreshScripts();
    mode.value = "list";
  } catch (err) {
    const message = err instanceof Error ? err.message : "Не удалось сохранить скрипт";
    error.value = message;
    showToast(message, "error");
  } finally {
    saving.value = false;
  }
}

function confirmRemoveScript(id: number, name: string) {
  requestConfirm({
    title: "Удалить скрипт",
    message: `Удалить скрипт "${name}" из БД?`,
    confirmLabel: "Удалить",
    danger: true,
    action: () => removeScript(id, name),
  });
}

async function removeScript(id: number, name: string) {
  try {
    await apiDeleteScript(id);
    showToast(`Скрипт "${name}" удален`, "success");
    await refreshScripts();
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось удалить скрипт";
  }
}

function shortDate(value: string | undefined) {
  if (!value) return "-";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return "-";
  return parsed.toLocaleString("ru-RU");
}

const runDrawer = ref<{ scriptId: number; scriptName: string } | null>(null);
const drawerRuns = ref<ScriptRunRecord[]>([]);
const selectedRunId = ref<string | null>(null);
const activeRunByScript = ref<Record<number, ScriptRunRecord | null>>({});
const runsLoading = ref(false);
const liveStream = ref<{ scriptId: number; scriptName: string; runId: string } | null>(null);
const dependenciesDialog = ref<HTMLElement | null>(null);
const launchParametersDialog = ref<HTMLElement | null>(null);
const configurationDialog = ref<HTMLElement | null>(null);
const runsDialog = ref<HTMLElement | null>(null);
const liveDialog = ref<HTMLElement | null>(null);
useModalDialog(dependenciesDialog, () => (dependenciesOpen.value = false));
useModalDialog(launchParametersDialog, () => (launchParametersOpen.value = false));
useModalDialog(configurationDialog, () => (configurationOpen.value = false));
useModalDialog(runsDialog, closeRunsDrawer);
useModalDialog(liveDialog, closeLiveStream);
const liveStreamStatus = ref<"connecting" | "live" | "ended" | "error">("connecting");
const ACTIVE_RUN_POLL_INTERVAL = 10_000;
let pollTimer: ReturnType<typeof setInterval> | null = null;
const activeFeedLive = ref(false);
let activeFeed: LiveFeed | undefined;
let disposed = false;

const TERMINAL_STATUSES = new Set(["succeeded", "failed", "timeout", "cancelled"]);

function isTerminal(status: string | undefined) {
  return !!status && TERMINAL_STATUSES.has(status);
}

function statusBadgeClass(status: string | undefined) {
  if (!status) return "muted";
  if (status === "running" || status === "preparing" || status === "queued") return "running";
  if (status === "succeeded") return "success";
  return "error";
}

function streamBadgeClass(state: "connecting" | "live" | "ended" | "error") {
  if (state === "live") return "running";
  if (state === "ended") return "success";
  if (state === "error") return "error";
  return "muted";
}

function streamBadgeLabel(state: "connecting" | "live" | "ended" | "error") {
  if (state === "live") return "live";
  if (state === "ended") return "finished";
  if (state === "error") return "disconnected";
  return "connecting…";
}

function runDuration(run: ScriptRunRecord) {
  if (!run.started_at) return "—";
  const start = new Date(run.started_at).getTime();
  const endRaw = run.finished_at ?? null;
  const end = endRaw ? new Date(endRaw).getTime() : Date.now();
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return "—";
  const ms = end - start;
  if (ms < 1000) return `${ms} мс`;
  const sec = Math.floor(ms / 1000);
  if (sec < 60) return `${sec} с`;
  const min = Math.floor(sec / 60);
  const remSec = sec % 60;
  if (min < 60) return `${min} мин ${remSec} с`;
  const hr = Math.floor(min / 60);
  return `${hr} ч ${min % 60} мин`;
}

async function runScript(id: number, name: string) {
  try {
    const response = await apiStartScript(id);
    showToast(`Скрипт "${name}" запущен`, "success");
    activeRunByScript.value[id] = response.run;
    if (runDrawer.value?.scriptId === id) {
      await refreshDrawerRuns(id);
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось запустить скрипт";
  }
}

async function stopActiveRun(id: number) {
  const active = activeRunByScript.value[id];
  if (!active) return;
  const script = scripts.value.find((s) => s.id === id);
  try {
    const response = await apiStopScriptRun(active.id);
    activeRunByScript.value[id] = isTerminal(response.run.status) ? null : response.run;
    showToast(`Скрипт "${script?.name ?? id}" остановлен`, "success");
    if (runDrawer.value?.scriptId === id) {
      await refreshDrawerRuns(id);
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось остановить запуск";
  }
}

const selectedRun = computed(() => {
  if (!selectedRunId.value) return drawerRuns.value[0] ?? null;
  return drawerRuns.value.find((r) => r.id === selectedRunId.value) ?? drawerRuns.value[0] ?? null;
});

async function openRunsDrawer(id: number, name: string) {
  runDrawer.value = { scriptId: id, scriptName: name };
  selectedRunId.value = null;
  await refreshDrawerRuns(id);
}

function closeRunsDrawer() {
  runDrawer.value = null;
  drawerRuns.value = [];
  selectedRunId.value = null;
}

function openLiveStream(id: number, name: string) {
  const active = activeRunByScript.value[id];
  if (!active || isTerminal(active.status)) {
    error.value = "Нет активного запуска для стрима";
    return;
  }
  liveStream.value = { scriptId: id, scriptName: name, runId: active.id };
  liveStreamStatus.value = "connecting";
}

function closeLiveStream() {
  liveStream.value = null;
  liveStreamStatus.value = "connecting";
}

function onTerminalStatus(status: "connecting" | "open" | "closed") {
  if (status === "connecting") liveStreamStatus.value = "connecting";
  if (status === "open") liveStreamStatus.value = "live";
  if (status === "closed" && liveStreamStatus.value !== "ended") liveStreamStatus.value = "error";
}

function onTerminalEnded() {
  liveStreamStatus.value = "ended";
  void refreshActiveRuns();
}

async function refreshDrawerRuns(id: number) {
  runsLoading.value = true;
  try {
    const response = await listScriptRuns(id, 20);
    drawerRuns.value = response.items;
    const latestActive = response.items.find((r) => !isTerminal(r.status));
    if (latestActive) {
      activeRunByScript.value[id] = latestActive;
    } else {
      activeRunByScript.value[id] = null;
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : "Не удалось загрузить запуски";
  } finally {
    runsLoading.value = false;
  }
}

async function pollActiveRuns() {
  const entries = Object.entries(activeRunByScript.value);
  for (const [scriptIdStr, run] of entries) {
    if (!run || isTerminal(run.status)) continue;
    if (liveStreamStatus.value === "live" && liveStream.value?.runId === run.id) continue;
    try {
      const response = await getScriptRun(run.id);
      const scriptId = Number(scriptIdStr);
      activeRunByScript.value[scriptId] = isTerminal(response.run.status) ? null : response.run;
      if (runDrawer.value?.scriptId === scriptId) {
        const index = drawerRuns.value.findIndex((r) => r.id === response.run.id);
        if (index >= 0) drawerRuns.value[index] = response.run;
      }
    } catch {}
  }
}

async function refreshActiveRuns() {
  await Promise.all(
    scripts.value.map(async (script) => {
      try {
        const response = await listScriptRuns(script.id, 5);
        const active = response.items.find((r) => !isTerminal(r.status));
        activeRunByScript.value[script.id] = active ?? null;
      } catch {
        activeRunByScript.value[script.id] = null;
      }
    })
  );
}

async function refreshPage() {
  await refreshScripts();
  await refreshActiveRuns();
  if (runDrawer.value) await refreshDrawerRuns(runDrawer.value.scriptId);
}

useContextRefresh(() => guarded(refreshPage));

const hasActiveRuns = computed(() =>
  Object.values(activeRunByScript.value).some((run) => run && !isTerminal(run.status))
);

function syncPolling() {
  const needed = hasActiveRuns.value && !activeFeedLive.value;
  if (needed && !pollTimer) {
    pollTimer = setInterval(pollActiveRuns, ACTIVE_RUN_POLL_INTERVAL);
  } else if (!needed && pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

watch([hasActiveRuns, activeFeedLive], syncPolling);

function applyActiveRuns(items: ScriptRunRecord[]) {
  const latest: Record<number, ScriptRunRecord> = {};
  for (const run of items) {
    if (!latest[run.script_id]) latest[run.script_id] = run;
  }
  const finished: number[] = [];
  const ids = new Set([
    ...scripts.value.map((script) => script.id),
    ...Object.keys(activeRunByScript.value).map(Number),
  ]);
  for (const id of ids) {
    const previous = activeRunByScript.value[id];
    const next = latest[id] ?? null;
    if (previous && !isTerminal(previous.status) && (!next || next.id !== previous.id)) finished.push(id);
    activeRunByScript.value[id] = next;
  }
  const drawerId = runDrawer.value?.scriptId;
  if (drawerId === undefined) return;
  if (finished.includes(drawerId)) {
    void refreshDrawerRuns(drawerId);
    return;
  }
  const live = latest[drawerId];
  if (!live) return;
  const index = drawerRuns.value.findIndex((run) => run.id === live.id);
  if (index >= 0)
    drawerRuns.value[index] = { ...drawerRuns.value[index], ...live, log_tail: drawerRuns.value[index].log_tail };
}

function startActiveFeed() {
  if (!("WebSocket" in window)) return false;
  activeFeed = openLiveFeed(activeScriptRunsStreamURL(), {
    onOpen: () => {
      activeFeedLive.value = true;
    },
    onDown: () => {
      activeFeedLive.value = false;
    },
    onMessage: (data) => {
      try {
        applyActiveRuns((JSON.parse(data) as { items?: ScriptRunRecord[] }).items || []);
        activeFeedLive.value = true;
      } catch {
        return;
      }
    },
  });
  return true;
}

onMounted(async () => {
  const [, hosts] = await Promise.all([
    refreshScripts(),
    listScriptRunners().catch(() => ({ items: [{ id: 0, name: "epsgen", local: true }], count: 1 })),
  ]);
  runnerHosts.value = hosts.items;
  if (disposed) return;
  if (!startActiveFeed()) await refreshActiveRuns();
  syncPolling();
});

onBeforeUnmount(() => {
  disposed = true;
  activeFeed?.close();
  activeFeed = undefined;
  if (pollTimer) clearInterval(pollTimer);
});
</script>

<template>
  <section class="scripts-page" :class="mode === 'list' ? 'page-fill fill-stack' : 'script-editor-page'">
    <AppTablePanel
      v-if="mode === 'list'"
      class="scripts-list-panel fill-panel"
      :items="visibleScripts"
      :colspan="7"
      unit="скриптов"
      :reset-key="scriptSearch"
    >
      <template #title>
        <strong>Скрипты</strong>
        <span class="list-count">{{ activeScriptsCount }} активных / {{ scripts.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="scriptSearch"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск скриптов"
          aria-label="Поиск скриптов"
        />
      </template>
      <template #actions>
        <button class="primary-button compact-action" type="button" @click="guarded(async () => startCreate())">
          <Plus :size="15" /> Новый скрипт
        </button>
      </template>
      <template #head>
        <th>Имя</th>
        <th>Python</th>
        <th>CPU / RAM</th>
        <th>Timeout</th>
        <th>Статус</th>
        <th>Обновлен</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Имя">
            <strong>{{ item.name }}</strong>
            <div v-if="item.description" class="muted small">{{ item.description }}</div>
          </td>
          <td data-label="Python">{{ item.python_version }}</td>
          <td data-label="CPU / RAM">{{ item.cpu_cores }} / {{ item.mem_mb }}MB</td>
          <td data-label="Timeout">
            {{ item.timeout_minutes === 0 ? "∞" : `${item.timeout_minutes} мин` }}
          </td>
          <td data-label="Статус">
            <span
              v-if="activeRunByScript[item.id]"
              class="run-badge"
              :class="statusBadgeClass(activeRunByScript[item.id]?.status)"
              >{{ activeRunByScript[item.id]?.status }}</span
            >
            <span v-else class="muted small">—</span>
          </td>
          <td data-label="Обновлен">{{ shortDate(item.updated_at) }}</td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip
                v-if="activeRunByScript[item.id] && !isTerminal(activeRunByScript[item.id]?.status)"
                text="Остановить"
              >
                <button class="icon-button" type="button" @click.stop="guarded(() => stopActiveRun(item.id))">
                  <Square :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip
                v-else
                :text="
                  !item.files.length ? 'В скрипте нет файлов' : item.entrypoint ? 'Запустить' : 'Не выбран entrypoint'
                "
              >
                <button
                  class="icon-button"
                  type="button"
                  :disabled="!item.files.length || !item.entrypoint"
                  @click.stop="guarded(() => runScript(item.id, item.name))"
                >
                  <Play :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="История запусков">
                <button
                  class="icon-button"
                  type="button"
                  @click.stop="guarded(() => openRunsDrawer(item.id, item.name))"
                >
                  <FileClock :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Интерактивный терминал">
                <button
                  class="icon-button"
                  type="button"
                  :disabled="!activeRunByScript[item.id] || isTerminal(activeRunByScript[item.id]?.status)"
                  @click.stop="openLiveStream(item.id, item.name)"
                >
                  <TerminalIcon :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Редактировать">
                <button class="icon-button" type="button" @click.stop="guarded(() => startEdit(item.id))">
                  <Pencil :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button class="icon-button" type="button" @click.stop="confirmRemoveScript(item.id, item.name)">
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>{{ loadingList ? "Загрузка..." : "Скриптов пока нет" }}</template>
    </AppTablePanel>

    <form v-else class="editor-panel" novalidate @submit.prevent="guarded(persistScript)">
      <div class="template-edit-control-row">
        <button class="text-button" type="button" @click="backToList"><ArrowLeft :size="15" /> Назад</button>
        <div class="panel-actions">
          <button class="text-button" type="button" @click="dependenciesOpen = true">
            <Package :size="16" /> Зависимости
          </button>
          <button class="text-button" type="button" @click="launchParametersOpen = true">
            <SlidersHorizontal :size="16" /> Параметры запуска
            <span v-if="enabledEnvironmentCount" class="http-tab-count">{{ enabledEnvironmentCount }}</span>
          </button>
          <button class="text-button" type="button" @click="configurationOpen = true">
            <Settings2 :size="16" /> Конфигурация
          </button>
          <button class="primary-button" type="submit" :disabled="saving">
            <Save :size="16" /> {{ form.id ? "Сохранить" : "Создать" }}
          </button>
        </div>
      </div>

      <label>
        Имя
        <input v-model="form.name" required placeholder="Script Name" @input="formDirty = true" />
      </label>

      <label>
        Описание
        <input v-model="form.description" placeholder="Опционально" @input="formDirty = true" />
      </label>

      <label>
        Хост выполнения
        <AppSelect
          :model-value="form.runner_host_id"
          :options="runnerHostOptions"
          placeholder="Основной хост"
          @update:model-value="
            form.runner_host_id = Number($event) || 0;
            formDirty = true;
          "
        />
      </label>

      <div class="script-workspace">
        <aside class="script-file-panel" @contextmenu="openFilePanelMenu">
          <div class="script-file-panel-head">
            <strong>Файлы</strong>
            <span v-if="importing" class="script-file-importing">Импорт…</span>
            <div class="script-file-actions">
              <AppTooltip text="Создать текстовый файл">
                <button class="icon-button" type="button" @click="guarded(() => addFile())"><Plus :size="14" /></button>
              </AppTooltip>
              <AppTooltip text="Создать папку">
                <button class="icon-button" type="button" @click="guarded(() => addDirectory())">
                  <FolderPlus :size="14" />
                </button>
              </AppTooltip>
              <AppTooltip text="Загрузить файлы">
                <button class="icon-button" type="button" @click="pickFiles()"><Download :size="14" /></button>
              </AppTooltip>
              <AppTooltip text="Загрузить папку">
                <button class="icon-button" type="button" @click="pickFolder()"><FolderDown :size="14" /></button>
              </AppTooltip>
            </div>
          </div>
          <input
            ref="fileInput"
            class="visually-hidden"
            type="file"
            multiple
            @change="guarded(() => onFilesPicked($event))"
          />
          <input
            ref="folderInput"
            class="visually-hidden"
            type="file"
            multiple
            webkitdirectory
            @change="guarded(() => onFilesPicked($event, true))"
          />
          <div
            class="script-file-list"
            :class="{ 'drop-target': dropDirectory === '' }"
            @dragover.prevent="markDropDirectory($event, '')"
            @dragleave.self="dropDirectory = null"
            @drop.prevent="guarded(() => dropOn($event, ''))"
          >
            <div
              v-for="row in treeRows"
              :key="`${row.kind}:${row.path}`"
              class="script-file-row"
              :class="{
                active: row.kind === 'file' && row.fileIndex === activeFileIndex,
                directory: row.kind === 'directory',
                selected: row.kind === 'directory' && row.path === selectedDirectory,
                'drop-target': row.kind === 'directory' && row.path === dropDirectory,
              }"
              :style="{ paddingLeft: `${8 + row.depth * 16}px` }"
              :data-tree-kind="row.kind"
              :data-tree-path="row.path"
              role="button"
              tabindex="0"
              :draggable="row.kind === 'file'"
              @click="row.kind === 'directory' ? toggleDirectory(row.path) : guarded(() => openFile(row.fileIndex))"
              @keydown.enter.prevent="
                row.kind === 'directory' ? toggleDirectory(row.path) : guarded(() => openFile(row.fileIndex))
              "
              @keydown.space.prevent="
                row.kind === 'directory' ? toggleDirectory(row.path) : guarded(() => openFile(row.fileIndex))
              "
              @dragstart="row.kind === 'file' && startFileDrag($event, row)"
              @dragend="finishFileDrag"
              @dragover.stop.prevent="
                markDropDirectory($event, row.kind === 'directory' ? row.path : parentPath(row.path))
              "
              @dragleave.stop="dropDirectory = null"
              @drop.stop.prevent="
                guarded(() => dropOn($event, row.kind === 'directory' ? row.path : parentPath(row.path)))
              "
            >
              <template v-if="row.kind === 'directory'">
                <ChevronDown v-if="row.expanded" class="script-tree-chevron" :size="13" />
                <ChevronRight v-else class="script-tree-chevron" :size="13" />
                <FolderOpen v-if="row.expanded" :size="15" />
                <Folder v-else :size="15" />
                <span class="script-file-name">{{ row.name }}</span>
                <span class="script-file-size"></span>
                <span class="script-file-delete placeholder" aria-hidden="true"></span>
              </template>
              <template v-else>
                <span class="script-tree-chevron placeholder" aria-hidden="true"></span>
                <FileIcon :size="15" />
                <span class="script-file-name">{{ row.name }}</span>
                <span class="script-file-size">{{ fileSize(form.files[row.fileIndex].size) }}</span>
                <button
                  v-if="form.entrypoint !== row.path || form.files.length <= 1"
                  class="script-file-delete"
                  type="button"
                  aria-label="Удалить файл"
                  title="Удалить"
                  @click.stop="guarded(() => removeFile(row.fileIndex))"
                  @keydown.enter.stop
                  @keydown.space.stop
                >
                  <X :size="12" />
                </button>
                <span v-else class="script-file-delete placeholder" aria-hidden="true"></span>
              </template>
            </div>
            <div v-if="treeRows.length === 0" class="empty-state">Файлов нет</div>
          </div>
        </aside>
        <div class="script-file-editor">
          <div v-if="activeFile" class="script-file-editor-head">
            <label class="script-rename">
              <span class="script-breadcrumb">
                <template v-for="(part, index) in activeFileParts" :key="`${part}-${index}`">
                  <button
                    v-if="index < activeFileParts.length - 1"
                    type="button"
                    @click="selectedDirectory = activeFileParts.slice(0, index + 1).join('/')"
                  >
                    {{ part }}
                  </button>
                  <input
                    v-else
                    :value="part"
                    aria-label="Имя файла"
                    @change="guarded(() => renameActiveFile(($event.target as HTMLInputElement).value))"
                  />
                  <ChevronRight v-if="index < activeFileParts.length - 1" :size="13" />
                </template>
              </span>
            </label>
            <div class="script-file-editor-actions">
              <label class="script-entrypoint-toggle" :class="{ disabled: !canBeEntrypoint(activeFile) }">
                <input
                  type="checkbox"
                  :checked="form.entrypoint === activeFile.name"
                  :disabled="!canBeEntrypoint(activeFile)"
                  @change="toggleActiveEntrypoint(($event.target as HTMLInputElement).checked)"
                />
                Entrypoint
              </label>
              <a
                v-if="form.id && !activeFile.local && activeFile.persistedName === activeFile.name"
                class="text-button compact-action"
                :href="scriptFileDownloadURL(form.id, activeFile.name)"
                download
              >
                <Download :size="13" /> Скачать
              </a>
            </div>
          </div>
          <CodeEditor
            v-if="activeFile?.editable && activeFile.loaded"
            :key="editorKey"
            :model-value="activeFile.content ?? ''"
            :extra-extensions="editorExtensions"
            min-height="360px"
            max-height="560px"
            @update:model-value="updateActiveFileContent"
          />
          <div v-else-if="activeFile?.editable" class="empty-state">Загрузка файла…</div>
          <div v-else-if="activeFile" class="script-binary-file">
            <FileIcon :size="36" />
            <strong>{{ activeFile.name }}</strong>
            <span>{{ fileSize(activeFile.size) }} · бинарный файл</span>
            <a
              v-if="form.id && !activeFile.local && activeFile.persistedName === activeFile.name"
              class="text-button"
              :href="scriptFileDownloadURL(form.id, activeFile.name)"
              download
            >
              <Download :size="14" /> Скачать
            </a>
          </div>
          <div v-else class="empty-state">Файлов нет — создайте файл или перетащите их в панель слева</div>
        </div>
      </div>
    </form>

    <Transition name="app-modal">
      <div v-if="dependenciesOpen && mode === 'edit'" class="modal-backdrop" @click.self="dependenciesOpen = false">
        <div
          ref="dependenciesDialog"
          class="script-config-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="script-dependencies-title"
        >
          <div class="preview-dialog-head">
            <h2 id="script-dependencies-title">Зависимости</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="dependenciesOpen = false"
            >
              <X :size="18" />
            </button>
          </div>
          <form class="script-config-form" @submit.prevent="dependenciesOpen = false">
            <div v-if="rootRequirementsIndex >= 0" class="script-requirements-file-notice">
              <div>
                <strong>Используется корневой requirements.txt</strong>
                <span>Файл имеет приоритет над списком ниже.</span>
              </div>
              <button class="text-button" type="button" @click="guarded(openRootRequirements)">Открыть файл</button>
            </div>
            <label>
              Список пакетов
              <textarea
                v-model="form.requirements"
                rows="10"
                :disabled="rootRequirementsIndex >= 0"
                placeholder="requests==2.31.0&#10;pandas&#10;# одна строка — одна зависимость"
                @input="formDirty = true"
              ></textarea>
            </label>
            <p class="muted small">
              Если в корне проекта есть файл requirements.txt, раннер установит зависимости из него автоматически.
            </p>
            <div class="script-config-actions">
              <button class="primary-button" type="submit">Готово</button>
            </div>
          </form>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div
        v-if="launchParametersOpen && mode === 'edit'"
        class="modal-backdrop"
        @click.self="launchParametersOpen = false"
      >
        <div
          ref="launchParametersDialog"
          class="script-config-dialog script-launch-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="script-launch-title"
        >
          <div class="preview-dialog-head">
            <h2 id="script-launch-title">Параметры запуска</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="launchParametersOpen = false"
            >
              <X :size="18" />
            </button>
          </div>
          <form class="script-config-form" @submit.prevent="launchParametersOpen = false">
            <label>
              Аргументы
              <input
                v-model="form.arguments"
                class="script-launch-arguments"
                placeholder="--host 0.0.0.0 --port 8443"
                @input="formDirty = true"
              />
            </label>
            <p class="muted small">Кавычки объединяют значения с пробелами: <code>--title "Demo server"</code>.</p>

            <div class="script-environment-head">
              <strong>Переменные окружения</strong>
              <span>{{ enabledEnvironmentCount }} включено</span>
            </div>
            <div class="script-environment-table">
              <div v-for="(variable, index) in form.environment" :key="index" class="script-environment-row">
                <input
                  v-model="variable.enabled"
                  type="checkbox"
                  :aria-label="`Включить переменную ${variable.name || index + 1}`"
                  @change="formDirty = true"
                />
                <input
                  v-model="variable.name"
                  aria-label="Имя переменной"
                  placeholder="NAME"
                  spellcheck="false"
                  @input="onEnvironmentInput"
                />
                <input
                  v-model="variable.value"
                  aria-label="Значение переменной"
                  placeholder="Значение"
                  spellcheck="false"
                  @input="onEnvironmentInput"
                />
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Удалить переменную"
                  @click="removeEnvironmentVariable(index)"
                >
                  <X :size="14" />
                </button>
              </div>
            </div>
            <p class="muted small">
              Имена должны иметь формат <code>NAME</code>. Значения хранятся открыто и видны через API и Docker.
            </p>
            <div class="script-command-preview">
              <span>Команда</span>
              <code v-if="form.entrypoint"
                >python {{ form.entrypoint }}{{ form.arguments.trim() ? ` ${form.arguments.trim()}` : "" }}</code
              >
              <code v-else class="muted">{{ form.files.length ? "entrypoint не выбран" : "файлы не выбраны" }}</code>
            </div>
            <div class="script-config-actions">
              <button class="primary-button" type="submit">Готово</button>
            </div>
          </form>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="configurationOpen && mode === 'edit'" class="modal-backdrop" @click.self="configurationOpen = false">
        <div
          ref="configurationDialog"
          class="script-config-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="script-configuration-title"
        >
          <div class="preview-dialog-head">
            <h2 id="script-configuration-title">Конфигурация</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="configurationOpen = false"
            >
              <X :size="18" />
            </button>
          </div>
          <form class="script-config-form" @submit.prevent="configurationOpen = false">
            <label>
              Python
              <AppSelect
                v-model="form.python_version"
                :options="pythonVersionOptions"
                @update:model-value="formDirty = true"
              />
            </label>
            <div class="script-config-resources">
              <label>
                CPU (ядер)
                <input
                  v-model.number="form.cpu_cores"
                  type="text"
                  inputmode="decimal"
                  required
                  @input="formDirty = true"
                />
              </label>
              <label>
                RAM (МБ)
                <input
                  v-model.number="form.mem_mb"
                  type="text"
                  inputmode="numeric"
                  required
                  @input="formDirty = true"
                />
              </label>
            </div>
            <label>
              Timeout (мин, 0 = ∞)
              <input
                v-model.number="form.timeout_minutes"
                type="text"
                inputmode="numeric"
                required
                @input="formDirty = true"
              />
            </label>
            <div class="script-config-actions">
              <button class="primary-button" type="submit">Готово</button>
            </div>
          </form>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="runDrawer" class="modal-backdrop" @click.self="closeRunsDrawer">
        <div
          ref="runsDialog"
          class="executor-task-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="script-runs-title"
        >
          <div class="preview-dialog-head">
            <h2 id="script-runs-title">Запуски: {{ runDrawer.scriptName }}</h2>
            <div class="preview-dialog-actions">
              <button
                class="icon-button modal-close-button"
                type="button"
                aria-label="Закрыть"
                @click="closeRunsDrawer"
              >
                <X :size="18" />
              </button>
            </div>
          </div>

          <div class="executor-task-layout">
            <div class="executor-task-list">
              <table>
                <thead>
                  <tr>
                    <th>ID</th>
                    <th>Хост</th>
                    <th>Статус</th>
                    <th>Exit</th>
                    <th>Старт</th>
                    <th>Финиш</th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="run in drawerRuns"
                    :key="run.id"
                    :class="{ selected: selectedRun?.id === run.id }"
                    @click="selectedRunId = run.id"
                  >
                    <td class="mono" data-label="ID">
                      <button
                        class="table-row-select"
                        type="button"
                        :aria-current="selectedRun?.id === run.id ? 'true' : undefined"
                        @click.stop="selectedRunId = run.id"
                      >
                        {{ run.id }}
                      </button>
                    </td>
                    <td data-label="Хост">{{ run.runner_host_name || "epsgen" }}</td>
                    <td data-label="Статус">
                      <span class="run-badge" :class="statusBadgeClass(run.status)">{{ run.status }}</span>
                    </td>
                    <td data-label="Exit">{{ run.exit_code ?? "—" }}</td>
                    <td data-label="Старт">{{ shortDate(run.started_at) }}</td>
                    <td data-label="Финиш">{{ run.finished_at ? shortDate(run.finished_at) : "—" }}</td>
                  </tr>
                  <tr v-if="!runsLoading && drawerRuns.length === 0">
                    <td colspan="6"><div class="empty-state">Запусков ещё не было</div></td>
                  </tr>
                </tbody>
              </table>
            </div>

            <div class="executor-task-detail" v-if="selectedRun">
              <div class="executor-task-detail-head">
                <strong>
                  <span class="run-badge" :class="statusBadgeClass(selectedRun.status)">{{ selectedRun.status }}</span>
                </strong>
                <span>{{ selectedRun.id }}</span>
              </div>
              <div class="detail-grid compact">
                <div>
                  <span>Хост</span>
                  <strong>{{ selectedRun.runner_host_name || "epsgen" }}</strong>
                </div>
                <div>
                  <span>Exit code</span>
                  <strong>{{ selectedRun.exit_code ?? "—" }}</strong>
                </div>
                <div>
                  <span>Старт</span>
                  <strong>{{ shortDate(selectedRun.started_at) }}</strong>
                </div>
                <div>
                  <span>Финиш</span>
                  <strong>{{ selectedRun.finished_at ? shortDate(selectedRun.finished_at) : "—" }}</strong>
                </div>
                <div>
                  <span>Длительность</span>
                  <strong>{{ runDuration(selectedRun) }}</strong>
                </div>
              </div>
              <div v-if="selectedRun.error" class="executor-task-error">{{ selectedRun.error }}</div>
              <pre v-if="selectedRun.log_tail" class="executor-task-output">{{ selectedRun.log_tail }}</pre>
              <div v-else-if="!selectedRun.error" class="empty-state">Лога ещё нет</div>
            </div>
            <div class="executor-task-detail" v-else>
              <div class="empty-state">Выберите запуск слева</div>
            </div>
          </div>
        </div>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="liveStream" class="modal-backdrop" @click.self="closeLiveStream">
        <div
          ref="liveDialog"
          class="preview-dialog stream-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="script-live-title"
        >
          <div class="preview-dialog-head">
            <h2 id="script-live-title">
              Live: {{ liveStream.scriptName }}
              <span class="mono small muted">{{ liveStream.runId }}</span>
            </h2>
            <div class="preview-dialog-actions">
              <span class="run-badge" :class="streamBadgeClass(liveStreamStatus)">{{
                streamBadgeLabel(liveStreamStatus)
              }}</span>
              <button
                class="icon-button modal-close-button"
                type="button"
                aria-label="Закрыть"
                @click="closeLiveStream"
              >
                <X :size="18" />
              </button>
            </div>
          </div>
          <div class="preview-dialog-body stream-body">
            <ScriptTerminal :run-id="liveStream.runId" @status="onTerminalStatus" @ended="onTerminalEnded" />
          </div>
        </div>
      </div>
    </Transition>

    <AppPrompt ref="promptDialog" />
    <AppContextMenu ref="contextMenu" @select="onTreeMenuSelect" />
  </section>
</template>
