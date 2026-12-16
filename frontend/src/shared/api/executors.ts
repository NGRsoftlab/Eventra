import { apiBase, request } from "./http";

export type ExecutorState = "new" | "installing" | "installed" | "failed";

export type ExecutorAction = "install" | "upgrade" | "start" | "stop" | "restart" | "uninstall";

export type ExecutorRunStatus = "queued" | "running" | "succeeded" | "failed" | "cancelled" | "skipped";

export interface ExecutorHost {
  id: number;
  local: boolean;
  name: string;
  host: string;
  ssh_port: number;
  username: string;
  has_secret: boolean;
  state: ExecutorState;
  binary_sha256?: string;
  outdated: boolean;
  last_error?: string;
  last_seen_at?: string;
  script_runner_state: ExecutorState;
  script_runner_binary_sha256?: string;
  script_runner_outdated: boolean;
  script_runner_last_error?: string;
  script_runner_last_seen_at?: string;
  wire_interfaces: string[];
  sort_order: number;
  created_by_username?: string;
  created_at: string;
  updated_at: string;
}

export interface ExecutorProcessMetrics {
  pid?: number;
  rss_bytes?: number;
  heap_bytes?: number;
  goroutines?: number;
  threads?: number;
  cpu_percent: number;
}

export interface ExecutorMetrics {
  host_id: number;
  name: string;
  local: boolean;
  available: boolean;
  collected_at?: string;
  hostname?: string;
  os?: string;
  arch?: string;
  kernel?: string;
  distribution?: string;
  uptime_seconds?: number;
  cpu_cores?: number;
  cpu_percent: number;
  cpu_user_percent: number;
  cpu_system_percent: number;
  cpu_iowait_percent: number;
  cpu_steal_percent: number;
  load1: number;
  load5: number;
  load15: number;
  mem_total_bytes?: number;
  mem_available_bytes?: number;
  mem_used_bytes?: number;
  mem_cached_bytes?: number;
  mem_used_percent: number;
  swap_total_bytes?: number;
  swap_used_bytes?: number;
  disk_path?: string;
  disk_total_bytes?: number;
  disk_free_bytes?: number;
  disk_used_percent: number;
  process: ExecutorProcessMetrics;
  partial?: boolean;
  detail?: string;
}

export interface ExecutorMetricsList {
  items: ExecutorMetrics[];
  count: number;
  updated_at: string;
}

export interface ExecutorHostPayload {
  name: string;
  host: string;
  ssh_port: number;
  username: string;
  password?: string;
  wire_interfaces?: string[];
}

export interface ExecutorHostList {
  items: ExecutorHost[];
  count: number;
  binary_available: boolean;
  binary_path?: string;
  binary_sha256?: string;
  outdated: number;
  script_runner_binary_available: boolean;
  script_runner_binary_path?: string;
  script_runner_binary_sha256?: string;
}

export interface ExecutorPreflight {
  reachable: boolean;
  os?: string;
  arch?: string;
  systemd: boolean;
  root: boolean;
  sudo: boolean;
  fingerprint?: string;
  error?: string;
}

export interface ExecutorHealth {
  host_id: number;
  reachable: boolean;
  error?: string;
  checked_at: string;
}

export interface ExecutorRunStep {
  name: string;
  title: string;
  status: ExecutorRunStatus;
  error?: string;
  started_at?: string;
  finished_at?: string;
}

export interface ExecutorRun {
  id: string;
  host_id: number;
  host_name: string;
  action: ExecutorAction;
  component: "generator" | "script_runner";
  status: ExecutorRunStatus;
  error?: string;
  log_tail?: string;
  steps: ExecutorRunStep[];
  started_by_username?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
}

export function listExecutors() {
  return request<ExecutorHostList>("/api/executors");
}

export function createExecutor(payload: ExecutorHostPayload) {
  return request<ExecutorHost>("/api/executors", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function updateExecutor(id: number, payload: ExecutorHostPayload) {
  return request<ExecutorHost>(`/api/executors/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deleteExecutor(id: number, force = false) {
  const query = force ? "?force=true" : "";
  return request<{ deleted: boolean }>(`/api/executors/${encodeURIComponent(id)}${query}`, {
    method: "DELETE",
  });
}

export function checkExecutor(id: number) {
  return request<ExecutorPreflight>(`/api/executors/${encodeURIComponent(id)}/check`, {
    method: "POST",
  });
}

export function executorHealth(id: number) {
  return request<ExecutorHealth>(`/api/executors/${encodeURIComponent(id)}/health`);
}

export interface ExecutorLiveState {
  hosts: ExecutorHostList;
  health: { items: ExecutorHealth[]; count: number };
  runs: { items: ExecutorRun[]; count: number };
}

export function listExecutorHealth() {
  return request<{ items: ExecutorHealth[]; count: number }>("/api/executors/health");
}

export function listExecutorMetrics() {
  return request<ExecutorMetricsList>("/api/executors/metrics");
}

export function executorMetrics(id: number) {
  return request<ExecutorMetrics>(`/api/executors/${encodeURIComponent(id)}/metrics`);
}

export function runExecutorAction(
  id: number,
  action: ExecutorAction,
  component: "generator" | "script_runner" = "generator"
) {
  return request<{ run: ExecutorRun }>(`/api/executors/${encodeURIComponent(id)}/actions`, {
    method: "POST",
    body: JSON.stringify({ action, component }),
  });
}

export function listExecutorRuns(limit = 50) {
  return request<{ items: ExecutorRun[]; count: number }>(`/api/executor-runs?limit=${limit}`);
}

export function getExecutorRun(runId: string) {
  return request<{ run: ExecutorRun }>(`/api/executor-runs/${encodeURIComponent(runId)}`);
}

export function stopExecutorRun(runId: string) {
  return request<{ run: ExecutorRun }>(`/api/executor-runs/${encodeURIComponent(runId)}/stop`, {
    method: "POST",
  });
}

export function executorRunStreamURL(runId: string) {
  return `${apiBase}/api/executor-runs/${encodeURIComponent(runId)}/stream`;
}
