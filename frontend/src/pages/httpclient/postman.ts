// Postman → Getman conversion. Everything here is pure and works on parsed
// JSON: no network, no eval. Supported inputs are collection v2.0/v2.1, an
// environment (or globals) export, and the "Export Data" backup that bundles
// several of both.
//
// Postman's own {{name}} substitution syntax matches ours, so URLs, headers and
// bodies are carried over verbatim - only the surrounding structure differs.

import {
  emptyAuth,
  emptyDraft,
  emptyFormRow,
  emptyRow,
  newID,
  type AuthConfig,
  type BodyKind,
  type FormRow,
  type KeyValueRow,
  type RequestDraft,
  type SavedRequest,
} from "./request";
import { emptyPostAction, type PostAction, type PostActionSource } from "./post-actions";
import type { Variable } from "./variables";

type Json = Record<string, unknown>;

export type PostmanImport = {
  // Names of the collections and environments found in the file.
  labels: string[];
  requests: SavedRequest[];
  variables: Variable[];
  // Everything that could not be carried over one to one.
  notes: string[];
};

function asObject(value: unknown): Json | null {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Json) : null;
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

function asString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

// Postman writes numbers and booleans into value fields as-is.
function asScalar(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}

export function isPostmanCollection(root: Json): boolean {
  return Array.isArray(root.item) && asObject(root.info) !== null;
}

export function isPostmanEnvironment(root: Json): boolean {
  if (!Array.isArray(root.values)) return false;
  const scope = asString(root._postman_variable_scope);
  return scope === "environment" || scope === "globals" || typeof root.name === "string";
}

// Postman 1.x collections keep requests in a flat `requests` array and have no
// `info` block. Postman itself dropped that format, so it is only recognised to
// be able to say why the file is not accepted.
export function isLegacyPostmanCollection(root: Json): boolean {
  return Array.isArray(root.requests) && typeof root.id === "string" && !isPostmanCollection(root);
}

// Collects every collection and environment in the payload: a plain export, an
// API response wrapped in `collection`/`environment`, or an "Export Data"
// backup with `collections` and `environments` arrays.
function gather(root: Json) {
  const collections: Json[] = [];
  const environments: Json[] = [];

  const push = (value: unknown) => {
    const item = asObject(value);
    if (!item) return;
    if (isPostmanCollection(item)) collections.push(item);
    else if (isPostmanEnvironment(item)) environments.push(item);
  };

  push(root.collection);
  push(root.environment);
  push(root.globals);
  for (const item of asArray(root.collections)) push(item);
  for (const item of asArray(root.environments)) push(item);
  push(root);

  return { collections, environments };
}

export function looksLikePostman(root: Json): boolean {
  const { collections, environments } = gather(root);
  return collections.length > 0 || environments.length > 0;
}

export function convertPostman(root: Json): PostmanImport {
  const { collections, environments } = gather(root);
  const notes = new Set<string>();
  const result: PostmanImport = { labels: [], requests: [], variables: [], notes: [] };

  for (const collection of collections) {
    const name = asString(asObject(collection.info)?.name).trim() || "Без названия";
    result.labels.push(`коллекция «${name}»`);
    walkItems(asArray(collection.item), [], readAuth(collection.auth, notes), notes, result.requests);
    for (const variable of listVariables(collection.variable)) addVariable(result.variables, variable);
  }

  for (const environment of environments) {
    const name = asString(environment.name).trim() || "Без названия";
    result.labels.push(`окружение «${name}»`);
    for (const variable of listVariables(environment.values)) addVariable(result.variables, variable);
  }

  result.notes = [...notes];
  return result;
}

function addVariable(target: Variable[], variable: Variable) {
  if (target.some((item) => item.name === variable.name)) return;
  target.push(variable);
}

// Both `variable` (collection) and `values` (environment) are lists of
// key/value pairs; the only difference is the flag that disables a row.
function listVariables(value: unknown): Variable[] {
  const variables: Variable[] = [];
  for (const raw of asArray(value)) {
    const entry = asObject(raw);
    if (!entry) continue;
    const name = asString(entry.key).trim();
    if (!name) continue;
    variables.push({ enabled: entry.enabled !== false && entry.disabled !== true, name, value: asScalar(entry.value) });
  }
  return variables;
}

// Folders are items that carry their own `item` array. They become a name
// prefix - the collection panel is a flat list - and may override the auth the
// requests inside them inherit.
function walkItems(
  items: unknown[],
  path: string[],
  inheritedAuth: AuthConfig | null,
  notes: Set<string>,
  out: SavedRequest[]
) {
  for (const raw of items) {
    const item = asObject(raw);
    if (!item) continue;
    const name = asString(item.name).trim();
    if (Array.isArray(item.item)) {
      walkItems(item.item, [...path, name], readAuth(item.auth, notes) ?? inheritedAuth, notes, out);
      continue;
    }
    const request = asObject(item.request);
    if (!request) continue;
    out.push(convertRequest(item, request, [...path, name], inheritedAuth, notes));
  }
}

function convertRequest(
  item: Json,
  request: Json,
  path: string[],
  inheritedAuth: AuthConfig | null,
  notes: Set<string>
): SavedRequest {
  const draft: RequestDraft = emptyDraft();
  draft.method = (asString(request.method) || "GET").toUpperCase();
  draft.url = readURL(request.url);
  draft.headers = readHeaders(request.header);
  // An absent `auth` block means "inherit" in Postman, an explicit `noauth`
  // means the request opts out of what it would have inherited.
  draft.auth = readAuth(request.auth, notes) ?? inheritedAuth ?? emptyAuth();
  applyBody(draft, asObject(request.body), notes);
  draft.postActions = readPostActions(item.event, notes);

  const name = path.filter(Boolean).join(" / ");
  return { ...draft, id: newID(), name: name || draft.url || "Без названия" };
}

function readURL(value: unknown): string {
  if (typeof value === "string") return value;
  const url = asObject(value);
  if (!url) return "";
  const raw = asString(url.raw);
  if (raw) return raw;

  const protocol = asString(url.protocol);
  const host = Array.isArray(url.host) ? url.host.map(asString).filter(Boolean).join(".") : asString(url.host);
  const port = asScalar(url.port);
  const segments = Array.isArray(url.path)
    ? url.path.map((part) => asString(part) || asString(asObject(part)?.value)).filter(Boolean)
    : asString(url.path).split("/").filter(Boolean);
  const query = asArray(url.query)
    .map(asObject)
    .filter((entry): entry is Json => entry !== null && entry.disabled !== true && asString(entry.key) !== "")
    .map((entry) => `${asString(entry.key)}=${asScalar(entry.value)}`)
    .join("&");

  let result = protocol ? `${protocol}://` : "";
  result += port ? `${host}:${port}` : host;
  if (segments.length) result += `/${segments.join("/")}`;
  if (query) result += `?${query}`;
  return result;
}

function readHeaders(value: unknown): KeyValueRow[] {
  const rows: KeyValueRow[] = [];

  // Older exports keep the headers as one raw block.
  if (typeof value === "string") {
    for (const line of value.split(/\r?\n/)) {
      const index = line.indexOf(":");
      if (index <= 0) continue;
      rows.push({ enabled: true, name: line.slice(0, index).trim(), value: line.slice(index + 1).trim() });
    }
  }

  for (const raw of asArray(value)) {
    const header = asObject(raw);
    if (!header) continue;
    const name = asString(header.key).trim();
    if (!name) continue;
    rows.push({ enabled: header.disabled !== true, name, value: asScalar(header.value) });
  }

  rows.push(emptyRow());
  return rows;
}

// Auth parameters are a list of {key, value} in v2.1 and a plain object in
// older exports.
function authParams(value: unknown): Record<string, string> {
  const params: Record<string, string> = {};
  if (Array.isArray(value)) {
    for (const raw of value) {
      const entry = asObject(raw);
      const key = asString(entry?.key);
      if (entry && key) params[key] = asScalar(entry.value);
    }
    return params;
  }
  const direct = asObject(value);
  if (direct) {
    for (const [key, entry] of Object.entries(direct)) params[key] = asScalar(entry);
  }
  return params;
}

// Returns null when the block is missing, which is Postman's way of saying the
// request inherits auth from its folder or collection.
function readAuth(value: unknown, notes: Set<string>): AuthConfig | null {
  const auth = asObject(value);
  if (!auth) return null;
  const type = asString(auth.type).toLowerCase();
  if (!type) return null;

  const params = authParams(auth[type]);
  switch (type) {
    case "noauth":
      return emptyAuth();
    case "basic":
      return { ...emptyAuth(), kind: "basic", username: params.username ?? "", password: params.password ?? "" };
    case "bearer":
      return { ...emptyAuth(), kind: "bearer", token: params.token ?? "" };
    case "apikey":
      return {
        ...emptyAuth(),
        kind: "apikey",
        keyName: params.key ?? "",
        keyValue: params.value ?? "",
        keyIn: params.in === "query" ? "query" : "header",
      };
    default:
      notes.add(`авторизация ${type} не поддерживается - задайте её вручную`);
      return emptyAuth();
  }
}

const rawBodyKinds: Record<string, BodyKind> = {
  json: "json",
  xml: "xml",
  html: "text",
  javascript: "text",
  text: "text",
};

function applyBody(draft: RequestDraft, body: Json | null, notes: Set<string>) {
  if (!body || body.disabled === true) return;

  switch (asString(body.mode)) {
    case "raw": {
      const raw = asString(body.raw);
      if (!raw.trim()) return;
      const language = asString(asObject(asObject(body.options)?.raw)?.language).toLowerCase();
      draft.bodyKind = rawBodyKinds[language] ?? "text";
      draft.body = raw;
      return;
    }
    case "urlencoded":
      draft.bodyKind = "form";
      draft.formRows = readFormRows(body.urlencoded, notes);
      return;
    case "formdata":
      draft.bodyKind = "multipart";
      draft.multipartRows = readFormRows(body.formdata, notes);
      return;
    case "file": {
      draft.bodyKind = "binary";
      const source = asString(asObject(body.file)?.src);
      draft.binaryFileName = baseName(source);
      if (source) notes.add("файлы в теле запроса не переносятся - выберите их заново");
      return;
    }
    case "graphql": {
      // GraphQL has no dedicated body type here; it goes out as the JSON the
      // server would have received anyway.
      const graphql = asObject(body.graphql);
      draft.bodyKind = "json";
      draft.body = JSON.stringify(
        { query: asString(graphql?.query), variables: parseGraphQLVariables(graphql?.variables) },
        null,
        2
      );
      return;
    }
    default:
      return;
  }
}

function parseGraphQLVariables(value: unknown): unknown {
  const object = asObject(value);
  if (object) return object;
  const text = asString(value).trim();
  if (!text) return {};
  try {
    return JSON.parse(text);
  } catch {
    return {};
  }
}

function readFormRows(value: unknown, notes: Set<string>): FormRow[] {
  const rows: FormRow[] = [];
  for (const raw of asArray(value)) {
    const entry = asObject(raw);
    if (!entry) continue;
    const name = asString(entry.key).trim();
    if (!name) continue;
    const isFile = asString(entry.type) === "file";
    if (isFile) notes.add("файлы в теле запроса не переносятся - выберите их заново");
    const source = Array.isArray(entry.src) ? asString(entry.src[0]) : asString(entry.src);
    rows.push({
      enabled: entry.disabled !== true,
      name,
      value: isFile ? "" : asScalar(entry.value),
      kind: isFile ? "file" : "text",
      file: null,
      fileName: isFile ? baseName(source) : "",
    });
  }
  rows.push(emptyFormRow());
  return rows;
}

function baseName(path: string): string {
  const parts = path.split(/[\\/]/);
  return parts[parts.length - 1] ?? "";
}

// --- test scripts -----------------------------------------------------------
//
// Postman tests are JavaScript and nothing here executes them. Only the pattern
// that actually matters is translated: taking one value out of the response and
// writing it into a variable. Assertions and anything else are dropped, and the
// user is told so.

type Extractor = { source: PostActionSource; expression: string };

const SET_CALL = /^pm\.(?:environment|globals|collectionVariables|variables)\.set\(\s*(["'`])(.+?)\1\s*,([\s\S]+)\)$/;
const ASSIGNMENT = /^(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=([\s\S]+)$/;
const RESPONSE_HEADER = /^pm\.response\.headers\.get\(\s*(["'`])(.+?)\1\s*\)$/;
const RESPONSE_JSON = /^pm\.response\.json\(\)/;

function readPostActions(events: unknown, notes: Set<string>): PostAction[] {
  const actions: PostAction[] = [];
  let dropped = false;

  for (const raw of asArray(events)) {
    const event = asObject(raw);
    if (!event || asString(event.listen) !== "test") continue;
    const script = asObject(event.script);
    const source = Array.isArray(script?.exec) ? script.exec.map(asString).join("\n") : asString(script?.exec);
    const translated = translateScript(source);
    actions.push(...translated.actions);
    dropped = dropped || translated.dropped;
  }

  if (dropped) notes.add("тестовые скрипты перенесены частично - проверьте вкладку Post-response");
  actions.push(emptyPostAction());
  return actions;
}

function translateScript(source: string): { actions: PostAction[]; dropped: boolean } {
  const actions: PostAction[] = [];
  const known = new Map<string, Extractor>();
  const statements = splitStatements(source);
  let understood = 0;

  for (const statement of statements) {
    const assignment = ASSIGNMENT.exec(statement);
    if (assignment) {
      const extractor = readExtractor(assignment[2], known);
      if (extractor) {
        known.set(assignment[1], extractor);
        understood += 1;
      }
      continue;
    }

    const call = SET_CALL.exec(statement);
    if (!call) continue;
    const extractor = readExtractor(call[3], known);
    // A JSON extractor with an empty path is the whole body: usable as a base
    // for a longer path, but not as a value on its own.
    if (!extractor || (extractor.source === "json" && !extractor.expression)) continue;
    actions.push({
      enabled: true,
      source: extractor.source,
      expression: extractor.expression,
      variable: call[2].trim(),
      onlySuccess: true,
    });
    understood += 1;
  }

  return { actions, dropped: understood < statements.length };
}

// Good enough for the one-liners this translates; a separator inside a string
// literal only costs a statement that is then not understood.
function splitStatements(source: string): string[] {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/^[^\S\r\n]*\/\/.*$/gm, "")
    .split(/[;\r\n]+/)
    .map((line) => line.trim())
    .filter(Boolean);
}

function readExtractor(raw: string, known: Map<string, Extractor>): Extractor | null {
  const expression = raw.trim();

  const header = RESPONSE_HEADER.exec(expression);
  if (header) return { source: "header", expression: header[2] };

  const json = RESPONSE_JSON.exec(expression);
  if (json) {
    const path = readPath(expression.slice(json[0].length));
    return path === null ? null : { source: "json", expression: path.replace(/^\./, "") };
  }

  const identifier = /^([A-Za-z_$][\w$]*)/.exec(expression);
  if (!identifier) return null;
  const base = known.get(identifier[1]);
  if (!base) return null;
  const rest = readPath(expression.slice(identifier[1].length));
  if (rest === null) return null;
  if (base.source === "header") return rest ? null : base;
  return { source: "json", expression: `${base.expression}${rest}`.replace(/^\./, "") };
}

// Turns the tail of a member expression into the dotted path the post-response
// rules use: `.data.tokens[0].value`. Returns null on anything else - a call, an
// operator, a computed key - so the statement is left alone.
function readPath(input: string): string | null {
  let rest = input.trim();
  let path = "";
  while (rest) {
    const property = /^\.([A-Za-z_$][\w$]*)/.exec(rest);
    if (property) {
      path += `.${property[1]}`;
      rest = rest.slice(property[0].length);
      continue;
    }
    const index = /^\[\s*(\d+)\s*\]/.exec(rest);
    if (index) {
      path += `[${index[1]}]`;
      rest = rest.slice(index[0].length);
      continue;
    }
    const key = /^\[\s*(["'`])(.+?)\1\s*\]/.exec(rest);
    if (key) {
      path += `.${key[2]}`;
      rest = rest.slice(key[0].length);
      continue;
    }
    return null;
  }
  return path;
}
