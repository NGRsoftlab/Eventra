import { request } from "./http";

export type HttpDraftSlot = {
  slot_key: string;
  payload: unknown;
};

export type HttpDrafts = {
  workspace?: unknown;
  slots: HttpDraftSlot[];
  undecryptable?: number;
};

export function fetchHttpDrafts() {
  return request<HttpDrafts>("/api/http/drafts");
}

export function saveHttpDrafts(payload: { workspace: unknown; slots: HttpDraftSlot[] }) {
  return request<{ status: string }>("/api/http/drafts", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deleteHttpDraftSlot(slotKey: string) {
  return request<{ deleted: boolean }>(`/api/http/drafts/${encodeURIComponent(slotKey)}`, {
    method: "DELETE",
  });
}
