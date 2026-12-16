// JSON body with comments, the way Postman accepts it: // and /* */ outside
// strings are cut before sending, and so are the commas a commented-out last
// field leaves dangling. A body without comments goes out untouched, so a
// deliberately broken JSON can still be sent as typed.

import { jsonLanguage } from "@codemirror/lang-json";

export const jsonCommentTokens = [
  jsonLanguage.data.of({ commentTokens: { line: "//", block: { open: "/*", close: "*/" } } }),
];

export function stripJsonComments(source: string): string {
  let out = "";
  let found = false;
  let i = 0;
  while (i < source.length) {
    const ch = source[i];
    if (ch === '"') {
      const end = stringEnd(source, i);
      out += source.slice(i, end);
      i = end;
      continue;
    }
    if (ch === "/" && source[i + 1] === "/") {
      found = true;
      const newline = source.indexOf("\n", i);
      i = newline < 0 ? source.length : newline;
      continue;
    }
    if (ch === "/" && source[i + 1] === "*") {
      found = true;
      const close = source.indexOf("*/", i + 2);
      i = close < 0 ? source.length : close + 2;
      out += " ";
      continue;
    }
    out += ch;
    i++;
  }
  return found ? dropTrailingCommas(out) : source;
}

function stringEnd(source: string, start: number) {
  let i = start + 1;
  while (i < source.length) {
    const ch = source[i];
    if (ch === "\\") {
      i += 2;
      continue;
    }
    if (ch === '"' || ch === "\n") return i + 1;
    i++;
  }
  return source.length;
}

function dropTrailingCommas(source: string) {
  let out = "";
  let i = 0;
  while (i < source.length) {
    const ch = source[i];
    if (ch === '"') {
      const end = stringEnd(source, i);
      out += source.slice(i, end);
      i = end;
      continue;
    }
    if (ch === ",") {
      let next = i + 1;
      while (next < source.length && /\s/.test(source[next])) next++;
      if (source[next] === "}" || source[next] === "]") {
        i++;
        continue;
      }
    }
    out += ch;
    i++;
  }
  return out;
}
