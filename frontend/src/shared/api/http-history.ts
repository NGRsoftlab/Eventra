import { request } from "./http";

// The server treats all three blobs as opaque, so the shapes below are purely a
// client-side contract: summary is what the sidebar renders, request and
// response are fetched only when an entry is replayed.
export type HttpHistorySummary = {
  method: string;
  url: string;
  status: number;
  error: string;
  duration_ms: number;
};

export type HttpHistoryItem = {
  client_id: string;
  summary: HttpHistorySummary;
  request?: unknown;
  response?: unknown;
  has_response: boolean;
  body_dropped: boolean;
  sent_at: string;
};

export type HttpHistoryList = {
  items: HttpHistoryItem[];
  count: number;
  undecryptable?: number;
};

export function fetchHttpHistory() {
  return request<HttpHistoryList>("/api/http/history");
}

export function fetchHttpHistoryEntry(clientID: string) {
  return request<{ item: HttpHistoryItem }>(`/api/http/history/${encodeURIComponent(clientID)}`);
}

export function appendHttpHistory(item: HttpHistoryItem) {
  return request<{ item: HttpHistoryItem }>("/api/http/history", {
    method: "POST",
    body: JSON.stringify(item),
  });
}

export function deleteHttpHistoryEntry(clientID: string) {
  return request<{ deleted: boolean }>(`/api/http/history/${encodeURIComponent(clientID)}`, {
    method: "DELETE",
  });
}

export function clearHttpHistory() {
  return request<{ deleted: number }>("/api/http/history", { method: "DELETE" });
}

export function stripHttpHistoryResponses() {
  return request<{ deleted: number }>("/api/http/history/responses", { method: "DELETE" });
}
