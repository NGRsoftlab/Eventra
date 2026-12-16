import { request } from "./http";
import type { ListResponse, PlaceholderPreviewResponse, PlaceholderRecord } from "./types";

export function getPlaceholders() {
  return request<ListResponse<PlaceholderRecord>>("/api/placeholders");
}

export function createPlaceholderRule(payload: {
  name: string;
  category?: string;
  description?: string;
  rule: Record<string, unknown>;
}) {
  return request<PlaceholderRecord>("/api/placeholders", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function savePlaceholderRule(
  id: number,
  payload: {
    name: string;
    category?: string;
    description?: string;
    rule: Record<string, unknown>;
  }
) {
  return request<PlaceholderRecord>(`/api/placeholders/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function deletePlaceholderRule(id: number) {
  return request<{ deleted: boolean }>(`/api/placeholders/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function previewPlaceholderRule(payload: {
  name: string;
  category?: string;
  description?: string;
  rule: Record<string, unknown>;
}) {
  return request<PlaceholderPreviewResponse>("/api/placeholders/preview", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
