BEGIN;

-- M5 reserves an immutable audit envelope; no live write path is authorized yet.
CREATE TABLE proposal_analyses (
    analysis_id char(64) PRIMARY KEY CHECK (analysis_id ~ '^[0-9a-f]{64}$'),
    capture_run_id text NOT NULL REFERENCES capture_cycles(run_id),
    portfolio_analysis_id char(64) REFERENCES portfolio_analyses(analysis_id),
    decision_as_of timestamptz NOT NULL,
    horizon_market_date date NOT NULL,
    scenario_engine_version text NOT NULL,
    policy_version text NOT NULL,
    optimizer_version text NOT NULL,
    input_sha256 char(64) NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    result_sha256 char(64) NOT NULL CHECK (result_sha256 ~ '^[0-9a-f]{64}$'),
    result_json jsonb NOT NULL,
    state text NOT NULL CHECK (state IN ('ABSTAIN', 'BLOCKED', 'NO_TRADE', 'PROPOSED')),
    is_synthetic boolean NOT NULL CHECK (is_synthetic),
    recommendations_allowed boolean NOT NULL DEFAULT false CHECK (NOT recommendations_allowed),
    recorded_at timestamptz NOT NULL DEFAULT now(),
    CHECK (horizon_market_date >= (decision_as_of AT TIME ZONE 'Europe/Moscow')::date)
);

CREATE INDEX proposal_analyses_capture_idx ON proposal_analyses
    (capture_run_id, decision_as_of DESC);

CREATE TRIGGER proposal_analyses_append_only BEFORE UPDATE OR DELETE ON proposal_analyses
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

INSERT INTO schema_migrations (version) VALUES (6);
COMMIT;
