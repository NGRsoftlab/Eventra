// Request history. Like the profile, the database is the only copy: there is no
// IndexedDB behind this any more, so an entry that fails to store is gone and
// the caller is told so rather than left assuming it landed.

import {
  appendHttpHistory,
  clearHttpHistory,
  deleteHttpHistoryEntry,
  fetchHttpHistory,
  fetchHttpHistoryEntry,
  stripHttpHistoryResponses,
  type HttpHistorySummary,
} from "../../shared/api/http-history";

// What the sidebar shows for one entry.
export type HistoryListEntry = {
  id: string;
  method: string;
  url: string;
  status: number;
  error: string;
  durationMs: number;
  at: string;
  stored?: boolean;
  hasResponse?: boolean;
};

export type HistoryPayload = {
  request: unknown;
  response?: unknown;
  bodyDropped: boolean;
};

function summaryOf(entry: HistoryListEntry): HttpHistorySummary {
  return {
    method: entry.method,
    url: entry.url,
    status: entry.status,
    error: entry.error,
    duration_ms: entry.durationMs,
  };
}

export async function listHistory(): Promise<{ entries: HistoryListEntry[]; undecryptable: number }> {
  const response = await fetchHttpHistory();
  return {
    entries: response.items.map((item) => ({
      id: item.client_id,
      method: item.summary?.method ?? "",
      url: item.summary?.url ?? "",
      status: item.summary?.status ?? 0,
      error: item.summary?.error ?? "",
      durationMs: item.summary?.duration_ms ?? 0,
      at: item.sent_at,
      stored: true,
      hasResponse: item.has_response,
    })),
    undecryptable: response.undecryptable ?? 0,
  };
}

// Returns what actually got stored, so the caller can render the entry honestly
// rather than assuming the write succeeded.
export async function appendHistory(
  entry: HistoryListEntry,
  payload: HistoryPayload
): Promise<{ stored: boolean; hasResponse: boolean; error?: string }> {
  try {
    const saved = await appendHttpHistory({
      client_id: entry.id,
      summary: summaryOf(entry),
      request: payload.request,
      response: payload.response,
      has_response: payload.response !== undefined,
      body_dropped: payload.bodyDropped,
      sent_at: entry.at,
    });
    return { stored: true, hasResponse: saved.item.has_response };
  } catch (err) {
    return {
      stored: false,
      hasResponse: false,
      error: err instanceof Error ? err.message : "не удалось сохранить запись",
    };
  }
}

export async function readHistoryPayload(id: string): Promise<HistoryPayload | null> {
  const response = await fetchHttpHistoryEntry(id);
  const item = response.item;
  return { request: item.request, response: item.response, bodyDropped: item.body_dropped };
}

export function removeHistoryEntry(id: string) {
  return deleteHttpHistoryEntry(id);
}

export function clearHistory() {
  return clearHttpHistory();
}

export function stripHistoryResponses() {
  return stripHttpHistoryResponses();
}
