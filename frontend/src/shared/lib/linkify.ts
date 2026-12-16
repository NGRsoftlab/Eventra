export type MessagePart =
  | { kind: "text"; text: string }
  | { kind: "link"; text: string; href: string };

const URL_PATTERN = /https?:\/\/[^\s<>"']+/gi;
const TRAILING_PUNCTUATION = ".,;:!?»«\"'…";

// Ссылки превращаем в разметку только для http/https: javascript: и прочие
// схемы остаются обычным текстом, чтобы сообщение не могло выполнить код.
export function messageParts(text: string): MessagePart[] {
  const parts: MessagePart[] = [];
  let cursor = 0;
  for (const match of text.matchAll(URL_PATTERN)) {
    const start = match.index ?? 0;
    const link = trimTrailing(match[0]);
    if (!link) continue;
    if (start > cursor) parts.push({ kind: "text", text: text.slice(cursor, start) });
    parts.push({ kind: "link", text: link, href: link });
    cursor = start + link.length;
  }
  if (cursor < text.length) parts.push({ kind: "text", text: text.slice(cursor) });
  return parts;
}

function trimTrailing(value: string): string {
  let result = value;
  for (;;) {
    const last = result[result.length - 1];
    if (!last) return result;
    if (TRAILING_PUNCTUATION.includes(last)) {
      result = result.slice(0, -1);
      continue;
    }
    if (last === ")" && count(result, "(") < count(result, ")")) {
      result = result.slice(0, -1);
      continue;
    }
    if (last === "]" && count(result, "[") < count(result, "]")) {
      result = result.slice(0, -1);
      continue;
    }
    return result;
  }
}

function count(value: string, symbol: string): number {
  let total = 0;
  for (const char of value) {
    if (char === symbol) total += 1;
  }
  return total;
}
