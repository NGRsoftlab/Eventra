// Shape of a request in the HTTP client, plus the factories that build an empty
// one. It lives outside the page component so that import converters can produce
// exactly the drafts the UI edits, instead of a look-alike structure.

import { emptyPostAction, type PostAction } from "./post-actions";

export type KeyValueRow = {
  enabled: boolean;
  name: string;
  value: string;
};

export type FormRow = KeyValueRow & {
  kind: "text" | "file";
  file: File | null;
  fileName: string;
};

export type BodyKind = "none" | "json" | "text" | "form" | "multipart" | "binary" | "xml";

export type AuthKind = "none" | "basic" | "bearer" | "apikey";

export type AuthConfig = {
  kind: AuthKind;
  username: string;
  password: string;
  token: string;
  keyName: string;
  keyValue: string;
  keyIn: "header" | "query";
};

export type RequestDraft = {
  method: string;
  url: string;
  auth: AuthConfig;
  defaultHeaders: KeyValueRow[];
  headers: KeyValueRow[];
  bodyKind: BodyKind;
  body: string;
  formRows: FormRow[];
  multipartRows: FormRow[];
  binaryFile: File | null;
  binaryFileName: string;
  postActions: PostAction[];
  timeoutMs: number;
  followRedirects: boolean;
  insecureSkipVerify: boolean;
};

export type SavedRequest = RequestDraft & {
  id: string;
  name: string;
};

export function emptyRow(): KeyValueRow {
  return { enabled: true, name: "", value: "" };
}

export function emptyFormRow(kind: "text" | "file" = "text"): FormRow {
  return { enabled: true, name: "", value: "", kind, file: null, fileName: "" };
}

export function emptyAuth(): AuthConfig {
  return { kind: "none", username: "", password: "", token: "", keyName: "", keyValue: "", keyIn: "header" };
}

// Headers the client would otherwise send silently. Accept-Encoding stays off
// by default: setting it by hand disables Go's transparent gzip decoding.
export function defaultHeaderRows(): KeyValueRow[] {
  return [
    { enabled: true, name: "User-Agent", value: "epsgen-http-client" },
    { enabled: true, name: "Accept", value: "*/*" },
    { enabled: false, name: "Accept-Encoding", value: "gzip, deflate" },
    { enabled: false, name: "Connection", value: "keep-alive" },
  ];
}

export function emptyDraft(): RequestDraft {
  return {
    method: "GET",
    url: "",
    auth: emptyAuth(),
    defaultHeaders: defaultHeaderRows(),
    headers: [emptyRow()],
    bodyKind: "none",
    body: "",
    formRows: [emptyFormRow()],
    multipartRows: [emptyFormRow()],
    binaryFile: null,
    binaryFileName: "",
    postActions: [emptyPostAction()],
    timeoutMs: 30000,
    followRedirects: true,
    insecureSkipVerify: true,
  };
}

export function newID() {
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

function cloneFormRows(rows: FormRow[]): FormRow[] {
  return rows.map((row) => ({ ...row }));
}

// Tolerant on purpose: the source may be a hand-edited or foreign file, and a
// missing field must fall back to the default instead of throwing.
export function cloneDraft(source: RequestDraft): RequestDraft {
  return {
    method: source.method || "GET",
    url: source.url ?? "",
    auth: { ...emptyAuth(), ...(source.auth ?? {}) },
    defaultHeaders: (source.defaultHeaders ?? defaultHeaderRows()).map((row) => ({ ...row })),
    headers: (source.headers ?? [emptyRow()]).map((row) => ({ ...row })),
    bodyKind: source.bodyKind ?? "none",
    body: source.body ?? "",
    formRows: cloneFormRows(source.formRows ?? [emptyFormRow()]),
    multipartRows: cloneFormRows(source.multipartRows ?? [emptyFormRow()]),
    binaryFile: source.binaryFile ?? null,
    binaryFileName: source.binaryFileName ?? "",
    postActions: (source.postActions ?? [emptyPostAction()]).map((action) => ({ ...action })),
    timeoutMs: source.timeoutMs ?? 30000,
    followRedirects: source.followRedirects ?? true,
    insecureSkipVerify: source.insecureSkipVerify ?? true,
  };
}

// File handles cannot survive a reload, so only their names are persisted and
// the user re-picks the file after loading a saved request.
export function storableRequest(item: SavedRequest) {
  return {
    ...item,
    binaryFile: null,
    formRows: item.formRows.map((row) => ({ ...row, file: null })),
    multipartRows: item.multipartRows.map((row) => ({ ...row, file: null })),
  };
}

function curlQuote(value: string) {
  return `'${value.replace(/'/g, `'"'"'`)}'`;
}

export function requestToCurl(item: RequestDraft) {
  const args = ["curl"];
  let url = item.url || "";
  const auth = item.auth || emptyAuth();
  if (auth.kind === "apikey" && auth.keyIn === "query" && auth.keyName.trim()) {
    const pair = `${encodeURIComponent(auth.keyName.trim())}=${encodeURIComponent(auth.keyValue)}`;
    url += `${url.includes("?") ? "&" : "?"}${pair}`;
  }
  if (item.followRedirects) args.push("--location");
  if (item.insecureSkipVerify) args.push("--insecure");
  if (item.timeoutMs > 0) args.push("--max-time", String(Math.max(1, Math.ceil(item.timeoutMs / 1000))));
  args.push("--request", item.method || "GET", curlQuote(url));

  const headers = [...(item.defaultHeaders || []), ...(item.headers || [])].filter(
    (row) => row.enabled && row.name.trim()
  );
  if (auth.kind === "bearer" && auth.token.trim()) {
    headers.push({ enabled: true, name: "Authorization", value: `Bearer ${auth.token}` });
  }
  if (auth.kind === "apikey" && auth.keyIn === "header" && auth.keyName.trim()) {
    headers.push({ enabled: true, name: auth.keyName.trim(), value: auth.keyValue });
  }
  if (auth.kind === "basic") args.push("--user", curlQuote(`${auth.username}:${auth.password}`));
  for (const header of headers) args.push("--header", curlQuote(`${header.name}: ${header.value}`));

  if (item.bodyKind === "json" && !headers.some((row) => row.name.toLowerCase() === "content-type")) {
    args.push("--header", curlQuote("Content-Type: application/json"));
  }
  if (["json", "text", "xml"].includes(item.bodyKind) && item.body) {
    args.push("--data-raw", curlQuote(item.body));
  } else if (item.bodyKind === "form") {
    for (const row of item.formRows || []) {
      if (row.enabled && row.name.trim()) args.push("--data-urlencode", curlQuote(`${row.name}=${row.value}`));
    }
  } else if (item.bodyKind === "multipart") {
    for (const row of item.multipartRows || []) {
      if (!row.enabled || !row.name.trim()) continue;
      const value = row.kind === "file" ? `@${row.fileName || "file"}` : row.value;
      args.push("--form", curlQuote(`${row.name}=${value}`));
    }
  } else if (item.bodyKind === "binary" && item.binaryFileName) {
    args.push("--data-binary", curlQuote(`@${item.binaryFileName}`));
  }

  return args.join(" ");
}
