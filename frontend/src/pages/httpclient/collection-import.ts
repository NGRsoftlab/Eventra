// Turns an uploaded JSON file into requests and variables for the collection
// panel. The format is detected from the file itself: either our own export or
// a Postman one.

import { cloneDraft, newID, type SavedRequest } from "./request";
import { convertPostman, isLegacyPostmanCollection, looksLikePostman } from "./postman";
import type { Variable } from "./variables";

export const EXPORT_FORMAT = "epsgen-http-client";
export const EXPORT_VERSION = 1;

export type ImportResult = {
  // What was recognised, for the message shown after the import.
  label: string;
  requests: SavedRequest[];
  variables: Variable[];
  notes: string[];
};

export type ImportOutcome = { ok: true; result: ImportResult } | { ok: false; error: string };

export function parseImportFile(text: string): ImportOutcome {
  let payload: unknown;
  try {
    payload = JSON.parse(text);
  } catch {
    return { ok: false, error: "Не удалось разобрать файл: это не JSON" };
  }

  const root =
    payload && typeof payload === "object" && !Array.isArray(payload) ? (payload as Record<string, unknown>) : null;
  if (!root) return { ok: false, error: "Файл не похож на выгрузку запросов" };

  if (root.format === EXPORT_FORMAT) return nativeImport(root);

  if (looksLikePostman(root)) {
    const imported = convertPostman(root);
    return {
      ok: true,
      result: {
        label: `Postman: ${imported.labels.join(", ")}`,
        requests: imported.requests,
        variables: imported.variables,
        notes: imported.notes,
      },
    };
  }

  if (isLegacyPostmanCollection(root)) {
    return {
      ok: false,
      error: "Коллекция Postman первой версии не поддерживается - переэкспортируйте её в формате v2.1",
    };
  }

  return { ok: false, error: "Формат файла не распознан: ожидалась выгрузка Getman или Postman" };
}

function nativeImport(root: Record<string, unknown>): ImportOutcome {
  if (!Array.isArray(root.requests))
    return { ok: false, error: "Файл не похож на выгрузку Getman: нет списка запросов" };

  // Imported requests always get fresh ids, so re-importing the same file adds
  // copies instead of silently overwriting what is already saved.
  const requests = (root.requests as SavedRequest[]).map((item) => ({
    ...cloneDraft(item),
    id: newID(),
    name: item?.name?.trim() || item?.url || "Без названия",
  }));

  const variables: Variable[] = [];
  for (const raw of Array.isArray(root.variables) ? (root.variables as Variable[]) : []) {
    const name = raw?.name?.trim();
    if (!name || variables.some((item) => item.name === name)) continue;
    variables.push({ enabled: raw.enabled !== false, name, value: raw.value ?? "" });
  }

  return { ok: true, result: { label: "выгрузка Getman", requests, variables, notes: [] } };
}
