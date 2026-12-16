import type { PcapImportFlow, PcapImportResponse } from "../../shared/api/types";

export const STEP_BODY_LIMIT = 1 << 20;
export const MAX_PAUSE_S = 3600;

export type PcapImportSelection = {
  flows: PcapImportFlow[];
  fileName: string;
  group: string;
  prefix: string;
  keepPauses: boolean;
};

export function flowLabel(flow: PcapImportFlow) {
  return `${flow.proto} ${flow.client} → ${flow.server}`;
}

export function fileStem(name: string) {
  return name.replace(/\.(pcapng|pcap|cap)$/i, "").trim() || "capture";
}

export function flowOffsets(flows: PcapImportFlow[]) {
  const first = flows.find((flow) => flow.started_at)?.started_at;
  const start = first ? Date.parse(first) : NaN;
  return flows.map((flow) => (flow.started_at && Number.isFinite(start) ? Date.parse(flow.started_at) - start : null));
}

export function flowPauses(flows: PcapImportFlow[]) {
  return flows.map((flow, index) => {
    const next = flows[index + 1];
    if (!next?.started_at || !flow.started_at) return 0;
    const seconds = (Date.parse(next.started_at) - Date.parse(flow.started_at)) / 1000;
    return Math.min(MAX_PAUSE_S, Math.max(0, Math.round(seconds * 1000) / 1000));
  });
}

export function skippedSummary(result: PcapImportResponse) {
  const skipped = result.skipped;
  return [
    [skipped.non_ipv4, "не IPv4"],
    [skipped.fragments, "фрагменты IP"],
    [skipped.other_protocols, "не TCP/UDP"],
    [skipped.malformed, "битые пакеты"],
    [skipped.empty_flows, "сессии без данных"],
    [skipped.large_flows, "сессии больше 4 МиБ"],
    [skipped.omitted_flows, "сессии сверх 200"],
  ]
    .filter(([count]) => Number(count) > 0)
    .map(([count, label]) => `${label}: ${count}`)
    .join(", ");
}

export function uniqueName(base: string, taken: Set<string>) {
  let name = base;
  for (let suffix = 2; taken.has(name); suffix++) name = `${base} (${suffix})`;
  taken.add(name);
  return name;
}
