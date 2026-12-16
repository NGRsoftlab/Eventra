// Pre-baked post-response actions. Deliberately not a JS engine: every action
// is a declarative rule that pulls one value out of the response and writes it
// into an environment variable — enough to carry an auth token from a login
// call to the next request without executing user code in the page.

import type { HttpExchangeResult } from "../../shared/api/types";

export type PostActionSource = "json" | "header" | "regex";

export type PostAction = {
  enabled: boolean;
  source: PostActionSource;
  expression: string;
  variable: string;
  onlySuccess: boolean;
};

export type AppliedValue = {
  variable: string;
  value: string;
};

export type PostActionOutcome = {
  applied: AppliedValue[];
  errors: string[];
};

export const postActionSourceLabels: Record<PostActionSource, string> = {
  json: "JSON-путь",
  header: "Заголовок",
  regex: "Регулярка",
};

export function emptyPostAction(): PostAction {
  return { enabled: true, source: "json", expression: "", variable: "", onlySuccess: true };
}

// Supports dotted paths with array indexes: data.tokens[0].access_token
export function lookupJSONPath(root: unknown, path: string): unknown {
  const parts = path
    .replace(/\[(\d+)\]/g, ".$1")
    .split(".")
    .filter(Boolean);
  let current = root;
  for (const part of parts) {
    if (current === null || current === undefined) return undefined;
    if (Array.isArray(current)) {
      const index = Number(part);
      if (!Number.isInteger(index)) return undefined;
      current = current[index];
      continue;
    }
    if (typeof current !== "object") return undefined;
    current = (current as Record<string, unknown>)[part];
  }
  return current;
}

function scalarToString(value: unknown): string | null {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return null;
}

function extractValue(action: PostAction, response: HttpExchangeResult): { value?: string; error?: string } {
  const expression = action.expression.trim();
  if (!expression) return { error: "не задано выражение" };

  if (action.source === "header") {
    const header = response.headers.find((item) => item.name.toLowerCase() === expression.toLowerCase());
    if (!header) return { error: `заголовок ${expression} отсутствует в ответе` };
    return { value: header.value };
  }

  if (response.body_encoding === "base64") {
    return { error: "тело ответа бинарное" };
  }

  if (action.source === "json") {
    let parsed: unknown;
    try {
      parsed = JSON.parse(response.body);
    } catch {
      return { error: "тело ответа не является JSON" };
    }
    const found = lookupJSONPath(parsed, expression);
    if (found === undefined) return { error: `путь ${expression} не найден в ответе` };
    const text = scalarToString(found);
    if (text === null) return { error: `значение по пути ${expression} не скалярное` };
    return { value: text };
  }

  let pattern: RegExp;
  try {
    pattern = new RegExp(expression);
  } catch {
    return { error: `некорректная регулярка ${expression}` };
  }
  const match = response.body.match(pattern);
  if (!match) return { error: `регулярка ${expression} ничего не нашла` };
  return { value: match[1] ?? match[0] };
}

export function runPostActions(actions: PostAction[], response: HttpExchangeResult): PostActionOutcome {
  const outcome: PostActionOutcome = { applied: [], errors: [] };
  const success = response.status >= 200 && response.status < 300;
  for (const action of actions) {
    const variable = action.variable.trim();
    if (!action.enabled || !variable) continue;
    if (action.onlySuccess && !success) continue;
    const { value, error } = extractValue(action, response);
    if (error || value === undefined) {
      outcome.errors.push(`${variable}: ${error}`);
      continue;
    }
    outcome.applied.push({ variable, value });
  }
  return outcome;
}
