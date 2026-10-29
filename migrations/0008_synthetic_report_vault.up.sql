BEGIN;

CREATE TABLE synthetic_report_vault (
    artifact_id text PRIMARY KEY CHECK (artifact_id ~ '^m7d-[0-9]+$'),
    parent_run_id text NOT NULL UNIQUE REFERENCES synthetic_workflow_archives(run_id),
    schema_version integer NOT NULL CHECK (schema_version = 1),
    key_id text NOT NULL CHECK (length(key_id) BETWEEN 1 AND 64),
    header_bytes bytea NOT NULL CHECK (octet_length(header_bytes) BETWEEN 1 AND 4096),
    header_sha256 char(64) NOT NULL CHECK (header_sha256 ~ '^[0-9a-f]{64}$'),
    sealed_bytes bytea NOT NULL CHECK (octet_length(sealed_bytes) BETWEEN 29 AND 65536),
    sealed_sha256 char(64) NOT NULL CHECK (sealed_sha256 ~ '^[0-9a-f]{64}$'),
    archived_at timestamptz NOT NULL,
    synthetic boolean NOT NULL CHECK (synthetic)
);

CREATE TRIGGER synthetic_report_vault_append_only BEFORE UPDATE OR DELETE ON synthetic_report_vault
    FOR EACH ROW EXECUTE FUNCTION reject_ingestion_fact_mutation();

INSERT INTO schema_migrations (version) VALUES (8);
COMMIT;
