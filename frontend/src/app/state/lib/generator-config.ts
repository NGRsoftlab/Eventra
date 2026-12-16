import type { GeneratorConfig, GeneratorScheduleWindow } from "../../../shared/api/types";
import { isRecord, isForeverDuration, jsonBlock, parseFieldOverrides, parseStringMap } from "./format";
import {
  DEFAULT_SOURCE_IP,
  defaultJDBCPort,
  defaultReceiverPortForProtocol,
  defaultTransportForProtocol,
  normalizeJDBCDriver,
  protocolSupportsSourceIPSpoof,
  protocolSupportsTLS,
  protocolSupportsTLSToggle,
  protocolTLSFollowsTransport,
  protocolTLSIsAlwaysOn,
  jdbcDriverSupportsCACertificate,
  jdbcDriverSupportsClientCertificate,
  sourceEPSRate,
  sourceProtocol,
  sourceTransport,
  transportIsStream,
} from "./protocol";

export function sourceTLSEnabled(source: GeneratorSourceForm) {
  const protocol = sourceProtocol(source);
  if (!protocolSupportsTLSToggle(protocol)) return false;
  if (protocolTLSIsAlwaysOn(protocol)) return true;
  if (protocol === "http") return (source.http_scheme || "https").toLowerCase() === "https";
  if (protocolTLSFollowsTransport(protocol)) return (source.transport || "").toLowerCase() === "tls";
  return Boolean(source.tls_enabled);
}

function sourceTLSPayload(source: GeneratorSourceForm, protocol: string, transport: string) {
  const enabled = protocolTLSIsAlwaysOn(protocol)
    ? true
    : protocol === "http"
      ? (source.http_scheme || "https").toLowerCase() === "https"
      : protocolTLSFollowsTransport(protocol)
        ? transport === "tls"
        : protocolSupportsTLSToggle(protocol) && Boolean(source.tls_enabled);
  const serverName = source.tls_server_name.trim();
  const caCert = source.tls_ca_cert_pem.trim();
  const clientCert = source.tls_client_cert_pem.trim();
  const clientKey = source.tls_client_key_pem.trim();
  if (!enabled && !serverName && !caCert && !clientCert && !clientKey) return undefined;
  if (!enabled) return undefined;
  return {
    enabled: true,
    server_name: serverName || undefined,
    insecure_skip_verify: source.tls_insecure_skip_verify,
    ca_cert_pem: caCert || undefined,
    client_cert_pem: clientCert || undefined,
    client_key_pem: clientKey || undefined,
  };
}

export type GeneratorSourceForm = {
  protocol: string;
  receiver_host: string;
  receiver_port: number;
  src_ip: string;
  src_type: string;
  hostname: string;
  template_group: string;
  template_name: string;
  eps: number;
  transport: string;
  source_port: number;
  udp_max_payload_bytes: number;
  udp_oversize_policy: string;
  field_overrides: string;
  netflow_version: number;
  netflow_template_interval: number;
  netflow_src_subnets: string;
  netflow_dst_subnets: string;
  netflow_dst_ports: string;
  netflow_protocols: string;
  raw_encoding: string;
  raw_codec: string;
  syslog_framing: string;
  tls_enabled: boolean;
  tls_server_name: string;
  tls_insecure_skip_verify: boolean;
  tls_ca_cert_pem: string;
  tls_client_cert_pem: string;
  tls_client_key_pem: string;
  jdbc_driver: string;
  jdbc_host: string;
  jdbc_port: number;
  jdbc_database: string;
  jdbc_table: string;
  jdbc_username: string;
  jdbc_password: string;
  jdbc_max_open_conns: number;
  jdbc_max_idle_conns: number;
  http_scheme: string;
  http_method: string;
  http_path: string;
  http_headers: string;
  http_query: string;
  http_follow_redirects: boolean;
  http_insecure_skip_verify: boolean;
  http_timeout_ms: number;
  kafka_broker: string;
  kafka_topic: string;
  kafka_client_id: string;
  kafka_auth_mode: string;
  kafka_auth_username: string;
  kafka_auth_password: string;
  kafka_compression: string;
  kafka_acks: string;
  snmp_version: string;
  snmp_community: string;
  snmp_trap_oid: string;
  snmp_message_oid: string;
  snmp_enterprise_oid: string;
  snmp_agent_address: string;
  snmp_timeout_ms: number;
  beats_beat: string;
  beats_version: string;
  beats_namespace: string;
  beats_codec: string;
  wire_interface: string;
  wire_dialect: string;
  wire_client_subnets: string;
  wire_gateway_mac: string;
  wire_vlan: number;
  wire_mss: number;
  template_body: string;
};

export type GeneratorLimitMode = "duration" | "events";

export const MAX_EVENT_LIMIT = 1_000_000_000_000;

export const DEFAULT_EVENT_LIMIT = 100_000;

export type GeneratorJobFormState = {
  duration: string;
  duration_forever: boolean;
  limit_mode: GeneratorLimitMode;
  max_events: number;
  placeholder_cache_enabled: boolean;
  placeholder_cache_pool_size: number;
  sla_enabled: boolean;
  sla_min_throughput_pct: number;
  sla_max_error_rate_pct: number;
  sla_max_drop_rate_pct: number;
  schedule_enabled: boolean;
  schedule_windows: GeneratorScheduleWindow[];
};

export function defaultScheduleWindow(overrides: Partial<GeneratorScheduleWindow> = {}): GeneratorScheduleWindow {
  return {
    start: "19:00",
    end: "09:00",
    target_eps: 100,
    tz: defaultScheduleTZ(),
    ...overrides,
  };
}

const SCHEDULE_TZ_OFFSET_MINUTES = [
  -720, -660, -600, -570, -540, -480, -420, -360, -300, -240, -210, -180, -120, -60, 0, 60, 120, 180, 210, 240, 270,
  300, 330, 345, 360, 390, 420, 480, 525, 540, 570, 600, 630, 660, 720, 765, 780, 840,
];

function formatUTCOffset(totalMinutes: number): string {
  const sign = totalMinutes < 0 ? "-" : "+";
  const abs = Math.abs(totalMinutes);
  const hh = String(Math.floor(abs / 60)).padStart(2, "0");
  const mm = String(abs % 60).padStart(2, "0");
  return `UTC${sign}${hh}:${mm}`;
}

export function scheduleTZOptions(): { value: string; label: string }[] {
  return SCHEDULE_TZ_OFFSET_MINUTES.map((minutes) => {
    const value = formatUTCOffset(minutes);
    return { value, label: value };
  });
}

export function defaultScheduleTZ(): string {
  try {
    return formatUTCOffset(-new Date().getTimezoneOffset());
  } catch {
    return "UTC+00:00";
  }
}

const TIME_OF_DAY = /^([01]\d|2[0-3]):([0-5]\d)$/;

function normalizeScheduleWindows(windows: GeneratorScheduleWindow[]): GeneratorScheduleWindow[] {
  const out: GeneratorScheduleWindow[] = [];
  for (const window of windows || []) {
    const start = String(window.start || "").trim();
    const end = String(window.end || "").trim();
    const targetEPS = Math.max(0, Math.floor(Number(window.target_eps) || 0));
    if (!TIME_OF_DAY.test(start) || !TIME_OF_DAY.test(end)) continue;
    const tz = String(window.tz || "").trim();
    out.push({ start, end, target_eps: targetEPS, ...(tz ? { tz } : {}) });
  }
  return out;
}

export type GeneratorConfigBuildOptions = {
  relaxed?: boolean;
};

export function defaultGeneratorSource(overrides: Partial<GeneratorSourceForm> = {}): GeneratorSourceForm {
  const source: GeneratorSourceForm = {
    protocol: "syslog",
    receiver_host: "",
    receiver_port: 514,
    src_ip: DEFAULT_SOURCE_IP,
    src_type: "",
    hostname: "",
    template_group: "",
    template_name: "",
    eps: 100,
    transport: "udp",
    source_port: 0,
    udp_max_payload_bytes: 0,
    udp_oversize_policy: "allow",
    field_overrides: "",
    netflow_version: 5,
    netflow_template_interval: 20,
    netflow_src_subnets: "",
    netflow_dst_subnets: "",
    netflow_dst_ports: "",
    netflow_protocols: "",
    raw_encoding: "text",
    raw_codec: "none",
    syslog_framing: "lf",
    tls_enabled: false,
    tls_server_name: "",
    tls_insecure_skip_verify: false,
    tls_ca_cert_pem: "",
    tls_client_cert_pem: "",
    tls_client_key_pem: "",
    jdbc_driver: "postgres",
    jdbc_host: "",
    jdbc_port: 5432,
    jdbc_database: "",
    jdbc_table: "",
    jdbc_username: "",
    jdbc_password: "",
    jdbc_max_open_conns: 0,
    jdbc_max_idle_conns: 0,
    http_scheme: "https",
    http_method: "POST",
    http_path: "/",
    http_headers: '{\n  "Content-Type": "application/json"\n}',
    http_query: "{}",
    http_follow_redirects: false,
    http_insecure_skip_verify: false,
    http_timeout_ms: 0,
    kafka_broker: "",
    kafka_topic: "",
    kafka_client_id: "epsgen",
    kafka_auth_mode: "none",
    kafka_auth_username: "",
    kafka_auth_password: "",
    kafka_compression: "none",
    kafka_acks: "all",
    snmp_version: "v2c",
    snmp_community: "public",
    snmp_trap_oid: "",
    snmp_message_oid: "",
    snmp_enterprise_oid: "",
    snmp_agent_address: "",
    snmp_timeout_ms: 2000,
    beats_beat: "",
    beats_version: "",
    beats_namespace: "",
    beats_codec: "json",
    wire_interface: "",
    wire_dialect: "http",
    wire_client_subnets: "",
    wire_gateway_mac: "",
    wire_vlan: 0,
    wire_mss: 0,
    template_body: "",
    ...overrides,
  };
  source.jdbc_driver = normalizeJDBCDriver(source.jdbc_driver);
  if (!source.jdbc_port || source.jdbc_port <= 0) {
    source.jdbc_port = defaultJDBCPort(source.jdbc_driver);
  }
  const protocol = source.protocol.toLowerCase();
  const transport = source.transport.toLowerCase();
  if (!protocolSupportsSourceIPSpoof(protocol, transport)) {
    source.src_ip = "";
  } else if (!source.src_ip) {
    source.src_ip = DEFAULT_SOURCE_IP;
  }
  return source;
}

function previewText(value: string, fallback: string, relaxed: boolean) {
  const text = value.trim();
  return text || (relaxed ? fallback : "");
}

function previewPort(value: number, fallback: number, relaxed: boolean) {
  const port = Number(value) || 0;
  return port || (relaxed ? fallback : 0);
}

function previewEPS(value: number, relaxed: boolean) {
  const eps = Number(value) || 0;
  if (relaxed && eps <= 0) return 1;
  return Math.max(0, eps);
}

export function buildGeneratorConfig(
  form: GeneratorJobFormState,
  sources: GeneratorSourceForm[],
  options: GeneratorConfigBuildOptions = {}
): GeneratorConfig {
  const relaxed = Boolean(options.relaxed);
  const sourceRows = relaxed
    ? sources.length > 0
      ? sources
      : [defaultGeneratorSource()]
    : sources.filter(
        (source) =>
          source.protocol ||
          source.receiver_host ||
          Number(source.receiver_port) ||
          source.src_ip ||
          source.src_type ||
          source.hostname ||
          source.template_group ||
          source.template_name ||
          source.transport ||
          Number(source.source_port) ||
          Number(source.eps) ||
          source.field_overrides.trim() ||
          source.template_body.trim() ||
          source.jdbc_host ||
          source.jdbc_database ||
          source.jdbc_table ||
          source.jdbc_username ||
          source.http_path ||
          source.http_headers.trim() ||
          source.http_query.trim() ||
          source.snmp_community.trim() ||
          source.snmp_trap_oid.trim() ||
          source.snmp_message_oid.trim() ||
          source.snmp_enterprise_oid.trim() ||
          source.snmp_agent_address.trim() ||
          Number(source.snmp_timeout_ms) ||
          source.beats_beat.trim() ||
          source.beats_version.trim() ||
          source.beats_namespace.trim() ||
          source.beats_codec === "plain" ||
          source.wire_interface.trim() ||
          source.wire_client_subnets.trim()
      );
  const builtSources = sourceRows.map((source, index) => {
    const protocol = sourceProtocol(source);
    const transport =
      protocol === "http"
        ? (source.http_scheme || "https").toLowerCase()
        : protocol === "wire"
          ? "tcp"
          : sourceTransport(source);
    const receiverPort = previewPort(
      protocol === "jdbc" ? source.jdbc_port : source.receiver_port,
      defaultReceiverPortForProtocol(protocol, transport),
      relaxed
    );
    const sourceIP = protocolSupportsSourceIPSpoof(protocol, transport)
      ? source.src_ip || (relaxed ? DEFAULT_SOURCE_IP : "")
      : "";
    const fieldOverrides = parseFieldOverrides(source.field_overrides, `Источник ${index + 1}`);
    const httpHeaders =
      protocol === "http" ? parseStringMap(source.http_headers, `Источник ${index + 1}: HTTP headers`) : undefined;
    const httpQuery =
      protocol === "http" ? parseStringMap(source.http_query, `Источник ${index + 1}: HTTP query`) : undefined;
    return {
      name:
        protocol === "jdbc"
          ? source.jdbc_table || source.jdbc_database || "jdbc"
          : protocol === "http"
            ? `${source.http_method || "POST"} ${source.http_path || "/"}`
            : source.template_group || protocol,
      type: protocol,
      receiver:
        protocol === "jdbc"
          ? undefined
          : {
              host: previewText(source.receiver_host, "127.0.0.1", relaxed),
              port: receiverPort || undefined,
              transport,
              udp:
                (protocol === "syslog" || protocol === "raw") &&
                transport === "udp" &&
                Number(source.udp_max_payload_bytes) > 0
                  ? {
                      max_payload_bytes: Number(source.udp_max_payload_bytes),
                      oversize_policy: source.udp_oversize_policy || "error",
                    }
                  : undefined,
            },
      sender:
        protocol === "http"
          ? {}
          : protocol === "wire"
            ? { hostname: source.hostname.trim() || undefined }
            : {
                src_ip: sourceIP || undefined,
                hostname: source.hostname.trim() || undefined,
                source_port: Number(source.source_port) || undefined,
              },
      generation: {
        eps: previewEPS(source.eps, relaxed),
        template:
          protocol === "netflow"
            ? undefined
            : {
                group: source.template_group || undefined,
                name: source.template_name || undefined,
                body: source.template_body || undefined,
              },
        field_overrides: fieldOverrides && Object.keys(fieldOverrides).length > 0 ? fieldOverrides : undefined,
      },
      source_group:
        source.src_type.trim() ||
        (protocol === "netflow"
          ? "network"
          : protocol === "jdbc"
            ? source.template_group || "jdbc"
            : protocol === "http"
              ? source.template_group || "http"
              : source.template_group || undefined),
      netflow:
        protocol === "netflow"
          ? {
              version: Number(source.netflow_version) || 5,
              template_interval: Number(source.netflow_template_interval) || 20,
              ...netflowFlowFilters(source),
            }
          : undefined,
      raw:
        protocol === "raw"
          ? {
              encoding: source.raw_encoding || "text",
              codec:
                (source.raw_encoding || "text") === "text" && source.raw_codec === "json_lines"
                  ? "json_lines"
                  : undefined,
            }
          : undefined,
      syslog: protocol === "syslog" && source.syslog_framing === "octet" ? { framing: "octet" } : undefined,
      tls: sourceTLSPayload(source, protocol, transport),
      jdbc:
        protocol === "jdbc"
          ? {
              driver: normalizeJDBCDriver(source.jdbc_driver),
              host: previewText(source.jdbc_host, "127.0.0.1", relaxed),
              port: receiverPort || defaultJDBCPort(source.jdbc_driver),
              database: previewText(source.jdbc_database, "epsgen", relaxed),
              table: source.jdbc_table || undefined,
              username: previewText(source.jdbc_username, "epsgen", relaxed),
              password: source.jdbc_password || undefined,
              max_open_conns: Number(source.jdbc_max_open_conns) || undefined,
              max_idle_conns: Number(source.jdbc_max_idle_conns) || undefined,
            }
          : undefined,
      http:
        protocol === "http"
          ? {
              scheme: source.http_scheme || "https",
              method: source.http_method || "POST",
              path: source.http_path || "/",
              headers: httpHeaders,
              query: httpQuery,
              follow_redirects: source.http_follow_redirects,
              insecure_skip_verify: source.http_insecure_skip_verify,
              timeout_ms: Number(source.http_timeout_ms) || undefined,
            }
          : undefined,
      kafka:
        protocol === "kafka"
          ? {
              broker: previewText(source.kafka_broker, "kafka:9092", relaxed),
              topic: previewText(source.kafka_topic, "epsgen", relaxed),
              client_id: source.kafka_client_id || undefined,
              compression:
                source.kafka_compression && source.kafka_compression !== "none" ? source.kafka_compression : undefined,
              acks: source.kafka_acks && source.kafka_acks !== "all" ? source.kafka_acks : undefined,
              auth:
                source.kafka_auth_mode && source.kafka_auth_mode !== "none"
                  ? {
                      mode: source.kafka_auth_mode,
                      username: source.kafka_auth_username || undefined,
                      password: source.kafka_auth_password || undefined,
                    }
                  : undefined,
            }
          : undefined,
      snmp:
        protocol === "snmptrap"
          ? {
              version: source.snmp_version || "v2c",
              community: source.snmp_community || "public",
              trap_oid: source.snmp_trap_oid || undefined,
              message_oid: source.snmp_message_oid || undefined,
              enterprise_oid: source.snmp_enterprise_oid || undefined,
              agent_address: source.snmp_agent_address || undefined,
              timeout_ms: Number(source.snmp_timeout_ms) || undefined,
            }
          : undefined,
      beats:
        protocol === "beats"
          ? {
              beat: source.beats_beat.trim() || undefined,
              version: source.beats_version.trim() || undefined,
              namespace: source.beats_namespace.trim() || undefined,
              codec: source.beats_codec === "plain" ? "plain" : undefined,
            }
          : undefined,
      wire: protocol === "wire" ? wireConfig(source) : undefined,
    };
  });
  const limitByEvents = !form.duration_forever && form.limit_mode === "events";
  const config: GeneratorConfig = {
    duration: form.duration_forever || limitByEvents ? "forever" : form.duration || (relaxed ? "1m" : ""),
    repeat: true,
    sources: builtSources,
  };
  if (limitByEvents) {
    const maxEvents = Math.floor(Number(form.max_events));
    if (maxEvents > 0) config.max_events = maxEvents;
  }
  config.placeholder_cache = form.placeholder_cache_enabled
    ? {
        mode: "dynamic",
        pool_size: Math.max(2, Math.min(10000, Number(form.placeholder_cache_pool_size) || 50)),
      }
    : { mode: "unique" };
  if (form.sla_enabled) {
    const thresholds: GeneratorConfig["thresholds"] = {};
    const min = Number(form.sla_min_throughput_pct);
    const errMax = Number(form.sla_max_error_rate_pct);
    const dropMax = Number(form.sla_max_drop_rate_pct);
    if (min > 0) thresholds.min_throughput_pct = min;
    if (errMax > 0) thresholds.max_error_rate_pct = errMax;
    if (dropMax > 0) thresholds.max_drop_rate_pct = dropMax;
    if (Object.keys(thresholds).length > 0) {
      config.thresholds = thresholds;
    }
  }
  if (form.schedule_enabled) {
    const windows = normalizeScheduleWindows(form.schedule_windows || []);
    if (windows.length > 0) {
      config.schedule = { windows };
    }
  }
  return config;
}

export function generatorSourcesFromConfig(config: GeneratorConfig): GeneratorSourceForm[] {
  const sources = (config.sources || []).map((source) => {
    const protocol = (source.type || "syslog").toLowerCase();
    const transport = (source.receiver?.transport || defaultTransportForProtocol(protocol)).toLowerCase();
    const supportsSourceIP = protocolSupportsSourceIPSpoof(protocol, transport);
    return {
      protocol,
      receiver_host: source.receiver?.host || "",
      receiver_port: Number(source.receiver?.port) || defaultReceiverPortForProtocol(protocol, transport),
      src_ip: source.sender?.src_ip || (supportsSourceIP ? DEFAULT_SOURCE_IP : ""),
      src_type: source.source_group || "",
      hostname: source.sender?.hostname || "",
      template_group: source.generation?.template?.group || "",
      template_name: source.generation?.template?.name || "",
      template_body: source.generation?.template?.body || "",
      eps: Math.max(0, Number(source.generation?.eps) || 0),
      transport,
      source_port: Math.max(0, Number(source.sender?.source_port) || 0),
      udp_max_payload_bytes: Math.max(0, Number(source.receiver?.udp?.max_payload_bytes) || 0),
      udp_oversize_policy:
        source.receiver?.udp?.oversize_policy ||
        (Number(source.receiver?.udp?.max_payload_bytes) > 0 ? "error" : "allow"),
      field_overrides: isRecord(source.generation?.field_overrides) ? jsonBlock(source.generation.field_overrides) : "",
      netflow_version: Number(source.netflow?.version) || 5,
      netflow_template_interval: Number(source.netflow?.template_interval) || 20,
      netflow_src_subnets: (source.netflow?.src_subnets || []).join(", "),
      netflow_dst_subnets: (source.netflow?.dst_subnets || []).join(", "),
      netflow_dst_ports: (source.netflow?.dst_ports || []).join(", "),
      netflow_protocols: (source.netflow?.protocols || []).join(", "),
      raw_encoding: source.raw?.encoding || "text",
      raw_codec: source.raw?.codec === "json_lines" ? "json_lines" : "none",
      syslog_framing: source.syslog?.framing === "octet" ? "octet" : "lf",
      tls_enabled: Boolean(source.tls?.enabled) || transport === "tls",
      tls_server_name: source.tls?.server_name || "",
      tls_insecure_skip_verify: Boolean(source.tls?.insecure_skip_verify),
      tls_ca_cert_pem: source.tls?.ca_cert_pem || "",
      tls_client_cert_pem: source.tls?.client_cert_pem || "",
      tls_client_key_pem: source.tls?.client_key_pem || "",
      jdbc_driver: normalizeJDBCDriver(source.jdbc?.driver),
      jdbc_host: source.jdbc?.host || "",
      jdbc_port: Number(source.jdbc?.port) || defaultJDBCPort(source.jdbc?.driver),
      jdbc_database: source.jdbc?.database || "",
      jdbc_table: source.jdbc?.table || "",
      jdbc_username: source.jdbc?.username || "",
      jdbc_password: source.jdbc?.password || "",
      jdbc_max_open_conns: Number(source.jdbc?.max_open_conns) || 0,
      jdbc_max_idle_conns: Number(source.jdbc?.max_idle_conns) || 0,
      http_scheme: source.http?.scheme || source.receiver?.transport || "https",
      http_method: source.http?.method || "POST",
      http_path: source.http?.path || "/",
      http_headers: isRecord(source.http?.headers)
        ? jsonBlock(source.http.headers)
        : '{\n  "Content-Type": "application/json"\n}',
      http_query: isRecord(source.http?.query) ? jsonBlock(source.http.query) : "{}",
      http_follow_redirects: Boolean(source.http?.follow_redirects),
      http_insecure_skip_verify: Boolean(source.http?.insecure_skip_verify),
      http_timeout_ms: Number(source.http?.timeout_ms) || 0,
      kafka_broker: source.kafka?.broker || "",
      kafka_topic: source.kafka?.topic || "",
      kafka_client_id: source.kafka?.client_id || "epsgen",
      kafka_auth_mode: source.kafka?.auth?.mode || "none",
      kafka_auth_username: source.kafka?.auth?.username || "",
      kafka_auth_password: source.kafka?.auth?.password || "",
      kafka_compression: source.kafka?.compression || "none",
      kafka_acks: source.kafka?.acks || "all",
      snmp_version: source.snmp?.version || "v2c",
      snmp_community: source.snmp?.community || "public",
      snmp_trap_oid: source.snmp?.trap_oid || "",
      snmp_message_oid: source.snmp?.message_oid || "",
      snmp_enterprise_oid: source.snmp?.enterprise_oid || "",
      snmp_agent_address: source.snmp?.agent_address || "",
      snmp_timeout_ms: Number(source.snmp?.timeout_ms) || 2000,
      beats_beat: source.beats?.beat || "",
      beats_version: source.beats?.version || "",
      beats_namespace: source.beats?.namespace || "",
      beats_codec: source.beats?.codec === "plain" ? "plain" : "json",
      wire_interface: source.wire?.interface || "",
      wire_dialect: source.wire?.dialect || "http",
      wire_client_subnets: (source.wire?.client_subnets || []).join(", "),
      wire_gateway_mac: source.wire?.gateway_mac || "",
      wire_vlan: Number(source.wire?.vlan) || 0,
      wire_mss: Number(source.wire?.mss) || 0,
    };
  });
  return sources.length > 0 ? sources : [defaultGeneratorSource()];
}

export function generatorJobFormFromConfig(config: GeneratorConfig): GeneratorJobFormState {
  const thresholds = config.thresholds || {};
  const slaEnabled = Boolean(
    Number(thresholds.min_throughput_pct) ||
    Number(thresholds.max_error_rate_pct) ||
    Number(thresholds.max_drop_rate_pct)
  );
  const scheduleWindows = normalizeScheduleWindows(config.schedule?.windows || []).map((window) => ({
    ...window,
    tz: window.tz || defaultScheduleTZ(),
  }));
  const maxEvents = Number(config.max_events) || 0;
  const forever = isForeverDuration(config.duration);
  return {
    duration_forever: forever && maxEvents <= 0,
    duration: forever ? (maxEvents > 0 ? "10m" : "forever") : config.duration || "1m",
    limit_mode: maxEvents > 0 ? "events" : "duration",
    max_events: maxEvents > 0 ? maxEvents : DEFAULT_EVENT_LIMIT,
    placeholder_cache_enabled: config.placeholder_cache?.mode === "dynamic",
    placeholder_cache_pool_size: Number(config.placeholder_cache?.pool_size) || 50,
    sla_enabled: slaEnabled,
    sla_min_throughput_pct: Number(thresholds.min_throughput_pct) || 0,
    sla_max_error_rate_pct: Number(thresholds.max_error_rate_pct) || 0,
    sla_max_drop_rate_pct: Number(thresholds.max_drop_rate_pct) || 0,
    schedule_enabled: scheduleWindows.length > 0,
    schedule_windows: scheduleWindows,
  };
}

export type GeneratorSourceTab = "conn" | "event" | "http" | "meta" | "tls";

export type GeneratorIssue = {
  message: string;
  sourceIndex: number;
  tab: GeneratorSourceTab;
  field: string;
};

const NETFLOW_MAX_SUBNETS = 64;
const NETFLOW_MAX_DST_PORTS = 256;
const NETFLOW_PROTOCOL_NAMES = [
  "icmp",
  "igmp",
  "tcp",
  "udp",
  "gre",
  "esp",
  "ah",
  "icmpv6",
  "ipv6-icmp",
  "ospf",
  "sctp",
  "dccp",
];
const IPV4_SUBNET_RE = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/(3[0-2]|[12]?\d))?$/;

function splitList(raw: string) {
  return String(raw || "")
    .split(/[\s,;]+/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function parsePortList(raw: string): { ports: number[]; error: string } {
  const ports: number[] = [];
  for (const item of splitList(raw)) {
    const match = /^(\d+)(?:-(\d+))?$/.exec(item);
    const from = match ? Number(match[1]) : NaN;
    const to = match && match[2] !== undefined ? Number(match[2]) : from;
    if (!match || from < 1 || to > 65535 || from > to) return { ports, error: `Неверный порт или диапазон: ${item}` };
    if (ports.length + (to - from + 1) > NETFLOW_MAX_DST_PORTS)
      return { ports, error: `Не больше ${NETFLOW_MAX_DST_PORTS} портов назначения.` };
    for (let port = from; port <= to; port++) ports.push(port);
  }
  return { ports, error: "" };
}

function wireConfig(source: GeneratorSourceForm) {
  const subnets = splitList(source.wire_client_subnets);
  return {
    interface: source.wire_interface.trim(),
    dialect: source.wire_dialect || "http",
    client_subnets: subnets.length > 0 ? subnets : undefined,
    gateway_mac: source.wire_gateway_mac.trim() || undefined,
    vlan: Number(source.wire_vlan) || undefined,
    mss: Number(source.wire_mss) || undefined,
  };
}

const IPV4_RE = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;
const MAC_RE = /^[0-9a-f]{2}([:-][0-9a-f]{2}){5}$/i;
export const WIRE_MIN_MSS = 64;
export const WIRE_MAX_MSS = 9176;

function wireIssues(source: GeneratorSourceForm): [string, string][] {
  const issues: [string, string][] = [];
  if (blank(source.wire_interface))
    issues.push([
      "wire_interface",
      "Выберите генератор и интерфейс: без них сценарий не запустить, PCAP скачать можно.",
    ]);
  if (!IPV4_RE.test(String(source.receiver_host || "").trim()))
    issues.push(["receiver_host", "Укажите IPv4-адрес сервера сессии."]);
  if (badPort(source.receiver_port)) issues.push(["receiver_port", "Порт сервера должен быть от 1 до 65535."]);
  const bad = splitList(source.wire_client_subnets).find((item) => !IPV4_SUBNET_RE.test(item));
  if (bad) issues.push(["wire_client_subnets", `Подсети клиентов: «${bad}» не IPv4-подсеть.`]);
  if (!blank(source.wire_gateway_mac) && !MAC_RE.test(source.wire_gateway_mac.trim()))
    issues.push(["wire_gateway_mac", "MAC шлюза должен быть вида 02:00:00:00:00:01."]);
  const vlan = Number(source.wire_vlan) || 0;
  if (!Number.isInteger(vlan) || vlan < 0 || vlan > 4094) issues.push(["wire_vlan", "VLAN должен быть от 0 до 4094."]);
  const mss = Number(source.wire_mss) || 0;
  if (!Number.isInteger(mss) || (mss !== 0 && (mss < WIRE_MIN_MSS || mss > WIRE_MAX_MSS)))
    issues.push(["wire_mss", `MSS должен быть 0 (по MTU карты) или от ${WIRE_MIN_MSS} до ${WIRE_MAX_MSS}.`]);
  return issues;
}

function netflowFlowFilters(source: GeneratorSourceForm) {
  const src = splitList(source.netflow_src_subnets);
  const dst = splitList(source.netflow_dst_subnets);
  const ports = parsePortList(source.netflow_dst_ports).ports;
  const protocols = splitList(source.netflow_protocols).map((item) => item.toLowerCase());
  return {
    src_subnets: src.length > 0 ? src : undefined,
    dst_subnets: dst.length > 0 ? dst : undefined,
    dst_ports: ports.length > 0 ? ports : undefined,
    protocols: protocols.length > 0 ? protocols : undefined,
  };
}

function netflowIssues(source: GeneratorSourceForm): [string, string][] {
  const issues: [string, string][] = [];
  const subnets: [string, string, string][] = [
    ["netflow_src_subnets", "Подсети источника", source.netflow_src_subnets],
    ["netflow_dst_subnets", "Подсети назначения", source.netflow_dst_subnets],
  ];
  for (const [field, label, raw] of subnets) {
    const items = splitList(raw);
    const bad = items.find((item) => !IPV4_SUBNET_RE.test(item));
    if (bad) issues.push([field, `${label}: неверная IPv4-подсеть ${bad}.`]);
    else if (items.length > NETFLOW_MAX_SUBNETS)
      issues.push([field, `${label}: не больше ${NETFLOW_MAX_SUBNETS} подсетей.`]);
  }
  const ports = parsePortList(source.netflow_dst_ports);
  if (ports.error) issues.push(["netflow_dst_ports", ports.error]);
  const badProtocol = splitList(source.netflow_protocols).find((item) => {
    if (/^\d+$/.test(item)) return Number(item) > 255;
    return !NETFLOW_PROTOCOL_NAMES.includes(item.toLowerCase());
  });
  if (badProtocol) issues.push(["netflow_protocols", `Неизвестный протокол: ${badProtocol}.`]);
  return issues;
}

function blank(value: unknown) {
  return String(value ?? "").trim() === "";
}

function badPort(value: unknown, min = 1) {
  const port = Number(value);
  return !Number.isFinite(port) || port < min || port > 65535;
}

function jsonIssue(raw: string, label: string) {
  if (blank(raw)) return "";
  try {
    parseFieldOverrides(raw, label);
    return "";
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    return message.startsWith(label) ? message : `${label}: ${message}`;
  }
}

const PEM_CERT_RE = /-----BEGIN CERTIFICATE-----[\s\S]+-----END CERTIFICATE-----/;
const PEM_KEY_RE = /-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+-----END [A-Z ]*PRIVATE KEY-----/;

function tlsIssues(source: GeneratorSourceForm, protocol: string): Omit<GeneratorIssue, "sourceIndex">[] {
  const caCert = source.tls_ca_cert_pem.trim();
  const clientCert = source.tls_client_cert_pem.trim();
  const clientKey = source.tls_client_key_pem.trim();
  if (!caCert && !clientCert && !clientKey) return [];
  const issues: Omit<GeneratorIssue, "sourceIndex">[] = [];
  const add = (field: string, message: string) => issues.push({ message, tab: "tls", field });

  if (!protocolSupportsTLSToggle(protocol)) {
    add("tls_ca_cert_pem", `Сертификаты TLS не поддерживаются протоколом ${protocol}.`);
    return issues;
  }
  if (caCert && !PEM_CERT_RE.test(caCert))
    add("tls_ca_cert_pem", "Сертификат CA должен быть в формате PEM (-----BEGIN CERTIFICATE-----).");
  if (clientCert && !PEM_CERT_RE.test(clientCert))
    add("tls_client_cert_pem", "Клиентский сертификат должен быть в формате PEM (-----BEGIN CERTIFICATE-----).");
  if (clientKey && !PEM_KEY_RE.test(clientKey))
    add("tls_client_key_pem", "Приватный ключ должен быть в формате PEM (-----BEGIN PRIVATE KEY-----).");
  if (clientCert && !clientKey) add("tls_client_key_pem", "Клиентский сертификат задан без приватного ключа.");
  if (clientKey && !clientCert) add("tls_client_cert_pem", "Приватный ключ задан без клиентского сертификата.");
  if (protocol === "jdbc") {
    if (caCert && !jdbcDriverSupportsCACertificate(source.jdbc_driver))
      add("tls_ca_cert_pem", "Драйвер oracle не поддерживает собственный сертификат CA.");
    if (clientCert && !jdbcDriverSupportsClientCertificate(source.jdbc_driver))
      add(
        "tls_client_cert_pem",
        `Драйвер ${normalizeJDBCDriver(source.jdbc_driver)} не поддерживает клиентские сертификаты.`
      );
  }
  return issues;
}

function sourceIssues(source: GeneratorSourceForm, sourceIndex: number, ratedSources: boolean): GeneratorIssue[] {
  const protocol = sourceProtocol(source);
  const transport = (source.transport || "").toLowerCase();
  const issues: GeneratorIssue[] = [];
  const add = (field: string, tab: GeneratorSourceTab, message: string) =>
    issues.push({ message, sourceIndex, tab, field });

  if (!ratedSources && (Number(source.eps) || 0) <= 0) add("eps", "conn", "EPS должен быть больше нуля.");

  if (protocol === "jdbc") {
    if (!["postgres", "oracle", "mssql", "mysql", "clickhouse"].includes(normalizeJDBCDriver(source.jdbc_driver)))
      add("jdbc_driver", "conn", "Драйвер должен быть postgres, oracle, mssql, mysql или clickhouse.");
    if (blank(source.jdbc_host)) add("jdbc_host", "conn", "Укажите хост базы данных.");
    if (badPort(source.jdbc_port)) add("jdbc_port", "conn", "Порт базы данных должен быть от 1 до 65535.");
    if (blank(source.jdbc_database)) add("jdbc_database", "conn", "Укажите имя базы данных.");
    if (blank(source.jdbc_username)) add("jdbc_username", "conn", "Укажите пользователя базы данных.");
  } else if (protocol === "kafka") {
    if (blank(source.kafka_broker)) add("kafka_broker", "conn", "Укажите broker Kafka.");
    if (blank(source.kafka_topic)) add("kafka_topic", "conn", "Укажите topic Kafka.");
    if (source.kafka_auth_mode && source.kafka_auth_mode !== "none" && blank(source.kafka_auth_username))
      add("kafka_auth_username", "conn", "Укажите пользователя для выбранного режима аутентификации.");
  } else if (protocol === "http") {
    const scheme = (source.http_scheme || "https").toLowerCase();
    if (scheme !== "http" && scheme !== "https") add("http_scheme", "conn", "Схема должна быть http или https.");
    if (!["GET", "POST", "PUT", "DELETE"].includes((source.http_method || "POST").toUpperCase()))
      add("http_method", "conn", "Метод должен быть GET, POST, PUT или DELETE.");
    if (blank(source.receiver_host)) add("receiver_host", "conn", "Укажите хост получателя.");
    if (badPort(source.receiver_port)) add("receiver_port", "conn", "Порт получателя должен быть от 1 до 65535.");
    const headers = jsonIssue(source.http_headers, "Headers");
    if (headers) add("http_headers", "http", headers);
    const query = jsonIssue(source.http_query, "Query");
    if (query) add("http_query", "http", query);
  } else if (protocol === "wire") {
    for (const [field, message] of wireIssues(source)) add(field, "conn", message);
  } else {
    if (protocol === "snmptrap" && transport !== "udp")
      add("transport", "conn", "snmptrap работает только поверх udp.");
    else if (protocol === "beats" && transport !== "tcp") add("transport", "conn", "beats работает только поверх tcp.");
    else if (protocol === "netflow" && transport !== "udp")
      add("transport", "conn", "netflow работает только поверх udp.");

    if (protocol === "netflow") {
      for (const [field, message] of netflowIssues(source)) add(field, "conn", message);
    } else if (transport === "tls" && !protocolSupportsTLS(protocol))
      add("transport", "conn", "Транспорт tls доступен только для syslog и raw.");
    else if (transport !== "tcp" && transport !== "udp" && transport !== "tls")
      add("transport", "conn", "Транспорт должен быть tcp, tls или udp.");

    if (protocol === "syslog" && source.syslog_framing === "octet" && !transportIsStream(transport))
      add("syslog_framing", "conn", "octet-фрейминг работает только поверх tcp или tls.");
    if (blank(source.receiver_host)) add("receiver_host", "conn", "Укажите хост получателя.");
    if (badPort(source.receiver_port)) add("receiver_port", "conn", "Порт получателя должен быть от 1 до 65535.");
    if (badPort(source.source_port, 0)) add("source_port", "conn", "Порт источника должен быть от 0 до 65535.");

    if ((protocol === "syslog" || protocol === "raw") && transport === "udp") {
      const maxPayload = Number(source.udp_max_payload_bytes);
      if (!Number.isInteger(maxPayload) || maxPayload < 0 || maxPayload > 65507)
        add(
          "udp_max_payload_bytes",
          "conn",
          "Лимит UDP payload должен быть целым числом от 1 до 65507 или 0 для отключения."
        );
      if (
        maxPayload > 0 &&
        !["allow", "error", "truncate"].includes(String(source.udp_oversize_policy || "").toLowerCase())
      )
        add("udp_oversize_policy", "conn", "При превышении выберите: отправить как есть, ошибка или обрезать.");
    }

    if (protocol === "beats") {
      const tokens: [string, string, string][] = [
        ["beats_beat", "beat", source.beats_beat],
        ["beats_version", "версия", source.beats_version],
        ["beats_namespace", "namespace", source.beats_namespace],
      ];
      for (const [field, label, value] of tokens) {
        if (value && !/^[A-Za-z0-9._-]+$/.test(value))
          add(field, "meta", `${label} может содержать только латиницу, цифры, точку, дефис и подчёркивание.`);
      }
    }
  }

  if (sourceTLSEnabled(source)) {
    for (const issue of tlsIssues(source, protocol)) issues.push({ ...issue, sourceIndex });
  }

  if (
    protocol !== "netflow" &&
    blank(source.template_group) &&
    blank(source.template_name) &&
    blank(source.template_body)
  )
    add("template_group", "event", "Укажите группу событий, конкретное событие или своё событие.");

  const overrides = jsonIssue(source.field_overrides, "Переопределения полей");
  if (overrides) add("field_overrides", "event", overrides);

  return issues;
}

export function generatorIssues(
  form: GeneratorJobFormState & { name?: string },
  sources: GeneratorSourceForm[]
): GeneratorIssue[] {
  const issues: GeneratorIssue[] = [];
  const addForm = (field: string, message: string) => issues.push({ message, sourceIndex: -1, tab: "conn", field });

  if (blank(form.name)) addForm("name", "Укажите имя задачи.");
  if (!form.duration_forever && form.limit_mode === "events") {
    const maxEvents = Number(form.max_events);
    if (!Number.isInteger(maxEvents) || maxEvents < 1 || maxEvents > MAX_EVENT_LIMIT)
      addForm("max_events", "Укажите целое число событий от 1 до 1 000 000 000 000 или включите «до остановки».");
  } else if (!form.duration_forever && blank(form.duration))
    addForm("duration", "Укажите длительность или включите «до остановки».");
  if (form.placeholder_cache_enabled) {
    const poolSize = Number(form.placeholder_cache_pool_size) || 0;
    if (poolSize < 2 || poolSize > 10000)
      addForm("placeholder_cache_pool_size", "Пул кэша payload должен быть от 2 до 10000.");
  }
  if (sources.length === 0) {
    addForm("sources", "Добавьте хотя бы один источник.");
    return issues;
  }

  const ratedSources = sources.some((source) => (Number(source.eps) || 0) > 0);
  sources.forEach((source, index) => issues.push(...sourceIssues(source, index, ratedSources)));
  return issues;
}
