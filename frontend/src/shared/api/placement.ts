import { request } from "./http";

export type PlacementLease = {
  holder: string;
  remaining_ms: number;
  ttl_ms: number;
  expired: boolean;
};

export type PlacementNode = {
  host_id: number;
  name: string;
  healthy: boolean;
  fenceable: boolean;
  resizable: boolean;
  quarantined: boolean;
  quarantined_until?: string;
  draining: boolean;
  drained_at?: string;
  healthy_since?: string;
  unhealthy_since?: string;
  fenced_at?: string;
  lease?: PlacementLease;
  slices: number;
  planned_eps: number;
  actual_eps: number;
};

export type PlacementSlice = {
  slot: number;
  runtime_id: string;
  host_id: number;
  host_name: string;
  state: string;
  epoch: number;
  rate: number;
  actual_eps: number;
  running: boolean;
  stop_reason?: string;
  sent: number;
  errors: number;
  updated_at: string;
};

export type PlacementJob = {
  id: number;
  name: string;
  mode: string;
  runtime_job_id: string;
  state: string;
  total_rate: number;
  actual_eps: number;
  closed_sent: number;
  closed_errors: number;
  slices: PlacementSlice[];
};

export type PlacementEvent = {
  id: number;
  job_id: number;
  runtime_job_id: string;
  at: string;
  kind: string;
  slot?: number;
  from_host?: string;
  to_host?: string;
  rate?: number;
  reason?: string;
};

export type PlacementOverview = {
  generated_at: string;
  nodes: PlacementNode[];
  jobs: PlacementJob[];
  events: PlacementEvent[];
};

export type PlacementAlert = {
  host_id: number;
  name: string;
  reason: "offline" | "quarantined";
};

export type PlacementAlerts = {
  total: number;
  usable: number;
  alerts: PlacementAlert[];
};

export function setNodeDraining(hostID: number, draining: boolean) {
  return request<void>(`/api/placement/nodes/${encodeURIComponent(hostID)}/drain`, {
    method: "PUT",
    body: JSON.stringify({ draining }),
  });
}

export function placementLine(node: PlacementNode | undefined) {
  if (!node) return "";
  if (node.draining) return "выведен из работы";
  if (node.quarantined) return "карантин";
  if (!node.fenceable) return "без аренды";
  if (!node.lease) return "аренды нет";
  if (node.lease.expired) return "аренда истекла";
  return `аренда ещё ${Math.max(0, Math.round(node.lease.remaining_ms / 1000))} с`;
}

export function getPlacement(jobID = 0) {
  const query = jobID > 0 ? `?job_id=${encodeURIComponent(jobID)}` : "";
  return request<PlacementOverview>(`/api/placement${query}`);
}
