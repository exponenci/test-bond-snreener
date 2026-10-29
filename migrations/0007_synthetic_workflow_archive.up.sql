BEGIN;

CREATE TABLE synthetic_workflow_attempts (
    run_id text PRIMARY KEY,
    as_of timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    completed_at timestamptz,
    state text NOT NULL CHECK (state IN ('RUNNING', 'FAILED', 'COMPLETE_SYNTHETIC')),
    failure_code text,
    requested_config_sha256 char(64) NOT NULL CHECK (requested_config_sha256 ~ '^[0-9a-f]{64}$'),
    requested_config_bytes bytea NOT NULL,
    compute_config_sha256 char(64) NOT NULL CHECK (compute_config_sha256 ~ '^[0-9a-f]{64}$'),
    manifest_json bytea,
    CHECK ((state = 'RUNNING' AND completed_at IS NULL) OR (state <> 'RUNNING' AND completed_at IS NOT NULL))
);

CREATE TABLE synthetic_workflow_archives (
    run_id text PRIMARY KEY REFERENCES synthetic_workflow_attempts(run_id),
    manifest_bytes bytea NOT NULL,
    package_bytes bytea NOT NULL,
    capture_bytes bytea NOT NULL,
    manifest_sha256 char(64) NOT NULL CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    package_sha256 char(64) NOT NULL CHECK (package_sha256 ~ '^[0-9a-f]{64}$'),
    capture_sha256 char(64) NOT NULL CHECK (capture_sha256 ~ '^[0-9a-f]{64}$'),
    published_at timestamptz NOT NULL DEFAULT now(),
    is_synthetic boolean NOT NULL CHECK (is_synthetic),
    recommendations_allowed boolean NOT NULL DEFAULT false CHECK (NOT recommendations_allowed),
    orders_allowed boolean NOT NULL DEFAULT false CHECK (NOT orders_allowed)
);

CREATE FUNCTION reject_terminal_workflow_attempt_mutation() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' OR OLD.state <> 'RUNNING' THEN
        RAISE EXCEPTION 'terminal synthetic workflow attempts are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER synthetic_workflow_attempts_terminal_guard BEFORE UPDATE OR DELETE ON synthetic_workflow_attempts
    FOR EACH ROW EXECUTE FUNCTION reject_terminal_workflow_attempt_mutation();

CREATE TRIGGER synthetic_workflow_archives_append_only BEFORE UPDATE OR DELETE ON synthetic_workflow_archives
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

CREATE TABLE synthetic_workflow_head (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    latest_run_id text REFERENCES synthetic_workflow_attempts(run_id),
    last_complete_run_id text REFERENCES synthetic_workflow_archives(run_id)
);

INSERT INTO synthetic_workflow_head (singleton) VALUES (true);
INSERT INTO schema_migrations (version) VALUES (7);
COMMIT;
