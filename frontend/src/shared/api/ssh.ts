import { ApiError, apiBase, request, websocketURL } from "./http";

export interface SshHost {
  id: number;
  name: string;
  host: string;
  port: number;
  username: string;
  has_secret: boolean;
  sort_order: number;
  created_at?: string;
  updated_at?: string;
}

export interface SshHostsResponse {
  items: SshHost[];
  count: number;
}

export interface SshHostPayload {
  name: string;
  host: string;
  port: number;
  username: string;
  password?: string;
}

export function listSshHosts() {
  return request<SshHostsResponse>("/api/ssh/hosts");
}

export function createSshHost(payload: SshHostPayload) {
  return request<SshHost>("/api/ssh/hosts", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function updateSshHost(id: number, payload: SshHostPayload) {
  return request<SshHost>(`/api/ssh/hosts/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deleteSshHost(id: number) {
  return request<{ deleted: boolean }>(`/api/ssh/hosts/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export interface SshTestResult {
  ok: boolean;
  fingerprint: string;
  key_type: string;
  server_version?: string;
  pinned: boolean;
}

export function testSshHost(id: number) {
  return request<SshTestResult>(`/api/ssh/hosts/${encodeURIComponent(id)}/test`, {
    method: "POST",
  });
}

export interface SshKnownHost {
  id: number;
  host: string;
  port: number;
  key_type: string;
  fingerprint: string;
  created_at: string;
}

export function listSshKnownHosts() {
  return request<{ items: SshKnownHost[]; count: number }>("/api/ssh/known-hosts");
}

export function deleteSshKnownHost(id: number) {
  return request<{ deleted: boolean }>(`/api/ssh/known-hosts/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export interface SshSession {
  id: string;
  host_id: number;
  host_name: string;
  address: string;
  username: string;
  fingerprint: string;
  created_at: string;
  last_activity: string;
  closed: boolean;
  close_reason?: string;
  attachments: number;
}

export function listSshSessions() {
  return request<{ items: SshSession[]; count: number }>("/api/ssh/sessions");
}

export function openSshSession(payload: { host_id: number; cols: number; rows: number }) {
  return request<SshSession>("/api/ssh/sessions", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function closeSshSession(id: string) {
  return request<{ deleted: boolean }>(`/api/ssh/sessions/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export interface SshFileEntry {
  name: string;
  size: number;
  mode: string;
  mode_bits: number;
  is_dir: boolean;
  is_link: boolean;
  uid: number;
  gid: number;
  mod_time: string;
}

export interface SshListing {
  path: string;
  parent: string;
  entries: SshFileEntry[];
}

function filesBase(sessionID: string) {
  return `/api/ssh/sessions/${encodeURIComponent(sessionID)}`;
}

export function listSshFiles(sessionID: string, remotePath: string) {
  return request<SshListing>(`${filesBase(sessionID)}/files?path=${encodeURIComponent(remotePath)}`);
}

export function makeSshDirectory(sessionID: string, remotePath: string) {
  return request<{ path: string }>(`${filesBase(sessionID)}/files/mkdir`, {
    method: "POST",
    body: JSON.stringify({ path: remotePath }),
  });
}

export function renameSshFile(sessionID: string, from: string, to: string) {
  return request<{ path: string }>(`${filesBase(sessionID)}/files/rename`, {
    method: "POST",
    body: JSON.stringify({ from, to }),
  });
}

export function deleteSshFile(sessionID: string, remotePath: string) {
  return request<{ deleted: boolean }>(`${filesBase(sessionID)}/files/delete`, {
    method: "POST",
    body: JSON.stringify({ path: remotePath }),
  });
}

export function chmodSshFile(sessionID: string, remotePath: string, mode: string) {
  return request<{ path: string }>(`${filesBase(sessionID)}/files/chmod`, {
    method: "POST",
    body: JSON.stringify({ path: remotePath, mode }),
  });
}

export function sshDownloadURL(sessionID: string, remotePath: string) {
  return `${apiBase}${filesBase(sessionID)}/download?path=${encodeURIComponent(remotePath)}`;
}

export function sshArchiveURL(sessionID: string, remotePath: string) {
  return `${apiBase}${filesBase(sessionID)}/download-archive?path=${encodeURIComponent(remotePath)}`;
}

export function uploadSshFile(
  sessionID: string,
  remotePath: string,
  file: File,
  onProgress?: (sent: number, total: number) => void
): Promise<{ path: string; size: number }> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `${apiBase}${filesBase(sessionID)}/upload?path=${encodeURIComponent(remotePath)}`);
    xhr.withCredentials = true;
    xhr.upload.onprogress = (event) => {
      if (onProgress && event.lengthComputable) onProgress(event.loaded, event.total);
    };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText));
        } catch {
          reject(new ApiError(xhr.status, "не удалось разобрать ответ сервера"));
        }
        return;
      }
      let message = xhr.statusText;
      let code: string | undefined;
      try {
        const parsed = JSON.parse(xhr.responseText);
        message = parsed?.error?.message || message;
        code = parsed?.error?.code;
      } catch {}
      reject(new ApiError(xhr.status, message, code));
    };
    xhr.onerror = () => reject(new ApiError(0, "сеть недоступна"));
    xhr.send(file);
  });
}

export function sshAttachURL(sessionID: string) {
  return websocketURL(`/api/ssh/sessions/${encodeURIComponent(sessionID)}/attach`);
}

export interface SshDiskUsage {
  mount: string;
  total: number;
  used: number;
  percent: number;
}

export interface SshMonitor {
  supported: boolean;
  hostname: string;
  username: string;
  logins: number;
  uptime_seconds: number;
  load: number[];
  cpu_percent: number | null;
  memory_total: number;
  memory_used: number;
  swap_total: number;
  swap_used: number;
  rx_bytes_per_second: number | null;
  tx_bytes_per_second: number | null;
  disks: SshDiskUsage[];
  cwd: string;
  sampled_at: string;
}

export function getSshMonitor(sessionID: string) {
  return request<SshMonitor>(`${filesBase(sessionID)}/monitor`);
}

export interface SshFileContent {
  path: string;
  content: string;
  size: number;
  mod_time: string;
  mode: string;
}

export function readSshFileContent(sessionID: string, remotePath: string) {
  return request<SshFileContent>(`${filesBase(sessionID)}/files/content?path=${encodeURIComponent(remotePath)}`);
}

export function writeSshFileContent(
  sessionID: string,
  remotePath: string,
  content: string,
  version?: { mod_time: string; size: number }
) {
  const query = new URLSearchParams({ path: remotePath });
  if (version) {
    query.set("mod_time", version.mod_time);
    query.set("size", String(version.size));
  }
  return request<{ path: string; size: number; mod_time: string }>(`${filesBase(sessionID)}/files/content?${query}`, {
    method: "PUT",
    headers: { "Content-Type": "text/plain; charset=utf-8" },
    body: content,
  });
}
