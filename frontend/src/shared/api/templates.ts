import { request, requestBlob } from "./http";
import type {
  ItemResponse,
  ListResponse,
  PcapImportResponse,
  TemplatePreviewResponse,
  TemplateRecord,
  TemplateSummaryRecord,
} from "./types";

export function getTemplates() {
  return request<ListResponse<TemplateSummaryRecord>>("/api/templates/list?limit=1000&offset=0");
}

export function getTemplate(id: number) {
  return request<ItemResponse<TemplateRecord>>(`/api/templates/${encodeURIComponent(id)}`);
}

export function saveTemplate(template: Pick<TemplateRecord, "id" | "name" | "group" | "kind" | "description" | "body">) {
  const path = template.id > 0 ? `/api/templates/${encodeURIComponent(template.id)}` : "/api/templates";
  return request<ItemResponse<TemplateRecord>>(path, {
    method: template.id > 0 ? "PUT" : "POST",
    body: JSON.stringify(template),
  });
}

export function deleteTemplate(id: number) {
  return request<{ deleted: boolean }>(`/api/templates/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function previewTemplate(options: { body: string; json: boolean }) {
  return request<TemplatePreviewResponse>("/api/templates/draft/preview", {
    method: "POST",
    body: JSON.stringify(options),
  });
}

export function templatePCAP(body: string) {
  return requestBlob("/api/templates/draft/pcap", { method: "POST", body: JSON.stringify({ body }) });
}

export function importTemplatePCAP(file: Blob) {
  return request<PcapImportResponse>("/api/templates/import/pcap", {
    method: "POST",
    headers: { "Content-Type": "application/vnd.tcpdump.pcap" },
    body: file,
  });
}

export function previewSavedTemplate(id: number, options: { json: boolean }) {
  return request<TemplatePreviewResponse>(`/api/templates/${encodeURIComponent(id)}/preview`, {
    method: "POST",
    body: JSON.stringify(options),
  });
}
