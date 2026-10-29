BEGIN;

CREATE TABLE research_artifacts (
    artifact_id text PRIMARY KEY,
    issuer_ref text NOT NULL,
    source_name text NOT NULL,
    source_url text NOT NULL,
    redirect_chain jsonb NOT NULL,
    access_method text NOT NULL CHECK (access_method IN ('API_FEED', 'DIRECT_DOCUMENT', 'WEB_DISCOVERY')),
    media_type text NOT NULL,
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    storage_ref text NOT NULL,
    published_at timestamptz NOT NULL,
    effective_from timestamptz NOT NULL,
    effective_to timestamptz,
    retrieved_at timestamptz NOT NULL,
    retrieval_status text NOT NULL,
    is_synthetic boolean NOT NULL,
    CHECK (effective_to IS NULL OR effective_to > effective_from),
    CHECK (published_at <= retrieved_at),
    CHECK (source_url ~ '^https://[^/]+' OR (is_synthetic AND source_url ~ '^fixture://[^/]+')),
    UNIQUE (artifact_id, issuer_ref, is_synthetic)
);
CREATE INDEX research_artifacts_as_known_idx ON research_artifacts
    (issuer_ref, published_at, retrieved_at, effective_from, effective_to);

CREATE TABLE research_claims (
    claim_id text PRIMARY KEY,
    artifact_id text NOT NULL,
    issuer_ref text NOT NULL,
    claim_kind text NOT NULL,
    reporting_period text NOT NULL DEFAULT '',
    value_text text NOT NULL,
    unit text NOT NULL DEFAULT '',
    source_location text NOT NULL,
    extraction_method text NOT NULL,
    verification_status text NOT NULL,
    published_at timestamptz NOT NULL,
    effective_from timestamptz NOT NULL,
    effective_to timestamptz,
    retrieved_at timestamptz NOT NULL,
    is_synthetic boolean NOT NULL,
    CHECK (effective_to IS NULL OR effective_to > effective_from),
    CHECK (published_at <= retrieved_at),
    FOREIGN KEY (artifact_id, issuer_ref, is_synthetic)
        REFERENCES research_artifacts(artifact_id, issuer_ref, is_synthetic)
);
CREATE INDEX research_claims_as_known_idx ON research_claims
    (issuer_ref, claim_kind, published_at, retrieved_at, effective_from, effective_to);

CREATE FUNCTION validate_research_claim_lineage() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE source_published timestamptz;
DECLARE source_retrieved timestamptz;
BEGIN
    SELECT published_at, retrieved_at INTO source_published, source_retrieved
    FROM research_artifacts WHERE artifact_id = NEW.artifact_id;
    IF NOT FOUND OR NEW.published_at < source_published OR NEW.retrieved_at < source_retrieved THEN
        RAISE EXCEPTION 'claim cannot precede source evidence';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER research_claim_lineage BEFORE INSERT ON research_claims
    FOR EACH ROW EXECUTE FUNCTION validate_research_claim_lineage();

CREATE TABLE research_retrieval_failures (
    failure_id text PRIMARY KEY,
    issuer_ref text NOT NULL,
    source_name text NOT NULL DEFAULT '',
    source_url text NOT NULL DEFAULT '',
    access_method text NOT NULL CHECK (access_method IN ('API_FEED', 'DIRECT_DOCUMENT', 'WEB_DISCOVERY')),
    reason_code text NOT NULL,
    detail text NOT NULL DEFAULT '',
    attempted_at timestamptz NOT NULL,
    is_synthetic boolean NOT NULL
);
CREATE INDEX research_failures_as_known_idx ON research_retrieval_failures
    (issuer_ref, attempted_at);

CREATE TABLE research_mapping_reviews (
    review_id text PRIMARY KEY,
    issuer_ref text NOT NULL,
    target_ref text NOT NULL,
    relation text NOT NULL CHECK (relation IN ('GROUP', 'GUARANTOR', 'ISSUE')),
    decision text NOT NULL CHECK (decision IN ('APPROVE', 'REJECT')),
    evidence_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
    reviewed_at timestamptz NOT NULL,
    effective_from timestamptz NOT NULL,
    effective_to timestamptz,
    is_synthetic boolean NOT NULL,
    CHECK (effective_to IS NULL OR effective_to > effective_from)
);
CREATE INDEX research_mapping_reviews_as_known_idx ON research_mapping_reviews
    (issuer_ref, relation, reviewed_at, effective_from, effective_to);

CREATE TRIGGER research_artifacts_append_only BEFORE UPDATE OR DELETE ON research_artifacts
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();
CREATE TRIGGER research_claims_append_only BEFORE UPDATE OR DELETE ON research_claims
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();
CREATE TRIGGER research_failures_append_only BEFORE UPDATE OR DELETE ON research_retrieval_failures
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();
CREATE TRIGGER research_mapping_reviews_append_only BEFORE UPDATE OR DELETE ON research_mapping_reviews
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

INSERT INTO schema_migrations (version) VALUES (5);
COMMIT;
