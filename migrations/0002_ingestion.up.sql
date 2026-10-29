BEGIN;

CREATE TABLE capture_cycles (
    run_id text PRIMARY KEY,
    as_of timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    completed_at timestamptz,
    state text NOT NULL CHECK (state IN ('BUILDING', 'MOCK_ONLY', 'CAPTURED', 'FAILED')),
    mode text NOT NULL,
    input_snapshot bytea NOT NULL,
    input_sha256 char(64) NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    engine_version text NOT NULL,
    config_sha256 char(64) NOT NULL CHECK (config_sha256 ~ '^[0-9a-f]{64}$'),
    recommendations_allowed boolean NOT NULL DEFAULT false CHECK (NOT recommendations_allowed),
    decision_ready boolean NOT NULL DEFAULT false CHECK (NOT decision_ready),
    failure_code text,
    failure_reason text,
    CHECK ((state = 'BUILDING' AND completed_at IS NULL) OR
           (state <> 'BUILDING' AND completed_at IS NOT NULL))
);

CREATE INDEX capture_cycles_completed_idx ON capture_cycles (completed_at DESC)
    WHERE state IN ('MOCK_ONLY', 'CAPTURED');

CREATE TABLE capture_sources (
    run_id text NOT NULL REFERENCES capture_cycles(run_id),
    source_name text NOT NULL,
    provider_name text NOT NULL,
    account_ref text NOT NULL DEFAULT '',
    required boolean NOT NULL,
    checkpoint text NOT NULL DEFAULT '',
    page_count bigint NOT NULL DEFAULT 0 CHECK (page_count >= 0),
    state text NOT NULL DEFAULT 'BUILDING' CHECK (state IN ('BUILDING', 'COMPLETE')),
    completed_at timestamptz,
    PRIMARY KEY (run_id, source_name, provider_name, account_ref),
    CHECK ((state = 'COMPLETE') = (completed_at IS NOT NULL))
);

CREATE TABLE raw_pages (
    page_id text PRIMARY KEY,
    run_id text NOT NULL,
    source_name text NOT NULL,
    provider_name text NOT NULL,
    account_ref text NOT NULL DEFAULT '',
    request_key text NOT NULL,
    cursor_before text NOT NULL,
    cursor_after text NOT NULL,
    schema_version text NOT NULL,
    payload bytea NOT NULL,
    payload_sha256 char(64) NOT NULL CHECK (payload_sha256 ~ '^[0-9a-f]{64}$'),
    observed_at timestamptz,
    published_at timestamptz,
    retrieved_at timestamptz NOT NULL,
    ends_source boolean NOT NULL DEFAULT false,
    is_synthetic boolean NOT NULL DEFAULT true,
    FOREIGN KEY (run_id, source_name, provider_name, account_ref)
        REFERENCES capture_sources(run_id, source_name, provider_name, account_ref),
    UNIQUE (page_id, run_id, source_name, provider_name, account_ref),
    UNIQUE (run_id, source_name, provider_name, account_ref, request_key, cursor_before)
);

CREATE INDEX raw_pages_run_idx ON raw_pages (run_id, source_name, account_ref, retrieved_at);

CREATE TABLE canonical_facts (
    fact_id char(64) PRIMARY KEY CHECK (fact_id ~ '^[0-9a-f]{64}$'),
    run_id text NOT NULL,
    page_id text NOT NULL,
    source_name text NOT NULL,
    provider_name text NOT NULL,
    account_ref text NOT NULL DEFAULT '',
    kind text NOT NULL CHECK (kind IN (
        'instrument', 'identifier', 'bond_terms', 'bond_event', 'issuer',
        'risk_group', 'issuer_group_membership', 'guarantor', 'price',
        'calendar', 'account', 'cash', 'operation', 'position', 'pending_order'
    )),
    entity_key text NOT NULL,
    identifier_type text,
    identifier_value text,
    mapped_instrument_key text,
    version text NOT NULL,
    effective_from timestamptz NOT NULL,
    effective_to timestamptz,
    observed_at timestamptz NOT NULL,
    published_at timestamptz NOT NULL,
    retrieved_at timestamptz NOT NULL,
    payload bytea NOT NULL,
    payload_sha256 char(64) NOT NULL CHECK (payload_sha256 ~ '^[0-9a-f]{64}$'),
    is_synthetic boolean NOT NULL DEFAULT true,
    FOREIGN KEY (page_id, run_id, source_name, provider_name, account_ref)
        REFERENCES raw_pages(page_id, run_id, source_name, provider_name, account_ref),
    CHECK (effective_to IS NULL OR effective_to > effective_from),
    CHECK (published_at <= retrieved_at),
    CHECK (observed_at <= retrieved_at),
    CHECK ((kind = 'identifier') =
        (identifier_type IS NOT NULL AND identifier_value IS NOT NULL AND mapped_instrument_key IS NOT NULL))
);

CREATE INDEX canonical_facts_as_known_idx ON canonical_facts
    (kind, entity_key, account_ref, provider_name, source_name, published_at DESC, retrieved_at DESC);
CREATE INDEX canonical_facts_run_idx ON canonical_facts (run_id, page_id);
CREATE INDEX canonical_identifier_lookup_idx ON canonical_facts
    (identifier_type, identifier_value, effective_from, published_at DESC)
    WHERE kind = 'identifier';

-- Corrections are new facts; raw evidence and prior facts cannot be rewritten.
CREATE FUNCTION reject_ingestion_fact_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME;
END;
$$;

CREATE TRIGGER raw_pages_append_only BEFORE UPDATE OR DELETE ON raw_pages
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();
CREATE TRIGGER canonical_facts_append_only BEFORE UPDATE OR DELETE ON canonical_facts
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

CREATE FUNCTION protect_capture_manifest() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF ROW(NEW.run_id, NEW.as_of, NEW.started_at, NEW.mode, NEW.input_snapshot,
           NEW.input_sha256, NEW.engine_version, NEW.config_sha256,
           NEW.recommendations_allowed, NEW.decision_ready)
       IS DISTINCT FROM
       ROW(OLD.run_id, OLD.as_of, OLD.started_at, OLD.mode, OLD.input_snapshot,
           OLD.input_sha256, OLD.engine_version, OLD.config_sha256,
           OLD.recommendations_allowed, OLD.decision_ready) THEN
        RAISE EXCEPTION 'capture manifest is immutable';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER capture_manifest_immutable BEFORE UPDATE ON capture_cycles
    FOR EACH ROW EXECUTE FUNCTION protect_capture_manifest();

INSERT INTO schema_migrations (version) VALUES (2);
COMMIT;
