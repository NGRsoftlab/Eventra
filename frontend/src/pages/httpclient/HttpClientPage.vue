<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, toRaw, watch } from "vue";
import {
  Check,
  ChevronRight,
  Copy,
  Download,
  FileDown,
  GripVertical,
  History,
  Share2,
  Layers,
  Lock,
  Paperclip,
  Pencil,
  Plus,
  Save,
  Send,
  Trash2,
  Upload,
  X,
} from "lucide-vue-next";
import AppPrompt from "../../shared/ui/AppPrompt.vue";
import AppSelect from "../../shared/ui/AppSelect.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import CodeEditor from "../../shared/ui/CodeEditor.vue";
import { useViewportHeight } from "../../shared/ui/useViewportHeight";
import { sendHttpExchange } from "../../shared/api/client";
import type { HttpExchangeHeader, HttpExchangeResponse } from "../../shared/api/types";
import {
  collectUnresolved,
  emptyVariable,
  resolveVariables,
  variableCompletion,
  variableValues,
  type Variable,
} from "./variables";
import { emptyPostAction, postActionSourceLabels, runPostActions, type PostAction } from "./post-actions";
import {
  cloneDraft,
  defaultHeaderRows,
  emptyAuth,
  emptyDraft,
  emptyFormRow,
  emptyRow,
  newID,
  requestToCurl,
  storableRequest,
  type AuthKind,
  type BodyKind,
  type FormRow,
  type KeyValueRow,
  type RequestDraft,
  type SavedRequest,
} from "./request";
import { EXPORT_FORMAT, EXPORT_VERSION, parseImportFile } from "./collection-import";
import { looksLikeCurl, parseCurl } from "./curl-import";
import { createProfileSync, isStorageUnavailable, loadProfile } from "./profile-storage";
import {
  appendHistory,
  clearHistory as clearRemoteHistory,
  listHistory,
  readHistoryPayload,
  removeHistoryEntry,
  stripHistoryResponses,
} from "./history-storage";
import { createDraftSync, loadDrafts, parkableResult, type DraftSyncState } from "./draft-storage";
import { fetchHttpShareTargets, shareHttpRequests, type HttpShareTarget } from "../../shared/api/http-share";
import VariableInput from "./VariableInput.vue";
import { jsonCommentTokens, stripJsonComments } from "./jsonc";
import { useAppStore } from "../../app/state/store";
import { cacheEntries, dropCache, readCache, writeCache } from "./session-cache";
import { setContextMenuActions, writeClipboard } from "../../shared/ui/context-menu";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";

type PreparedBody = {
  body: string;
  encoding: "text" | "base64";
  contentType: string;
  forceContentType: boolean;
};

type HistoryEntry = {
  id: string;
  method: string;
  url: string;
  status: number;
  error: string;
  durationMs: number;
  at: string;
  stored?: boolean;
  hasResponse?: boolean;
};

// received_at is added on the client: the API payload has no timestamp, and a
// restored response needs to show when it actually arrived.
type ResultPayload = HttpExchangeResponse & { received_at?: string };

type SessionState = {
  sideTab: "collection" | "history";
  requestTab: "params" | "auth" | "headers" | "body" | "actions" | "settings";
};

const SESSION_KEY = "session";
// The only thing still kept in the browser: a display preference whose loss
// costs nothing. Requests, variables, history and drafts all live in the
// database now.
const SETTINGS_KEY = "epsgen-http-settings";
// Mirrors storage.HTTPHistoryLimit. The server trims to the same number inside
// the insert, so this only keeps the rendered list from briefly disagreeing.
const HISTORY_LIMIT = 50;

// The backend caps a request payload at 32 MB and base64 inflates by a third,
// so refuse oversized attachments before they are read into memory.
const MAX_ATTACHMENT_BYTES = 20 * 1024 * 1024;

// Responses larger than this are kept in history as metadata only.
const MAX_STORED_RESPONSE_BYTES = 10 * 1024 * 1024;

// CodeMirror builds a syntax tree and a line layout for the whole document, so
// a multi-megabyte body costs hundreds of megabytes of heap. Past this size the
// body is shown as a card until the user explicitly asks to render it.
const MAX_RENDERED_BODY_BYTES = 512 * 1024;

// Pretty-printing keeps a second copy of the body in memory.
const MAX_PRETTY_BODY_BYTES = 256 * 1024;

// Double braces cannot be written inline in a Vue template.
const variableExample = "{{token}}";

const methodOptions = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"].map((value) => ({
  value,
  label: value,
}));

const bodyKindOptions: Array<{ value: BodyKind; label: string }> = [
  { value: "none", label: "Без тела" },
  { value: "json", label: "JSON" },
  { value: "text", label: "Text" },
  { value: "xml", label: "XML" },
  { value: "form", label: "Form URL-encoded" },
  { value: "multipart", label: "Form Data (multipart)" },
  { value: "binary", label: "Файл (binary)" },
];

// Only the types whose extension cannot be derived from the MIME subtype.
const contentTypeExtensions: Record<string, string> = {
  "text/plain": "txt",
  "text/markdown": "md",
  "application/octet-stream": "bin",
  "application/x-tar": "tar",
  "application/x-7z-compressed": "7z",
  "application/x-bzip2": "bz2",
  "application/java-archive": "jar",
  "application/vnd.ms-excel": "xls",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "xlsx",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "docx",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
  "image/jpeg": "jpg",
  "image/svg+xml": "svg",
  "audio/mpeg": "mp3",
  "video/quicktime": "mov",
};

const textBodyContentTypes: Partial<Record<BodyKind, string>> = {
  json: "application/json",
  text: "text/plain; charset=utf-8",
  xml: "application/xml",
  form: "application/x-www-form-urlencoded",
};

const { requestConfirm, showToast } = useAppStore();

const draft = ref<RequestDraft>(emptyDraft());
const params = ref<KeyValueRow[]>([emptyRow()]);
const requestTab = ref<"params" | "auth" | "headers" | "body" | "actions" | "settings">("params");
const responseTab = ref<"body" | "headers" | "details">("body");
const sending = ref(false);
// shallowRef: a response body can be megabytes and deep reactivity would walk
// and proxy it on every assignment for no benefit.
const result = shallowRef<ResultPayload | null>(null);
const copied = ref(false);
const prettyBody = ref(true);
const forceRenderBody = ref(false);
const actionReport = ref("");
const collection = ref<SavedRequest[]>([]);
const history = ref<HistoryEntry[]>([]);
const activeSavedID = ref<string | null>(null);
const initialDraftID = newID();
const drafts = ref<Array<{ id: string; method: string; url: string }>>([
  { id: initialDraftID, method: "GET", url: "" },
]);
const activeDraftID = ref(initialDraftID);
const sideTab = ref<"collection" | "history">("collection");
const collectionMessage = ref("");

const variables = ref<Variable[]>([]);
const varsModalOpen = ref(false);
const varsDraft = ref<Variable[]>([]);
const storeResponses = ref(false);

// Set when the backend cannot store anything for this user — no database, no
// encryption key, or a role without the HTTP client. The page keeps working in
// memory but says plainly that nothing is being kept.
const storageUnavailable = ref("");
// Shown continuously next to the tab list. With no local copy left, "not saved"
// has to be visible rather than something to catch in a five-second toast.
const draftState = ref<DraftSyncState>("idle");

// Toasts come from the app store so profile saves read the same as every other
// save in epsgen.
const profileToasts = {
  onSaved: (message: string) => showToast(message, "success"),
  onError: (message: string) => showToast(message, "error"),
};
const profileSync = createProfileSync(profileToasts);
const draftSync = createDraftSync(true, {
  onState: (state, message) => {
    draftState.value = state;
    if (state === "error" && message) draftError.value = message;
    if (state === "saved") draftError.value = "";
  },
});
const draftError = ref("");

// One flag for every open tab on purpose: the whole working state travels in a
// single request, so the tabs are all stored or all pending together. "idle" is
// the state right after a load, when everything on screen came from the server
// and is therefore saved by definition.
const draftSaved = computed(() => draftState.value === "saved" || draftState.value === "idle");

const draftStateHint = computed(() => {
  switch (draftState.value) {
    case "pending":
      return "Черновик не сохранён — сохранится в течение 30 секунд";
    case "error":
      return `Черновик не сохранён: ${draftError.value}`;
    default:
      return "Черновик сохранён";
  }
});

const varValues = computed(() => variableValues(variables.value));

const promptDialog = ref<InstanceType<typeof AppPrompt> | null>(null);

const sidePanel = ref<HTMLElement | null>(null);
const viewportHeight = useViewportHeight();
const sidePanelStyle = computed(() => {
  const top = sidePanel.value?.getBoundingClientRect().top ?? 190;
  return { maxHeight: `${Math.max(240, viewportHeight.value - top - 24)}px` };
});

// Stable function so the editor is never rebuilt.
const variableCompletionSource = variableCompletion(() => variableNames.value);

const response = computed(() => result.value?.response ?? null);

const statusClass = computed(() => {
  const status = response.value?.status ?? 0;
  if (status >= 500) return "status-5xx";
  if (status >= 400) return "status-4xx";
  if (status >= 300) return "status-3xx";
  if (status >= 200) return "status-2xx";
  return "";
});

const responseIsBinary = computed(() => response.value?.body_encoding === "base64");

const responseLanguage = computed(() => {
  const type = (response.value?.content_type || "").toLowerCase();
  return type.includes("json") ? "json" : "text";
});

const responseTooLarge = computed(() => (response.value?.body_bytes ?? 0) > MAX_RENDERED_BODY_BYTES);
const canPrettyPrint = computed(
  () => responseLanguage.value === "json" && (response.value?.body_bytes ?? 0) <= MAX_PRETTY_BODY_BYTES
);
const renderBody = computed(() => !responseIsBinary.value && (!responseTooLarge.value || forceRenderBody.value));

// Binary payloads are never rendered — the body here is the raw base64 and is
// only reachable through the copy button.
const responseBody = computed(() => {
  const current = response.value;
  if (!current) return "";
  if (current.body_encoding === "base64") {
    return current.body;
  }
  if (prettyBody.value && canPrettyPrint.value && current.body.trim()) {
    try {
      return JSON.stringify(JSON.parse(current.body), null, 2);
    } catch {
      return current.body;
    }
  }
  return current.body;
});

const activeHeaders = computed(() => draft.value.headers.filter((row) => row.enabled && row.name.trim()));

const bodyRowCount = computed(() => {
  switch (draft.value.bodyKind) {
    case "none":
      return 0;
    case "form":
      return draft.value.formRows.filter((row) => row.enabled && row.name.trim()).length;
    case "multipart":
      return draft.value.multipartRows.filter((row) => row.enabled && row.name.trim()).length;
    case "binary":
      return draft.value.binaryFile ? 1 : 0;
    default:
      return draft.value.body.trim() ? 1 : 0;
  }
});

const requestTabs = computed(() => [
  { key: "params" as const, label: "Params", count: params.value.filter((row) => row.name.trim()).length },
  {
    key: "auth" as const,
    label: "Authorization",
    count: draft.value.auth.kind === "none" ? 0 : 1,
  },
  { key: "headers" as const, label: "Headers", count: activeHeaders.value.length },
  { key: "body" as const, label: "Body", count: bodyRowCount.value },
  {
    key: "actions" as const,
    label: "Post-response",
    count: draft.value.postActions.filter((action) => action.enabled && action.variable.trim()).length,
  },
  { key: "settings" as const, label: "Settings", count: 0 },
]);

const postActionSourceOptions = (Object.keys(postActionSourceLabels) as Array<keyof typeof postActionSourceLabels>).map(
  (value) => ({ value, label: postActionSourceLabels[value] })
);

const actionHint = "Пример: JSON-путь data.access_token → переменная token, дальше в заголовке Authorization.";

// Read-only echo of what the Authorization tab will add, so the header and the
// query param are visible where the user expects to see them.
const authPreview = computed(() => (draft.value.auth.kind === "none" ? null : authHeader()));
const authQueryPreview = computed(() => {
  const auth = draft.value.auth;
  if (auth.kind !== "apikey" || auth.keyIn !== "query" || !auth.keyName.trim()) return null;
  return { name: resolve(auth.keyName.trim()), value: resolve(auth.keyValue) };
});

const showDefaults = ref(false);
const enabledDefaultHeaders = computed(() => draft.value.defaultHeaders.filter((row) => row.enabled).length);

const authKindOptions: Array<{ value: AuthKind; label: string }> = [
  { value: "none", label: "Без авторизации" },
  { value: "basic", label: "Basic" },
  { value: "bearer", label: "Bearer Token" },
  { value: "apikey", label: "API Key" },
];

const authHint = computed(() => {
  switch (draft.value.auth.kind) {
    case "basic":
      return "Логин и пароль кодируются в base64 и уходят заголовком Authorization: Basic.";
    case "bearer":
      return "Уходит заголовком Authorization: Bearer <токен>.";
    case "apikey":
      return "Ключ добавляется заголовком или параметром запроса — на выбор.";
    default:
      return "Заголовок Authorization не добавляется; при необходимости задайте его вручную во вкладке «Заголовки».";
  }
});

const NEW_VARIABLE_OPTION = "__new__";

const variableNames = computed(() => variables.value.map((variable) => variable.name.trim()).filter(Boolean));

// The current value is always included as an option, so a name that does not
// exist yet still shows up instead of falling back to the placeholder.
function variableOptionsFor(current: string) {
  const names = [...variableNames.value];
  const trimmed = current.trim();
  if (trimmed && !names.includes(trimmed)) names.push(trimmed);
  return [
    ...names.map((name) => ({ value: name, label: name })),
    { value: NEW_VARIABLE_OPTION, label: "Новая переменная…" },
  ];
}

async function pickVariable(action: PostAction, value: string) {
  if (value !== NEW_VARIABLE_OPTION) {
    action.variable = value;
    ensureActionRow();
    return;
  }
  const name = await promptDialog.value?.show({
    title: "Новая переменная",
    label: "Имя переменной",
    placeholder: "token",
  });
  const trimmed = name?.trim();
  if (!trimmed) return;
  action.variable = trimmed;
  ensureActionRow();
}

const bodyHint = computed(() => {
  switch (draft.value.bodyKind) {
    case "none":
      return "Запрос уйдёт без тела.";
    case "form":
      return "Поля кодируются как name=value через & и уходят с Content-Type: application/x-www-form-urlencoded.";
    case "multipart":
      return "Тело собирается в multipart/form-data с собственной границей — заголовок Content-Type задаётся автоматически.";
    case "binary":
      return "Файл уходит как есть, байт в байт; Content-Type берётся из типа файла.";
    case "json":
      return "Комментарии // и /* */ (Ctrl+/) вырезаются перед отправкой вместе с запятой, оставшейся висеть перед } или ].";
    default:
      return "Текст уходит в теле как есть, в кодировке UTF-8.";
  }
});

function formatBytes(bytes: number) {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}

function formatMS(ms: number) {
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)} с`;
  return `${ms.toFixed(0)} мс`;
}

// The URL field owns the query string. Params are re-parsed out of it when the
// field is edited directly, and written back when a row changes.
function parseParamsFromURL() {
  const raw = draft.value.url;
  const index = raw.indexOf("?");
  if (index < 0) {
    params.value = [emptyRow()];
    return;
  }
  const parsed = new URLSearchParams(raw.slice(index + 1));
  const rows: KeyValueRow[] = [];
  parsed.forEach((value, name) => rows.push({ enabled: true, name, value }));
  rows.push(emptyRow());
  params.value = rows;
}

function applyParamsToURL() {
  const raw = draft.value.url;
  const index = raw.indexOf("?");
  const base = index < 0 ? raw : raw.slice(0, index);
  const query = params.value
    .filter((row) => row.enabled && row.name.trim())
    .map((row) => `${encodeURIComponent(row.name.trim())}=${encodeURIComponent(row.value)}`)
    .join("&");
  draft.value.url = query ? `${base}?${query}` : base;
}

function ensureTrailingRow<T extends KeyValueRow>(rows: T[], make: () => T) {
  const last = rows[rows.length - 1];
  if (!last || last.name.trim() || last.value.trim()) {
    rows.push(make());
  }
}

function onParamInput() {
  ensureTrailingRow(params.value, emptyRow);
  applyParamsToURL();
}

function onUrlPaste(event: ClipboardEvent) {
  const text = event.clipboardData?.getData("text") ?? "";
  if (!looksLikeCurl(text)) return;
  event.preventDefault();
  const outcome = parseCurl(text);
  if (!outcome.ok) {
    showToast(outcome.error, "error");
    return;
  }
  draft.value = cloneDraft(outcome.draft);
  parseParamsFromURL();
  actionReport.value = "";
  result.value = null;
  showToast("curl разобран по вкладкам", "success");
}

function onHeaderInput() {
  ensureTrailingRow(draft.value.headers, emptyRow);
}

function onFormInput(rows: FormRow[]) {
  ensureTrailingRow(rows, () => emptyFormRow());
}

function removeParam(index: number) {
  params.value.splice(index, 1);
  if (!params.value.length) params.value.push(emptyRow());
  applyParamsToURL();
}

function removeHeader(index: number) {
  draft.value.headers.splice(index, 1);
  if (!draft.value.headers.length) draft.value.headers.push(emptyRow());
}

function removeFormRow(rows: FormRow[], index: number) {
  rows.splice(index, 1);
  if (!rows.length) rows.push(emptyFormRow());
}

function ensureActionRow() {
  const actions = draft.value.postActions;
  const last = actions[actions.length - 1];
  if (!last || last.expression.trim() || last.variable.trim()) actions.push(emptyPostAction());
}

function removeAction(index: number) {
  draft.value.postActions.splice(index, 1);
  if (!draft.value.postActions.length) draft.value.postActions.push(emptyPostAction());
}

function pickRowFile(event: Event, row: FormRow) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0] || null;
  if (file && file.size > MAX_ATTACHMENT_BYTES) {
    showToast(`Файл больше ${formatBytes(MAX_ATTACHMENT_BYTES)} — отправка не поддерживается`, "error");
    input.value = "";
    return;
  }
  row.file = file;
  row.fileName = file?.name || "";
  onFormInput(draft.value.multipartRows);
}

function pickBinaryFile(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0] || null;
  if (file && file.size > MAX_ATTACHMENT_BYTES) {
    showToast(`Файл больше ${formatBytes(MAX_ATTACHMENT_BYTES)} — отправка не поддерживается`, "error");
    input.value = "";
    return;
  }
  draft.value.binaryFile = file;
  draft.value.binaryFileName = file?.name || "";
}

function blobToBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error || new Error("не удалось прочитать файл"));
    reader.onload = () => {
      const raw = String(reader.result || "");
      resolve(raw.slice(raw.indexOf(",") + 1));
    };
    reader.readAsDataURL(blob);
  });
}

function base64ToBytes(value: string) {
  const binary = window.atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

async function buildMultipartBody(rows: FormRow[]): Promise<PreparedBody> {
  const boundary = `----epsgen${newID()}`;
  const parts: BlobPart[] = [];
  for (const row of rows) {
    const name = resolve(row.name.trim());
    if (!row.enabled || !name) continue;
    parts.push(`--${boundary}\r\n`);
    if (row.kind === "file") {
      if (!row.file) continue;
      parts.push(`Content-Disposition: form-data; name="${name}"; filename="${row.file.name}"\r\n`);
      parts.push(`Content-Type: ${row.file.type || "application/octet-stream"}\r\n\r\n`);
      parts.push(row.file);
    } else {
      parts.push(`Content-Disposition: form-data; name="${name}"\r\n\r\n`);
      parts.push(resolve(row.value));
    }
    parts.push("\r\n");
  }
  parts.push(`--${boundary}--\r\n`);
  return {
    body: await blobToBase64(new Blob(parts)),
    encoding: "base64",
    contentType: `multipart/form-data; boundary=${boundary}`,
    forceContentType: true,
  };
}

function resolve(input: string) {
  return resolveVariables(input, varValues.value);
}

async function buildBody(): Promise<PreparedBody> {
  const kind = draft.value.bodyKind;
  if (kind === "none") {
    return { body: "", encoding: "text", contentType: "", forceContentType: false };
  }
  if (kind === "form") {
    const encoded = draft.value.formRows
      .filter((row) => row.enabled && row.name.trim())
      .map((row) => `${encodeURIComponent(resolve(row.name.trim()))}=${encodeURIComponent(resolve(row.value))}`)
      .join("&");
    return {
      body: encoded,
      encoding: "text",
      contentType: textBodyContentTypes.form || "",
      forceContentType: false,
    };
  }
  if (kind === "multipart") {
    return buildMultipartBody(draft.value.multipartRows);
  }
  if (kind === "binary") {
    const file = draft.value.binaryFile;
    if (!file) {
      throw new Error("Выберите файл для отправки");
    }
    return {
      body: await blobToBase64(file),
      encoding: "base64",
      contentType: file.type || "application/octet-stream",
      forceContentType: true,
    };
  }
  return {
    body: resolve(textBody()),
    encoding: "text",
    contentType: textBodyContentTypes[kind] || "",
    forceContentType: false,
  };
}

function textBody() {
  return draft.value.bodyKind === "json" ? stripJsonComments(draft.value.body) : draft.value.body;
}

function base64Text(value: string) {
  const bytes = new TextEncoder().encode(value);
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary);
}

function authHeader(): HttpExchangeHeader | null {
  const auth = draft.value.auth;
  if (auth.kind === "basic") {
    return {
      name: "Authorization",
      value: `Basic ${base64Text(`${resolve(auth.username)}:${resolve(auth.password)}`)}`,
    };
  }
  if (auth.kind === "bearer" && auth.token.trim()) {
    return { name: "Authorization", value: `Bearer ${resolve(auth.token.trim())}` };
  }
  if (auth.kind === "apikey" && auth.keyIn === "header" && auth.keyName.trim()) {
    return { name: resolve(auth.keyName.trim()), value: resolve(auth.keyValue) };
  }
  return null;
}

// Later sources win by header name: defaults, then explicit rows, then auth.
function buildHeaders(prepared: PreparedBody): HttpExchangeHeader[] {
  const headers: HttpExchangeHeader[] = [];
  const put = (name: string, value: string) => {
    const index = headers.findIndex((header) => header.name.toLowerCase() === name.toLowerCase());
    if (index >= 0) headers[index] = { name, value };
    else headers.push({ name, value });
  };

  for (const row of draft.value.defaultHeaders) {
    if (row.enabled && row.name.trim()) put(row.name.trim(), resolve(row.value));
  }
  for (const row of activeHeaders.value) {
    put(resolve(row.name.trim()), resolve(row.value));
  }
  const auth = authHeader();
  if (auth) put(auth.name, auth.value);

  const hasContentType = headers.some((header) => header.name.toLowerCase() === "content-type");
  if (prepared.contentType && (prepared.forceContentType || (!hasContentType && prepared.body))) {
    put("Content-Type", prepared.contentType);
  }
  return headers;
}

// Everything that can carry a {{variable}} is checked up front: sending a
// literal "{{token}}" as an auth header just burns a round trip.
function unresolvedInRequest() {
  const auth = draft.value.auth;
  const inputs = [draft.value.url, auth.username, auth.password, auth.token, auth.keyName, auth.keyValue];
  for (const row of activeHeaders.value) inputs.push(row.name, row.value);
  for (const row of draft.value.defaultHeaders) if (row.enabled) inputs.push(row.value);
  if (draft.value.bodyKind === "form" || draft.value.bodyKind === "multipart") {
    const rows = draft.value.bodyKind === "form" ? draft.value.formRows : draft.value.multipartRows;
    for (const row of rows) {
      if (!row.enabled) continue;
      inputs.push(row.name);
      if (row.kind !== "file") inputs.push(row.value);
    }
  } else if (draft.value.bodyKind !== "none" && draft.value.bodyKind !== "binary") {
    inputs.push(textBody());
  }
  return collectUnresolved(inputs, varValues.value);
}

function requestURL() {
  const url = resolve(draft.value.url.trim());
  const auth = draft.value.auth;
  if (auth.kind !== "apikey" || auth.keyIn !== "query" || !auth.keyName.trim()) return url;
  const pair = `${encodeURIComponent(resolve(auth.keyName.trim()))}=${encodeURIComponent(resolve(auth.keyValue))}`;
  return `${url}${url.includes("?") ? "&" : "?"}${pair}`;
}

async function send() {
  if (sending.value) return;
  if (!draft.value.url.trim()) {
    showToast("Укажите URL", "error");
    return;
  }
  const missing = unresolvedInRequest();
  if (missing.length) {
    showToast(`Не заданы переменные: ${missing.join(", ")}`, "error");
    return;
  }
  sending.value = true;
  // Releases the previous body before the next one is parsed, so two large
  // responses are never held at once.
  result.value = null;
  actionReport.value = "";
  forceRenderBody.value = false;
  try {
    const prepared = await buildBody();
    const payload: ResultPayload = await sendHttpExchange({
      method: draft.value.method,
      url: requestURL(),
      headers: buildHeaders(prepared),
      body: prepared.body,
      body_encoding: prepared.encoding,
      timeout_ms: draft.value.timeoutMs,
      follow_redirects: draft.value.followRedirects,
      insecure_skip_verify: draft.value.insecureSkipVerify,
    });
    payload.received_at = new Date().toISOString();
    result.value = payload;
    rememberCurrent();
    responseTab.value = "body";
    applyPostActions(payload);
    await pushHistory(payload);
  } catch (err) {
    result.value = null;
    showToast(err instanceof Error ? err.message : String(err), "error");
  } finally {
    sending.value = false;
  }
}

function applyPostActions(payload: HttpExchangeResponse) {
  const active = draft.value.postActions.filter((action) => action.enabled && action.variable.trim());
  if (!active.length || !payload.response) return;

  const outcome = runPostActions(active, payload.response);
  for (const { variable, value } of outcome.applied) {
    const existing = variables.value.find((item) => item.name.trim() === variable);
    if (existing) {
      existing.value = value;
    } else {
      variables.value.push({ enabled: true, name: variable, value });
    }
  }
  if (outcome.applied.length) persistVariables();

  const saved = outcome.applied.map((item) => item.variable).join(", ");
  const parts: string[] = [];
  if (saved) parts.push(`сохранено: ${saved}`);
  if (outcome.errors.length) parts.push(outcome.errors.join("; "));
  actionReport.value = parts.join(" · ");
}

async function pushHistory(payload: HttpExchangeResponse) {
  const id = newID();
  const at = new Date().toISOString();
  const entry: HistoryEntry = {
    id,
    method: payload.sent.method,
    url: payload.sent.url,
    status: payload.response?.status ?? 0,
    error: payload.error || "",
    durationMs: payload.duration_ms,
    at,
  };

  const saved = await appendHistory(entry, historyPayloadFor(payload));
  if (saved.error && !storageUnavailable.value) {
    showToast(`История не сохранена: ${saved.error}`, "error");
  }
  entry.stored = saved.stored;
  entry.hasResponse = saved.hasResponse;

  history.value.unshift(entry);
  // The server trims its own copy inside the insert; this keeps the rendered
  // list from disagreeing with it until the next load.
  history.value = history.value.slice(0, HISTORY_LIMIT);
}

// The request snapshot is always kept; only the response depends on the toggle,
// since that is the part that can weigh megabytes.
//
// Nothing binary is stored. Attached files are already dropped by
// storableDraft, and a binary response body is dropped here: base64 is how the
// exchange endpoint reports a body that is not valid UTF-8, and there is no
// reason to keep a downloaded archive in the history. The rest of the response
// — status, headers, timings, and the body_encoding that says why the body is
// missing — is kept, so a replayed entry still shows what happened.
function historyPayloadFor(payload: HttpExchangeResponse) {
  const entry = {
    request: storableDraft(draft.value),
    response: undefined as unknown,
    bodyDropped: false,
  };
  if (!storeResponses.value) return entry;

  const response = payload.response;
  const binary = response?.body_encoding === "base64";
  const tooLarge = (response?.body_bytes ?? 0) > MAX_STORED_RESPONSE_BYTES;
  if (response && (binary || tooLarge)) {
    entry.response = { ...payload, response: { ...response, body: "" } };
    entry.bodyDropped = true;
  } else {
    entry.response = payload;
  }
  return entry;
}

async function copyResponse() {
  try {
    await navigator.clipboard.writeText(responseBody.value);
    copied.value = true;
    window.setTimeout(() => (copied.value = false), 1500);
  } catch {
    showToast("Не удалось скопировать в буфер обмена", "error");
  }
}

function extensionForContentType(contentType: string) {
  const type = contentType.split(";")[0].trim().toLowerCase();
  if (!type) return "bin";
  if (contentTypeExtensions[type]) return contentTypeExtensions[type];
  // application/vnd.…+json, image/svg+xml and friends carry the useful part
  // after the last "+", everything else falls back to the subtype itself.
  const subtype = type.slice(type.indexOf("/") + 1);
  const suffix = subtype.includes("+") ? subtype.slice(subtype.lastIndexOf("+") + 1) : subtype;
  return /^[a-z0-9.-]{1,12}$/.test(suffix) ? suffix : "bin";
}

function responseFileName() {
  const current = response.value;
  const disposition = current?.headers.find((header) => header.name.toLowerCase() === "content-disposition");
  const match = disposition?.value.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i);
  if (match) {
    // The server named the file, so its extension is authoritative.
    return decodeURIComponent(match[1]);
  }

  let base = "response";
  try {
    const path = new URL(result.value?.sent.url || "").pathname;
    const tail = path.split("/").filter(Boolean).pop();
    if (tail) base = tail;
  } catch {
    // Keeps the generic base name.
  }
  if (/\.[a-z0-9]{1,12}$/i.test(base)) return base;
  return `${base}.${extensionForContentType(current?.content_type || "")}`;
}

function downloadResponse() {
  const current = response.value;
  if (!current) return;
  const bytes =
    current.body_encoding === "base64" ? base64ToBytes(current.body) : new TextEncoder().encode(current.body);
  const blob = new Blob([bytes as BlobPart], { type: current.content_type || "application/octet-stream" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = responseFileName();
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

function newRequest() {
  const id = newID();
  drafts.value.push({ id, method: "GET", url: "" });
  void activateSlot(null, emptyDraft, id);
}

async function saveRequest() {
  const url = draft.value.url.trim();
  if (!url) {
    showToast("Укажите URL перед сохранением", "error");
    return;
  }
  const snapshot = cloneDraft(draft.value);
  const existing = collection.value.find((item) => item.id === activeSavedID.value);
  let savedName: string;
  if (existing) {
    Object.assign(existing, snapshot);
    savedName = existing.name;
  } else {
    const name = await promptDialog.value?.show({
      title: "Сохранить запрос",
      label: "Название",
      value: `${draft.value.method} ${url}`,
      confirmLabel: "Сохранить",
    });
    if (name === null || name === undefined) return;
    const saved: SavedRequest = { ...snapshot, id: newID(), name: name.trim() || url };
    collection.value.unshift(saved);
    // The draft became a saved request, so its slot and its row are retired.
    forgetSlot(slotKey(null));
    const entry = drafts.value.find((item) => item.id === activeDraftID.value);
    if (drafts.value.length > 1) {
      drafts.value = drafts.value.filter((item) => item.id !== activeDraftID.value);
      activeDraftID.value = drafts.value[0].id;
    } else if (entry) {
      entry.method = "GET";
      entry.url = "";
    }
    activeSavedID.value = saved.id;
    savedName = saved.name;
  }
  persistCollection(`Запрос "${savedName}" сохранён`);
}

type SlotState = { draft: RequestDraft; params: KeyValueRow[]; result: ResultPayload | null };

// A slot is either a saved request or one of the open drafts; both keep their
// edits and last response for the duration of the browser session.
function slotKey(savedID: string | null, draftID = activeDraftID.value) {
  return savedID ? `saved:${savedID}` : `draft:${draftID}`;
}

// The in-memory copy still holds File handles so the current session can send
// them; they are dropped on the way to the server, which is why a reload asks
// for the file again.
function serializableSlot(): SlotState {
  const copy = cloneDraft(draft.value);
  copy.binaryFile = copy.binaryFile ? toRaw(copy.binaryFile) : null;
  copy.formRows = copy.formRows.map((row) => ({ ...row, file: row.file ? toRaw(row.file) : null }));
  copy.multipartRows = copy.multipartRows.map((row) => ({ ...row, file: row.file ? toRaw(row.file) : null }));
  return {
    draft: copy,
    params: params.value.map((row) => ({ ...row })),
    result: toRaw(result.value),
  };
}

// Parks the working state of the request being left. The in-memory cache keeps
// switching instant; the timed sync is what survives a reload.
function rememberCurrent() {
  parkCurrent();
  draftSync.touch();
}

function parkCurrent() {
  writeCache(slotKey(activeSavedID.value), serializableSlot());
}

// Everything parked is already in the module cache: the slots arrive from the
// server on mount and are written back there, so there is nothing to await.
function readSlot(key: string): SlotState | undefined {
  return readCache<SlotState>(key);
}

// What a slot looks like on the wire. Files cannot survive JSON and a parked
// response is trimmed by parkableResult, so this is deliberately lossy.
function transportableSlot(state: SlotState) {
  return {
    draft: {
      ...state.draft,
      binaryFile: null,
      formRows: state.draft.formRows.map((row) => ({ ...row, file: null })),
      multipartRows: state.draft.multipartRows.map((row) => ({ ...row, file: null })),
    },
    params: state.params,
    result: parkableResult(state.result),
  };
}

// Collects the whole working state for the timed save. Parks the active tab
// without marking anything dirty — the sync is already mid-flight when it calls
// this, and re-arming the flag here would make it push forever.
function draftSnapshot() {
  parkCurrent();
  const slots = [];
  for (const [key, state] of cacheEntries<SlotState>()) {
    if (!key.startsWith("draft:") && !key.startsWith("saved:")) continue;
    slots.push({ slot_key: key, payload: transportableSlot(state) });
  }
  return {
    workspace: {
      drafts: drafts.value.map((item) => ({ ...item })),
      activeDraftID: activeDraftID.value,
      activeSavedID: activeSavedID.value,
    },
    slots,
  };
}

function applySlot(id: string | null, draftID: string, parked: SlotState | undefined, fallback: () => RequestDraft) {
  activeDraftID.value = draftID;
  draft.value = parked ? cloneDraft(parked.draft) : fallback();
  activeSavedID.value = id;
  if (parked?.params) params.value = parked.params.map((row) => ({ ...row }));
  else parseParamsFromURL();
  result.value = parked?.result ?? null;
  actionReport.value = "";
  forceRenderBody.value = false;
}

function activateSlot(id: string | null, fallback: () => RequestDraft, draftID = activeDraftID.value) {
  rememberCurrent();
  applySlot(id, draftID, readSlot(slotKey(id, draftID)), fallback);
  persistDrafts();
}

function loadSaved(item: SavedRequest) {
  activateSlot(item.id, () => cloneDraft(item));
}

function loadDraftSlot(id: string) {
  if (activeSavedID.value === null && activeDraftID.value === id) return;
  activateSlot(null, emptyDraft, id);
}

function forgetSlot(key: string) {
  dropCache(key);
  void draftSync.forget(key);
}

function closeDraft(id: string) {
  if (drafts.value.length <= 1) return;
  drafts.value = drafts.value.filter((item) => item.id !== id);
  forgetSlot(slotKey(null, id));
  if (activeSavedID.value === null && activeDraftID.value === id) {
    void activateSlot(null, emptyDraft, drafts.value[0].id);
  } else {
    persistDrafts();
  }
}

function exportCollection() {
  const payload = {
    format: EXPORT_FORMAT,
    version: EXPORT_VERSION,
    exported_at: new Date().toISOString(),
    requests: collection.value.map(storableRequest),
    variables: variables.value,
  };
  const blob = new Blob([JSON.stringify(payload, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `${EXPORT_FORMAT}-${new Date().toISOString().slice(0, 10)}.json`;
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
  collectionMessage.value = `Выгружено запросов: ${collection.value.length}, переменных: ${variables.value.length}`;
}

// The format is recognised from the file itself: our own export or a Postman
// collection or environment.
async function importCollection(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;

  collectionMessage.value = "";
  const outcome = parseImportFile(await file.text());
  if (!outcome.ok) {
    collectionMessage.value = outcome.error;
    return;
  }

  const { label, requests: imported, variables: incoming, notes } = outcome.result;
  if (imported.length) {
    collection.value = [...imported, ...collection.value];
    // The footer message below reports what the file contained; this one
    // reports that it survived the trip to the database.
    persistCollection(`Импортировано запросов: ${imported.length}`);
  }

  // Existing variables win: an import must not clobber a token that already
  // works on this machine.
  let added = 0;
  let skipped = 0;
  for (const variable of incoming) {
    if (variables.value.some((item) => item.name.trim() === variable.name)) {
      skipped += 1;
      continue;
    }
    variables.value.push({ ...variable });
    added += 1;
  }
  if (added) persistVariables(`Импортировано переменных: ${added}`);

  const parts = [`${label} - запросов: ${imported.length}`];
  if (added) parts.push(`новых переменных: ${added}`);
  if (skipped) parts.push(`переменных уже было: ${skipped}`);
  collectionMessage.value = [parts.join(", "), ...notes].join(". ");
}

async function renameSaved(item: SavedRequest) {
  const name = await promptDialog.value?.show({
    title: "Переименовать запрос",
    label: "Название",
    value: item.name,
    confirmLabel: "Сохранить",
  });
  const trimmed = name?.trim();
  if (!trimmed) return;
  item.name = trimmed;
  persistCollection(`Запрос переименован в "${trimmed}"`);
}

// Reordering the collection. The order is simply the array order — the server
// stores it as sort_order on save — so a move is a splice plus the usual
// persist, with no separate endpoint.
const dragIndex = ref<number | null>(null);
const dragOverIndex = ref<number | null>(null);

function startReorder(index: number, event: DragEvent) {
  dragIndex.value = index;
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = "move";
    // Firefox refuses to start a drag unless some data is set.
    event.dataTransfer.setData("text/plain", String(index));
  }
}

// dragover fires continuously while the pointer sits still, so the ref is only
// written when the row under the pointer actually changes.
function hoverReorder(index: number) {
  if (dragOverIndex.value !== index) dragOverIndex.value = index;
}

// Which edge of a row to draw the drop line on: above when the item is moving
// up, below when it is moving down. Without this the line sits on the wrong
// side of the target half the time and the drop looks off by one.
function dropEdge(index: number) {
  const from = dragIndex.value;
  const over = dragOverIndex.value;
  if (from === null || over === null || over !== index || from === over) return "";
  return from > over ? "drop-before" : "drop-after";
}

function dropReorder(target: number) {
  const from = dragIndex.value;
  endReorder();
  if (from === null || from === target) return;
  const next = [...collection.value];
  const [moved] = next.splice(from, 1);
  next.splice(target, 0, moved);
  collection.value = next;
  // No label: the reordering is its own confirmation — the row is already where
  // the user dropped it, and a toast per drag would be noise.
  persistCollection();
}

function endReorder() {
  dragIndex.value = null;
  dragOverIndex.value = null;
}

// Sharing hands another user an independent copy: no live link, so nothing has
// to be reconciled later and the recipient can edit or delete freely.
const shareModalOpen = ref(false);
const shareDialog = ref<HTMLElement | null>(null);
const varsDialog = ref<HTMLElement | null>(null);
useModalDialog(shareDialog, () => (shareModalOpen.value = false));
useModalDialog(varsDialog, () => (varsModalOpen.value = false));
const shareTargets = ref<HttpShareTarget[]>([]);
const shareRecipient = ref<number | null>(null);
const shareSelection = ref<string[]>([]);
const shareError = ref("");
const shareBusy = ref(false);

const shareRecipientOptions = computed(() =>
  shareTargets.value.map((target) => ({ value: String(target.id), label: target.username }))
);

async function openShare(preselect?: SavedRequest) {
  shareError.value = "";
  shareSelection.value = preselect ? [preselect.id] : [];
  shareModalOpen.value = true;
  try {
    const response = await fetchHttpShareTargets();
    shareTargets.value = response.items;
    // Only preselect when there is no choice to make.
    shareRecipient.value = response.items.length === 1 ? response.items[0].id : null;
    if (!response.items.length) {
      shareError.value = "Некому отправить: нет других пользователей с доступом к HTTP-клиенту";
    }
  } catch (err) {
    shareError.value = err instanceof Error ? err.message : "не удалось получить список пользователей";
  }
}

function toggleShareSelection(id: string) {
  const index = shareSelection.value.indexOf(id);
  if (index === -1) shareSelection.value.push(id);
  else shareSelection.value.splice(index, 1);
}

async function submitShare() {
  if (shareRecipient.value === null || !shareSelection.value.length) return;
  shareBusy.value = true;
  shareError.value = "";
  try {
    const result = await shareHttpRequests(shareRecipient.value, [...shareSelection.value]);
    shareModalOpen.value = false;
    showToast(`Отправлено пользователю ${result.recipient}: ${result.shared}`, "success");
  } catch (err) {
    shareError.value = err instanceof Error ? err.message : "не удалось отправить";
  } finally {
    shareBusy.value = false;
  }
}

function cloneSaved(item: SavedRequest) {
  const copy: SavedRequest = { ...cloneDraft(item), id: newID(), name: `${item.name} (копия)` };
  const index = collection.value.findIndex((entry) => entry.id === item.id);
  collection.value.splice(index + 1, 0, copy);
  persistCollection(`Создана копия "${copy.name}"`);
  loadSaved(copy);
}

function removeSaved(item: SavedRequest) {
  collection.value = collection.value.filter((entry) => entry.id !== item.id);
  forgetSlot(slotKey(item.id));
  if (activeSavedID.value === item.id) {
    void activateSlot(null, emptyDraft, activeDraftID.value);
  }
  persistCollection(`Запрос "${item.name}" удалён`);
}

async function copyHttpValue(value: string, message: string) {
  if (await writeClipboard(value)) showToast(message, "success", 2000);
  else showToast("Не удалось скопировать в буфер обмена", "error");
}

function openSavedContextMenu(event: MouseEvent, item: SavedRequest) {
  setContextMenuActions(event, [
    { label: "Открыть запрос", run: () => loadSaved(item) },
    {
      label: "Копировать как cURL",
      run: () => copyHttpValue(requestToCurl(item), "Команда cURL скопирована"),
    },
    { label: "Копировать URL", run: () => copyHttpValue(item.url, "URL скопирован") },
  ]);
}

async function replayHistory(entry: HistoryEntry) {
  actionReport.value = "";
  forceRenderBody.value = false;
  if (entry.stored) {
    try {
      const record = await readHistoryPayload(entry.id);
      if (record?.request) {
        draft.value = cloneDraft(record.request as RequestDraft);
        parseParamsFromURL();
        activeSavedID.value = null;
        result.value = (record.response as ResultPayload) ?? null;
        responseTab.value = "body";
        if (record.bodyDropped) {
          // The kept body_encoding is what distinguishes the two reasons; saying
          // "over 10 MB" about a small PNG would just be wrong.
          showToast(
            result.value?.response?.body_encoding === "base64"
              ? "Тело ответа не сохранялось — двоичный ответ"
              : "Тело ответа не сохранялось — превышен лимит 10 МБ",
            "error"
          );
        }
        return;
      }
    } catch {
      // Falls back to replaying just the URL below.
    }
  }
  draft.value = { ...emptyDraft(), method: entry.method, url: entry.url };
  parseParamsFromURL();
  activeSavedID.value = null;
  result.value = null;
}

async function copyHistoryAsCurl(entry: HistoryEntry) {
  let request: RequestDraft | null = null;
  if (entry.stored) {
    try {
      const record = await readHistoryPayload(entry.id);
      request = (record?.request as RequestDraft | undefined) || null;
    } catch {}
  }
  const command = request
    ? requestToCurl(request)
    : `curl --request ${entry.method} '${entry.url.replace(/'/g, `'"'"'`)}'`;
  await copyHttpValue(command, "Команда cURL скопирована");
}

async function replayAndSend(entry: HistoryEntry) {
  await replayHistory(entry);
  await nextTick();
  await send();
}

function confirmRemoveHistoryEntry(entry: HistoryEntry) {
  requestConfirm({
    title: "Удалить запись истории",
    message: `${entry.method} ${entry.url}`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      if (entry.stored) await removeHistoryEntry(entry.id);
      history.value = history.value.filter((item) => item.id !== entry.id);
      showToast("Запись истории удалена", "success");
    },
  });
}

function openHistoryContextMenu(event: MouseEvent, entry: HistoryEntry) {
  setContextMenuActions(event, [
    { label: "Открыть запрос", run: () => replayHistory(entry) },
    { label: "Повторить запрос", run: () => replayAndSend(entry) },
    { label: "Копировать как cURL", run: () => copyHistoryAsCurl(entry) },
    { label: "Копировать URL", run: () => copyHttpValue(entry.url, "URL скопирован") },
    { label: "Удалить из истории", danger: true, run: () => confirmRemoveHistoryEntry(entry) },
  ]);
}

function confirmClearHistory() {
  requestConfirm({
    title: "Очистить историю",
    message: "Будут удалены все записи истории вместе с сохранёнными запросами и ответами. Действие необратимо.",
    confirmLabel: "Очистить",
    danger: true,
    action: clearHistory,
  });
}

async function clearHistory() {
  try {
    await clearRemoteHistory();
    history.value = [];
  } catch (err) {
    showToast(`История не очищена: ${err instanceof Error ? err.message : "ошибка"}`, "error");
  }
}

async function toggleStoreResponses(value: boolean) {
  storeResponses.value = value;
  persistSettings();
  if (value) return;
  // Only the responses go; the request snapshots stay available for replay.
  try {
    await stripHistoryResponses();
    history.value = history.value.map((entry) => ({ ...entry, hasResponse: false }));
  } catch (err) {
    showToast(`Ответы не удалены: ${err instanceof Error ? err.message : "ошибка"}`, "error");
  }
}

// Files cannot survive JSON, so a stored request never carries one.
function storableDraft(source: RequestDraft) {
  return {
    ...cloneDraft(source),
    binaryFile: null,
    formRows: source.formRows.map((row) => ({ ...row, file: null })),
    multipartRows: source.multipartRows.map((row) => ({ ...row, file: null })),
  };
}

function openVariables() {
  varsDraft.value = variables.value.map((variable) => ({ ...variable }));
  ensureVariableRow();
  varsModalOpen.value = true;
}

function ensureVariableRow() {
  const rows = varsDraft.value;
  const last = rows[rows.length - 1];
  if (!last || last.name.trim() || last.value.trim()) rows.push(emptyVariable());
}

function removeVariable(index: number) {
  varsDraft.value.splice(index, 1);
  if (!varsDraft.value.length) varsDraft.value.push(emptyVariable());
}

function saveVariables() {
  variables.value = varsDraft.value.filter((variable) => variable.name.trim());
  persistVariables(`Переменных сохранено: ${variables.value.length}`);
  varsModalOpen.value = false;
}

// The label is what the toast will say once the server confirms the write. It
// is left empty for saves the user did not ask for — an autosave announcing
// itself is noise.
function persistVariables(label = "") {
  profileSync.pushVariables(variables.value, label);
}

function persistSettings() {
  try {
    window.localStorage.setItem(SETTINGS_KEY, JSON.stringify({ storeResponses: storeResponses.value }));
  } catch {
    // A blocked or full localStorage must not break sending; losing a display
    // preference costs nothing.
  }
}

// Opening, closing or switching tabs only marks the working state dirty; the
// timer decides when it actually travels.
function persistDrafts() {
  draftSync.touch();
}

function persistCollection(label = "") {
  profileSync.pushRequests(collection.value, label);
}

function readSettings() {
  try {
    const raw = window.localStorage.getItem(SETTINGS_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? (parsed as { storeResponses?: boolean }) : null;
  } catch {
    return null;
  }
}

const receivedAt = computed(() => {
  const raw = result.value?.received_at;
  if (!raw) return "";
  const parsed = new Date(raw);
  if (Number.isNaN(parsed.getTime())) return "";
  const sameDay = parsed.toDateString() === new Date().toDateString();
  return sameDay ? parsed.toLocaleTimeString("ru-RU") : parsed.toLocaleString("ru-RU");
});

function shortTime(value: string) {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleTimeString("ru-RU");
}

// Keeps the draft row in the list showing what is actually typed in it.
watch(
  () => [draft.value.method, draft.value.url] as const,
  ([method, url]) => {
    if (activeSavedID.value !== null) return;
    const entry = drafts.value.find((item) => item.id === activeDraftID.value);
    if (entry) {
      entry.method = method;
      entry.url = url;
      persistDrafts();
    }
  }
);

watch(
  () => draft.value.bodyKind,
  (kind) => {
    if (kind !== "none" && requestTab.value !== "body") requestTab.value = "body";
  }
);

async function refreshPage() {
  await profileSync.flush();
  storageUnavailable.value = "";
  try {
    const profile = await loadProfile();
    collection.value = profile.requests;
    variables.value = profile.variables;
    if (profile.notice) showToast(profile.notice.message, profile.notice.kind);
  } catch (err) {
    if (isStorageUnavailable(err)) {
      storageUnavailable.value = "Хранилище недоступно: запросы, переменные и история не сохраняются";
      return;
    }
    showToast(`Профиль не загружен: ${err instanceof Error ? err.message : "ошибка"}`, "error");
  }

  try {
    const { entries, undecryptable } = await listHistory();
    history.value = entries;
    if (undecryptable) showToast(`Не удалось расшифровать записей истории: ${undecryptable}`, "error");
  } catch (err) {
    showToast(`История не загружена: ${err instanceof Error ? err.message : "ошибка"}`, "error");
  }
}

useContextRefresh(refreshPage);

onMounted(async () => {
  const settings = readSettings();
  storeResponses.value = Boolean(settings?.storeResponses);

  const session = readCache<SessionState>(SESSION_KEY);
  if (session) {
    sideTab.value = session.sideTab;
    requestTab.value = session.requestTab;
  }

  // Everything below is the only copy there is, so a failure here is not a
  // degraded mode to paper over — the page says so and keeps working in memory.
  try {
    const profile = await loadProfile();
    collection.value = profile.requests;
    variables.value = profile.variables;
    if (profile.notice) showToast(profile.notice.message, profile.notice.kind);
  } catch (err) {
    if (isStorageUnavailable(err)) {
      storageUnavailable.value = "Хранилище недоступно: запросы, переменные и история не сохраняются";
    } else {
      showToast(`Профиль не загружен: ${err instanceof Error ? err.message : "ошибка"}`, "error");
    }
  }

  if (!storageUnavailable.value) {
    try {
      const { entries, undecryptable } = await listHistory();
      history.value = entries;
      if (undecryptable) {
        showToast(`Не удалось расшифровать записей истории: ${undecryptable}`, "error");
      }
    } catch (err) {
      showToast(`История не загружена: ${err instanceof Error ? err.message : "ошибка"}`, "error");
    }

    try {
      const parked = await loadDrafts();
      for (const [key, payload] of parked.slots) {
        writeCache(key, payload);
      }
      if (parked.workspace?.drafts?.length) {
        drafts.value = parked.workspace.drafts;
        const draftID = parked.workspace.drafts.some((item) => item.id === parked.workspace?.activeDraftID)
          ? parked.workspace.activeDraftID
          : parked.workspace.drafts[0].id;
        const savedID =
          parked.workspace.activeSavedID && collection.value.some((item) => item.id === parked.workspace?.activeSavedID)
            ? parked.workspace.activeSavedID
            : null;
        applySlot(savedID, draftID, readSlot(slotKey(savedID, draftID)), emptyDraft);
      }
      if (parked.undecryptable) {
        showToast(`Не удалось расшифровать черновиков: ${parked.undecryptable}`, "error");
      }
    } catch (err) {
      showToast(`Черновики не загружены: ${err instanceof Error ? err.message : "ошибка"}`, "error");
    }
  }

  // Started last so the timer never races the load and pushes an empty
  // workspace over what was just fetched, and after a tick so the watchers that
  // the restore itself triggered have already run.
  await nextTick();
  draftSync.start(draftSnapshot);
});

// The page is unmounted on navigation, so the working state is parked in the
// module-scope cache and picked back up on return.
onBeforeUnmount(() => {
  rememberCurrent();
  // Navigating away must not swallow an edit that is still sitting in the
  // debounce window, nor thirty seconds of typing waiting on the draft timer.
  profileSync.flush();
  void draftSync.flush();
  writeCache(SESSION_KEY, { sideTab: sideTab.value, requestTab: requestTab.value } satisfies SessionState);
});
</script>

<template>
  <section class="http-page">
    <div ref="sidePanel" class="table-panel http-side-panel" :style="sidePanelStyle">
      <div class="panel-title">
        <div class="http-side-tabs">
          <button
            class="http-tab"
            :class="{ active: sideTab === 'collection' }"
            type="button"
            @click="sideTab = 'collection'"
          >
            Сохранённые
            <span class="http-tab-count">{{ collection.length }}</span>
          </button>
          <button
            class="http-tab"
            :class="{ active: sideTab === 'history' }"
            type="button"
            @click="sideTab = 'history'"
          >
            История
            <span class="http-tab-count">{{ history.length }}</span>
          </button>
        </div>
      </div>

      <div class="http-side-toolbar">
        <button class="primary-button compact-action http-new-request" type="button" @click="newRequest">
          <Plus :size="15" />
          Новый запрос
        </button>
        <div class="panel-actions">
          <AppTooltip text="Импорт выгрузки Getman или Postman">
            <label class="icon-button http-import-button" aria-label="Импорт">
              <Download :size="16" />
              <input type="file" accept="application/json,.json" @change="importCollection" />
            </label>
          </AppTooltip>
          <AppTooltip text="Экспорт запросов и переменных">
            <button class="icon-button" type="button" aria-label="Экспорт" @click="exportCollection">
              <Upload :size="16" />
            </button>
          </AppTooltip>
          <AppTooltip text="Отправить запросы другому пользователю">
            <button
              class="icon-button"
              type="button"
              aria-label="Поделиться"
              :disabled="!collection.length"
              @click="openShare()"
            >
              <Share2 :size="16" />
            </button>
          </AppTooltip>
        </div>
      </div>

      <div v-if="storageUnavailable" class="http-side-footer">
        <span class="inline-label http-side-message">{{ storageUnavailable }}</span>
      </div>

      <template v-if="sideTab === 'collection'">
        <div class="http-side-list">
          <div
            v-for="item in drafts"
            :key="item.id"
            class="http-side-item http-session-item"
            :class="{ active: activeSavedID === null && activeDraftID === item.id }"
            role="button"
            tabindex="0"
            :title="item.url"
            @click="loadDraftSlot(item.id)"
            @keydown.enter="loadDraftSlot(item.id)"
            @keydown.space.prevent="loadDraftSlot(item.id)"
          >
            <span class="http-method-badge">{{ item.method }}</span>
            <span class="http-side-item-text">
              <strong>Черновик</strong>
              <small>{{ item.url || "не сохранён" }}</small>
            </span>
            <span class="http-side-item-actions">
              <AppTooltip :text="draftStateHint">
                <span class="http-draft-state" :class="draftSaved ? 'saved' : 'unsaved'">
                  <Save :size="14" />
                </span>
              </AppTooltip>
              <AppTooltip v-if="drafts.length > 1" text="Закрыть черновик">
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Закрыть"
                  @click.stop="closeDraft(item.id)"
                >
                  <X :size="14" />
                </button>
              </AppTooltip>
            </span>
          </div>

          <div
            v-for="(item, index) in collection"
            :key="item.id"
            class="http-side-item http-side-item-reorderable"
            :class="[{ active: item.id === activeSavedID }, dragIndex === index ? 'dragging' : '', dropEdge(index)]"
            role="button"
            tabindex="0"
            @click="loadSaved(item)"
            @contextmenu="openSavedContextMenu($event, item)"
            @keydown.enter="loadSaved(item)"
            @keydown.space.prevent="loadSaved(item)"
            @dragover.prevent="hoverReorder(index)"
            @dragenter.prevent
            @drop.prevent="dropReorder(index)"
          >
            <!-- Only the handle is draggable: the row itself is a button, and
                 making all of it draggable turns an ordinary click-and-move into
                 an accidental reorder. The row still takes the drop. -->
            <span
              class="http-drag-handle"
              draggable="true"
              aria-label="Перетащить"
              title="Перетащите, чтобы изменить порядок"
              @click.stop
              @dragstart="startReorder(index, $event)"
              @dragend="endReorder"
            >
              <GripVertical :size="14" />
            </span>
            <span class="http-method-badge">{{ item.method }}</span>
            <span class="http-side-item-text" :title="`${item.name}\n${item.url}`">
              <strong>{{ item.name }}</strong>
              <small>{{ item.url }}</small>
            </span>
            <span class="http-side-item-actions">
              <AppTooltip text="Дублировать">
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Дублировать"
                  @click.stop="cloneSaved(item)"
                >
                  <Copy :size="14" />
                </button>
              </AppTooltip>
              <AppTooltip text="Переименовать">
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Переименовать"
                  @click.stop="renameSaved(item)"
                >
                  <Pencil :size="14" />
                </button>
              </AppTooltip>
              <AppTooltip text="Отправить пользователю">
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Отправить"
                  @click.stop="openShare(item)"
                >
                  <Share2 :size="14" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Удалить"
                  @click.stop="removeSaved(item)"
                >
                  <Trash2 :size="14" />
                </button>
              </AppTooltip>
            </span>
          </div>
          <div v-if="!collection.length" class="empty-state">Нет сохранённых запросов</div>
        </div>
        <div v-if="collectionMessage" class="http-side-footer">
          <span class="inline-label http-side-message">{{ collectionMessage }}</span>
        </div>
      </template>

      <template v-else>
        <div class="http-side-list">
          <button
            v-for="entry in history"
            :key="entry.id"
            class="http-side-item"
            type="button"
            @click="replayHistory(entry)"
            @contextmenu="openHistoryContextMenu($event, entry)"
          >
            <span class="http-method-badge">{{ entry.method }}</span>
            <span class="http-side-item-text" :title="`${entry.method} ${entry.url}`">
              <strong>{{ entry.error ? "ошибка" : entry.status }} · {{ formatMS(entry.durationMs) }}</strong>
              <small>{{ entry.url }}</small>
            </span>
            <span class="http-side-item-time">{{ shortTime(entry.at) }}</span>
          </button>
          <div v-if="!history.length" class="empty-state">История пуста</div>
        </div>
        <div class="http-side-footer">
          <label class="http-setting check-label compact-check">
            <input
              type="checkbox"
              :checked="storeResponses"
              :disabled="Boolean(storageUnavailable)"
              @change="toggleStoreResponses(($event.target as HTMLInputElement).checked)"
            />
            <span>Хранить ответы</span>
          </label>
          <button v-if="history.length" class="text-button compact-action" type="button" @click="confirmClearHistory">
            <History :size="14" /> Очистить историю
          </button>
          <span class="http-hint http-side-message"> Последние {{ HISTORY_LIMIT }} запросов </span>
        </div>
      </template>
    </div>

    <div class="http-main">
      <form class="table-panel http-request-panel" @submit.prevent="send">
        <div class="http-vars-row">
          <button class="text-button compact-action" type="button" @click="openVariables">
            <Layers :size="15" />
            Переменные
            <span v-if="variableNames.length" class="http-tab-count">{{ variableNames.length }}</span>
          </button>
          <span class="http-hint"
            ><code>{{ variableExample }}</code></span
          >
        </div>

        <div class="http-url-row">
          <AppSelect v-model="draft.method" class="http-method-select" :options="methodOptions" aria-label="Метод" />
          <VariableInput
            v-model="draft.url"
            class="http-url-input"
            :variables="variableNames"
            placeholder="https://example.com/api/v1/resource"
            aria-label="URL"
            @change="parseParamsFromURL"
            @paste="onUrlPaste"
          />
          <button class="primary-button" type="submit" :disabled="sending">
            <Send :size="15" />
            {{ sending ? "Отправка..." : "Отправить" }}
          </button>
          <AppTooltip :text="activeSavedID ? 'Обновить сохранённый запрос' : 'Сохранить запрос'">
            <button class="text-button compact-action" type="button" @click="saveRequest">
              <Save :size="15" />
            </button>
          </AppTooltip>
        </div>

        <div class="http-tabs">
          <button
            v-for="tab in requestTabs"
            :key="tab.key"
            class="http-tab"
            :class="{ active: requestTab === tab.key }"
            type="button"
            @click="requestTab = tab.key"
          >
            {{ tab.label }}
            <span v-if="tab.count" class="http-tab-count">{{ tab.count }}</span>
          </button>
        </div>

        <div v-if="requestTab === 'params'" class="http-kv-table">
          <div v-if="authQueryPreview" class="http-kv-row http-auth-preview">
            <Lock :size="13" />
            <input :value="authQueryPreview.name" readonly />
            <input :value="authQueryPreview.value" readonly />
            <span></span>
          </div>
          <div v-for="(row, index) in params" :key="`param-${index}`" class="http-kv-row">
            <input v-model="row.enabled" type="checkbox" aria-label="Включить параметр" @change="applyParamsToURL" />
            <VariableInput
              v-model="row.name"
              :variables="variableNames"
              placeholder="имя"
              @update:model-value="onParamInput"
            />
            <VariableInput
              v-model="row.value"
              :variables="variableNames"
              placeholder="значение"
              @update:model-value="onParamInput"
            />
            <button class="icon-button tiny-action" type="button" aria-label="Удалить" @click="removeParam(index)">
              <X :size="14" />
            </button>
          </div>
        </div>

        <div v-else-if="requestTab === 'auth'" class="http-auth-tab">
          <AppSelect
            v-model="draft.auth.kind"
            class="http-body-select"
            :options="authKindOptions"
            aria-label="Тип авторизации"
          />

          <template v-if="draft.auth.kind === 'basic'">
            <label class="http-auth-field">
              <span>Пользователь</span>
              <VariableInput v-model="draft.auth.username" :variables="variableNames" placeholder="user" />
            </label>
            <label class="http-auth-field">
              <span>Пароль</span>
              <VariableInput v-model="draft.auth.password" :variables="variableNames" placeholder="{{password}}" />
            </label>
          </template>

          <label v-else-if="draft.auth.kind === 'bearer'" class="http-auth-field">
            <span>Токен</span>
            <VariableInput v-model="draft.auth.token" :variables="variableNames" placeholder="{{token}}" />
          </label>

          <template v-else-if="draft.auth.kind === 'apikey'">
            <label class="http-auth-field">
              <span>Ключ</span>
              <VariableInput v-model="draft.auth.keyName" :variables="variableNames" placeholder="X-API-Key" />
            </label>
            <label class="http-auth-field">
              <span>Значение</span>
              <VariableInput v-model="draft.auth.keyValue" :variables="variableNames" placeholder="{{apikey}}" />
            </label>
            <label class="http-auth-field">
              <span>Передавать в</span>
              <AppSelect
                v-model="draft.auth.keyIn"
                :options="[
                  { value: 'header', label: 'Заголовке' },
                  { value: 'query', label: 'Query-параметре' },
                ]"
                aria-label="Куда передавать ключ"
              />
            </label>
          </template>

          <p class="http-hint">{{ authHint }}</p>
        </div>

        <div v-else-if="requestTab === 'headers'" class="http-kv-table">
          <div v-if="authPreview" class="http-kv-row http-auth-preview">
            <Lock :size="13" />
            <input :value="authPreview.name" readonly />
            <input :value="authPreview.value" readonly />
            <span></span>
          </div>
          <div v-for="(row, index) in draft.headers" :key="`header-${index}`" class="http-kv-row">
            <input v-model="row.enabled" type="checkbox" aria-label="Включить заголовок" />
            <VariableInput
              v-model="row.name"
              :variables="variableNames"
              placeholder="Header"
              @update:model-value="onHeaderInput"
            />
            <VariableInput
              v-model="row.value"
              :variables="variableNames"
              placeholder="значение"
              @update:model-value="onHeaderInput"
            />
            <button class="icon-button tiny-action" type="button" aria-label="Удалить" @click="removeHeader(index)">
              <X :size="14" />
            </button>
          </div>

          <button
            class="text-button compact-action http-defaults-toggle"
            type="button"
            @click="showDefaults = !showDefaults"
          >
            <ChevronRight :size="14" :class="{ 'http-chevron-open': showDefaults }" />
            Заголовки по умолчанию
            <span class="http-tab-count">{{ enabledDefaultHeaders }}</span>
          </button>

          <template v-if="showDefaults">
            <div v-for="(row, index) in draft.defaultHeaders" :key="`default-${index}`" class="http-kv-row">
              <input v-model="row.enabled" type="checkbox" :aria-label="`Включить ${row.name}`" />
              <input :value="row.name" readonly class="http-default-name" />
              <VariableInput v-model="row.value" :variables="variableNames" placeholder="значение" />
              <span></span>
            </div>
            <p class="http-hint">
              Content-Type, Authorization, Content-Length и Host подставляются сами. Строка выше их перебивает.
            </p>
          </template>
        </div>

        <div v-else-if="requestTab === 'body'" class="http-body-tab">
          <div class="http-body-head">
            <AppSelect
              v-model="draft.bodyKind"
              class="http-body-select"
              :options="bodyKindOptions"
              aria-label="Тип тела запроса"
            />
            <span class="http-hint">{{ bodyHint }}</span>
          </div>

          <div v-if="draft.bodyKind === 'form'" class="http-kv-table">
            <div v-for="(row, index) in draft.formRows" :key="`form-${index}`" class="http-kv-row">
              <input v-model="row.enabled" type="checkbox" aria-label="Включить поле" />
              <VariableInput
                v-model="row.name"
                :variables="variableNames"
                placeholder="имя поля"
                @update:model-value="onFormInput(draft.formRows)"
              />
              <VariableInput
                v-model="row.value"
                :variables="variableNames"
                placeholder="значение"
                @update:model-value="onFormInput(draft.formRows)"
              />
              <button
                class="icon-button tiny-action"
                type="button"
                aria-label="Удалить"
                @click="removeFormRow(draft.formRows, index)"
              >
                <X :size="14" />
              </button>
            </div>
          </div>

          <div v-else-if="draft.bodyKind === 'multipart'" class="http-kv-table">
            <div v-for="(row, index) in draft.multipartRows" :key="`multipart-${index}`" class="http-kv-row multipart">
              <input v-model="row.enabled" type="checkbox" aria-label="Включить поле" />
              <VariableInput
                v-model="row.name"
                :variables="variableNames"
                placeholder="имя поля"
                @update:model-value="onFormInput(draft.multipartRows)"
              />
              <AppSelect
                v-model="row.kind"
                class="http-form-kind"
                :options="[
                  { value: 'text', label: 'Текст' },
                  { value: 'file', label: 'Файл' },
                ]"
                aria-label="Тип поля"
              />
              <VariableInput
                v-if="row.kind === 'text'"
                v-model="row.value"
                :variables="variableNames"
                placeholder="значение"
                @update:model-value="onFormInput(draft.multipartRows)"
              />
              <label v-else class="http-file-field">
                <Paperclip :size="14" />
                <span>{{ row.fileName || "Выбрать файл" }}</span>
                <input type="file" @change="pickRowFile($event, row)" />
              </label>
              <button
                class="icon-button tiny-action"
                type="button"
                aria-label="Удалить"
                @click="removeFormRow(draft.multipartRows, index)"
              >
                <X :size="14" />
              </button>
            </div>
          </div>

          <div v-else-if="draft.bodyKind === 'binary'" class="http-binary-field">
            <label class="http-file-field">
              <Paperclip :size="14" />
              <span>{{ draft.binaryFileName || "Выбрать файл" }}</span>
              <input type="file" @change="pickBinaryFile" />
            </label>
            <span v-if="draft.binaryFile" class="inline-label">
              {{ formatBytes(draft.binaryFile.size) }} · {{ draft.binaryFile.type || "application/octet-stream" }}
            </span>
          </div>

          <CodeEditor
            v-else-if="draft.bodyKind !== 'none'"
            v-model="draft.body"
            :language="draft.bodyKind === 'json' ? 'json' : 'text'"
            :completion-source="variableCompletionSource"
            :extra-extensions="jsonCommentTokens"
            min-height="180px"
            max-height="320px"
            placeholder="Тело запроса"
          />
        </div>

        <div v-else-if="requestTab === 'actions'" class="http-actions-tab">
          <p class="http-hint">{{ actionHint }}</p>
          <div class="http-kv-table">
            <div v-for="(action, index) in draft.postActions" :key="`action-${index}`" class="http-kv-row action">
              <input v-model="action.enabled" type="checkbox" aria-label="Включить действие" />
              <AppSelect v-model="action.source" :options="postActionSourceOptions" aria-label="Источник значения" />
              <input
                v-model="action.expression"
                :placeholder="
                  action.source === 'json'
                    ? 'data.access_token'
                    : action.source === 'header'
                      ? 'Authorization'
                      : 'token=([A-Za-z0-9._-]+)'
                "
                spellcheck="false"
                @input="ensureActionRow"
              />
              <span class="http-action-arrow">→</span>
              <AppSelect
                :model-value="action.variable"
                :options="variableOptionsFor(action.variable)"
                placeholder="переменная"
                aria-label="Переменная окружения"
                @update:model-value="pickVariable(action, ($event as string) || '')"
              />
              <label class="http-setting check-label compact-check">
                <input v-model="action.onlySuccess" type="checkbox" />
                <span>Только 2xx</span>
              </label>
              <button class="icon-button tiny-action" type="button" aria-label="Удалить" @click="removeAction(index)">
                <X :size="14" />
              </button>
            </div>
          </div>
        </div>

        <div v-else class="http-settings-tab">
          <label class="http-setting">
            <span>Таймаут, мс</span>
            <input v-model.number="draft.timeoutMs" type="text" inputmode="numeric" />
          </label>
          <label class="http-setting check-label compact-check">
            <input v-model="draft.followRedirects" type="checkbox" />
            <span>Следовать редиректам</span>
          </label>
          <label class="http-setting check-label compact-check">
            <input v-model="draft.insecureSkipVerify" type="checkbox" />
            <span>Не проверять TLS-сертификат</span>
          </label>
        </div>

        <div v-if="actionReport" class="http-action-report">{{ actionReport }}</div>
      </form>

      <div class="table-panel http-response-panel">
        <div class="panel-title">
          <div class="http-response-summary">
            <strong>Response</strong>
            <span v-if="receivedAt" class="inline-label http-received-at">{{ receivedAt }}</span>
            <template v-if="response">
              <span class="http-status" :class="statusClass">{{ response.status }} {{ response.status_text }}</span>
              <span class="inline-label">{{ formatMS(result?.duration_ms ?? 0) }}</span>
              <span class="inline-label">{{ formatBytes(response.body_bytes) }}</span>
              <span class="inline-label">{{ response.proto }}</span>
            </template>
            <span v-else-if="result?.error" class="http-status status-5xx">Запрос не выполнен</span>
          </div>
          <div v-if="response" class="panel-actions http-response-actions">
            <label v-if="canPrettyPrint && renderBody" class="http-pretty-toggle">
              <input v-model="prettyBody" type="checkbox" />
              <span>Форматировать</span>
            </label>
            <AppTooltip text="Скачать тело ответа файлом">
              <button class="icon-button" type="button" @click="downloadResponse"><Download :size="16" /></button>
            </AppTooltip>
            <AppTooltip text="Скопировать тело ответа">
              <button class="icon-button" type="button" @click="copyResponse">
                <Check v-if="copied" :size="16" />
                <Copy v-else :size="16" />
              </button>
            </AppTooltip>
          </div>
        </div>

        <div v-if="result?.error" class="http-response-error">
          <div class="error-strip">{{ result.error }}</div>
          <p class="http-hint">{{ result.sent.method }} {{ result.sent.url }}</p>
        </div>

        <template v-else-if="response">
          <div class="http-tabs">
            <button
              class="http-tab"
              :class="{ active: responseTab === 'body' }"
              type="button"
              @click="responseTab = 'body'"
            >
              Body
            </button>
            <button
              class="http-tab"
              :class="{ active: responseTab === 'headers' }"
              type="button"
              @click="responseTab = 'headers'"
            >
              Headers
              <span class="http-tab-count">{{ response.headers.length }}</span>
            </button>
            <button
              class="http-tab"
              :class="{ active: responseTab === 'details' }"
              type="button"
              @click="responseTab = 'details'"
            >
              Details
            </button>
          </div>

          <div v-if="responseTab === 'body'" class="http-response-body">
            <p v-if="response.body_truncated" class="http-hint">
              Тело обрезано до {{ formatBytes(response.body_bytes) }}.
            </p>
            <div v-if="!renderBody" class="http-binary-response">
              <FileDown :size="26" />
              <div class="http-binary-response-text">
                <strong>{{ responseIsBinary ? "Бинарный ответ" : "Большой ответ" }}</strong>
                <span class="inline-label">
                  {{ formatBytes(response.body_bytes) }} ·
                  {{ response.content_type || "application/octet-stream" }}
                </span>
                <span class="inline-label mono">{{ responseFileName() }}</span>
              </div>
              <button
                v-if="!responseIsBinary"
                class="text-button compact-action"
                type="button"
                @click="forceRenderBody = true"
              >
                Показать всё равно
              </button>
              <button class="primary-button compact-action" type="button" @click="downloadResponse">
                <Download :size="15" />
                Скачать
              </button>
            </div>
            <CodeEditor
              v-else
              :model-value="responseBody"
              :language="responseLanguage"
              min-height="220px"
              max-height="420px"
              read-only
            />
          </div>

          <div v-else-if="responseTab === 'headers'" class="http-response-headers">
            <table>
              <tbody>
                <tr v-for="(header, index) in response.headers" :key="`${header.name}-${index}`">
                  <td class="mono http-header-name">{{ header.name }}</td>
                  <td class="mono">{{ header.value }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-else class="http-response-details">
            <div class="detail-grid compact http-timing-grid">
              <div>
                <span>DNS</span><strong>{{ formatMS(response.timings.dns_ms) }}</strong>
              </div>
              <div>
                <span>Соединение</span><strong>{{ formatMS(response.timings.connect_ms) }}</strong>
              </div>
              <div>
                <span>TLS</span><strong>{{ formatMS(response.timings.tls_ms) }}</strong>
              </div>
              <div>
                <span>Первый байт</span><strong>{{ formatMS(response.timings.first_byte_ms) }}</strong>
              </div>
              <div>
                <span>Всего</span><strong>{{ formatMS(response.timings.total_ms) }}</strong>
              </div>
              <div>
                <span>Адрес</span><strong>{{ response.remote_addr || "—" }}</strong>
              </div>
              <div>
                <span>Переиспользование</span>
                <strong>{{ response.connection_reused ? "да" : "нет" }}</strong>
              </div>
              <div v-if="response.tls">
                <span>TLS</span><strong>{{ response.tls.version }}</strong>
              </div>
              <div v-if="response.tls">
                <span>Шифр</span><strong>{{ response.tls.cipher_suite }}</strong>
              </div>
            </div>
            <div v-if="response.redirects?.length" class="http-redirects">
              <strong>Редиректы</strong>
              <ol>
                <li v-for="(hop, index) in response.redirects" :key="index" class="mono">
                  {{ hop.status }} → {{ hop.location }}
                </li>
              </ol>
            </div>
          </div>
        </template>

        <div v-else class="empty-state">Отправьте запрос, чтобы увидеть ответ</div>
      </div>
    </div>

    <Transition name="app-modal">
      <div v-if="shareModalOpen" class="modal-backdrop">
        <form
          ref="shareDialog"
          class="orchestration-config-dialog http-vars-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="http-share-title"
          @submit.prevent="submitShare"
        >
          <div class="preview-dialog-head">
            <h2 id="http-share-title">Отправить запросы</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="shareModalOpen = false"
            >
              <X :size="16" />
            </button>
          </div>

          <div class="http-vars-form">
            <label class="field">
              <span class="inline-label">Кому</span>
              <AppSelect
                :model-value="shareRecipient === null ? '' : String(shareRecipient)"
                :options="shareRecipientOptions"
                placeholder="Выберите пользователя"
                aria-label="Получатель"
                @update:model-value="shareRecipient = $event ? Number($event) : null"
              />
            </label>

            <div class="http-kv-table http-vars-table">
              <label v-for="item in collection" :key="item.id" class="http-kv-row check-label">
                <input
                  type="checkbox"
                  :checked="shareSelection.includes(item.id)"
                  @change="toggleShareSelection(item.id)"
                />
                <span class="http-method-badge">{{ item.method }}</span>
                <span class="http-side-item-text">
                  <strong>{{ item.name }}</strong>
                  <small>{{ item.url }}</small>
                </span>
              </label>
            </div>

            <p class="http-hint">
              Уходит независимая копия, ваши запросы она не затронет. Переменные не передаются — их получатель заводит
              сам.
            </p>
            <p v-if="shareError" class="http-hint http-share-error">{{ shareError }}</p>
          </div>

          <div class="executor-deploy-dialog-actions">
            <button
              class="primary-button"
              type="submit"
              :disabled="shareBusy || shareRecipient === null || !shareSelection.length"
            >
              Отправить{{ shareSelection.length ? ` (${shareSelection.length})` : "" }}
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="varsModalOpen" class="modal-backdrop">
        <form
          ref="varsDialog"
          class="orchestration-config-dialog http-vars-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="http-vars-title"
          @submit.prevent="saveVariables"
        >
          <div class="preview-dialog-head">
            <h2 id="http-vars-title">Переменные</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="varsModalOpen = false"
            >
              <X :size="16" />
            </button>
          </div>

          <div class="http-vars-form">
            <div class="http-kv-table http-vars-table">
              <div v-for="(variable, index) in varsDraft" :key="`var-${index}`" class="http-kv-row">
                <input v-model="variable.enabled" type="checkbox" aria-label="Включить переменную" />
                <input v-model="variable.name" placeholder="token" spellcheck="false" @input="ensureVariableRow" />
                <input v-model="variable.value" placeholder="значение" spellcheck="false" @input="ensureVariableRow" />
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Удалить"
                  @click="removeVariable(index)"
                >
                  <X :size="14" />
                </button>
              </div>
            </div>
          </div>

          <div class="executor-deploy-dialog-actions">
            <button class="primary-button" type="submit">
              <Save :size="15" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <AppPrompt ref="promptDialog" />
  </section>
</template>
