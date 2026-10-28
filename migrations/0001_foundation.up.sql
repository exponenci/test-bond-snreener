BEGIN;

CREATE TABLE schema_migrations (
    version bigint PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE analysis_runs (
    run_id text PRIMARY KEY,
    as_of timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    completed_at timestamptz,
    state text NOT NULL CHECK (state IN ('BUILDING', 'READY', 'STALE', 'FAILED', 'MOCK_ONLY')),
    mode text NOT NULL,
    input_sha256 char(64),
    input_snapshot jsonb NOT NULL,
    engine_version text NOT NULL,
    config_sha256 char(64),
    recommendations_allowed boolean NOT NULL DEFAULT false,
    failure_code text,
    CHECK (state <> 'READY' OR (completed_at IS NOT NULL AND input_sha256 IS NOT NULL))
);

CREATE TABLE source_snapshots (
    run_id text NOT NULL REFERENCES analysis_runs(run_id),
    source_name text NOT NULL,
    state text NOT NULL,
    observed_at timestamptz,
    retrieved_at timestamptz,
    payload_sha256 char(64),
    quality jsonb NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (run_id, source_name)
);

INSERT INTO schema_migrations (version) VALUES (1);
COMMIT;
