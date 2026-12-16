import {
  buildGeneratorConfig,
  defaultGeneratorSource,
  generatorIssues,
  generatorSourcesFromConfig,
  type GeneratorJobFormState,
  type GeneratorSourceForm,
} from "../../app/state/lib/generator-config";
import { isRecord, jsonBlock } from "../../app/state/lib/format";
import type {
  CorrelationKind,
  CorrelationRunStatus,
  CorrelationScenario,
  CorrelationScenarioPayload,
  CorrelationValue,
  CorrelationVerdict,
  GeneratorConfig,
} from "../../shared/api/types";

export const CORRELATION_PROTOCOLS = ["syslog", "raw", "beats", "jdbc", "http", "kafka", "snmptrap"];
export const DEFAULT_INTERVAL_S = 0.1;
export const SYSTEM_VARIABLES = [
  { token: "{run_id}", name: "run_id", description: "Идентификатор прогона: удобно искать события" },
  { token: "{iteration}", name: "iteration", description: "Номер повтора сценария, начиная с 1." },
];

export type StepKind = "template" | "group" | "body";

export type StepForm = {
  key: number;
  name: string;
  kind: StepKind;
  template: string;
  group: string;
  body: string;
  count: number;
  interval_s: number;
  delay_after_s: number;
  overrides: string;
  overridesOpen: boolean;
  session_client: string;
  session_server: string;
  session_vlan: number;
  session_mss: number;
  session_gateway_mac: string;
  sessionOpen: boolean;
};

export type VariableForm = {
  key: number;
  name: string;
  values: string;
};

export type ScenarioForm = {
  id: number | null;
  kind: CorrelationKind;
  name: string;
  description: string;
  expected: string;
  executor_host_id: number;
  iterations: number;
  iteration_pause_s: number;
  variables: VariableForm[];
  steps: StepForm[];
};

const jobForm: GeneratorJobFormState = {
  duration: "",
  duration_forever: true,
  limit_mode: "duration",
  max_events: 0,
  placeholder_cache_enabled: false,
  placeholder_cache_pool_size: 50,
  sla_enabled: false,
  sla_min_throughput_pct: 0,
  sla_max_error_rate_pct: 0,
  sla_max_drop_rate_pct: 0,
  schedule_enabled: false,
  schedule_windows: [],
};

let nextKey = 1;

export function newStep(overrides: Partial<StepForm> = {}): StepForm {
  return {
    key: nextKey++,
    name: "",
    kind: "template",
    template: "",
    group: "",
    body: "",
    count: 1,
    interval_s: DEFAULT_INTERVAL_S,
    delay_after_s: 0,
    overrides: "",
    overridesOpen: false,
    session_client: "",
    session_server: "",
    session_vlan: 0,
    session_mss: 0,
    session_gateway_mac: "",
    sessionOpen: false,
    ...overrides,
  };
}

const TRAFFIC_SAMPLE_BODY = `POST /upload?trace={run_id} HTTP/1.1
Host: files.example.com
Content-Type: text/plain

passport 4510 123456`;

export const MAX_STEPS = 50;

export function isTrafficSampleStep(step: StepForm) {
  return step.kind === "body" && step.body === TRAFFIC_SAMPLE_BODY && !step.name.trim();
}

export function newVariable(overrides: Partial<VariableForm> = {}): VariableForm {
  return { key: nextKey++, name: "", values: "", ...overrides };
}

export function emptyForm(kind: CorrelationKind = "siem"): ScenarioForm {
  if (kind === "traffic")
    return {
      id: null,
      kind,
      name: "",
      description: "",
      expected: "",
      executor_host_id: 0,
      iterations: 1,
      iteration_pause_s: 0,
      variables: [newVariable({ name: "user_ip", values: "10.20.30.40" })],
      steps: [newStep({ kind: "body", body: TRAFFIC_SAMPLE_BODY, session_client: "{user_ip}", sessionOpen: true })],
    };
  return {
    id: null,
    kind,
    name: "",
    description: "",
    expected: "",
    executor_host_id: 0,
    iterations: 1,
    iteration_pause_s: 0,
    variables: [newVariable({ name: "attacker_ip", values: "{public_ip}" })],
    steps: [newStep()],
  };
}

export function defaultTarget(kind: CorrelationKind = "siem"): GeneratorSourceForm {
  if (kind === "traffic")
    return defaultGeneratorSource({
      eps: 1,
      protocol: "wire",
      transport: "tcp",
      receiver_port: 80,
      wire_dialect: "http",
    });
  return defaultGeneratorSource({ eps: 1 });
}

function seconds(ms: number) {
  return Math.round(Number(ms) || 0) / 1000;
}

function milliseconds(value: number) {
  return Math.max(0, Math.round((Number(value) || 0) * 1000));
}

export function copyName(name: string, taken: string[]) {
  const base = name.trim() || "Сценарий";
  const names = new Set(taken);
  let candidate = `${base} (копия)`;
  for (let index = 2; names.has(candidate); index += 1) {
    candidate = `${base} (копия ${index})`;
  }
  return candidate;
}

export function formFromScenario(item: CorrelationScenario): { form: ScenarioForm; target: GeneratorSourceForm } {
  const target = generatorSourcesFromConfig({ sources: [item.target] } as GeneratorConfig)[0];
  const form: ScenarioForm = {
    id: item.id,
    kind: item.kind === "traffic" ? "traffic" : "siem",
    name: item.name,
    description: item.description,
    expected: item.expected,
    executor_host_id: item.executor_host_id || 0,
    iterations: item.iterations || 1,
    iteration_pause_s: seconds(item.iteration_pause_ms),
    variables: item.variables.map((variable) =>
      newVariable({ name: variable.name, values: variable.values.join("\n") })
    ),
    steps: item.steps.map((step) =>
      newStep({
        name: step.name,
        kind: step.body ? "body" : step.group ? "group" : "template",
        template: step.template || "",
        group: step.group || "",
        body: step.body || "",
        count: step.count || 1,
        interval_s: seconds(step.interval_ms),
        delay_after_s: seconds(step.delay_after_ms),
        overrides: isRecord(step.overrides) ? jsonBlock(step.overrides) : "",
        overridesOpen: isRecord(step.overrides),
        session_client: step.session?.client || "",
        session_server: step.session?.server || "",
        session_vlan: Number(step.session?.vlan) || 0,
        session_mss: Number(step.session?.mss) || 0,
        session_gateway_mac: step.session?.gateway_mac || "",
        sessionOpen: Boolean(step.session),
      })
    ),
  };
  return { form, target: { ...target, eps: 1 } };
}

function parseOverrides(raw: string, label: string) {
  const text = raw.trim();
  if (!text) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (err) {
    throw new Error(`${label}: ${err instanceof Error ? err.message : String(err)}`);
  }
  if (!isRecord(parsed)) throw new Error(`${label}: переопределения должны быть JSON-объектом.`);
  return Object.keys(parsed).length > 0 ? parsed : undefined;
}

export function scenarioPayload(form: ScenarioForm, target: GeneratorSourceForm): CorrelationScenarioPayload {
  const source = {
    ...target,
    eps: 1,
    template_group: "",
    template_name: "",
    template_body: "",
    field_overrides: "",
    src_type: "",
  };
  const built = buildGeneratorConfig(jobForm, [source]).sources?.[0] || {};
  delete built.generation;
  return {
    kind: form.kind,
    name: form.name.trim(),
    description: form.description.trim(),
    expected: form.expected.trim(),
    target: built,
    executor_host_id: Number(form.executor_host_id) || 0,
    variables: form.variables
      .filter((variable) => variable.name.trim() || variable.values.trim())
      .map((variable) => ({
        name: variable.name.trim(),
        values: variable.values.split("\n").filter((value) => value.trim() !== ""),
      })),
    steps: form.steps.map((step, index) => ({
      name: step.name.trim(),
      template: step.kind === "template" ? step.template.trim() : undefined,
      group: step.kind === "group" ? step.group.trim() : undefined,
      body: step.kind === "body" ? step.body : undefined,
      count: Math.max(1, Math.round(Number(step.count) || 1)),
      interval_ms: milliseconds(step.interval_s),
      delay_after_ms: milliseconds(step.delay_after_s),
      overrides: parseOverrides(step.overrides, `Шаг ${index + 1}`),
      session: form.kind === "traffic" ? stepSession(step) : undefined,
    })),
    iterations: Math.max(1, Math.round(Number(form.iterations) || 1)),
    iteration_pause_ms: milliseconds(form.iteration_pause_s),
  };
}

function stepSession(step: StepForm) {
  const session = {
    client: step.session_client.trim() || undefined,
    server: step.session_server.trim() || undefined,
    vlan: Number(step.session_vlan) || undefined,
    mss: Number(step.session_mss) || undefined,
    gateway_mac: step.session_gateway_mac.trim() || undefined,
  };
  return Object.values(session).some((value) => value !== undefined) ? session : undefined;
}

export function scenarioTotals(form: ScenarioForm) {
  const iterations = Math.max(1, Math.round(Number(form.iterations) || 1));
  let perIteration = 0;
  let durationMs = 0;
  form.steps.forEach((step) => {
    const count = Math.max(1, Math.round(Number(step.count) || 1));
    perIteration += count;
    durationMs += (count - 1) * milliseconds(step.interval_s) + milliseconds(step.delay_after_s);
  });
  const last = form.steps[form.steps.length - 1];
  const total =
    iterations * durationMs +
    (iterations - 1) * milliseconds(form.iteration_pause_s) -
    (last ? milliseconds(last.delay_after_s) : 0);
  return { events: perIteration * iterations, durationMs: Math.max(0, total) };
}

export function formatDuration(ms: number) {
  if (!ms) return "0 с";
  if (ms < 1000) return `${ms} мс`;
  const totalSeconds = ms / 1000;
  if (totalSeconds < 60) return `${Number(totalSeconds.toFixed(1)).toLocaleString("ru-RU")} с`;
  const minutes = Math.floor(totalSeconds / 60);
  const rest = Math.round(totalSeconds - minutes * 60);
  if (minutes < 60) return rest ? `${minutes} мин ${rest} с` : `${minutes} мин`;
  const hours = Math.floor(minutes / 60);
  return `${hours} ч ${minutes - hours * 60} мин`;
}

export function targetLabel(target: CorrelationScenario["target"]) {
  const protocol = target.type || "";
  if (protocol === "jdbc") return `jdbc → ${target.jdbc?.host || "?"}:${target.jdbc?.port || ""}`;
  if (protocol === "kafka") return `kafka → ${target.kafka?.broker || "?"}/${target.kafka?.topic || ""}`;
  if (protocol === "wire")
    return `${target.wire?.dialect || "http"} ${target.wire?.interface || "?"} → ${target.receiver?.host || "?"}:${target.receiver?.port || ""}`;
  const transport = target.receiver?.transport ? `/${target.receiver.transport}` : "";
  return `${protocol}${transport} → ${target.receiver?.host || "?"}:${target.receiver?.port || ""}`;
}

export type Segment = { text: string; variable?: string };

export function highlightSegments(body: string, values: CorrelationValue[]): Segment[] {
  const candidates = values
    .filter((item) => item.value.trim().length >= 2)
    .sort((left, right) => right.value.length - left.value.length);
  if (!candidates.length) return [{ text: body }];
  const segments: Segment[] = [];
  let plain = "";
  let index = 0;
  while (index < body.length) {
    const hit = candidates.find((item) => body.startsWith(item.value, index));
    if (!hit) {
      plain += body[index];
      index++;
      continue;
    }
    if (plain) segments.push({ text: plain });
    plain = "";
    segments.push({ text: hit.value, variable: hit.name });
    index += hit.value.length;
  }
  if (plain) segments.push({ text: plain });
  return segments;
}

export function runStatusLabel(status: CorrelationRunStatus | undefined) {
  switch (status) {
    case "running":
      return "идёт";
    case "succeeded":
      return "отправлен";
    case "failed":
      return "ошибка";
    case "cancelled":
      return "остановлен";
    case "interrupted":
      return "прерван";
    default:
      return "—";
  }
}

export function runStatusClass(status: CorrelationRunStatus | undefined) {
  if (status === "running") return "running";
  if (status === "succeeded") return "success";
  if (status === "cancelled" || status === "interrupted") return "muted";
  return status ? "error" : "muted";
}

export function verdictLabel(verdict: CorrelationVerdict | undefined) {
  if (verdict === "triggered") return "сработало";
  if (verdict === "not_triggered") return "не сработало";
  return "не проверено";
}

export function verdictClass(verdict: CorrelationVerdict | undefined) {
  if (verdict === "triggered") return "success";
  if (verdict === "not_triggered") return "error";
  return "muted";
}

export function targetIssues(target: GeneratorSourceForm) {
  return generatorIssues({ ...jobForm, name: "correlation" }, [target]).filter(
    (issue) => issue.field !== "name" && issue.field !== "duration" && issue.field !== "template_group"
  );
}
