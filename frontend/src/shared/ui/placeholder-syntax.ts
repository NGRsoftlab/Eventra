// Подсветка и автодополнение {плейсхолдеров} прямо в редакторе события.
// Набор символов совпадает с isPlaceholderChar в internal/render/generator.go:
// то, что здесь считается токеном, тем же считает и генератор.

import type { CompletionSource } from "@codemirror/autocomplete";
import {
  Decoration,
  EditorView,
  MatchDecorator,
  ViewPlugin,
  type DecorationSet,
  type ViewUpdate,
} from "@codemirror/view";

export type PlaceholderHint = {
  token: string;
  name: string;
  description?: string;
  example?: string;
};

const TOKEN_RE = /\{([A-Za-z0-9_.+-]+)\}/g;
const HEAD_RE = /\{[A-Za-z0-9_.+-]*/;
const TAIL_RE = /^[A-Za-z0-9_.+-]*\}?/;

export function knownPlaceholderNames(items: { name: string }[]) {
  return new Set(items.map((item) => item.name));
}

// faker.* резолвится генератором динамически, каталогом не перечисляется.
export function isKnownPlaceholder(name: string, known: Set<string>) {
  return known.has(name) || name.startsWith("faker.");
}

export function unknownPlaceholders(body: string, known: Set<string>) {
  const missing: string[] = [];
  for (const match of body.matchAll(TOKEN_RE)) {
    const name = match[1];
    if (isKnownPlaceholder(name, known) || missing.includes(name)) continue;
    missing.push(name);
  }
  return missing;
}

const MISSING_INLINE = 3;
const MISSING_TOOLTIP = 60;

export function summarizeMissingTokens(names: string[]) {
  const tokens = names.map((name) => "{" + name + "}");
  const listed = tokens.slice(0, MISSING_TOOLTIP).join(" ");
  const beyond = tokens.length - MISSING_TOOLTIP;
  return {
    inline: tokens.slice(0, MISSING_INLINE).join(" "),
    rest: Math.max(0, tokens.length - MISSING_INLINE),
    tooltip: beyond > 0 ? `${listed}\n… и ещё ${beyond}` : listed,
  };
}

export function placeholderTail(text: string) {
  return TAIL_RE.exec(text)?.[0].length ?? 0;
}

// Каталог читается в момент показа подсказки, поэтому редактор не приходится
// пересобирать при обновлении списка плейсхолдеров.
export function placeholderCompletion(items: () => PlaceholderHint[]): CompletionSource {
  return (context) => {
    const match = context.matchBefore(HEAD_RE);
    if (!match) return null;
    const typed = context.state.sliceDoc(match.from, match.to);
    // Одна открывающая скобка без букв — это чаще всего начало JSON-объекта,
    // а не плейсхолдер: там подсказка только по Ctrl+Space.
    if (typed.length < 2 && !context.explicit) return null;
    const available = items();
    if (!available.length) return null;
    const line = context.state.doc.lineAt(context.pos);
    return {
      from: match.from,
      to: context.pos + placeholderTail(context.state.sliceDoc(context.pos, line.to)),
      options: available.map((item) => ({
        label: item.token,
        detail: item.example || "",
        info: item.description || "",
        type: "variable",
        apply: item.token,
      })),
    };
  };
}

const knownMark = Decoration.mark({ class: "cm-eps-token" });
const unknownMark = Decoration.mark({ class: "cm-eps-token-unknown" });

export const placeholderTheme = EditorView.baseTheme({
  ".cm-eps-token": {
    color: "var(--accent-strong)",
    backgroundColor: "var(--accent-soft)",
    borderRadius: "3px",
  },
  ".cm-eps-token-unknown": {
    color: "var(--syntax-invalid)",
    textDecoration: "underline wavy",
    textUnderlineOffset: "3px",
  },
});

export function placeholderDecorations(known: () => Set<string>) {
  const matcher = new MatchDecorator({
    regexp: new RegExp(TOKEN_RE.source, "g"),
    decoration: (match) => (isKnownPlaceholder(match[1], known()) ? knownMark : unknownMark),
  });
  return ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;

      constructor(view: EditorView) {
        this.decorations = matcher.createDeco(view);
      }

      update(update: ViewUpdate) {
        this.decorations = matcher.updateDeco(update, this.decorations);
      }
    },
    { decorations: (plugin) => plugin.decorations }
  );
}
