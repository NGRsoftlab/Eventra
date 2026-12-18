CREATE TABLE IF NOT EXISTS app_users (
    id BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    roles TEXT[] NOT NULL DEFAULT ARRAY['operator'],
    auth_source TEXT NOT NULL DEFAULT 'local',
    active BOOLEAN NOT NULL DEFAULT true,
    avatar_updated_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT app_users_roles_check CHECK (
        cardinality(roles) > 0 AND roles <@ ARRAY['admin', 'operator', 'postman', 'script', 'ssh', 'gitlab']::TEXT[]
    ),
    CONSTRAINT app_users_auth_source_check CHECK (auth_source IN ('local', 'ldap'))
);

INSERT INTO app_users (username, password_hash, roles, active)
VALUES ('admin', '$2a$10$r.pMCK49haY7pMJyeEw3oeibS8lcdNwdO1mxHV7i.264fqThirSVO', ARRAY['admin'], true)
ON CONFLICT (username) DO NOTHING;

CREATE TABLE IF NOT EXISTS user_avatars (
    user_id BIGINT PRIMARY KEY REFERENCES app_users(id) ON DELETE CASCADE,
    mime TEXT NOT NULL,
    image BYTEA NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_events (
    id BIGSERIAL PRIMARY KEY,
    actor_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    actor_username TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL DEFAULT '',
    entity_name TEXT NOT NULL DEFAULT '',
    remote_addr TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS audit_events_created_at_idx ON audit_events (created_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_entity_idx ON audit_events (entity_type, entity_id);

CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX IF NOT EXISTS audit_events_search_idx ON audit_events USING gin ((
    actor_username || ' ' || action || ' ' || entity_type || ' ' || entity_id || ' ' || entity_name || ' ' || remote_addr || ' ' || user_agent || ' ' || details::text
) gin_trgm_ops);

CREATE TABLE IF NOT EXISTS templates (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    template_group TEXT NOT NULL DEFAULT 'default',
    kind TEXT NOT NULL DEFAULT 'event' CHECK (kind IN ('event', 'traffic')),
    description TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS templates_group_idx ON templates (template_group);

CREATE TABLE IF NOT EXISTS executor_hosts (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    host TEXT NOT NULL,
    ssh_port INTEGER NOT NULL DEFAULT 22,
    username TEXT NOT NULL,
    secret_encrypted BYTEA,
    state TEXT NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'installing', 'installed', 'failed')),
    binary_sha256 TEXT NOT NULL DEFAULT '',
    cert_serial TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ,
	script_runner_state TEXT NOT NULL DEFAULT 'new' CHECK (script_runner_state IN ('new', 'installing', 'installed', 'failed')),
	script_runner_binary_sha256 TEXT NOT NULL DEFAULT '',
	script_runner_cert_serial TEXT NOT NULL DEFAULT '',
	script_runner_last_error TEXT NOT NULL DEFAULT '',
	script_runner_last_seen_at TIMESTAMPTZ,
    wire_interfaces TEXT[] NOT NULL DEFAULT '{}',
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_by_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    created_by_username TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS executor_hosts_name_idx ON executor_hosts (lower(name));
CREATE INDEX IF NOT EXISTS executor_hosts_order_idx ON executor_hosts (sort_order, id);
DROP INDEX IF EXISTS executor_hosts_endpoint_idx;
DROP INDEX IF EXISTS executor_hosts_script_runner_endpoint_idx;

CREATE TABLE IF NOT EXISTS load_job_folders (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS load_job_folders_name_idx ON load_job_folders (lower(name));

CREATE TABLE IF NOT EXISTS load_jobs (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    config JSONB NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    state TEXT NOT NULL DEFAULT 'stopped' CHECK (state IN ('running', 'stopped')),
    runtime_job_id TEXT,
    executor_host_id BIGINT REFERENCES executor_hosts(id) ON DELETE SET NULL,
    executor_mode TEXT NOT NULL DEFAULT 'single' CHECK (executor_mode IN ('single', 'all', 'external', 'set')),
    executor_host_ids BIGINT[] NOT NULL DEFAULT '{}',
    folder_id BIGINT REFERENCES load_job_folders(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    stopped_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS load_jobs_executor_idx ON load_jobs (executor_host_id);
CREATE INDEX IF NOT EXISTS load_jobs_folder_idx ON load_jobs (folder_id);

CREATE TABLE IF NOT EXISTS load_job_runs (
    id BIGSERIAL PRIMARY KEY,
    load_job_id BIGINT NOT NULL REFERENCES load_jobs(id) ON DELETE CASCADE,
    runtime_job_id TEXT NOT NULL UNIQUE,
    planned_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    generated BIGINT NOT NULL DEFAULT 0,
    sent BIGINT NOT NULL DEFAULT 0,
    dropped BIGINT NOT NULL DEFAULT 0,
    errors BIGINT NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    verdict JSONB,
    executor_host_id BIGINT,
    executor_host_name TEXT NOT NULL DEFAULT '',
    executor_hosts TEXT[] NOT NULL DEFAULT '{}',
    started_at TIMESTAMPTZ NOT NULL,
    stopped_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS load_job_runs_job_idx ON load_job_runs (load_job_id, started_at DESC);

CREATE TABLE IF NOT EXISTS load_job_run_errors (
    id BIGSERIAL PRIMARY KEY,
    run_id BIGINT NOT NULL REFERENCES load_job_runs(id) ON DELETE CASCADE,
    source_name TEXT NOT NULL DEFAULT '',
    source_type TEXT NOT NULL DEFAULT '',
    error_type TEXT NOT NULL,
    count BIGINT NOT NULL DEFAULT 0,
    first_seen TIMESTAMPTZ,
    last_seen TIMESTAMPTZ,
    max_payload_bytes INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS load_job_run_errors_run_idx ON load_job_run_errors (run_id);
CREATE INDEX IF NOT EXISTS load_job_run_errors_source_idx ON load_job_run_errors (source_name, error_type);

CREATE TABLE IF NOT EXISTS load_job_slices (
    load_job_id BIGINT NOT NULL REFERENCES load_jobs(id) ON DELETE CASCADE,
    slot INTEGER NOT NULL,
    runtime_id TEXT NOT NULL,
    executor_host_id BIGINT NOT NULL DEFAULT 0,
    planned_rate DOUBLE PRECISION NOT NULL,
    epoch BIGINT NOT NULL DEFAULT 1,
    state TEXT NOT NULL CHECK (state IN ('pending', 'running', 'stopping', 'done')),
    max_events BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (load_job_id, slot)
);

CREATE TABLE IF NOT EXISTS load_job_placement_events (
    id BIGSERIAL PRIMARY KEY,
    load_job_id BIGINT NOT NULL REFERENCES load_jobs(id) ON DELETE CASCADE,
    runtime_job_id TEXT NOT NULL DEFAULT '',
    at TIMESTAMPTZ NOT NULL DEFAULT now(),
    kind TEXT NOT NULL,
    slot INTEGER,
    from_host_id BIGINT,
    to_host_id BIGINT,
    rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    reason TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS load_job_placement_events_job_idx ON load_job_placement_events (load_job_id, at DESC);
CREATE INDEX IF NOT EXISTS load_job_placement_events_at_idx ON load_job_placement_events (at);

CREATE TABLE IF NOT EXISTS load_job_slice_segments (
    id BIGSERIAL PRIMARY KEY,
    load_job_id BIGINT NOT NULL REFERENCES load_jobs(id) ON DELETE CASCADE,
    runtime_job_id TEXT NOT NULL,
    slot INTEGER NOT NULL,
    epoch BIGINT NOT NULL,
    executor_host_id BIGINT NOT NULL,
    executor_host_name TEXT NOT NULL DEFAULT '',
    planned_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    generated BIGINT NOT NULL DEFAULT 0,
    sent BIGINT NOT NULL DEFAULT 0,
    dropped BIGINT NOT NULL DEFAULT 0,
    errors BIGINT NOT NULL DEFAULT 0,
    stop_reason TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL,
    stopped_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS load_job_slice_segments_run_idx ON load_job_slice_segments (runtime_job_id);
CREATE INDEX IF NOT EXISTS load_job_slice_segments_created_idx ON load_job_slice_segments (created_at);

CREATE TABLE IF NOT EXISTS load_node_drains (
    host_id BIGINT PRIMARY KEY,
    drained_by TEXT NOT NULL DEFAULT '',
    drained_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS placeholder_rules (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    category TEXT NOT NULL DEFAULT 'Custom',
    description TEXT NOT NULL DEFAULT '',
    rule JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS scripts (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    python_version TEXT NOT NULL DEFAULT '3.12',
    cpu_cores NUMERIC(5,2) NOT NULL DEFAULT 1 CHECK (cpu_cores > 0),
    mem_mb INTEGER NOT NULL DEFAULT 256 CHECK (mem_mb > 0),
    timeout_minutes INTEGER NOT NULL DEFAULT 0 CHECK (timeout_minutes >= 0),
    entrypoint TEXT NOT NULL DEFAULT 'main.py',
    requirements TEXT NOT NULL DEFAULT '',
    environment JSONB NOT NULL DEFAULT '[]'::jsonb,
    arguments TEXT NOT NULL DEFAULT '',
	runner_host_id BIGINT REFERENCES executor_hosts(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS script_files (
    script_id BIGINT NOT NULL REFERENCES scripts(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    content BYTEA NOT NULL DEFAULT ''::bytea,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (script_id, name)
);

CREATE TABLE IF NOT EXISTS script_runs (
    id TEXT PRIMARY KEY,
    script_id BIGINT NOT NULL REFERENCES scripts(id) ON DELETE CASCADE,
    script_name TEXT NOT NULL DEFAULT '',
	runner_host_id BIGINT REFERENCES executor_hosts(id) ON DELETE SET NULL,
	runner_host_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'preparing', 'running', 'succeeded', 'failed', 'timeout', 'cancelled')),
    exit_code INTEGER,
    error TEXT NOT NULL DEFAULT '',
    log_tail TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS script_runs_script_id_idx ON script_runs (script_id, started_at DESC);
CREATE INDEX IF NOT EXISTS script_runs_status_idx ON script_runs (status);

CREATE TABLE IF NOT EXISTS http_saved_requests (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS http_saved_requests_owner_client_idx
    ON http_saved_requests (owner_user_id, client_id);
CREATE INDEX IF NOT EXISTS http_saved_requests_owner_order_idx
    ON http_saved_requests (owner_user_id, sort_order, id);

CREATE TABLE IF NOT EXISTS http_variables (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    value_encrypted BYTEA NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS http_variables_owner_order_idx
    ON http_variables (owner_user_id, sort_order, id);

CREATE TABLE IF NOT EXISTS http_history (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    summary BYTEA NOT NULL,
    request BYTEA NOT NULL,
    response BYTEA,
    body_dropped BOOLEAN NOT NULL DEFAULT false,
    sent_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS http_history_owner_client_idx
    ON http_history (owner_user_id, client_id);
CREATE INDEX IF NOT EXISTS http_history_owner_sent_idx
    ON http_history (owner_user_id, sent_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS http_history_sent_idx ON http_history (sent_at);

CREATE TABLE IF NOT EXISTS http_drafts (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    slot_key TEXT NOT NULL,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS http_drafts_owner_slot_idx
    ON http_drafts (owner_user_id, slot_key);

CREATE TABLE IF NOT EXISTS http_draft_workspace (
    owner_user_id BIGINT PRIMARY KEY REFERENCES app_users(id) ON DELETE CASCADE,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS ssh_hosts (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL DEFAULT 22,
    username TEXT NOT NULL,
    secret_encrypted BYTEA,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS ssh_hosts_owner_name_idx
    ON ssh_hosts (owner_user_id, lower(name));
CREATE INDEX IF NOT EXISTS ssh_hosts_owner_order_idx
    ON ssh_hosts (owner_user_id, sort_order, id);

CREATE TABLE IF NOT EXISTS ssh_known_hosts (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    host TEXT NOT NULL,
    port INTEGER NOT NULL DEFAULT 22,
    key_type TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DROP INDEX IF EXISTS ssh_known_hosts_endpoint_idx;
CREATE UNIQUE INDEX IF NOT EXISTS ssh_known_hosts_owner_endpoint_idx
    ON ssh_known_hosts (owner_user_id, host, port);

CREATE TABLE IF NOT EXISTS gitlab_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    base_url TEXT NOT NULL DEFAULT '',
    source_branch TEXT NOT NULL DEFAULT 'master',
    updated_by_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    updated_by_username TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS gitlab_user_tokens (
    user_id BIGINT PRIMARY KEY REFERENCES app_users(id) ON DELETE CASCADE,
    token_encrypted BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    token_hint TEXT NOT NULL,
    expires_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS api_tokens_owner_idx ON api_tokens (owner_user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS snake_scores (
    user_id BIGINT PRIMARY KEY REFERENCES app_users(id) ON DELETE CASCADE,
    score INTEGER NOT NULL CHECK (score >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS snake_scores_leaderboard_idx ON snake_scores (score DESC, updated_at ASC, user_id ASC);

CREATE TABLE IF NOT EXISTS snake_sessions (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    seed BIGINT NOT NULL CHECK (seed >= 0 AND seed <= 4294967295),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS snake_sessions_user_idx ON snake_sessions (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS gitlab_projects (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    project_id TEXT NOT NULL,
    source_branch TEXT NOT NULL DEFAULT '',
    steps JSONB NOT NULL DEFAULT '[]'::jsonb,
    artifact BOOLEAN NOT NULL DEFAULT false,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS gitlab_projects_name_idx ON gitlab_projects (lower(name));
CREATE INDEX IF NOT EXISTS gitlab_projects_order_idx ON gitlab_projects (sort_order, id);

CREATE TABLE IF NOT EXISTS gitlab_groups (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    sequential BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS gitlab_groups_name_idx ON gitlab_groups (lower(name));

CREATE TABLE IF NOT EXISTS gitlab_group_items (
    id BIGSERIAL PRIMARY KEY,
    group_id BIGINT NOT NULL REFERENCES gitlab_groups(id) ON DELETE CASCADE,
    project_id BIGINT NOT NULL REFERENCES gitlab_projects(id) ON DELETE CASCADE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    branch_override TEXT NOT NULL DEFAULT '',
    steps_override JSONB,
    artifact_override BOOLEAN,
    depends_on JSONB NOT NULL DEFAULT '[]'::jsonb
);

CREATE INDEX IF NOT EXISTS gitlab_group_items_group_idx ON gitlab_group_items (group_id, sort_order, id);
CREATE INDEX IF NOT EXISTS gitlab_group_items_project_idx ON gitlab_group_items (project_id);

CREATE TABLE IF NOT EXISTS gitlab_runs (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    target_id BIGINT,
    target_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    log_tail TEXT NOT NULL DEFAULT '',
    targets JSONB NOT NULL DEFAULT '[]'::jsonb,
    events JSONB NOT NULL DEFAULT '[]'::jsonb,
    started_by_username TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS gitlab_runs_created_at_idx ON gitlab_runs (created_at DESC);
CREATE INDEX IF NOT EXISTS gitlab_runs_target_idx ON gitlab_runs (kind, target_id, created_at DESC);

CREATE TABLE IF NOT EXISTS platform_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    updated_by_username TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS user_notifications (
    id BIGSERIAL PRIMARY KEY,
    recipient_user_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    message TEXT NOT NULL,
    data JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    read_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS user_notifications_release_dedup_idx
    ON user_notifications (recipient_user_id, type, (data->>'version'))
    WHERE type = 'update_available';
CREATE INDEX IF NOT EXISTS user_notifications_recipient_idx
    ON user_notifications (recipient_user_id, id DESC);
CREATE INDEX IF NOT EXISTS user_notifications_unread_idx
    ON user_notifications (recipient_user_id) WHERE read_at IS NULL;

CREATE TABLE IF NOT EXISTS platform_update_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO platform_update_state (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS ldap_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT false,
    domain TEXT NOT NULL DEFAULT '',
    servers TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    bind_dn TEXT NOT NULL DEFAULT '',
    bind_password_encrypted BYTEA,
    user_base TEXT NOT NULL DEFAULT '',
    username_attribute TEXT NOT NULL DEFAULT 'sAMAccountName',
    tls TEXT NOT NULL DEFAULT 'none' CHECK (tls IN ('none', 'starttls', 'ldaps')),
    insecure_skip_verify BOOLEAN NOT NULL DEFAULT false,
    connect_timeout_seconds INTEGER NOT NULL DEFAULT 5,
    updated_by_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    updated_by_username TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS chat_messages (
    id BIGSERIAL PRIMARY KEY,
    sender_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    recipient_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    body BYTEA NOT NULL,
    read_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS chat_messages_pair_idx ON chat_messages (LEAST(sender_id, recipient_id), GREATEST(sender_id, recipient_id), id DESC);
CREATE INDEX IF NOT EXISTS chat_messages_unread_idx ON chat_messages (recipient_id, sender_id) WHERE read_at IS NULL;
CREATE INDEX IF NOT EXISTS chat_messages_sender_idx ON chat_messages (sender_id, recipient_id);
CREATE INDEX IF NOT EXISTS chat_messages_recipient_idx ON chat_messages (recipient_id, sender_id);

CREATE TABLE IF NOT EXISTS chat_attachments (
    id BIGSERIAL PRIMARY KEY,
    sender_id BIGINT NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    recipient_id BIGINT REFERENCES app_users(id) ON DELETE CASCADE,
    message_id BIGINT REFERENCES chat_messages(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('file', 'image')),
    mime TEXT NOT NULL DEFAULT 'application/octet-stream',
    name BYTEA NOT NULL,
    size BIGINT NOT NULL DEFAULT 0 CHECK (size >= 0),
    digest TEXT NOT NULL,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    preview_mime TEXT NOT NULL DEFAULT '',
    preview_size BIGINT NOT NULL DEFAULT 0 CHECK (preview_size >= 0),
    preview_digest TEXT NOT NULL DEFAULT '',
    preview_width INTEGER NOT NULL DEFAULT 0,
    preview_height INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS chat_attachments_message_idx ON chat_attachments (message_id);
CREATE INDEX IF NOT EXISTS chat_attachments_sender_idx ON chat_attachments (sender_id, created_at DESC);
CREATE INDEX IF NOT EXISTS chat_attachments_pending_idx ON chat_attachments (created_at) WHERE message_id IS NULL;
CREATE INDEX IF NOT EXISTS chat_attachments_digest_idx ON chat_attachments (digest);

CREATE TABLE IF NOT EXISTS executor_deploy_runs (
    id TEXT PRIMARY KEY,
    host_id BIGINT REFERENCES executor_hosts(id) ON DELETE CASCADE,
    host_name TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
	component TEXT NOT NULL DEFAULT 'generator',
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    log_tail TEXT NOT NULL DEFAULT '',
    steps JSONB NOT NULL DEFAULT '[]'::jsonb,
    started_by_user_id BIGINT REFERENCES app_users(id) ON DELETE SET NULL,
    started_by_username TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS executor_deploy_runs_created_at_idx ON executor_deploy_runs (created_at DESC);
CREATE INDEX IF NOT EXISTS executor_deploy_runs_host_idx ON executor_deploy_runs (host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS executor_deploy_runs_active_idx ON executor_deploy_runs (host_id)
    WHERE status IN ('queued', 'running');

CREATE TABLE IF NOT EXISTS correlation_scenarios (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'siem' CHECK (kind IN ('siem', 'traffic')),
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    expected TEXT NOT NULL DEFAULT '',
    target JSONB NOT NULL DEFAULT '{}'::jsonb,
    executor_host_id BIGINT REFERENCES executor_hosts(id) ON DELETE SET NULL,
    variables JSONB NOT NULL DEFAULT '[]'::jsonb,
    steps JSONB NOT NULL DEFAULT '[]'::jsonb,
    iterations INTEGER NOT NULL DEFAULT 1 CHECK (iterations > 0),
    iteration_pause_ms BIGINT NOT NULL DEFAULT 0 CHECK (iteration_pause_ms >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS correlation_runs (
    id TEXT PRIMARY KEY,
    scenario_id BIGINT NOT NULL REFERENCES correlation_scenarios(id) ON DELETE CASCADE,
    scenario_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'succeeded', 'failed', 'cancelled', 'interrupted')),
    error TEXT NOT NULL DEFAULT '',
    started_by TEXT NOT NULL DEFAULT '',
    executor_host_id BIGINT NOT NULL DEFAULT 0,
    total_events INTEGER NOT NULL DEFAULT 0,
    sent_events INTEGER NOT NULL DEFAULT 0,
    iterations JSONB NOT NULL DEFAULT '[]'::jsonb,
    events JSONB NOT NULL DEFAULT '[]'::jsonb,
    verdict TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'triggered', 'not_triggered')),
    verdict_comment TEXT NOT NULL DEFAULT '',
    verdict_by TEXT NOT NULL DEFAULT '',
    verdict_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS correlation_runs_scenario_idx ON correlation_runs (scenario_id, started_at DESC);
CREATE INDEX IF NOT EXISTS correlation_runs_active_idx ON correlation_runs (status) WHERE status = 'running';

CREATE OR REPLACE FUNCTION touch_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS templates_touch_updated_at ON templates;
CREATE TRIGGER templates_touch_updated_at
BEFORE UPDATE ON templates
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS app_users_touch_updated_at ON app_users;
CREATE TRIGGER app_users_touch_updated_at
BEFORE UPDATE ON app_users
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS load_jobs_touch_updated_at ON load_jobs;
CREATE TRIGGER load_jobs_touch_updated_at
BEFORE UPDATE ON load_jobs
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS load_job_folders_touch_updated_at ON load_job_folders;
CREATE TRIGGER load_job_folders_touch_updated_at
BEFORE UPDATE ON load_job_folders
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS placeholder_rules_touch_updated_at ON placeholder_rules;
CREATE TRIGGER placeholder_rules_touch_updated_at
BEFORE UPDATE ON placeholder_rules
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS scripts_touch_updated_at ON scripts;
CREATE TRIGGER scripts_touch_updated_at
BEFORE UPDATE ON scripts
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS script_files_touch_updated_at ON script_files;
CREATE TRIGGER script_files_touch_updated_at
BEFORE UPDATE ON script_files
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS script_runs_touch_updated_at ON script_runs;
CREATE TRIGGER script_runs_touch_updated_at
BEFORE UPDATE ON script_runs
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS http_saved_requests_touch_updated_at ON http_saved_requests;
CREATE TRIGGER http_saved_requests_touch_updated_at
BEFORE UPDATE ON http_saved_requests
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS http_variables_touch_updated_at ON http_variables;
CREATE TRIGGER http_variables_touch_updated_at
BEFORE UPDATE ON http_variables
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS http_drafts_touch_updated_at ON http_drafts;
CREATE TRIGGER http_drafts_touch_updated_at
BEFORE UPDATE ON http_drafts
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS http_draft_workspace_touch_updated_at ON http_draft_workspace;
CREATE TRIGGER http_draft_workspace_touch_updated_at
BEFORE UPDATE ON http_draft_workspace
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS ssh_hosts_touch_updated_at ON ssh_hosts;
CREATE TRIGGER ssh_hosts_touch_updated_at
BEFORE UPDATE ON ssh_hosts
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS gitlab_settings_touch_updated_at ON gitlab_settings;
CREATE TRIGGER gitlab_settings_touch_updated_at
BEFORE UPDATE ON gitlab_settings
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS gitlab_projects_touch_updated_at ON gitlab_projects;
CREATE TRIGGER gitlab_projects_touch_updated_at
BEFORE UPDATE ON gitlab_projects
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS gitlab_groups_touch_updated_at ON gitlab_groups;
CREATE TRIGGER gitlab_groups_touch_updated_at
BEFORE UPDATE ON gitlab_groups
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS gitlab_runs_touch_updated_at ON gitlab_runs;
CREATE TRIGGER gitlab_runs_touch_updated_at
BEFORE UPDATE ON gitlab_runs
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS platform_settings_touch_updated_at ON platform_settings;
CREATE TRIGGER platform_settings_touch_updated_at
BEFORE UPDATE ON platform_settings
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS ldap_settings_touch_updated_at ON ldap_settings;
CREATE TRIGGER ldap_settings_touch_updated_at
BEFORE UPDATE ON ldap_settings
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS executor_hosts_touch_updated_at ON executor_hosts;
CREATE TRIGGER executor_hosts_touch_updated_at
BEFORE UPDATE ON executor_hosts
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS executor_deploy_runs_touch_updated_at ON executor_deploy_runs;
CREATE TRIGGER executor_deploy_runs_touch_updated_at
BEFORE UPDATE ON executor_deploy_runs
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS correlation_scenarios_touch_updated_at ON correlation_scenarios;
CREATE TRIGGER correlation_scenarios_touch_updated_at
BEFORE UPDATE ON correlation_scenarios
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DROP TRIGGER IF EXISTS correlation_runs_touch_updated_at ON correlation_runs;
CREATE TRIGGER correlation_runs_touch_updated_at
BEFORE UPDATE ON correlation_runs
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
