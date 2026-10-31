# RFC 0002: Architecture and Data

- Status: Accepted
- Date: 2026-10-16

## Decision

Begin as a Go modular monolith backed by PostgreSQL. Use asynchronous jobs inside the same deployable application for collection and analysis. Run a once-per-day full analysis and expose a single on-demand CLI/browser action that starts the same versioned workflow. Prevent overlapping runs for the same owner and preserve prior completed snapshots when a run fails. Split services only when ownership, reliability, or measured workload requires it. Define external and durable internal contracts with Protocol Buffers. Local development and operation must work without Docker or Docker Compose; container packaging may be added for another host.

## Modules

| Module | Responsibility |
|---|---|
| Connectors | T-Investments, exchange/reference data, CBR curves/rates, ratings, disclosure feeds, web research, and documents |
| Raw store | Immutable responses with provider, request, retrieval time, checksum, and schema version |
| Canonical store | Point-in-time instruments, cash flows, prices, accounts, operations, issuers, and evidence |
| Analytics | Ledger, pricing, yield, duration, spread, scenarios, risk, and attribution |
| Policy | Eligibility, freshness, concentration, liquidity, risk budget, and approval gates |
| Research | Issuer evidence extraction, scorecards, contradiction detection, and AI memos |
| Decisions | Candidate ranking, portfolio proposals, recommendation history, and outcomes |
| Delivery | Browser application as the primary interface; CLI for diagnostics, batch work, and reproducible operations |

## Canonical records

Every temporal record has `observed_at`, `effective_from`, optional `effective_to`, `retrieved_at`, source, and quality state. Bitemporal storage is required where later corrections could otherwise leak into a backtest.

Core entities are account, instrument, bond terms, cash-flow event, quote/order-book snapshot, trading calendar, operation, tax lot, position snapshot, pending order, legal issuer, risk group, guarantor, rating event, financial statement, disclosure, evidence item, analytics snapshot, policy result, recommendation, approval, proposed order, execution, and outcome attribution.

Effective-dated facts such as ratings, group membership, offers, calls, and financial statements use child/event records. They are not overwritten scalar columns or date arrays on the current instrument row. Cash-flow identity permits multiple event components on the same date and includes source/version; `(instrument, payment_date)` is not a sufficient key.

Identifiers are provider-independent internally. Store FIGI, instrument UID, ISIN, registration number, ticker/class code, and issuer identifiers as mappings with validity ranges. Never join solely by display name. Human-reviewed mappings resolve issuer groups and guarantors; all mapping changes are audited.

Prices record clean/dirty convention, accrued coupon, side (`bid`, `ask`, `last`, `close`), quantity/depth, currency, lot size, timestamp, and source. A valuation and a tradable decision may use different price policies; both must be declared.

## Portfolio ledger and reconciliation

Operations are the accounting source of truth. Position snapshots from the broker are reconciliation evidence. Rebuild quantity, invested cash, received coupons, amortization, fees, and realized P&L from operations, then compare with broker positions and cash. Import all available historical operations for each configured ordinary brokerage account with stable event identity, pagination/checkpoints, and source lineage. Where broker history is incomplete, support an owner-supplied historical report or export behind a versioned import adapter; preserve the original file and a reconciliation trail. A report does not silently fill unknown cost basis or override conflicting broker events. Keep account-level and consolidated views, without double-counting transfers between owned accounts.

A snapshot is decision-ready only when:

- all configured accounts completed for the same logical cycle;
- positions and cash reconcile within declared tolerances;
- pending orders and blocked quantities are included;
- instrument terms cover every held or candidate bond;
- timestamps satisfy the configured freshness policy.

Differences create a visible incident and block affected recommendations. Corrections append records; they do not rewrite raw history.

The owner has confirmed that only ordinary brokerage accounts belonging to the same tax person are in the current investment-portfolio scope. This fixes the account *type* and tax-person boundary, not the exact open/closed roster or an opening basis. The owner's expectation that a future read-only token can retrieve history since November 2025 is a capability hypothesis. Earliest available operations, closed-account coverage, transfers, basis and completeness must be observed and reconciled against broker reports or other dated opening evidence before a live ledger can be decision-ready. External work/bank funds are outside portfolio NAV, while uncommitted brokerage cash remains part of the account reconciliation.

The fixed-rate accounting baseline pins one completed capture run and hashes its selected canonical fact IDs. Synthetic owner-report previews add exact-file hashes and retrieval time. A later report cannot become evidence available at the earlier capture time. Persisted synthetic portfolio analyses are append-only; live owner-report bytes require an encrypted retention design before ingestion.

## Provider spike: Phase 0

Before relying on a live capability, verify it against current official provider documentation and a read-only account or permitted test source:

1. account, portfolio, position, operation, pending-order, instrument, coupon, offer, amortization, quote, order-book, trading-status, and qualification coverage;
2. pagination, rate limits, history limits, identifiers, units, clean/dirty prices, and timestamp semantics;
3. which data requires another licensed source, especially full MOEX universe history, issuer financials, ratings, corporate actions, and reliable historical order books;
4. terms for storing, deriving, and redistributing data in a multi-user product.

Record the result in `docs/provider-capabilities.md` and amend this RFC if it changes architecture or data contracts. Until credentials and a real account are supplied, use explicitly labeled synthetic fixtures for implementation and tests. Mock success is not provider proof, account reconciliation, market coverage, tax validation, or permission to make a live recommendation. Connector capability gaps must not be papered over with scraping or inferred values.

Issuer research does not depend on issuer-provided APIs. All acquisition methods implement a common contract returning a source locator, retrieval status, publication/effective times when known, content checksum, media type, access method, and immutable artifact reference. Implementations may use an official API/feed, direct permitted download, or a web agent that searches and navigates public pages. Browser automation is a fallback for discovery and retrieval, not a license to bypass authentication, access controls, robots policy, or redistribution terms.

## Reliability and security

Collectors are idempotent and resumable. Provider requests use bounded retries with jitter, rate limiting, checkpoints, and dead-letter records. Analytics consume completed immutable snapshots, never partially updated tables.

Broker tokens use least privilege and a secret manager. Encrypt sensitive data in transit and at rest, redact logs, rotate credentials, and audit secret access. Separate user/account data by tenant before public sharing. Backups need tested restoration, explicit retention, and deletion workflows.

Each run retains an immutable, versioned allowlist of non-secret input and configuration values alongside their hashes. Replay uses this snapshot; credentials and account identifiers are excluded. Migration application must fail on an existing or incompatible schema instead of silently marking a version applied.

## M7b native synthetic run-package contract (2026-10-29)

The no-PostgreSQL mock workflow writes a versioned local run package before publishing a completed run. It binds the complete capture, portfolio, screen, issuer index, proposal preview, and memo-result JSON to stage SHA-256s, a package SHA-256, and a manifest SHA-256. The package freezes an analytical configuration allowlist (mock mode, backend, timezone, horizon, basis-point assumptions, and budgets); state path, listening address, schedule, credentials, and owner identifiers are excluded. A run-ID readback loads frozen bytes only. Replay may recompute deterministic stages from the archived capture and config after checking that the caller's analytical assumptions have not drifted. A changed current configuration cannot silently rescreen an old run.

Each completed file archive also has a create-only per-run publication marker. The marker is the commit point after the archive and status pointers are written: an interrupted run without it is never restored as completed, even after later cycles. The reader may recover an earlier marked completion while exposing the interrupted latest run as an integrity incident. Backup and restore must retain the marker alongside the archive; this local protocol is not a production power-loss durability claim.

One compile-time, explicitly hypothetical two-account operations/opening CSV pair is the only report input accepted by this native workflow. Its bytes, fixture version, hash, and retrieval time are frozen. The later-retrieved report is not applied to an earlier decision time. Account B deliberately conflicts with captured cash, so portfolio and downstream policy remain unreconciled and abstaining. Real owner reports remain limited to the separate transient preview until encrypted retention and privacy controls exist; there is no report-path configuration or CLI upload into this archive.

The M7b package is a new synthetic file contract, not a PostgreSQL or protobuf migration. Earlier M7 v1 mock archives have no stage payloads or frozen configuration and cannot be promoted to v2 by relabeling. The new reader returns `LEGACY_ARCHIVE_UNSUPPORTED`; the operator must retain the older binary and files for historical inspection, or start a fresh, clearly new synthetic analysis at a **new state path**. Reusing an M7 state path can block restore/readback; deleting old files is not a migration. SHA-256 catches accidental changes and supports reproducibility; it is not a signature or production-grade encrypted backup.

## M5c optional linked artifact (2026-10-29)

The native synthetic run package remains the same six-stage M7b v2 contract. A separate create-only, versioned hypothetical decision artifact may link to a verified parent run through its published manifest, package, configuration, and capture hashes. The link is audit context only: the artifact's invented portfolio, quotes, deposit and issuer note are independent of the owner's captured accounts. Pinned readback verifies the parent and stored artifact without current-configuration substitution; explicit replay checks configuration compatibility and recomputes. The versioned reader remains code-contract-bound: a later incompatible binary needs its prior reader or an explicit migration. The optional artifact cannot amend any owner stage, status pointer, recommendation or order state. Missing or corrupt optional artifacts do not invalidate a completed parent run. No PostgreSQL or protobuf migration is implied. See the M5c operator guide.

## M1b offline provider contract probe (2026-10-29)

An isolated `internal/connectors/tinvest` module checks four documented T-Invest REST shapes against synthetic loopback HTTP responses: account roster, positions/cash, active orders, and cursor-paginated operations. It is not registered with the M1/M7 collectors, CLI, browser, configuration, or owner pipeline; no token, public endpoint, provider payload persistence, or order method is available. Construction requires explicit opt-in, a numeric loopback HTTP address, no proxy, and no redirects. The v1 canonical probe keeps exact source currency and kopecks, blocked and available security **pieces**, requested/executed order **lots**, mutable operation IDs, cancelled/progress states, raw response bytes in memory, request/response hashes, and retrieval lineage. Operation date is an effective/event time, not publication time. Undated positions and cash have retrieval-only time quality. A multi-account sequence is not an atomic portfolio snapshot.

The probe is always `DecisionReady=false` and fails closed on inconsistent account identity, incomplete pagination, sub-kopeck or overflowing MoneyValue, stale pages, unsupported derivatives, and malformed required fields. Its strict proto-JSON fixture subset requires explicit zero fields and empty arrays; real gateway compatibility, including omission of default protobuf JSON values, is **not** verified. A live adapter needs a separately reviewed presence/default contract, encrypted raw storage, history correction model, all-account reconciliation, source freshness and licensing, and bond/market/reference normalization. Adding a token or swapping the base URL is not a valid promotion. There is no migration or owner recommendation behavior change. See [M1b contract notes](../m1b-provider-contracts.md).

## M1c offline bond and market contract probe (2026-10-29)

The M1b loopback-only probe additionally recognizes seven documented read-only REST method shapes for BASE/ALL bond lists, one selected BondBy UID, dated coupon/bond-event/accrual observations, unary order book, and trading status. Its new v1 `BondMarketSnapshot` is a separate in-memory canonical contract with raw-page hashes and retrieval/effective lineage. It is not joined to an owner account, M7 run, CLI, browser, configuration, or live provider. BASE membership is a provider API baseline, not owner eligibility or complete MOEX coverage. The selected UID and event window are a bounded fixture probe, not a whole-universe collector.

Bond quote Quotation is a percent of current nominal per piece; book quantities are lots. Exact clean money is `quote_nanos × current_nominal_kopecks / 100_000_000_000`; a fractional kopeck is visibly unpriced. Dirty money adds same-currency BondBy accrued coupon only after a same-UTC-date accrual observation agrees in value and nominal. This check does not synchronize BondBy, accrual, and exchange book times, so even displayed prices are indicative and never decision-ready. Missing/stale observations, non-RUB without FX, unverified nominal history, offers, amortization, indexation, unsupported terms, trading status, or depth block a usable decision price. Coupons and bond events remain dated provider observations, never confirmed paid cash flows or validated yield-to-worst inputs. No unary REST book consistency flag or publication timestamp is invented. See [M1c contract notes](../m1c-bond-market-contracts.md).

This isolated module adds no migration/protobuf change, owner recommendation, order capability, token path, or promotion of M1b's strict fixture JSON subset. Live interoperability, full inventory/pagination limits, historical corrections, MOEX/CBR cross-checks, account eligibility and source rights require a later reviewed milestone.

## M1d offline reference contract probe (2026-10-29)

An isolated `internal/connectors/reference` package adds a versioned in-memory **synthetic** MOEX ISS listing-page fixture contract and a typed CBR zero-curve table-transcription contract. The MOEX loopback GET checks bounded `start` pagination, stable table metadata/columns, composite `BOARDID+SECID` and exact ISIN consistency; it does not establish actual listing coverage, T-Invest UID mapping, owner eligibility, default/delist history, market prices, or live endpoint compatibility. The CBR fixture retains a dated 12-tenor percent-per-annum row as exact integer basis points, retrieval time, raw transcription checksum and unresolved same-date revisions. It is not a SOAP/HTML adapter; neither source has a verified per-row publication time here. Both outputs are always `DecisionReady=false` and stay disconnected from the owner pipeline and broker actions.

MOEX's current ISS notice requires an agreement for profit-related use; accessible or delayed pages do not confer decision-use or redistribution rights. Authentication, subscription and schema/columns verification are later gates. The CBR table is a published benchmark shape, not a validated investable OFZ curve or trading calendar. No migration, protobuf contract, CLI/browser route, live credentials, endpoint or recommendation changes are implied. See [M1d contract notes](../m1d-reference-coverage.md).

## M1e retrieval-only research seam (2026-10-29)

The offline M1b/c/d probes do not supply verified provider publication timestamps. Their effective/event dates and local retrieval times must never be substituted for `canonical_facts.published_at`. M1e therefore leaves the decision-grade PostgreSQL and `store.Fact` contracts unchanged and adds only an ephemeral, synthetic `internal/bridge` research projection. Its observations have unknown publication, per-source retrieval availability, raw-response hashes, an in-process parser-output integrity seal, and a permanent `DecisionReady=false`. The seal is not provider authentication. `AvailableAt` is retrieval-time inspection, not a historical backtest or occurrence query; corrections remain separate. It never feeds the owner capture, ledger, CLI/browser, recommendations or orders. No raw brokerage payload is persisted by this seam; live use requires verified publication semantics or an explicitly reviewed unknown-publication policy, encrypted retention, source rights, complete account reconciliation, and a new promotion decision. See [M1e bridge contract](../m1e-temporal-bridge.md).

## M1f bounded synthetic coverage probe (2026-10-30)

The existing offline T-Invest account and bond contracts are composed into a separate, guarded CLI/browser coverage probe for three invented ordinary accounts and one detailed bond. Its versioned in-memory source manifest includes every request/response hash and retrieval time, opaque account scope, BASE/ALL inventory digests, and the selected-detail source set. It exposes only sanitized counts, gaps, state, and manifest hash. `BoundedCollectionComplete` refers only to the documented synthetic fixture; `COVERAGE_UNKNOWN`, unknown owner roster and eligibility, unknown publication, and `DecisionReady=false` remain permanent. A 429 permits one full-cycle restart with attempt count; there is no checkpoint/resume or atomic snapshot claim. Partial, malformed, stale, oversize or unsupported responses fail closed without publishing a partial manifest. No raw account bytes persist, and no canonical/owner decision contract, migration, live token path, proposal or order changes. See [M1f coverage contract](../m1f-capture-coverage.md).

The earlier aspiration to import operations with a stable event identity is a target, not a proven T-Invest guarantee: provider operation IDs may change and some corporate-action history may be unavailable. M1f's `OPEN` GetAccounts roster also excludes closed ordinary accounts that may contain relevant transfer/tax history. Correction identity, complete owner roster (open and historical closed accounts), and complete historical ledger require independent evidence and a separately reviewed model; provider IDs alone must not silently deduplicate events.

## M1g disabled authenticated read transport (2026-10-30)

A separate T-Invest read-only adapter pins the official production HTTPS REST origin, obtains a bearer token through an out-of-band callback, and permits only the existing M1b/c read methods. It is **not** wired to CLI, browser, daily analysis, canonical/PG storage, or recommendations. All tests use fake transport and token values; no real endpoint, owner account or provider quota has been exercised. The adapter rejects a returned `FULL_ACCESS` account access level, but cannot independently prove token issuance type or token-scoped owner completeness. The private collection-window upper bound is replaced with observed completion as-of before any bundle is exposed; source retrieval hashes/times remain intact, and indicative quote validity is rechecked. A redacted coverage coordinator requires an explicit expected account roster and fails closed on any mismatch. `COVERAGE_UNKNOWN`, unknown publication/eligibility, and `DecisionReady=false` are permanent. Read-only in-memory raw snapshots must not be serialized into the plaintext synthetic archive or decision-grade canonical facts. Bounded 429 retry honors short `Retry-After` only in this contract boundary; observed provider limits, `GetUserTariff`, pacing and checkpoint/resume are promotion gates. Actual proto-JSON default omission and response semantics remain unverified, so a live operator route stays disabled. See [M1g adapter operation](../m1g-readonly-adapter.md).

## M1h token-visible capability envelope (2026-10-30)

The existing disabled, pinned-origin read adapter may additionally query `GetAccounts(ACCOUNT_STATUS_ALL)`, `GetInfo`, and `GetUserTariff` as one bounded in-memory contract cycle. One bearer value is pinned privately for all requests in a cycle, including the existing M1g account/bond bundle; token callback rotation cannot splice users. The capability parser distinguishes explicit false/zero/empty values from omitted proto-JSON defaults and fails closed on omitted critical fields, duplicate/conflicting account rows, unknown types/status/access, missing expected open or closed ordinary accounts, malformed quota groups, stale/future pages and incomplete HTTP responses. It retains per-page request/response hashes and retrieval times but exposes only a redacted summary. No account IDs, user ID, raw body or token is written to logs, CLI/browser, canonical facts or PostgreSQL.

`ACCOUNT_STATUS_ALL` is still token-scoped, not a proof of every owner account. Closed rows are roster evidence only, not complete operations or tax basis. `GetInfo` qualification/test access is user-level, not per-account or per-bond eligibility. `GetUserTariff` unary method limits are dynamic observations, not a static rate policy; live default-field behavior and quotas remain unverified. The output permanently reports `COVERAGE_UNKNOWN`, owner scope/eligibility unknown and `DecisionReady=false`, with no live route or decision promotion. No migration/protobuf change is implied. See [M1h operation](../m1h-account-capabilities.md).

## M1i unactivated bond inventory contract (2026-10-30)

A private, fake-transport-only `Bonds(BASE/ALL)` cycle tests full-body inventory parsing separately from the older one-UID collector. The two sequential calls share one pinned credential and a 20-second observed window. Each Bonds response has a 32 MiB hard body cap and 100,000-row parser cap; other methods retain 4 MiB, and the one-UID collector retains its 64 MiB aggregate guard. The parser rejects duplicate JSON keys, duplicate UIDs, unknown response envelopes, missing/truncated bodies, BASE UIDs absent from ALL, and contradictory same-UID secondary identifiers. It preserves repeated ISIN/FIGI across distinct UIDs as explicit mapping ambiguity rather than assuming those are globally unique. No undocumented cursor is synthesized. Only counts, missing/ambiguous mapping diagnostics, response hashes and retrieval times leave the connector.

The official [Bonds API](https://developer.tbank.ru/invest/api/instruments-service-bonds) and [instrument methods](https://developer.tbank.ru/invest/services/instruments/methods) specify BASE/ALL but do not prove complete MOEX coverage or owner eligibility. `BoundedResponsesComplete` means our bounded transport and JSON parse completed, not that the provider catalogue is complete. The output remains `COVERAGE_UNKNOWN`, `DecisionReady=false`, unknown publication time and unverified token/account scope. This contract has no owner CLI/browser route, canonical/PG publication, recommendation or order effect. Real catalog size/defaults, source rights, quotas, MOEX mappings and owner access remain live promotion gates. See [M1i operation](../m1i-universe-contract.md).

## M1j unactivated historical-operations contract (2026-10-30)

The M1j fake-transport boundary compares `GetAccounts(ALL)` with an explicitly expected open/closed ordinary roster and then captures bounded `GetOperationsByCursor` pages for each expected account under one pinned credential. It requests limit 100 and explicit false commission/trade/overnight exclusion flags, without date, type, state, or instrument filters. Complete bounded pages do not prove provider, closed-account, or all-owner historical completeness. Provider operation IDs remain mutable observations, never stable ledger keys; repeated IDs and similar rows with changed IDs are retained rather than deduplicated. Account-number binding, default JSON behavior, and flag semantics require live verification. The [cursor method](https://developer.tbank.ru/invest/api/operations-service-get-operations-by-cursor), [operation caveats](https://developer.tbank.ru/invest/services/operations/operations_problems), and [operations FAQ](https://developer.tbank.ru/invest/services/operations/faq_operations) inform this contract; the broker report and opening balance remain mandatory reconciliation gates.

The 32-page/account, 128-total-page, 16 MiB aggregate and 20-second caps fail closed without partial publication. Raw pages and rows remain private in memory, not canonical/PG facts or owner run inputs. Explicit summary JSON has owner-specific aggregate counts and must be restricted and never logged; formatting/structured-log values redact activity. Unknown publication time, missing reconciliation and account scope keep `COVERAGE_UNKNOWN` and `DecisionReady=false` even for a terminated fixture cycle. There is no CLI/browser route, historical ledger promotion, recommendation or order effect. No migration/protobuf change is implied. See [M1j operation](../m1j-history-contract.md).

## M1l guarded fixture-sequence checkpoint (2026-10-30)

A private fake-transport-only coordinator now composes the M1h roster parser and M1j history-page parser into bounded, one-response-at-a-time in-memory capture. An injected fixture adapter and exact contract version are required; the public production-origin read adapter is rejected. The mock credential is pinned within the sequence. A canceled call can resume only in the same process, within the original 20-second budget, after rechecking the unchanged roster. Accepted raw pages and lineage hashes are frozen in memory; successful responses consume byte/response budgets even if not committed before cancellation, while cursors advance only on commit. Malformed, stale, changed-source, over-limit, or provider-error results fail closed without partial publication. A completed fixture permits only retrieval-time inspection of its preserved mutable-ID observations. It is not a broker-atomic snapshot, complete history, durable checkpoint, historical publication fact, or owner decision input.

The M1 synthetic runner's PostgreSQL page/checkpoint contract still requires labeled fixture envelopes with known `published_at`. M1l does not serialize T-Invest-shaped pages or unknown-publication rows into that plaintext store, any native run package, canonical facts, CLI/browser/server route, or backtest. `COVERAGE_UNKNOWN` and `DecisionReady=false` are permanent. A separately reviewed encrypted temporal store and live capability verification remain prerequisites for owner-history resume. No migration or protobuf change is implied. See [M1l operation](../m1l-guarded-history-sequence.md).

## M1m opt-in sandbox connectivity diagnostic (2026-10-31)

An entirely separate CLI command may perform exactly one `SandboxService/GetSandboxAccounts` REST POST on the pinned sandbox HTTPS host after an explicit network opt-in and a sandbox-only bearer. Its request uses `ACCOUNT_STATUS_ALL`; it does not call the production-host M1g adapter, create/close a sandbox account, place an order, import account rows, or persist a raw response. The output is restricted to fixed status categories, HTTP status, account count and top-level schema presence, with `DecisionReady=false`. A missing `accounts` array is an unverified schema observation, not evidence of zero accounts. The connection has a fixed five-second deadline, 16 KiB response-header and 128 KiB success-body caps, verified TLS hostname, no proxy, redirect or retry, and no caller-supplied endpoint.

The optional local `.env` reader accepts only an explicit file path, a regular current-user-owned file without group/other permissions and a literal exact `SANDBOX_TINVEST_TOKEN` assignment; it never executes the file. The token and returned account identifiers must not be logged or archived. All development tests use fake transports and mock credentials. A future observed sandbox success validates only this sandbox method under that token at that time; it cannot establish ordinary owner-account coverage, real token permissions, tariff, tax, suitability or live recommendation readiness. No migration/protobuf or owner run contract changes. See [M1m operation](../m1m-sandbox-read-probe.md).

The M1n diagnostic follow-up retains the same single sandbox request and response boundary. It replaces the generic local error with fixed, payload-free credential, DNS, TLS, connection, timeout, malformed-response and fallback codes. No raw transport error, token, URL, account data or response body may enter the error log. These codes distinguish failure stage, not provider acceptance or owner coverage; no live gate is lifted. See [M1m operation](../m1m-sandbox-read-probe.md).

## M7c synthetic PostgreSQL archive (2026-10-29)

The accepted M7b six-stage synthetic package may be stored in PostgreSQL without changing its file v2 format or promoting any external account feed. A fresh-only ordered 0001–0007 migration runner records the checksum of each script and a catalog-shape fingerprint. Existing untracked schemas fail closed: later stamping cannot prove which historical SQL created them. These hashes detect accidental migration/schema drift, not adversarial tampering by a database writer. A PostgreSQL run pins both the requested `postgres` analytical configuration and the native `file` synthetic compute configuration; it never treats one as the other on replay. Capture/package/manifest bytes are immutable and published atomically with the last-complete pointer. A separate attempt row exposes failure without replacing the prior completion. See [M7c operation](../m7c-postgres-parity.md).

## M7d synthetic report vault (2026-10-30)

Migration 0008 adds a separate create-only encrypted artifact table for the *exact* compile-time synthetic M7b report/opening fixture. A fresh database applies 0001–0008; an existing M7c database upgrades only after verifying its attested v7 migration checksums and catalog fingerprint, then applies 0008 and the new fingerprint atomically. Unattested or drifted schemas remain blocked. This vault does not alter the frozen six-stage run package, which still contains the invented CSV bytes in plaintext; real reports remain disabled. Vault `archived_at` is later than parent `as_of`, and cannot establish decision-time availability. AES-256-GCM authenticated metadata binds identity, lineage and timestamps; a mock key is supplied out of band. A verified encrypted artifact may be reinserted only into a target with an independently verified parent archive. See [M7d operation](../m7d-encrypted-synthetic-report-vault.md).

## M7e raw report-input-free synthetic run package (2026-10-30)

New file and PostgreSQL runs write manifest/package v3. The report input field contains only the compile-time invented fixture's source, version, retrieval time, exact SHA-256s and byte lengths; CSV bytes are not written into new package or transient package staging. The six stage result/checksum contract, capture hash, immutable publication, and last-complete semantics are unchanged. Replay first validates the complete archived package and then rehydrates only that exact compiled fixture in memory. A mismatched descriptor or later retrieval fails closed; no arbitrary file or real-owner input can be rehydrated.

The reader accepts exact M7b v2 synthetic package bytes without rewriting them, and refuses changed CSV even when an archive is rehashed. A verified v2 `RunArchive.Package.Report` returned to CLI/API is a sanitized descriptor, not the byte-identical historical package; its JSON therefore cannot be rehashed to the manifest's stored package SHA-256. The stored archive remains authoritative. Earlier v1 and unknown versions remain unsupported. No PostgreSQL migration or protobuf change is required. The M7d vault still links to the verified parent package/result hashes and stores its separate encrypted fixture copy. Legacy v2 plaintext synthetic archives and derived account detail in v3 stage/capture payloads remain; this is not owner-data confidentiality or permission for real reports. See [M7e operation](../m7e-report-free-run-package.md).

## M7g protected synthetic run archive boundary (2026-10-30)

A new library-only, synthetic-only path computes the mock capture and six deterministic stages in memory, freezes the v3 report descriptor and analytical configuration, validates lineage and replay, and writes one bounded AES-256-GCM envelope to a new private file. It does not stage plaintext files or tables on this path. The authenticated plaintext includes the complete capture, stage package, manifest, and sensitive hashes. The outer canonical envelope contains only a random opaque artifact ID, schema version, mock key ID, UTC creation time, synthetic flag, ciphertext length and SHA-256, and ciphertext. Associated data binds the outer identity/version/key/time/synthetic fields; the ciphertext hash detects storage drift but is not an external authenticity or rollback anchor. The only accepted input is the compile-time synthetic fixture, not arbitrary report bytes or owner account payloads.

This is not a replacement of M7/M7b–f storage: native and PostgreSQL runs, M1/M2/M5 tables, legacy v2 files, v3 derived-account stages, and separate M7d vaults retain their existing plaintext or separate-copy properties. No live connector, CLI/browser route, migration, protobuf contract, recommendation, or order capability is added. A real-owner archive would require a separately reviewed input and complete sink inventory, key custody, retention/deletion, privacy and host controls, and an explicit promotion decision. See [M7g operation](../m7g-protected-synthetic-archive.md).

## M2b synthetic observation adjudication boundary (2026-10-30)

An isolated, in-memory `internal/ledger/observed` v1 contract retains every bounded synthetic broker/report row by canonical typed-batch SHA-256 and ordinal. This hash is not a checksum of original broker document bytes or proof of provider authenticity. Mutable provider operation IDs remain attributes, never ledger event keys. A caller explicitly pins row-to-logical-event adjudications, equivalent cross-source rows, correction links, and reused-ID distinctions; unadjudicated, contradictory, late or ambiguous rows block projection. Complete dated roster provenance, opening balances with known lot basis, and zero-pending broker snapshots are mandatory. The selected projection is checked account by account against snapshots and consolidated only after every gate passes.

The v1 path has no report upload, owner ingest, persistent store, CLI/browser/server route, migration, protobuf change, or recommendation link. Its `Synthetic=true` assertion and reviewer timestamps are fixture contracts, not a security boundary or a real human review system. Even `RECONCILED_SYNTHETIC` means only that the supplied mock evidence agrees under this model; `DecisionReady` remains false. Sources published or retrieved after the as-of cutoff and later reviews are excluded before validation, hashing and output. Rows already known but not yet effective are retained for inspection, marked not applicable, and cannot be posted. Existing owner-facing abstention is unchanged. See [M2b operation](../m2b-synthetic-observation-adjudication.md).

## Acceptance criteria

- Replaying the same raw dataset creates byte-equivalent canonical facts, aside from run metadata.
- Golden-account fixtures reconcile quantity and cash and expose deliberate mismatches.
- A point-in-time query cannot see later publications or corrections.
- Provider outages preserve the last known state while marking it stale and blocking unsafe decisions.
- Every field used in a recommendation traces to a source record or a versioned deterministic derivation.
