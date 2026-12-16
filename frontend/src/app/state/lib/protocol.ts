export const DEFAULT_SOURCE_IP = "10.20.30.40";
export const DEFAULT_HOSTNAME = "epsgen";

export const UDP_SAFE_PAYLOAD_BYTES = 1400;
export const UDP_MTU_PAYLOAD_BYTES = 1472;

export const SYSLOG_TLS_PORT = 6514;

export const DEFAULT_RECEIVER_PORTS: Record<string, number> = {
  syslog: 514,
  raw: 5055,
  beats: 5044,
  netflow: 2055,
  jdbc: 5432,
  http: 443,
  snmptrap: 162,
  wire: 80,
};

export const JDBC_DEFAULT_PORTS: Record<string, number> = {
  postgres: 5432,
  oracle: 1521,
  mssql: 1433,
  mysql: 3306,
  clickhouse: 9000,
};

export type GeneratorSourceRateLike = {
  eps?: number;
  generation?: {
    eps?: number;
  };
};

export type GeneratorSourceProtocolLike = {
  protocol?: string;
  type?: string;
  transport?: string;
  udp_max_payload_bytes?: number;
  udp_oversize_policy?: string;
  receiver?: {
    transport?: string;
    udp?: {
      max_payload_bytes?: number;
      oversize_policy?: string;
    };
  };
};

export function normalizeJDBCDriver(driver: unknown) {
  const normalized = String(driver || "")
    .trim()
    .toLowerCase();
  if (!normalized) return "postgres";
  if (normalized === "postgresql") return "postgres";
  if (normalized === "sqlserver" || normalized === "ms sql" || normalized === "ms-sql") return "mssql";
  if (normalized === "oracle" || normalized === "mssql" || normalized === "mysql" || normalized === "clickhouse")
    return normalized;
  return normalized;
}

export function defaultJDBCPort(driver: unknown) {
  return JDBC_DEFAULT_PORTS[normalizeJDBCDriver(driver)] || 5432;
}

export function defaultTransportForProtocol(protocol = "syslog") {
  if (protocol.toLowerCase() === "http") return "https";
  if (protocol.toLowerCase() === "jdbc") return "jdbc";
  return protocol.toLowerCase() === "beats" || protocol.toLowerCase() === "wire" ? "tcp" : "udp";
}

export function defaultReceiverPortForProtocol(protocol = "syslog", transport = "") {
  if (protocol.toLowerCase() === "syslog" && transport.toLowerCase() === "tls") return SYSLOG_TLS_PORT;
  return DEFAULT_RECEIVER_PORTS[protocol.toLowerCase()] || 514;
}

const DEFAULT_RECEIVER_PORT_SET = new Set<number>([...Object.values(DEFAULT_RECEIVER_PORTS), SYSLOG_TLS_PORT]);

export function isDefaultReceiverPort(port: unknown) {
  const value = Number(port) || 0;
  return !value || DEFAULT_RECEIVER_PORT_SET.has(value);
}

export function sourceProtocol(source?: GeneratorSourceProtocolLike) {
  return (source?.type || source?.protocol || "syslog").toLowerCase();
}

export function sourceTransport(source?: GeneratorSourceProtocolLike) {
  const protocol = sourceProtocol(source);
  return (source?.receiver?.transport || source?.transport || defaultTransportForProtocol(protocol)).toLowerCase();
}

export function protocolSupportsTLS(protocol: string) {
  const name = protocol.toLowerCase();
  return name === "syslog" || name === "raw";
}

const TLS_TOGGLE_PROTOCOLS = new Set(["syslog", "raw", "kafka", "jdbc", "http", "beats"]);

export function protocolSupportsTLSToggle(protocol: string) {
  return TLS_TOGGLE_PROTOCOLS.has(protocol.toLowerCase());
}

export function protocolTLSIsAlwaysOn(protocol: string) {
  return protocol.toLowerCase() === "beats";
}

export function protocolTLSFollowsTransport(protocol: string) {
  const name = protocol.toLowerCase();
  return name === "syslog" || name === "raw" || name === "http";
}

const JDBC_DRIVERS_WITHOUT_CLIENT_CERT = new Set(["mssql", "oracle"]);
const JDBC_DRIVERS_WITHOUT_CA = new Set(["oracle"]);

export function jdbcDriverSupportsClientCertificate(driver: string) {
  return !JDBC_DRIVERS_WITHOUT_CLIENT_CERT.has(normalizeJDBCDriver(driver));
}

export function jdbcDriverSupportsCACertificate(driver: string) {
  return !JDBC_DRIVERS_WITHOUT_CA.has(normalizeJDBCDriver(driver));
}

export function transportIsStream(transport: string) {
  const name = transport.toLowerCase();
  return name === "tcp" || name === "tls";
}

export function protocolSupportsSourceIPSpoof(protocol: string, transport: string) {
  if (protocol === "netflow") return true;
  return (protocol === "syslog" || protocol === "raw") && transport === "udp";
}

export function isUDPRisk(bytes: number, source?: GeneratorSourceProtocolLike) {
  if (sourceTransport(source) !== "udp") return false;
  const limit = udpPayloadLimit(source);
  return bytes > (limit || UDP_SAFE_PAYLOAD_BYTES);
}

export function udpPayloadLimit(source?: GeneratorSourceProtocolLike) {
  return Math.max(0, Number(source?.receiver?.udp?.max_payload_bytes || source?.udp_max_payload_bytes) || 0);
}

export function udpOversizePolicy(source?: GeneratorSourceProtocolLike) {
  return String(source?.receiver?.udp?.oversize_policy || source?.udp_oversize_policy || "").toLowerCase();
}

export function udpLimitEnforced(source?: GeneratorSourceProtocolLike) {
  return udpPayloadLimit(source) > 0 && udpOversizePolicy(source) !== "allow";
}

export function previewSizeTitle(bytes: number, source?: GeneratorSourceProtocolLike) {
  if (sourceTransport(source) !== "udp") {
    return "Размер payload";
  }
  const limit = udpPayloadLimit(source);
  if (limit > 0) {
    if (!udpLimitEnforced(source)) {
      if (bytes > limit) return `Больше ориентира ${limit} B, уйдёт целиком с IP-фрагментацией`;
      return `Укладывается в ориентир ${limit} B`;
    }
    if (bytes > limit) return `Больше настроенного UDP-лимита ${limit} B`;
    return `Укладывается в UDP-лимит ${limit} B`;
  }
  if (bytes > UDP_MTU_PAYLOAD_BYTES) {
    return `Лимит не задан, скорее всего больше UDP MTU ${UDP_MTU_PAYLOAD_BYTES} B`;
  }
  if (bytes > UDP_SAFE_PAYLOAD_BYTES) {
    return `Лимит не задан, близко к безопасному UDP-размеру ${UDP_SAFE_PAYLOAD_BYTES} B`;
  }
  return `Лимит не задан, безопасный размер для UDP, меньше ${UDP_SAFE_PAYLOAD_BYTES} B`;
}

export function sourceEPSRate(sources: GeneratorSourceRateLike[]) {
  return sources.reduce((sum, source) => sum + Math.max(0, Number(source.generation?.eps ?? source.eps) || 0), 0);
}

export function plannedRate(events: number, interval: string) {
  const match = /^(\d+(?:\.\d+)?)(ms|s|m|h)$/.exec(interval.trim());
  if (!match) return events;
  const value = Number(match[1]);
  const unit = match[2];
  const seconds = unit === "ms" ? value / 1000 : unit === "m" ? value * 60 : unit === "h" ? value * 3600 : value;
  return seconds > 0 ? Math.ceil(events / seconds) : events;
}

export function actualEPSForExecutor(node: { actual_eps?: number }) {
  return node.actual_eps || 0;
}

export function actualEPSForReservation(item: { actual_eps?: number }) {
  return item.actual_eps || 0;
}
