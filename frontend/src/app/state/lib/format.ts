export function utf8Bytes(value: string) {
  return new TextEncoder().encode(value || "").length;
}

export function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(2)} KiB`;
}

const pluralRules = new Intl.PluralRules("ru-RU");

export function plural(count: number, one: string, few: string, many: string) {
  const form = pluralRules.select(count);
  const word = form === "one" ? one : form === "many" ? many : few;
  return `${count.toLocaleString("ru-RU")} ${word}`;
}

export function shortDate(value?: string) {
  if (!value) return "";
  return new Intl.DateTimeFormat("ru-RU", {
    day: "2-digit",
    month: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(value));
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function numberValue(value: unknown) {
  if (typeof value === "number") return value;
  if (typeof value === "string") {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

export function isForeverDuration(value: unknown) {
  if (typeof value === "number") return value === 0;
  if (typeof value !== "string") return false;
  return ["", "0", "0s", "forever", "infinite", "never", "none"].includes(value.trim().toLowerCase());
}

export function editorLanguage(body = "") {
  const trimmed = body.trim();
  return trimmed.startsWith("{") || trimmed.startsWith("[") ? "json" : "text";
}

export function jsonBlock(value: unknown) {
  return JSON.stringify(value ?? {}, null, 2);
}

export function parseFieldOverrides(raw: string, label: string) {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const parsed = JSON.parse(trimmed);
  if (!isRecord(parsed)) {
    throw new Error(`${label}: переопределения полей должны быть JSON-объектом.`);
  }
  return parsed;
}

export function parseStringMap(raw: string, label: string) {
  const parsed = parseFieldOverrides(raw, label);
  if (!parsed) return undefined;
  const result: Record<string, string> = {};
  for (const [key, value] of Object.entries(parsed)) {
    if (!key.trim()) continue;
    result[key.trim()] = String(value ?? "");
  }
  return Object.keys(result).length > 0 ? result : undefined;
}
