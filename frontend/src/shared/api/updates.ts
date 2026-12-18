import { request } from "./http";
import type { UpdateCheckState, UpdateOperation, UpdateSnapshotList, UpdateStatus } from "./types";

export function getUpdateStatus() {
  return request<UpdateStatus>("/api/updates");
}

export function checkUpdates() {
  return request<UpdateCheckState>("/api/updates/check", { method: "POST" });
}

export function getUpdateSnapshots() {
  return request<UpdateSnapshotList>("/api/settings/update/snapshots");
}

export function applyUpdate(password: string) {
  return request<UpdateOperation>("/api/settings/update/apply", {
    method: "POST",
    body: JSON.stringify({ password }),
  });
}

export function restoreSnapshot(snapshotID: string, password: string) {
  return request<UpdateOperation>("/api/settings/update/restore", {
    method: "POST",
    body: JSON.stringify({ snapshot_id: snapshotID, password }),
  });
}
