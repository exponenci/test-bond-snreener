# M1 synthetic capture

M1 persists synthetic, provider-shaped pages and canonical facts in PostgreSQL. It does not connect to T-Investments, reconcile a portfolio, analyze bonds, or enable recommendations. The synthetic account and instrument identifiers are fixtures, not market facts.

## Local operation

Apply `migrations/0001_foundation.up.sql` and `migrations/0002_ingestion.up.sql` in order to a fresh PostgreSQL database. Migrations fail on an incompatible or already-applied schema. Docker is not required.

Set `BOND_SCREENER_DB_DSN` in the process environment; do not put credentials in configuration or logs. Then use:

```sh
bondctl run -config configs/ingestion.example.json
bondctl capture-status -config configs/ingestion.example.json -json
bondctl capture-replay -config configs/ingestion.example.json
bondctl serve -config configs/ingestion.example.json
```

`run` and server startup capture the same fixture through the same workflow; server mode repeats daily at the configured Moscow time. `capture-status` reports the latest attempt, the last complete capture, source progress, and whether that last capture is older than 24 hours. The browser shows capture state and exposes `/api/capture`. `capture-resume` continues the latest `BUILDING` cycle from its persisted per-source cursor after an interruption. A failed cycle remains visible; it does not replace the last complete capture. Stop the server with Ctrl+C. Set `ingestion_backend` to `file` or omit it to use the M0 status-only scaffold.

The migration stores exact response bytes, their SHA-256, provider/resource/account/request/cursor metadata, immutable canonical facts, and raw-page lineage. A page, its facts, and its provider-specific checkpoint commit together. Every fact has effective, observed, publication, and retrieval times. Point-in-time reads require completed captures and exclude later publication, retrieval, observation, or correction. Repeated identical facts collapse to one point-in-time result; conflicting same-time payloads remain visible. Unknown publication time is rejected by this mock normalizer. Identifier mappings have explicit validity intervals; conflicting mappings are reported as ambiguous.

The capture manifest contains a versioned allowlist of non-secret inputs and account count. Account references remain internal to the database; public status and logs contain only counts and source categories. All stored payloads in M1 are synthetic. Do not route a live broker response into this storage path: encryption, retention, source terms, and live capability verification are outstanding. Raw pages and facts are append-only. Status tables alone are mutable for checkpoints and lifecycle transitions.

`MOCK_ONLY` means the required source pages were captured. It never means decision-ready: ledger reconstruction, cash/position reconciliation, instrument coverage, quote freshness, and eligibility checks arrive in later milestones. Both decision-ready and recommendations-allowed remain false. The 24-hour stale flag measures the age of the completed *cycle*, not source-level quote freshness; source-specific thresholds follow in screening.

## Tests and diagnosis

Run `go fmt ./...`, `go vet ./...`, and `go test ./...`. PostgreSQL integration tests in `internal/store` are opt-in with `BOND_TEST_DATABASE_URL`; they create a dedicated temporary schema, apply both migrations, and check lifecycle, replay, append-only facts, identifier validity, temporal leakage, repeated captures, and account/provider collisions. Use a disposable test database with schema-create rights. No container runtime is needed. The integration suite has not yet run in this environment because the sandbox blocked local PostgreSQL writes and the scoped approval attempt did not complete. This remains an open verification gate.

Structured logs include run ID, source counts, and fixed failure codes. They intentionally omit account references, broker tokens, and provider payloads. Inspect `capture-status` and the database capture/source rows for failed or partial cycles. If capture is unavailable, keep the last complete snapshot for diagnosis and leave recommendations disabled. Disable PostgreSQL capture by reverting `ingestion_backend` to `file`; this does not delete stored evidence.

Live account/operation history, provider quotas and terms, executable-price semantics, five cross-source mappings, and real reconciliation remain open in `docs/provider-capabilities.md`. Mock success cannot close those gates.
