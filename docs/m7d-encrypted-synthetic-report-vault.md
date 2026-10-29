# M7d: encrypted synthetic report-fixture vault

This is a bounded encryption and linked-restore exercise, not a real brokerage-report importer. Only the exact compile-time, invented M7b statement/opening CSV pair is accepted. The PostgreSQL vault is separate from the six-stage run archive. Legacy v2 packages still store that invented CSV pair in plaintext (and their private readback staging may do so); new M7e v3 packages omit it. Derived stage and capture data remain plaintext synthetic detail, so neither version provides end-to-end owner-report confidentiality or authorizes real owner reports. Portfolio reconciliation remains unresolved and recommendations/orders remain disabled.

## Operator workflow

Use the PostgreSQL mock configuration and a completed synthetic `bondctl analyze` run. Supply a fresh 32-byte mock key as 64 hex characters through `BOND_MOCK_VAULT_KEY_HEX` in the process environment; do not put it in config, command arguments, shell history, logs, or backups. The following commands require `-synthetic-fixture` and reject `-statement-file` and `-opening-file`:

```text
bondctl report-vault-create -config configs/ingestion.example.json -synthetic-fixture -run-id <synthetic-run-id> -json
bondctl report-vault-status -config configs/ingestion.example.json -synthetic-fixture -artifact-id m7d-<synthetic-run-id> -json
bondctl report-vault-preview -config configs/ingestion.example.json -synthetic-fixture -artifact-id m7d-<synthetic-run-id> -json
bondctl report-vault-export -config configs/ingestion.example.json -synthetic-fixture -artifact-id m7d-<synthetic-run-id> -backup-file <new-private-path>
bondctl report-vault-restore-check -config configs/ingestion.example.json -synthetic-fixture -backup-file <private-path> -json
```

The export file is create-only with mode `0600` and contains ciphertext and authenticated metadata, not CSV. `restore-check` authenticates and verifies an export **without inserting a vault artifact row**; opening the database may still apply verified schema migration 0008. The library's linked restore path was tested into a fresh schema only after the parent M7c run was independently restored and verified; an encrypted export alone cannot recover a lost database. Create-only uniqueness permits one artifact per parent run and forbids overwrite, including same-schema restore. There is no arbitrary report-file upload or browser write/decrypt endpoint. `/report-vault?artifact_id=...` and `/api/report-vault?artifact_id=...` expose metadata and integrity state only; metadata checks cannot attest the GCM tag until an authorized in-memory preview uses the key. Any unavailable/corrupt artifact fails closed.

`api/v1/synthetic_report_vault.proto` documents the versioned metadata/preview shape only; no Go API code is generated from it, and it contains no plaintext CSV or account-content fields.

For an immediate disable path, omit the mock key and do not invoke vault commands. Stop `bondctl serve` to disable the browser and scheduled analysis; the browser has no vault mutation path. PostgreSQL account access must be separately revoked by the operator if database writes must stop. This is not a persisted PG pause switch.

## Provenance and cryptography

Migration 0008 creates an append-only synthetic vault table with a 64 KiB sealed-payload cap. Fresh schemas apply 0001–0008; a previously attested v7 schema upgrades only after exact migration-checksum and catalog-shape verification. Untracked, partial, or drifted schemas are rejected. Migration and row hashes detect accidental drift, not a malicious database administrator.

The payload is encrypted in memory with Go's standard-library AES-256-GCM random-nonce AEAD. Each encryption embeds a fresh 96-bit nonce and authenticates canonical header bytes as associated data. That header binds artifact and parent run IDs, parent result/package/capture hashes and as-of, exact fixture source/version/retrieval time and CSV hashes/lengths, vault archive time, schema version, algorithm, and key ID. The plaintext is verified against the exact fixture after authentication, then parsed/reconciled only in memory. The GCM key must not exceed Go's 2^32-encryption-per-key limit. The static mock key ID is not a key-management system.

`archived_at` is the later vault-copy time; it is distinct from the fixture's `retrieved_at` and the parent run's `as_of`. A vault preview explicitly reports `historical_replay=false` and `decision_ready=false`: this copy cannot retroactively become a run input, alter a stage hash, fill unknown basis, override broker events, or promote the proposal. The frozen parent package is the actual synthetic run input. M7e v3 parents use a checked descriptor and in-memory exact-fixture rehydration; verified v2 parents retain their original package and result hashes.

Wrong keys, altered tags/ciphertext, metadata swaps, invalid schema/export versions, missing parents, and duplicate writes fail closed. A previously valid old database snapshot or encrypted export can be replayed into a fresh database without being cryptographically recognized as stale; detecting that requires an external trusted monotonic anchor. The version-regression test rejects unsupported envelopes, **not** genuine snapshot rollback.

## Remaining gates

The 64 KiB cap and one-artifact-per-run rule are deliberately narrow; M2's much larger CSV adapters are not enabled here. There is no production key custody or rotation protocol, old-key retrieval policy, artifact retention/deletion schedule, full PostgreSQL backup/restore, privacy review, or assurance that environment secrets are protected from host/process administrators. Losing the key makes the ciphertext unrecoverable. Do not submit real owner statements or assume encrypted vault export replaces a PostgreSQL backup. M7e removes raw invented CSV from new run packages, but before real report ingestion, define versioned provider/owner formats and reconciliation rules, encrypt or exclude all derived account/capture persistence, establish key custody and legacy-v2 retention controls, and complete privacy, retention, and restore reviews.

Native no-Docker verification with a fresh test PostgreSQL schema: `BOND_TEST_DATABASE_URL=<test-dsn> go test ./migrations ./internal/workflow ./cmd/bondctl ./internal/web`, then `go test -race ./...`, `go vet ./...`, `gofmt -l` and `git diff --check`. The integration suite covers v7→v8 upgrade, wrong key, tamper, swap, nonce separation, duplicate rejection, encrypted export, and linked restore into a fresh schema.
