import { request, requestBlob, websocketURL } from "./http";
import type {
  CorrelationKind,
  CorrelationPreview,
  CorrelationRun,
  CorrelationScenario,
  CorrelationScenarioPayload,
  CorrelationScenarioSummary,
  CorrelationVerdict,
} from "./types";

export function listCorrelationScenarios(kind?: CorrelationKind) {
  const query = kind ? `?kind=${encodeURIComponent(kind)}` : "";
  return request<{ items: CorrelationScenarioSummary[]; count: number }>(`/api/correlation/scenarios${query}`);
}

export function trafficScenarioPCAP(payload: CorrelationScenarioPayload) {
  return requestBlob("/api/correlation/scenarios/draft/pcap", { method: "POST", body: JSON.stringify(payload) });
}

export function correlationScenariosStreamURL() {
  return websocketURL("/api/correlation/scenarios/stream");
}

export function getCorrelationScenario(id: number) {
  return request<{ item: CorrelationScenario }>(`/api/correlation/scenarios/${encodeURIComponent(id)}`);
}

export function saveCorrelationScenario(id: number | null, payload: CorrelationScenarioPayload) {
  const path = id && id > 0 ? `/api/correlation/scenarios/${encodeURIComponent(id)}` : "/api/correlation/scenarios";
  return request<{ item: CorrelationScenario }>(path, {
    method: id && id > 0 ? "PUT" : "POST",
    body: JSON.stringify(payload),
  });
}

export function deleteCorrelationScenario(id: number) {
  return request<{ deleted: boolean }>(`/api/correlation/scenarios/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function previewCorrelationScenario(payload: CorrelationScenarioPayload) {
  return request<CorrelationPreview>("/api/correlation/scenarios/draft/preview", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function startCorrelationRun(id: number) {
  return request<{ run: CorrelationRun }>(`/api/correlation/scenarios/${encodeURIComponent(id)}/runs`, {
    method: "POST",
  });
}

export function listCorrelationRuns(id: number, limit = 50) {
  return request<{ items: CorrelationRun[]; count: number }>(
    `/api/correlation/scenarios/${encodeURIComponent(id)}/runs?limit=${limit}`
  );
}

export function getCorrelationRun(runId: string) {
  return request<{ run: CorrelationRun }>(`/api/correlation/runs/${encodeURIComponent(runId)}`);
}

export function correlationRunStreamURL(runId: string) {
  return websocketURL(`/api/correlation/runs/${encodeURIComponent(runId)}/stream`);
}

export function cancelCorrelationRun(runId: string) {
  return request<{ run: CorrelationRun }>(`/api/correlation/runs/${encodeURIComponent(runId)}/cancel`, {
    method: "POST",
  });
}

export function setCorrelationVerdict(runId: string, verdict: CorrelationVerdict, comment: string) {
  return request<{ run: CorrelationRun }>(`/api/correlation/runs/${encodeURIComponent(runId)}/verdict`, {
    method: "PUT",
    body: JSON.stringify({ verdict, comment }),
  });
}
