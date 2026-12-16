import { request } from "./http";
import type { OrchestrationStatus } from "./types";

export function getOrchestrationStatus() {
  return request<OrchestrationStatus>("/api/orchestration/status");
}
