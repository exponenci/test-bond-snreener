BEGIN;

CREATE TABLE portfolio_analyses (
    analysis_id char(64) PRIMARY KEY CHECK (analysis_id ~ '^[0-9a-f]{64}$'),
    capture_run_id text NOT NULL REFERENCES capture_cycles(run_id),
    analysis_as_of timestamptz NOT NULL,
    engine_version text NOT NULL,
    fact_set_sha256 char(64) NOT NULL CHECK (fact_set_sha256 ~ '^[0-9a-f]{64}$'),
    input_sha256 char(64) NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    result_sha256 char(64) NOT NULL CHECK (result_sha256 ~ '^[0-9a-f]{64}$'),
    result_json jsonb NOT NULL,
    is_synthetic boolean NOT NULL CHECK (is_synthetic),
    recommendations_allowed boolean NOT NULL DEFAULT false CHECK (NOT recommendations_allowed),
    recorded_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX portfolio_analyses_capture_idx ON portfolio_analyses
    (capture_run_id, analysis_as_of DESC);

CREATE TRIGGER portfolio_analyses_append_only BEFORE UPDATE OR DELETE ON portfolio_analyses
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

INSERT INTO schema_migrations (version) VALUES (3);
COMMIT;
