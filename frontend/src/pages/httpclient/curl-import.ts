import {
  emptyAuth,
  emptyDraft,
  emptyFormRow,
  emptyRow,
  type BodyKind,
  type FormRow,
  type KeyValueRow,
  type RequestDraft,
} from "./request";

export type CurlImportResult = { ok: true; draft: RequestDraft } | { ok: false; error: string };

const VALUE_FLAGS = new Set([
  "-X",
  "--request",
  "-H",
  "--header",
  "-d",
  "--data",
  "--data-raw",
  "--data-binary",
  "--data-ascii",
  "--data-urlencode",
  "-F",
  "--form",
  "--form-string",
  "-u",
  "--user",
  "-b",
  "--cookie",
  "-A",
  "--user-agent",
  "-e",
  "--referer",
  "--referrer",
  "--url",
  "-T",
  "--upload-file",
  "-o",
  "--output",
  "-m",
  "--max-time",
  "--connect-timeout",
  "-x",
  "--proxy",
  "-c",
  "--cookie-jar",
  "-w",
  "--write-out",
  "--retry",
  "-E",
  "--cert",
  "--key",
  "--cacert",
]);

const SHORT_VALUE_FLAGS = new Set(["X", "H", "d", "F", "u", "b", "A", "e", "T", "o", "m", "x", "c", "w", "E"]);

export function looksLikeCurl(input: string): boolean {
  return /^\s*curl[\s'"]/i.test(input) || /^\s*curl$/i.test(input.trim());
}

function tokenize(input: string): string[] {
  const tokens: string[] = [];
  const n = input.length;
  let cur = "";
  let has = false;
  let i = 0;
  while (i < n) {
    const c = input[i];
    if (c === "\\") {
      const next = input[i + 1];
      if (next === "\n" || next === "\r") {
        i += 2;
        continue;
      }
      if (next !== undefined) {
        cur += next;
        has = true;
        i += 2;
        continue;
      }
      i += 1;
      continue;
    }
    if (c === "'") {
      has = true;
      i += 1;
      while (i < n && input[i] !== "'") {
        cur += input[i];
        i += 1;
      }
      i += 1;
      continue;
    }
    if (c === '"') {
      has = true;
      i += 1;
      while (i < n && input[i] !== '"') {
        if (input[i] === "\\" && '"\\$`\n'.includes(input[i + 1] ?? "")) {
          if (input[i + 1] === "\n") {
            i += 2;
            continue;
          }
          cur += input[i + 1];
          i += 2;
          continue;
        }
        cur += input[i];
        i += 1;
      }
      i += 1;
      continue;
    }
    if (c === "$" && input[i + 1] === "'") {
      has = true;
      i += 2;
      while (i < n && input[i] !== "'") {
        if (input[i] === "\\") {
          const e = input[i + 1];
          const map: Record<string, string> = {
            n: "\n",
            t: "\t",
            r: "\r",
            "\\": "\\",
            "'": "'",
            '"': '"',
            "0": "\0",
          };
          cur += e in map ? map[e] : e ?? "";
          i += 2;
          continue;
        }
        cur += input[i];
        i += 1;
      }
      i += 1;
      continue;
    }
    if (c === " " || c === "\t" || c === "\n" || c === "\r") {
      if (has) {
        tokens.push(cur);
        cur = "";
        has = false;
      }
      i += 1;
      continue;
    }
    cur += c;
    has = true;
    i += 1;
  }
  if (has) tokens.push(cur);
  return tokens;
}

function splitFirst(value: string, sep: string): [string, string] {
  const index = value.indexOf(sep);
  if (index < 0) return [value, ""];
  return [value.slice(0, index), value.slice(index + sep.length)];
}

function safeDecode(value: string): string {
  try {
    return decodeURIComponent(value.replace(/\+/g, " "));
  } catch {
    return value;
  }
}

function safeAtob(value: string): string | null {
  try {
    return decodeURIComponent(escape(window.atob(value)));
  } catch {
    try {
      return window.atob(value);
    } catch {
      return null;
    }
  }
}

type Flag = { name: string; value: string; hasValue: boolean };

function expandTokens(tokens: string[]): Array<{ flag?: Flag; positional?: string }> {
  const out: Array<{ flag?: Flag; positional?: string }> = [];
  for (let i = 0; i < tokens.length; i += 1) {
    const token = tokens[i];
    if (token.startsWith("--")) {
      const [name, inline] = splitFirst(token, "=");
      if (VALUE_FLAGS.has(name)) {
        const value = token.includes("=") ? inline : tokens[++i] ?? "";
        out.push({ flag: { name, value, hasValue: true } });
      } else {
        out.push({ flag: { name, value: "", hasValue: false } });
      }
      continue;
    }
    if (token.startsWith("-") && token.length > 1) {
      let j = 1;
      let consumed = false;
      while (j < token.length) {
        const letter = token[j];
        const name = `-${letter}`;
        if (SHORT_VALUE_FLAGS.has(letter)) {
          const rest = token.slice(j + 1);
          const value = rest.length ? rest : tokens[++i] ?? "";
          out.push({ flag: { name, value, hasValue: true } });
          consumed = true;
          break;
        }
        out.push({ flag: { name, value: "", hasValue: false } });
        j += 1;
      }
      if (!consumed && j >= token.length) continue;
      continue;
    }
    out.push({ positional: token });
  }
  return out;
}

function headerName(headers: KeyValueRow[], name: string): KeyValueRow | undefined {
  return headers.find((row) => row.name.toLowerCase() === name.toLowerCase());
}

function buildFormRows(pieces: string[]): FormRow[] {
  const rows: FormRow[] = [];
  for (const piece of pieces) {
    const [name, rawValue] = splitFirst(piece, "=");
    if (!name) continue;
    if (rawValue.startsWith("@") || rawValue.startsWith("<")) {
      const spec = rawValue.slice(1).split(";")[0];
      const fileName = spec.split(/[\\/]/).pop() || spec;
      rows.push({ ...emptyFormRow("file"), name, fileName });
    } else {
      rows.push({ ...emptyFormRow("text"), name, value: rawValue });
    }
  }
  rows.push(emptyFormRow());
  return rows;
}

function urlencodedRows(body: string): FormRow[] {
  const rows: FormRow[] = [];
  for (const pair of body.split("&")) {
    if (!pair) continue;
    const [name, value] = splitFirst(pair, "=");
    rows.push({ ...emptyFormRow("text"), name: safeDecode(name), value: safeDecode(value) });
  }
  return rows;
}

export function parseCurl(input: string): CurlImportResult {
  const tokens = tokenize(input);
  if (tokens.length && /(^|[\\/])curl(\.exe)?$/i.test(tokens[0])) tokens.shift();
  if (!tokens.length) return { ok: false, error: "Пустая команда curl" };

  const draft = emptyDraft();
  draft.auth = emptyAuth();
  draft.headers = [];

  let method = "";
  let url = "";
  let user = "";
  const dataParts: Array<{ value: string; urlencode: boolean }> = [];
  const formParts: string[] = [];
  let getFlag = false;
  let head = false;
  let insecure = false;
  let location = false;

  const items = expandTokens(tokens);
  for (const item of items) {
    if (item.positional !== undefined) {
      if (!url) url = item.positional;
      continue;
    }
    const flag = item.flag;
    if (!flag) continue;
    switch (flag.name) {
      case "-X":
      case "--request":
        method = flag.value.toUpperCase();
        break;
      case "--url":
        url = flag.value;
        break;
      case "-H":
      case "--header": {
        const raw = flag.value;
        if (raw.includes(":")) {
          const [name, value] = splitFirst(raw, ":");
          if (name.trim()) draft.headers.push({ enabled: true, name: name.trim(), value: value.trim() });
        } else if (raw.endsWith(";")) {
          draft.headers.push({ enabled: true, name: raw.slice(0, -1).trim(), value: "" });
        }
        break;
      }
      case "-d":
      case "--data":
      case "--data-raw":
      case "--data-ascii":
      case "--data-binary":
        dataParts.push({ value: flag.value, urlencode: false });
        break;
      case "--data-urlencode":
        dataParts.push({ value: flag.value, urlencode: true });
        break;
      case "-F":
      case "--form":
      case "--form-string":
        formParts.push(flag.value);
        break;
      case "-u":
      case "--user":
        user = flag.value;
        break;
      case "-b":
      case "--cookie":
        if (flag.value.includes("=")) draft.headers.push({ enabled: true, name: "Cookie", value: flag.value });
        break;
      case "-A":
      case "--user-agent":
        draft.headers.push({ enabled: true, name: "User-Agent", value: flag.value });
        break;
      case "-e":
      case "--referer":
      case "--referrer":
        draft.headers.push({ enabled: true, name: "Referer", value: flag.value.split(";")[0] });
        break;
      case "-G":
      case "--get":
        getFlag = true;
        break;
      case "-I":
      case "--head":
        head = true;
        break;
      case "-k":
      case "--insecure":
        insecure = true;
        break;
      case "-L":
      case "--location":
        location = true;
        break;
      default:
        break;
    }
  }

  if (!url) return { ok: false, error: "В команде curl не найден URL" };

  const contentType = headerName(draft.headers, "content-type")?.value.toLowerCase() ?? "";
  const joinedData = dataParts.map((part) => part.value).join("&");
  const hasData = dataParts.length > 0;
  const hasForm = formParts.length > 0;

  if (getFlag && hasData) {
    const query = dataParts
      .map((part) => {
        if (!part.urlencode) return part.value;
        const [name, value] = splitFirst(part.value, "=");
        if (!part.value.includes("=")) return encodeURIComponent(part.value);
        return `${name}=${encodeURIComponent(value)}`;
      })
      .join("&");
    url += (url.includes("?") ? "&" : "?") + query;
  }

  draft.url = url;

  if (head) method = "HEAD";
  if (!method) {
    if (getFlag) method = "GET";
    else if (hasForm || (hasData && !getFlag)) method = "POST";
    else method = "GET";
  }
  draft.method = method;

  let bodyKind: BodyKind = "none";
  if (hasForm) {
    bodyKind = "multipart";
    draft.multipartRows = buildFormRows(formParts);
  } else if (hasData && !getFlag) {
    const trimmed = joinedData.trim();
    const looksJson = trimmed.startsWith("{") || trimmed.startsWith("[");
    const looksUrlencoded = /^[^=&\s]+=[^&]*(&[^=&\s]+=[^&]*)*$/.test(trimmed);
    const wantsUrlencode = dataParts.some((part) => part.urlencode);
    if (contentType.includes("json") || (!contentType && looksJson)) {
      bodyKind = "json";
      draft.body = joinedData;
    } else if (contentType.includes("x-www-form-urlencoded") || wantsUrlencode || (!contentType && looksUrlencoded)) {
      bodyKind = "form";
      const rows = wantsUrlencode
        ? dataParts.map((part) => {
            const [name, value] = splitFirst(part.value, "=");
            return { ...emptyFormRow("text"), name, value };
          })
        : urlencodedRows(joinedData);
      rows.push(emptyFormRow());
      draft.formRows = rows;
    } else {
      bodyKind = "text";
      draft.body = joinedData;
    }
  }
  draft.bodyKind = bodyKind;

  const authHeader = headerName(draft.headers, "authorization");
  if (user) {
    const [username, password] = splitFirst(user, ":");
    draft.auth = { ...emptyAuth(), kind: "basic", username, password };
  } else if (authHeader) {
    const value = authHeader.value;
    if (/^bearer\s+/i.test(value)) {
      draft.auth = { ...emptyAuth(), kind: "bearer", token: value.replace(/^bearer\s+/i, "") };
      draft.headers = draft.headers.filter((row) => row !== authHeader);
    } else if (/^basic\s+/i.test(value)) {
      const decoded = safeAtob(value.replace(/^basic\s+/i, ""));
      if (decoded !== null) {
        const [username, password] = splitFirst(decoded, ":");
        draft.auth = { ...emptyAuth(), kind: "basic", username, password };
        draft.headers = draft.headers.filter((row) => row !== authHeader);
      }
    }
  }

  draft.headers = draft.headers.filter((row) => {
    const lower = row.name.toLowerCase();
    if (lower === "content-length" || lower === "host") return false;
    if (lower === "content-type" && (bodyKind === "json" || bodyKind === "form" || bodyKind === "multipart")) {
      return false;
    }
    return true;
  });
  draft.headers.push(emptyRow());

  draft.followRedirects = location;
  draft.insecureSkipVerify = insecure;

  return { ok: true, draft };
}
