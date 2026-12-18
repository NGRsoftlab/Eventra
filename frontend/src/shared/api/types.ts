export type HealthResponse = {
  status: string;
};

export type UserRole = "admin" | "operator" | "postman" | "script" | "ssh" | "gitlab";

export type UserSource = "local" | "ldap";

export type AuthUser = {
  id: number;
  username: string;
  roles: UserRole[];
  active: boolean;
  source?: UserSource;
  is_system?: boolean;
  online?: boolean;
  avatar_updated_at?: string;
  created_at?: string;
  updated_at?: string;
};

export type PresenceSnapshot = {
  online: number[];
  updated_at: string;
};

export type NotificationMessage = {
  id?: number;
  type: string;
  title?: string;
  message: string;
  from: string;
  sent_at: string;
  created_at?: string;
  read_at?: string;
  data?: Record<string, unknown>;
};

export type NotificationList = {
  items: NotificationMessage[];
  unread: number;
};

export type UpdateRelease = {
  version: string;
  title: string;
  notes: string;
  page_url: string;
  package_url: string;
  manifest_url: string;
  signature_url: string;
  published_at?: string;
};

export type UpdateCheckState = {
  current_version: string;
  available?: UpdateRelease;
  last_checked_at?: string;
  last_error?: string;
};

export type UpdateOperation = {
  state: string;
  operation?: string;
  version?: string;
  snapshot_id?: string;
  message?: string;
  error?: string;
  started_at?: string;
  updated_at: string;
  finished_at?: string;
  rolled_back?: boolean;
};

export type UpdateStatus = UpdateCheckState & {
  updater_available: boolean;
  updater_error?: string;
  operation: UpdateOperation;
};

export type UpdateSnapshot = {
  id: string;
  version: string;
  reason: string;
  created_at: string;
  size: number;
};

export type UpdateSnapshotList = {
  items: UpdateSnapshot[];
};

export type AuditEvent = {
  id: number;
  actor_user_id?: number;
  actor_username?: string;
  action: string;
  entity_type: string;
  entity_id?: string;
  entity_name?: string;
  remote_addr?: string;
  user_agent?: string;
  details?: Record<string, unknown>;
  created_at: string;
};

export type AuditEventsPage = {
  items: AuditEvent[];
  count: number;
  next_id?: number;
  has_more: boolean;
};

export type AuditSummary = {
  total: number;
  last_24h: number;
  failed: number;
  actors: number;
};

export type TemplateKind = "event" | "traffic";

export type TemplateRecord = {
  id: number;
  name: string;
  group: string;
  kind?: TemplateKind;
  description: string;
  body: string;
  created_at: string;
  updated_at: string;
};

export type TemplateSummaryRecord = Omit<TemplateRecord, "body">;

export type TemplatePreviewResponse = {
  rendered: string;
};

export type PcapImportFlow = {
  proto: "tcp" | "udp";
  client: string;
  server: string;
  started_at?: string;
  packets: number;
  bytes: number;
  turns: number;
  gaps: boolean;
  body: string;
};

export type PcapImportResponse = {
  flows: PcapImportFlow[];
  packets: number;
  skipped: {
    non_ipv4: number;
    fragments: number;
    other_protocols: number;
    malformed: number;
    empty_flows: number;
    large_flows: number;
    omitted_flows: number;
  };
};

export type GeneratorSource = {
  name?: string;
  type?: string;
  receiver?: {
    host?: string;
    port?: number;
    transport?: string;
    udp?: {
      max_payload_bytes?: number;
      oversize_policy?: "allow" | "error" | "truncate" | string;
    };
  };
  sender?: {
    src_ip?: string;
    hostname?: string;
    source_port?: number;
  };
  generation?: {
    eps?: number;
    template?: {
      group?: string;
      name?: string;
      body?: string;
    };
    field_overrides?: Record<string, unknown>;
  };
  source_group?: string;
  netflow?: {
    version?: number;
    engine_id?: number;
    engine_type?: number;
    template_id?: number;
    sampling_interval?: number;
    template_interval?: number;
    src_subnets?: string[];
    dst_subnets?: string[];
    dst_ports?: number[];
    protocols?: string[];
  };
  raw?: {
    encoding?: string;
    codec?: string;
  };
  jdbc?: {
    driver?: string;
    host?: string;
    port?: number;
    database?: string;
    table?: string;
    username?: string;
    password?: string;
    sslmode?: string;
    max_open_conns?: number;
    max_idle_conns?: number;
  };
  syslog?: {
    framing?: "lf" | "octet" | string;
  };
  tls?: {
    enabled?: boolean;
    insecure_skip_verify?: boolean;
    server_name?: string;
    ca_cert_pem?: string;
    client_cert_pem?: string;
    client_key_pem?: string;
  };
  http?: {
    scheme?: string;
    method?: string;
    path?: string;
    query?: Record<string, string>;
    headers?: Record<string, string>;
    follow_redirects?: boolean;
    insecure_skip_verify?: boolean;
    timeout_ms?: number;
  };
  kafka?: {
    broker?: string;
    topic?: string;
    client_id?: string;
    compression?: string;
    acks?: string;
    batch_bytes?: number;
    batch_time_ms?: number;
    timeout_ms?: number;
    auth?: {
      mode?: "none" | "plain" | "scram-sha-256" | "scram-sha-512" | string;
      username?: string;
      password?: string;
    };
  };
  snmp?: {
    version?: "v1" | "v2c" | string;
    community?: string;
    trap_oid?: string;
    message_oid?: string;
    enterprise_oid?: string;
    agent_address?: string;
    timeout_ms?: number;
  };
  beats?: {
    beat?: string;
    version?: string;
    namespace?: string;
    codec?: string;
  };
  wire?: {
    interface?: string;
    dialect?: string;
    client_subnets?: string[];
    gateway_mac?: string;
    vlan?: number;
    mss?: number;
  };
  wire_load?: {
    interface?: string;
    profile?: "imix" | "fixed" | "syn" | "icmp" | string;
    frame_size?: number;
    flows?: number;
    src_ip?: string;
    dst_ip?: string;
    dst_mac?: string;
    vlan?: number;
  };
};

export type GeneratorThresholds = {
  min_throughput_pct?: number;
  max_error_rate_pct?: number;
  max_drop_rate_pct?: number;
};

export type GeneratorVerdict = {
  passed: boolean;
  violations?: string[];
};

export type GeneratorScheduleWindow = {
  start: string;
  end: string;
  target_eps: number;
  tz?: string;
};

export type GeneratorSchedule = {
  windows?: GeneratorScheduleWindow[];
};

export type GeneratorConfig = {
  duration?: string;
  max_events?: number;
  repeat?: boolean;
  placeholder_cache?: {
    mode?: "unique" | "dynamic";
    pool_size?: number;
  };
  sources?: GeneratorSource[];
  tls?: {
    enabled?: boolean;
    insecure_skip_verify?: boolean;
    server_name?: string;
    ca_cert_pem?: string;
    client_cert_pem?: string;
    client_key_pem?: string;
  };
  thresholds?: GeneratorThresholds;
  schedule?: GeneratorSchedule;
};

export type GeneratorErrorSource = {
  name?: string;
  type?: string;
  receiver: {
    host?: string;
    port?: number;
  };
};

export type GeneratorErrorSummary = {
  message: string;
  count: number;
  first_seen: string;
  last_seen: string;
  last_source: GeneratorErrorSource;
  last_payload_bytes?: number;
  max_payload_bytes?: number;
};

export type GeneratorJob = {
  id: number;
  name: string;
  config?: GeneratorConfig;
  state: string;
  runtime_job_id?: string;
  executor_host_id?: number;
  executor_host_name?: string;
  executor_mode?: string;
  executor_host_ids?: number[];
  executor_hosts?: string[];
  folder_id?: number;
  running: boolean;
  target: string;
  target_details?: string[];
  planned_rate: number;
  sources: number;
  workers: number;
  generated: number;
  sent: number;
  dropped: number;
  errors: number;
  last_error?: string;
  runtime_health?: string;
  duration?: string;
  max_events?: number;
  protocol?: string;
  transport?: string;
  template_name?: string;
  error_samples?: Array<{
    timestamp: string;
    message: string;
    source: GeneratorErrorSource;
    payload_bytes?: number;
  }>;
  error_summary?: GeneratorErrorSummary[];
  verdict?: GeneratorVerdict;
  created_at: string;
  updated_at: string;
  started_at: string;
  stopped_at?: string;
};

export type LoadJobFolder = {
  id: number;
  name: string;
  created_at: string;
  updated_at: string;
};

export type GeneratorJobSummary = Omit<GeneratorJob, "config" | "error_samples"> & {
  config?: never;
  error_samples?: never;
};

export type LoadJobRunDelta = {
  sent_pct: number;
  errors_pct: number;
  dropped_pct: number;
  duration_pct: number;
  previous_runtime_job_id?: string;
};

export type LoadJobRun = {
  id: number;
  load_job_id: number;
  runtime_job_id: string;
  planned_rate: number;
  generated: number;
  sent: number;
  dropped: number;
  errors: number;
  last_error?: string;
  verdict?: GeneratorVerdict;
  hosts?: string[];
  started_at: string;
  stopped_at: string;
  created_at: string;
  delta?: LoadJobRunDelta;
};

export type LoadJobRunError = {
  id: number;
  run_id: number;
  source_name: string;
  source_type: string;
  error_type: string;
  count: number;
  first_seen: string;
  last_seen: string;
  max_payload_bytes: number;
};

export type GeneratorJobActionResponse = {
  status: string;
  action: "start" | "restart" | "stop" | string;
  id: number;
  name: string;
  state: string;
  running: boolean;
  runtime_job_id?: string;
};

export type GeneratorPreviewResponse = {
  items: Array<{
    payload: string;
    wire_bytes?: number;
  }>;
  count: number;
};

export type GeneratorSendOneResponse = {
  status: string;
  sent: boolean;
};

export type GeneratorSendBatchResponse = {
  status: string;
  sent: number;
};

export type OrchestrationStatus = {
  settings: {
    ramp_up: number;
  };
  usage: {
    running_load_jobs: number;
    load_jobs: number;
    total_rate: number;
    actual_eps: number;
    workers: number;
  };
  reservations: Array<{
    kind: string;
    id: string;
    name: string;
    state: string;
    executor_host_id?: number;
    executor_host_name?: string;
    rate: number;
    actual_eps: number;
    rate_per_worker: number;
    workers: number;
    sources: number;
    generated: number;
    sent: number;
    dropped?: number;
    errors: number;
    last_error?: string;
    started_at: string;
  }>;
};

export type RetentionPolicy = {
  ttl_seconds: number;
  interval_seconds: number;
};

export type PlatformSettings = {
  generation: {
    smooth_start: boolean;
    ramp_up_seconds: number;
    adaptive_pacing: boolean;
    lease_ttl_seconds: number;
    lease_renew_seconds: number;
  };
  retention: {
    audit: RetentionPolicy;
    script_runs: RetentionPolicy;
    load_job_runs: RetentionPolicy;
    load_job_run_errors: RetentionPolicy;
    http_client_history: RetentionPolicy;
    gitlab_runs: RetentionPolicy;
  };
  ssh: {
    connect_timeout_seconds: number;
    idle_timeout_seconds: number;
    max_sessions_per_user: number;
    max_upload_bytes: number;
  };
  chat: {
    max_file_bytes: number;
    max_attachments_per_message: number;
    user_quota_bytes: number;
    pending_ttl_seconds: number;
  };
  updated_at?: string;
  updated_by?: string;
};

export type PlatformSettingsResponse = {
  settings: PlatformSettings;
  defaults: PlatformSettings;
};

export type LdapTlsMode = "none" | "starttls" | "ldaps";

export type LdapSettings = {
  enabled: boolean;
  domain: string;
  servers: string[];
  bind_dn: string;
  has_bind_password: boolean;
  user_base: string;
  username_attribute: string;
  tls: LdapTlsMode;
  insecure_skip_verify: boolean;
  connect_timeout_seconds: number;
  updated_at?: string;
  updated_by?: string;
};

export type LdapSettingsPayload = Omit<LdapSettings, "has_bind_password" | "updated_at" | "updated_by"> & {
  bind_password?: string;
};

export type LdapSettingsResponse = {
  settings: LdapSettings;
  defaults: LdapSettings;
};

export type LdapProbeResult = {
  server: string;
  entries: number;
  elapsed_ms: number;
};

export type RuntimeState = {
  status: string;
  updated_at: string;
  load_jobs: GeneratorJobSummary[];
  orchestration: OrchestrationStatus;
};

export type RuntimeOverview = {
  status: string;
  updated_at: string;
  runtime: {
    planned_rate: number;
    actual_eps: number;
    workers: number;
  };
  totals: {
    generated: number;
    sent: number;
    dropped: number;
    errors: number;
    total_jobs: number;
    running_jobs: number;
    sources: number;
  };
  errors?: OverviewErrorRow[];
};

export type OverviewErrorRow = {
  job_id: number;
  job_name: string;
  state: string;
  target: string;
  target_details?: string[];
  total_errors: number;
  last_error?: string;
  updated_at?: string;
  error_summary?: GeneratorErrorSummary[];
};

export type StopAllGeneratorsResponse = {
  status: string;
  stopped: number;
  errors?: string[];
};

export type PlaceholderRecord = {
  id?: number;
  name: string;
  token: string;
  category: string;
  description: string;
  example: string;
  local: boolean;
  rule?: Record<string, unknown>;
};

export type PlaceholderPreviewResponse = {
  example: string;
};

export type ScriptFile = {
  name: string;
  size: number;
  editable: boolean;
};

export type ScriptEnvironmentVariable = {
  enabled: boolean;
  name: string;
  value: string;
};

export type ScriptRecord = {
  id: number;
  name: string;
  description: string;
  python_version: string;
  cpu_cores: number;
  mem_mb: number;
  timeout_minutes: number;
  entrypoint: string;
  files: ScriptFile[];
  requirements: string;
  environment: ScriptEnvironmentVariable[];
  arguments: string;
  runner_host_id: number;
  created_at: string;
  updated_at: string;
};

export type ScriptRunRecord = {
  id: string;
  script_id: number;
  script_name: string;
  runner_host_id: number;
  runner_host_name: string;
  status: "queued" | "preparing" | "running" | "succeeded" | "failed" | "timeout" | "cancelled" | string;
  exit_code?: number;
  error?: string;
  log_tail?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
};

export type ScriptListResponse = {
  items: ScriptRecord[];
  count: number;
  total: number;
};

export type ScriptRunListResponse = {
  items: ScriptRunRecord[];
  count: number;
};

export type ListResponse<T> = {
  items: T[];
  count: number;
  limit: number;
  offset: number;
  total: number;
};

export type ItemResponse<T> = {
  item: T;
};

export type HttpExchangeHeader = {
  name: string;
  value: string;
};

export type HttpExchangeTimings = {
  dns_ms: number;
  connect_ms: number;
  tls_ms: number;
  first_byte_ms: number;
  total_ms: number;
};

export type HttpExchangeRedirect = {
  status: number;
  from: string;
  location: string;
};

export type HttpExchangeTLS = {
  version: string;
  cipher_suite: string;
  server_name?: string;
};

export type HttpExchangeRequest = {
  method: string;
  url: string;
  headers?: HttpExchangeHeader[];
  body?: string;
  body_encoding?: "text" | "base64";
  timeout_ms?: number;
  follow_redirects?: boolean;
  insecure_skip_verify?: boolean;
};

export type HttpExchangeResult = {
  status: number;
  status_text: string;
  proto: string;
  headers: HttpExchangeHeader[];
  body: string;
  body_encoding: "text" | "base64";
  body_truncated: boolean;
  body_bytes: number;
  content_length: number;
  content_type?: string;
  remote_addr?: string;
  connection_reused: boolean;
  tls?: HttpExchangeTLS;
  redirects?: HttpExchangeRedirect[];
  timings: HttpExchangeTimings;
};

export type HttpExchangeResponse = {
  ok: boolean;
  error?: string;
  sent: { method: string; url: string };
  response?: HttpExchangeResult;
  duration_ms: number;
};

export type CorrelationVariable = {
  name: string;
  values: string[];
};

export type CorrelationStep = {
  name: string;
  template?: string;
  group?: string;
  body?: string;
  count: number;
  interval_ms: number;
  delay_after_ms: number;
  overrides?: Record<string, unknown>;
  session?: CorrelationSession;
};

export type CorrelationSession = {
  client?: string;
  server?: string;
  vlan?: number;
  mss?: number;
  gateway_mac?: string;
};

export type CorrelationKind = "siem" | "traffic";

export type CorrelationScenarioPayload = {
  kind: CorrelationKind;
  name: string;
  description: string;
  expected: string;
  target: GeneratorSource;
  executor_host_id: number;
  variables: CorrelationVariable[];
  steps: CorrelationStep[];
  iterations: number;
  iteration_pause_ms: number;
};

export type CorrelationScenario = CorrelationScenarioPayload & {
  id: number;
  total_events: number;
  duration_ms: number;
  created_at: string;
  updated_at: string;
};

export type CorrelationRunStatus = "running" | "succeeded" | "failed" | "cancelled" | "interrupted";

export type CorrelationVerdict = "" | "triggered" | "not_triggered";

export type CorrelationValue = {
  name: string;
  value: string;
};

export type CorrelationSentEvent = {
  iteration: number;
  step: number;
  step_name: string;
  index: number;
  repeat: number;
  template: string;
  body: string;
  truncated: boolean;
  sent_at: string;
  last_sent_at?: string;
  error?: string;
};

export type CorrelationRun = {
  id: string;
  scenario_id: number;
  scenario_name: string;
  status: CorrelationRunStatus;
  error?: string;
  started_by: string;
  executor_host_id: number;
  total_events: number;
  sent_events: number;
  iterations: { iteration: number; values: CorrelationValue[] }[];
  events?: CorrelationSentEvent[];
  verdict: CorrelationVerdict;
  verdict_comment: string;
  verdict_by: string;
  verdict_at?: string;
  started_at: string;
  finished_at?: string;
};

export type CorrelationScenarioSummary = CorrelationScenario & {
  last_run?: CorrelationRun;
};

export type CorrelationPreview = {
  values: CorrelationValue[];
  events: {
    iteration: number;
    step: number;
    step_name: string;
    index: number;
    template: string;
    body: string;
    offset_ms: number;
  }[];
  total_events: number;
  duration_ms: number;
};
