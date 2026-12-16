// Browser-local variables shared by every request. A {{name}} in a URL, header
// or body is replaced before sending — double braces on purpose, so they never
// collide with epsgen's own {placeholder} syntax or with JSON braces in a body.

import type { CompletionSource } from "@codemirror/autocomplete";

export type Variable = {
  enabled: boolean;
  name: string;
  value: string;
};

const VARIABLE_PATTERN = /\{\{\s*([\w.-]+)\s*\}\}/g;

export function emptyVariable(): Variable {
  return { enabled: true, name: "", value: "" };
}

export function variableValues(variables: Variable[]): Map<string, string> {
  const values = new Map<string, string>();
  for (const variable of variables) {
    const name = variable.name.trim();
    if (!variable.enabled || !name) continue;
    values.set(name, variable.value);
  }
  return values;
}

export function resolveVariables(input: string, values: Map<string, string>) {
  if (!input.includes("{{")) return input;
  return input.replace(VARIABLE_PATTERN, (match, name: string) => values.get(name) ?? match);
}

// Completing a name replaces the whole placeholder, not only the part before
// the caret: picking {{token_operator}} in the middle of {{token_admin}} must
// not leave "admin}}" dangling behind the inserted name. Returns how many
// characters after the caret still belong to the placeholder.
const PLACEHOLDER_TAIL = /^[\w.-]*(\}\})?/;

export function placeholderTail(text: string, caret: number) {
  return PLACEHOLDER_TAIL.exec(text.slice(caret))?.[0].length ?? 0;
}

// The names are read at completion time, so the editor never has to be rebuilt
// when the variable list changes. Type-only import: nothing here calls into
// CodeMirror.
export function variableCompletion(names: () => string[]): CompletionSource {
  return (context) => {
    const match = context.matchBefore(/\{\{[\w.-]*/);
    if (!match || (match.from === match.to && !context.explicit)) return null;
    const available = names();
    if (!available.length) return null;
    // Only the current line is inspected for the rest of the placeholder: a
    // request body can be megabytes.
    const line = context.state.doc.lineAt(context.pos);
    return {
      from: match.from,
      to: context.pos + placeholderTail(context.state.sliceDoc(context.pos, line.to), 0),
      options: available.map((name) => ({ label: `{{${name}}}`, type: "variable", apply: `{{${name}}}` })),
    };
  };
}

export function unresolvedVariables(input: string, values: Map<string, string>) {
  if (!input.includes("{{")) return [];
  const missing: string[] = [];
  for (const match of input.matchAll(VARIABLE_PATTERN)) {
    const name = match[1];
    if (!values.has(name) && !missing.includes(name)) missing.push(name);
  }
  return missing;
}

export function collectUnresolved(inputs: string[], values: Map<string, string>) {
  const missing: string[] = [];
  for (const input of inputs) {
    for (const name of unresolvedVariables(input, values)) {
      if (!missing.includes(name)) missing.push(name);
    }
  }
  return missing;
}
