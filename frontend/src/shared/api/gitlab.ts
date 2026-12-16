import { apiBase, request } from "./http";

export interface GitlabSettings {
  base_url: string;
  source_branch: string;
  updated_by_username?: string;
  updated_at?: string;
}

export interface GitlabSettingsPayload {
  base_url: string;
  source_branch: string;
}

export interface GitlabToken {
  configured: boolean;
  base_url: string;
  has_token: boolean;
  updated_at?: string;
}

export interface GitlabConnectionTest {
  ok: boolean;
  base_url: string;
  version?: string;
  username?: string;
}

export interface GitlabProject {
  id: number;
  name: string;
  project_id: string;
  source_branch: string;
  steps: string[];
  artifact: boolean;
  sort_order: number;
  effective_source_branch: string;
  created_at?: string;
  updated_at?: string;
}

export interface GitlabProjectPayload {
  name: string;
  project_id: string;
  source_branch: string;
  steps: string[];
  artifact: boolean;
}

export interface GitlabProjectCheck {
  ok: boolean;
  name: string;
  path_with_namespace: string;
  web_url: string;
  default_branch: string;
  source_branch_found: boolean;
  source_branch: string;
}

export interface GitlabGroupItem {
  project_id: number;
  project_name?: string;
  sort_order: number;
  branch_override?: string;
  steps_override?: string[];
  artifact_override?: boolean;
  depends_on?: number[];
}

export interface GitlabGroup {
  id: number;
  name: string;
  description: string;
  sequential: boolean;
  sort_order: number;
  items: GitlabGroupItem[];
  created_at?: string;
  updated_at?: string;
}

export interface GitlabGroupPayload {
  name: string;
  description: string;
  sequential: boolean;
  items: Array<{
    project_id: number;
    branch_override?: string;
    steps_override?: string[] | null;
    artifact_override?: boolean | null;
    depends_on?: number[];
  }>;
}

export interface GitlabRunTarget {
  project_row_id?: number;
  name: string;
  project_id: string;
  source_branch: string;
  branch?: string;
  status: string;
  phase?: string;
  steps?: string[];
  current_step?: string;
  done_steps: number;
  depends_on?: number[];
  pipeline_id?: number;
  pipeline_url?: string;
  artifact_url?: string;
  error?: string;
  started_at?: string;
  finished_at?: string;
}

export interface GitlabRunEvent {
  id: number;
  project?: string;
  kind: string;
  key: string;
  title: string;
  detail?: string;
  status: string;
  url?: string;
  started_at: string;
  updated_at: string;
  finished_at?: string;
}

export interface GitlabRun {
  id: string;
  kind: "project" | "group";
  target_id?: number;
  target_name: string;
  status: string;
  error?: string;
  log_tail?: string;
  targets: GitlabRunTarget[];
  events?: GitlabRunEvent[];
  started_by_username?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
}

export function getGitlabSettings() {
  return request<GitlabSettings>("/api/gitlab/settings");
}

export function saveGitlabSettings(payload: GitlabSettingsPayload) {
  return request<GitlabSettings>("/api/gitlab/settings", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function getGitlabToken() {
  return request<GitlabToken>("/api/gitlab/token");
}

export function saveGitlabToken(token: string) {
  return request<GitlabToken>("/api/gitlab/token", {
    method: "PUT",
    body: JSON.stringify({ token }),
  });
}

export function deleteGitlabToken() {
  return request<void>("/api/gitlab/token", { method: "DELETE" });
}

export function testGitlabToken() {
  return request<GitlabConnectionTest>("/api/gitlab/token/test", { method: "POST" });
}

export function listGitlabBranches(projectId: string, search = "") {
  const query = new URLSearchParams({ project_id: projectId });
  if (search) query.set("search", search);
  return request<{ items: string[]; count: number }>(`/api/gitlab/branches?${query.toString()}`);
}

export function listGitlabJobs(projectId: string, branch = "") {
  const query = new URLSearchParams({ project_id: projectId });
  if (branch) query.set("branch", branch);
  return request<{ items: string[]; count: number }>(`/api/gitlab/jobs?${query.toString()}`);
}

export function listGitlabProjects() {
  return request<{ items: GitlabProject[]; count: number }>("/api/gitlab/projects");
}

export function createGitlabProject(payload: GitlabProjectPayload) {
  return request<GitlabProject>("/api/gitlab/projects", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function updateGitlabProject(id: number, payload: GitlabProjectPayload) {
  return request<GitlabProject>(`/api/gitlab/projects/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deleteGitlabProject(id: number) {
  return request<{ deleted: boolean }>(`/api/gitlab/projects/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function checkGitlabProject(id: number) {
  return request<GitlabProjectCheck>(`/api/gitlab/projects/${encodeURIComponent(id)}/check`, {
    method: "POST",
  });
}

export function runGitlabProject(id: number) {
  return request<{ run: GitlabRun }>(`/api/gitlab/projects/${encodeURIComponent(id)}/run`, {
    method: "POST",
  });
}

export function listGitlabGroups() {
  return request<{ items: GitlabGroup[]; count: number }>("/api/gitlab/groups");
}

export function createGitlabGroup(payload: GitlabGroupPayload) {
  return request<GitlabGroup>("/api/gitlab/groups", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function updateGitlabGroup(id: number, payload: GitlabGroupPayload) {
  return request<GitlabGroup>(`/api/gitlab/groups/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deleteGitlabGroup(id: number) {
  return request<{ deleted: boolean }>(`/api/gitlab/groups/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function runGitlabGroup(id: number) {
  return request<{ run: GitlabRun }>(`/api/gitlab/groups/${encodeURIComponent(id)}/run`, {
    method: "POST",
  });
}

export function listGitlabRuns(limit = 50) {
  return request<{ items: GitlabRun[]; count: number }>(`/api/gitlab/runs?limit=${limit}`);
}

export function getGitlabRun(runId: string) {
  return request<{ run: GitlabRun }>(`/api/gitlab/runs/${encodeURIComponent(runId)}`);
}

export function stopGitlabRun(runId: string) {
  return request<{ run: GitlabRun }>(`/api/gitlab/runs/${encodeURIComponent(runId)}/stop`, {
    method: "POST",
  });
}

export function retryGitlabRun(runId: string) {
  return request<{ run: GitlabRun }>(`/api/gitlab/runs/${encodeURIComponent(runId)}/retry`, {
    method: "POST",
  });
}

export function gitlabRunStreamURL(runId: string) {
  return `${apiBase}/api/gitlab/runs/${encodeURIComponent(runId)}/stream`;
}
