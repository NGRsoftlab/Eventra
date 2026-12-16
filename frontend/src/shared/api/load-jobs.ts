import { request } from "./http";
import type {
  GeneratorConfig,
  GeneratorJob,
  GeneratorJobActionResponse,
  GeneratorJobSummary,
  GeneratorPreviewResponse,
  GeneratorSendBatchResponse,
  GeneratorSendOneResponse,
  ItemResponse,
  LoadJobRun,
  LoadJobFolder,
  LoadJobRunError,
  StopAllGeneratorsResponse,
} from "./types";

export function stopAllGenerators() {
  return request<StopAllGeneratorsResponse>("/api/load-jobs/stop-all", { method: "POST" });
}

export type LoadJobExecutorOption = {
  id: number;
  name: string;
  available: boolean;
  wire_interfaces?: string[];
};

export function getLoadJobExecutors() {
  return request<{ items: LoadJobExecutorOption[]; count: number }>("/api/load-jobs/executors");
}

export function getGeneratorJobs() {
  return request<{ items: GeneratorJobSummary[]; count: number }>("/api/load-jobs/list");
}

export function getGeneratorJob(id: number) {
  return request<ItemResponse<GeneratorJob>>(`/api/load-jobs/${encodeURIComponent(id)}`);
}

export const ALL_EXECUTORS_ID = -1;
export const EXTERNAL_EXECUTORS_ID = -2;
export const PICKED_EXECUTORS_ID = -3;
export const EXECUTOR_MODE_ALL = "all";
export const EXECUTOR_MODE_SINGLE = "single";
export const EXECUTOR_MODE_EXTERNAL = "external";
export const EXECUTOR_MODE_SET = "set";

export function saveGeneratorJob(
  job: {
    id?: number | null;
    name: string;
    config: GeneratorConfig;
    executor_host_id?: number;
    executor_mode?: string;
    executor_host_ids?: number[];
  },
  options?: { stopRunning?: boolean }
) {
  const id = Number(job.id) || 0;
  const query = options?.stopRunning ? "?stop_running=true" : "";
  const path = id > 0 ? `/api/load-jobs/${encodeURIComponent(id)}${query}` : `/api/load-jobs${query}`;
  return request<ItemResponse<GeneratorJob>>(path, {
    method: id > 0 ? "PUT" : "POST",
    body: JSON.stringify(job),
  });
}

export function deleteGeneratorJob(id: number) {
  return request<{ deleted: boolean }>(`/api/load-jobs/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function startSavedGeneratorJob(id: number) {
  return request<GeneratorJobActionResponse>(`/api/load-jobs/${encodeURIComponent(id)}/start`, { method: "POST" });
}

export function restartSavedGeneratorJob(id: number) {
  return request<GeneratorJobActionResponse>(`/api/load-jobs/${encodeURIComponent(id)}/restart`, { method: "POST" });
}

export function stopSavedGeneratorJob(id: number) {
  return request<GeneratorJobActionResponse>(`/api/load-jobs/${encodeURIComponent(id)}/stop`, { method: "POST" });
}

export function getGeneratorJobRuns(id: number, limit = 50) {
  const query = limit > 0 ? `?limit=${limit}` : "";
  return request<{ items: LoadJobRun[]; count: number }>(`/api/load-jobs/${encodeURIComponent(id)}/runs${query}`);
}

export function getGeneratorJobRunErrors(id: number, runId: number) {
  return request<{ items: LoadJobRunError[]; count: number }>(
    `/api/load-jobs/${encodeURIComponent(id)}/runs/${encodeURIComponent(runId)}/errors`
  );
}

export function sendGeneratorEvent(config: GeneratorConfig, sourceIndex: number, name = "", executorHostID = 0) {
  return request<GeneratorSendOneResponse>("/api/load-jobs/draft/send-one", {
    method: "POST",
    body: JSON.stringify({ name, config, source_index: sourceIndex, executor_host_id: executorHostID }),
  });
}

export function sendGeneratorEvents(
  config: GeneratorConfig,
  sourceIndex: number,
  count: number,
  name = "",
  executorHostID = 0
) {
  return request<GeneratorSendBatchResponse>("/api/load-jobs/draft/send-batch", {
    method: "POST",
    body: JSON.stringify({ name, config, source_index: sourceIndex, count, executor_host_id: executorHostID }),
  });
}

export function previewGenerator(config: GeneratorConfig, count = 3) {
  return request<GeneratorPreviewResponse>("/api/load-jobs/draft/preview", {
    method: "POST",
    body: JSON.stringify({ config, count }),
  });
}

export function getLoadJobFolders() {
  return request<{ items: LoadJobFolder[]; count: number }>("/api/load-job-folders");
}

export function createLoadJobFolder(name: string) {
  return request<{ item: LoadJobFolder }>("/api/load-job-folders", {
    method: "POST",
    body: JSON.stringify({ name }),
  });
}

export function renameLoadJobFolder(id: number, name: string) {
  return request<{ item: LoadJobFolder }>(`/api/load-job-folders/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify({ name }),
  });
}

export function deleteLoadJobFolder(id: number) {
  return request<{ deleted: boolean }>(`/api/load-job-folders/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function moveLoadJobs(folderID: number, jobIDs: number[]) {
  return request<{ moved: number }>(`/api/load-job-folders/${encodeURIComponent(folderID)}/jobs`, {
    method: "PUT",
    body: JSON.stringify({ job_ids: jobIDs }),
  });
}
