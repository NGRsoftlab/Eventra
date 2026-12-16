import { ApiError, apiBase, request, websocketURL } from "./http";
import type { ItemResponse, ScriptListResponse, ScriptRecord, ScriptRunListResponse, ScriptRunRecord } from "./types";

export type ScriptRunResponse = { run: ScriptRunRecord };
export type ScriptUpload = { file: File; path: string };
export type ScriptRunnerOption = { id: number; name: string; local: boolean };

export type ScriptPayload = Pick<
  ScriptRecord,
  | "name"
  | "description"
  | "python_version"
  | "cpu_cores"
  | "mem_mb"
  | "timeout_minutes"
  | "entrypoint"
  | "requirements"
  | "environment"
  | "arguments"
  | "runner_host_id"
> & { files?: Array<{ name: string; content: string }> };

export function listScripts() {
  return request<ScriptListResponse>("/api/scripts");
}

export function listScriptRunners() {
  return request<{ items: ScriptRunnerOption[]; count: number }>("/api/scripts/runners");
}

export function getScript(id: number) {
  return request<ItemResponse<ScriptRecord>>(`/api/scripts/${encodeURIComponent(id)}`);
}

export function saveScript(id: number | null, payload: ScriptPayload) {
  const path = id && id > 0 ? `/api/scripts/${encodeURIComponent(id)}` : "/api/scripts";
  return request<ItemResponse<ScriptRecord>>(path, {
    method: id && id > 0 ? "PUT" : "POST",
    body: JSON.stringify(payload),
  });
}

export function deleteScript(id: number) {
  return request<{ deleted: boolean }>(`/api/scripts/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function listScriptRuns(id: number, limit = 50) {
  return request<ScriptRunListResponse>(`/api/scripts/${encodeURIComponent(id)}/runs?limit=${limit}`);
}

export function startScript(id: number) {
  return request<ScriptRunResponse>(`/api/scripts/${encodeURIComponent(id)}/start`, {
    method: "POST",
  });
}

export function stopScriptRun(runId: string) {
  return request<ScriptRunResponse>(`/api/script-runs/${encodeURIComponent(runId)}/stop`, {
    method: "POST",
  });
}

export function getScriptRun(runId: string) {
  return request<ScriptRunResponse>(`/api/script-runs/${encodeURIComponent(runId)}`);
}

export function activeScriptRunsStreamURL() {
  return websocketURL("/api/script-runs/active/stream");
}

export function scriptRunStreamURL(runId: string) {
  return `${apiBase}/api/script-runs/${encodeURIComponent(runId)}/stream`;
}

function scriptFilePath(scriptId: number, name: string) {
  return `/api/scripts/${encodeURIComponent(scriptId)}/files/${encodeURIComponent(name)}`;
}

export function scriptRunAttachURL(runId: string) {
  return websocketURL(`/api/script-runs/${encodeURIComponent(runId)}/attach`);
}

export function scriptFileDownloadURL(scriptId: number, name: string) {
  return `${apiBase}${scriptFilePath(scriptId, name)}`;
}

export async function readScriptFile(scriptId: number, name: string) {
  const response = await fetch(`${apiBase}${scriptFilePath(scriptId, name)}`, { credentials: "include" });
  if (!response.ok) throw await fileApiError(response);
  return response.arrayBuffer();
}

export function deleteScriptFile(scriptId: number, name: string) {
  return request<ItemResponse<ScriptRecord>>(scriptFilePath(scriptId, name), { method: "DELETE" });
}

export function renameScriptFile(scriptId: number, name: string, nextName: string) {
  return request<ItemResponse<ScriptRecord>>(`${scriptFilePath(scriptId, name)}/rename`, {
    method: "POST",
    body: JSON.stringify({ name: nextName }),
  });
}

export function deleteScriptDirectory(scriptId: number, path: string) {
  return request<ItemResponse<ScriptRecord>>(`/api/scripts/${encodeURIComponent(scriptId)}/directories/delete`, {
    method: "POST",
    body: JSON.stringify({ path }),
  });
}

export function renameScriptDirectory(scriptId: number, path: string, newPath: string) {
  return request<ItemResponse<ScriptRecord>>(`/api/scripts/${encodeURIComponent(scriptId)}/directories/rename`, {
    method: "POST",
    body: JSON.stringify({ path, new_path: newPath }),
  });
}

export async function uploadScriptFiles(scriptId: number, files: ScriptUpload[]) {
  const body = new FormData();
  for (const upload of files) body.append(`file:${encodeURIComponent(upload.path)}`, upload.file, upload.file.name);
  const response = await fetch(`${apiBase}/api/scripts/${encodeURIComponent(scriptId)}/files`, {
    method: "POST",
    credentials: "include",
    body,
  });
  if (!response.ok) throw await fileApiError(response);
  return (await response.json()) as ItemResponse<ScriptRecord>;
}

async function fileApiError(response: Response) {
  let data: any;
  try {
    data = await response.json();
  } catch {
    data = undefined;
  }
  return new ApiError(response.status, data?.error?.message || response.statusText, data?.error?.code);
}
