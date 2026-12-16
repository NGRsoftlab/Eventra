import { request } from "./http";
import type { AuditEventsPage, AuditSummary } from "./types";

export function getAuditEvents(options: { search?: string; beforeId?: number } = {}) {
  const params = new URLSearchParams();
  if (options.search) params.set("search", options.search);
  if (options.beforeId) params.set("before_id", String(options.beforeId));
  const query = params.toString();
  return request<AuditEventsPage>(`/api/audit-events${query ? `?${query}` : ""}`);
}

export function getAuditSummary(search = "") {
  const query = search ? `?search=${encodeURIComponent(search)}` : "";
  return request<AuditSummary>(`/api/audit-events/summary${query}`);
}
