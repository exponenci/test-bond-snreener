# M4 issuer dossier and credit-evidence operation

M4 adds a read-only, **synthetic** issuer dossier to the native Go CLI and loopback browser. It is a partial implementation of the issuer-research milestone, not a live issuer-research pass or a trade approval. The fixture has hypothetical issuer names, financial amounts, rating withdrawal, and a deliberate conflicting debt value. None describes a real issuer or market event.

## User-visible behavior and acceptance

- `bondctl issuers` enumerates every captured issuer and instruments with no mapped issuer. `bondctl issuer dossier -issuer-ref issuer-corp-1 -json` displays a dated dossier. The browser exposes `/issuers`, `/issuer?ref=issuer-corp-1`, matching JSON, and a checksum-verified local source-text viewer. The issuer list includes held and captured candidate issuers, but neither list is verified complete against live accounts or market coverage.
- Legal issuer, economic-group, guarantor, and instrument relationships remain distinct. Captured `HUMAN_REVIEWED` flags are not trusted without visible, dated, evidence-backed approval history. A review's synthetic/live provenance must match every cited artifact. Synthetic mapping reviews are labeled synthetic and cannot certify credit support.
- Every financial ratio names period, accounting standard, currency, source claims, units, state, and definition. Money inputs are integer RUB kopecks. Missing/contradictory/unverified facts remain undefined. A stock/flow ratio requires a full annual flow; flow/flow ratios require matching intervals. `DEBT_DUE_12M` and `DEBT_DUE_24M` are cumulative 0–12 and 0–24 month obligations as of the reporting-period end; 24 months includes the first 12 months. Inconsistent cumulative buckets block both ratios. These are not a complete maturity schedule.
- Material rating, payment, covenant, and disclosure claims show verification state and source location. Payment/covenant claims for the same event identity and effective time conflict even across sources; different rating agencies remain distinct observations. A rating withdrawal is not carried forward as a current rating. No event claim triggers an unconditional order.
- Coverage distinguishes unmapped legal identity, no checksum-retrievable evidence, source disabled by rights, and stale or contradictory financials. Metadata alone is not retrievable evidence. The market stress engine has configurable spread widening, falling-price breadth, and price/volume checks, but the current fixture lacks a historical cross-issue series, so its state is `INSUFFICIENT_HISTORY` with no triggered alert.
- The browser's retry-plan endpoint and CLI `bondctl issuer retry-plan -issuer-ref ... -source ...` are previews only. They neither fetch a source nor change a mapping. The append-only review contract and migration exist, but a durable authenticated manual correction/retry job workflow remains open.

## Local use

Use the existing native PostgreSQL setup and apply `migrations/0001_foundation.up.sql` through `0005_research_evidence.up.sql` in order, once each, to a compatible database. In the `postgres` mock capture mode, run:

```sh
go run ./cmd/bondctl run -config configs/ingestion.example.json
go run ./cmd/bondctl issuers -config configs/ingestion.example.json -json
go run ./cmd/bondctl issuer dossier -config configs/ingestion.example.json -issuer-ref issuer-corp-1 -json
go run ./cmd/bondctl issuer source -config configs/ingestion.example.json -issuer-ref issuer-corp-1 -artifact-id m4-synth-corp-report-1
go run ./cmd/bondctl issuer retry-plan -config configs/ingestion.example.json -issuer-ref issuer-corp-1 -source official-disclosure
go run ./cmd/bondctl serve -config configs/ingestion.example.json
```

The server logs only run ID, issuer count, coverage-state counts, and disabled recommendation state. It does not log document bytes, broker tokens, or account identifiers. Stop the server with Ctrl+C. To disable the synthetic dossier path, use the default file-store scaffold without PostgreSQL; `/issuers` then reports it unavailable. Do not expose the loopback browser remotely without a separate access design.

`run` performs the existing synthetic capture and portfolio analysis and computes issuer coverage for that capture. Dossier reads pin the selected capture as-of time and selected fact hash; they exclude later publications, retrievals, reviews, and future-effective facts. The evidence-input hash includes capture as-of, selected facts, evidence snapshot, available source-byte IDs, engine version, statement-age policy, and market-observation config. Captured facts and M4 fixture bytes are separate synthetic inputs; the fixture version is code-bound, not a live research collector. A source viewer opens only synthetic `text/plain` bytes whose SHA-256 matches the recorded artifact.

## Acquisition and gates

See [M4 acquisition boundary](m4-acquisition.md) for the common API/feed, direct-document, and web-discovery contract and bounded rights-gated HTTPS direct download. The direct adapter returns `FETCHED_UNPERSISTED` bytes, which cannot enter a dossier as evidence. A human must verify publication/issuer identity and access, retention, automation, and redistribution rights; encrypted immutable storage and claim review must be implemented before live use. API/feed and broad web discovery remain mock-only. There is no bypass of authentication, CAPTCHAs, robots restrictions, or source terms.

The accepted RFC's end-to-end no-issuer-API web-agent research path, complete issuer financials, cross-issue and rating/peer market history, persistent artifact reader/writer, durable correction/retry workflow, and real-account/issuer coverage are **not yet met**. Missing live credentials are not the only gate. M5 may consume the type boundaries and synthetic scorecards for tests, but must continue to abstain from live proposals when issuer evidence is incomplete. Native PostgreSQL integration tests could not run in this sandbox; Go unit, vet, and race checks are the available verification.
