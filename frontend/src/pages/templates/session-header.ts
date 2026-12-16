export const SESSION_HEADER_KEYS = [
  "proto",
  "app",
  "client",
  "server",
  "client-mac",
  "server-mac",
  "vlan",
  "dscp",
  "ttl",
  "window",
  "mss",
] as const;

export type SessionHeaderKey = (typeof SESSION_HEADER_KEYS)[number];

const HEADER_LINE = /^@([A-Za-z][A-Za-z.-]*):(.*)$/;

type HeaderLine = { key: string; value: string };

function splitHeader(body: string) {
  const lines = body.split("\n");
  const header: HeaderLine[] = [];
  let index = 0;
  for (; index < lines.length; index += 1) {
    const match = HEADER_LINE.exec(lines[index].replace(/\r$/, ""));
    if (!match) break;
    header.push({ key: match[1].toLowerCase(), value: match[2].trim() });
  }
  return { header, rest: lines.slice(index).join("\n") };
}

export function readSessionHeader(body: string): Record<SessionHeaderKey, string> {
  const { header } = splitHeader(body);
  const result = Object.fromEntries(SESSION_HEADER_KEYS.map((key) => [key, ""])) as Record<SessionHeaderKey, string>;
  for (const line of header) {
    if ((SESSION_HEADER_KEYS as readonly string[]).includes(line.key) && !result[line.key as SessionHeaderKey]) {
      result[line.key as SessionHeaderKey] = line.value;
    }
  }
  return result;
}

export function writeSessionHeader(body: string, key: SessionHeaderKey, value: string) {
  const { header, rest } = splitHeader(body);
  const trimmed = value.trim();
  const next: HeaderLine[] = [];
  let placed = false;
  for (const line of header) {
    if (line.key !== key) {
      next.push(line);
    } else if (!placed && trimmed) {
      next.push({ key, value: trimmed });
      placed = true;
    }
  }
  if (!placed && trimmed) {
    const order = SESSION_HEADER_KEYS.indexOf(key);
    const at = next.findIndex((line) => {
      const position = SESSION_HEADER_KEYS.indexOf(line.key as SessionHeaderKey);
      return position < 0 || position > order;
    });
    next.splice(at < 0 ? next.length : at, 0, { key, value: trimmed });
  }
  const lines = next.map((line) => `@${line.key}: ${line.value}`);
  if (!lines.length) return rest;
  return rest ? `${lines.join("\n")}\n${rest}` : `${lines.join("\n")}\n`;
}
