# RFC 0005: Evaluation, Execution, and Operations

- Status: Accepted
- Date: 2026-10-16

## Point-in-time evaluation

Backtests replay immutable snapshots and only information published by each decision time. The universe includes matured, delisted, defaulted, restructured, and illiquid issues. Corporate actions and identifier changes are applied as known then. Train/calibration and evaluation periods are separated with walk-forward testing; parameters are frozen before each evaluation window.

Every result declares universe, dates, benchmark, rebalance rule, latency, price side, fill model, lot rounding, fees, taxes, accrued interest, slippage, market impact, missed fills, recovery assumptions, cash yield, and data exclusions. Compare at least with cash/deposit proxy where available, a duration-matched OFZ portfolio, and the unchanged starting portfolio.

Report annualized net return, maximum drawdown, expected shortfall, volatility, downside capture, turnover, liquidity consumption, default loss, calibration, and performance by regime. Statistical uncertainty and sensitivity ranges accompany headline return.

## Promotion gates

A strategy progresses through fixture testing, historical replay, unseen walk-forward evaluation, live shadow mode, paper proposals, and only then limited human-approved orders. Promotion requires:

- no look-ahead or reconciliation defects;
- zero hard-policy violations;
- stable performance across plausible cost and recovery assumptions;
- adequate performance in more than one market regime;
- acceptable drawdown and tail loss for the owner's declared budget;
- explainable attribution and no dependence on a few unrepeatable trades;
- an operational rollback and kill-switch drill.

Numeric thresholds are set before evaluation from the owner's risk policy and sample size. If evidence is insufficient, remain in the current stage.

## Order lifecycle

Initial production output is a proposed order only. A proposal includes account, instrument UID, side, lots, limit price, maximum slippage, validity, rationale, input snapshot, and approval expiry. Immediately before submission, revalidate account state, trading status, quote freshness, lot size, cash/quantity, pending orders, investor eligibility, limits, and material new evidence.

The owner's request to compare limit and market orders is future research, not authorization to submit either. The initial human-reviewed proposal contract remains limit-priced. Market orders would need a separately reviewed policy for price uncertainty, depth, slippage and exceptional conditions, in addition to the promotion and authorization gates below. A tentative one-hour research freshness preference cannot substitute for pre-submission quote/depth validation. Remote browser access likewise remains disabled until authentication, host and secret handling are approved.

If broker submission is later enabled, use a stable idempotency key and persist intent before calling the broker. States are `PROPOSED`, `APPROVED`, `SUBMITTING`, `OPEN`, `PARTIAL`, `FILLED`, `CANCELLED`, `REJECTED`, and `UNKNOWN`. Timeouts produce `UNKNOWN` and reconciliation, never blind retry. Partial fills update the portfolio before any replacement order. A global kill switch disables submission without disabling observation and reconciliation.

## Operations

Track data freshness/completeness, connector errors and limits, reconciliation breaks, analytics failures, recommendation latency, abstention and policy-block rates, open-order divergence, realized slippage, and outcome attribution. Alert by user impact and preserve correlation from raw snapshot to recommendation and order.

Daily controls reconcile broker state and stale evidence. Release controls run migrations, fixtures, contract tests, backtest regression, security scanning, and rollback verification. Backups are encrypted and restore-tested. Incident procedures cover provider outage, leaked token, corrupted terms, duplicated order, stale quote, faulty model release, and incorrect recommendation.

## M7 local implementation boundary (2026-10-29)

The first M7 slice introduces a native, no-credential **synthetic-only** full-analysis workflow. `bondctl analyze`, the daily server trigger, and the loopback browser on-demand trigger call the same pinned capture → portfolio → screener → issuer dossier → proposal → memo pipeline. This is distinct from the older M0 `run|status` source check. A run is `COMPLETE_SYNTHETIC` only after every stage and a checksum-verified synthetic capture bundle/manifest are locally archived. Stage failure or archive corruption is visible, and the last inspectable completion is retained. The local file bundle is deliberately prohibited for real account payloads; production persistence, encrypted backups and restore objectives remain unimplemented.

The local browser POST requires the configured loopback Host and same Origin. An operator pause marker blocks new runs while preserving read-only inspection; there is no order submission path. Stage codes, hashes and synthetic labels support diagnostics without logging tokens or account payloads. A manual synthetic archive restore drill is documented, not a claim of production backup readiness.

`bondctl backtest` is guarded by an explicit hypothetical-fixture flag and one frozen synthetic evaluation window. The replay engine enforces publication/effective/retrieval visibility, lifecycle inclusion, lot and liquidity constraints, side-aware quote fills, provisional costs and delayed recovery, with cash/OFZ/unchanged benchmarks. Its report remains `INSUFFICIENT_EVIDENCE`; sparse tail/uncertainty metrics are undefined. It is neither an actual historical backtest nor completed walk-forward or shadow evaluation. The promotion gates above remain closed pending owner-account reconciliation, live source history, multiple unseen regimes, validated tax/cost/recovery assumptions, operational restore/rollback tests, and human authorization.

M7b adds a frozen, versioned synthetic run package and read-only run-ID replay/comparison surfaces. A completed status now requires all six result payloads and their checksums, not just a stage digest. Missing, corrupt, incomplete, or mismatched package/capture data fail closed; last-complete status is not replaced by a failed cycle. The package contains only the compile-time synthetic report fixture, never a live account report, and its retrieval time is checked against analysis as-of. A readback never substitutes current configuration or newly retrieved evidence for pinned historical output. These are local audit controls, not a claim of live point-in-time evaluation or readiness for order submission.

## M7c PostgreSQL synthetic operation (2026-10-29)

M7c uses PostgreSQL as an archive for the existing mock-only six-stage native computation. The server, daily trigger, CLI, and loopback browser share one full-run orchestration; cross-process advisory locking and transactional publication preserve the previous completed result if a newer run fails. This does not constitute PostgreSQL-native live ingestion, owner report validation, production backup, shadow evaluation, or execution readiness. Operator disable is process stop; no PG persisted pause switch is claimed. Synthetic abstention, no-order gates, and all RFC 0005 promotion requirements remain unchanged. See [M7c operation](../m7c-postgres-parity.md).

## M7d encrypted synthetic evidence exercise (2026-10-30)

Only an exact, invented report/opening fixture may enter the new PostgreSQL vault. Its encrypted copy is later research evidence, not a frozen run input and not a way to repair reconciliation or authorize recommendations. CLI restore-check authenticates an encrypted export but does not restore the database. A tested linked-artifact restore requires the separately verified parent run in the target. There is no real-report upload, production key custody/rotation/retention policy, full database backup, or rollback anchor; a valid old snapshot is not detectable without an external trusted monotonic record. All promotion and order gates remain closed. See [M7d operation](../m7d-encrypted-synthetic-report-vault.md).

## M7e run-package operation (2026-10-30)

New mock-only six-stage runs archive a v3 descriptor instead of raw invented report/opening CSV. Native and PostgreSQL replay verify the pinned package, exact compiled fixture metadata, configuration and stage checksums before recomputation. Exact v2 synthetic archives remain readable/replayable and compatible with the separate M7d vault, but stay plaintext on disk; readback suppresses their CSV bytes without altering stored hashes. Unsupported versions and mismatched legacy bytes fail closed. No new report upload, owner confidentiality claim, decision promotion, or order route is introduced. Stop the service or pause native analysis to disable new writes; keep old archive binaries for unsupported versions. See [M7e operation](../m7e-report-free-run-package.md).

## M7f dedicated synthetic database backup drill (2026-10-30)

M7f adds only a library/test exercise for a trusted, quiesced, dedicated loopback PostgreSQL database with attested schema and synthetic-only archived runs/vaults. Source and target guards cover enumerated catalog objects and application rows, not every possible PostgreSQL object; both require controlled dedicated/template0 provenance. Native `pg_dump -Fc` is bounded in memory, sealed with a versioned AES-256-GCM-authenticated manifest, and written as a create-only encrypted file. Restore authenticates before mutation, requires a distinct target fresh under those checks on the same PostgreSQL major version, and uses `pg_restore --single-transaction --exit-on-error --no-owner --no-acl` without clean/overwrite. Post-restore checks reverify migrations, every v2/v3 run's frozen-config replay, latest/last-complete pointers, and vault linkage/decryption. No plaintext dump file, owner route, recommendation or order path is introduced.

This is not production backup readiness or permission for real account data. The dump holds synthetic derived account detail and may include legacy v2 invented CSV in memory; keys and passwords remain exposed to host administrators. `pg_dump` does not include cluster roles/tablespaces, and `pg_restore` may execute source-controlled SQL. Pre/post source checks are not an atomic proof against concurrent or malicious writes; source trust/quiescence, key custody/rotation/retention, valid-old rollback anchoring, PG-version compatibility, RPO/RTO, real-owner confidentiality, and live shadow/kill-switch drills remain promotion gates. See [M7f operation](../m7f-encrypted-backup-drill.md).

## M7g protected synthetic archive drill (2026-10-30)

The separate library-only protected-run path writes no plaintext staging files: a complete mock capture and six-stage v3 package are authenticated together before its one create-only encrypted file is persisted. A purpose-scoped, in-memory mock resolver supplies a 32-byte key; neither key bytes nor a resolver enter config, the envelope, or logs. Reads authenticate and recompute every stage, and a fresh-target restore copies only verified encrypted bytes. Retention is an authenticated exact-expiry *dry run* and never deletes data. Missing old keys make old archives unreadable; key-ID changes do not re-encrypt old files. Existing plaintext synthetic run paths remain unchanged, and live owner storage is still disabled.

This exercise is not production key custody, rotation, retention/deletion, RPO/RTO, rollback detection, disaster recovery, or owner-data confidentiality. In-memory plaintext and keys may be visible to host administrators, process inspection, crash dumps or swap; directory checks do not defeat a hostile same-host actor. A valid old authenticated archive can be replayed without an external trusted monotonic record. No RFC 0005 promotion gate is lifted. See [M7g operation](../m7g-protected-synthetic-archive.md).

## M7h frozen synthetic evaluation windows (2026-10-31)

M7h adds a separate library-only, byte-sealed two-window hypothetical replay corpus. Each disjoint window has its own prior training/freeze time, parameter version, opening cash/holdings/basis, dated quotes and lifecycle events, and independent net-liquidation opening NAV. The retained fixture source bytes and each expanded replay input are hashed; the sealed source must be deliberately versioned to change. `replay.Run` supplies side-aware fills, provisional costs/tax, missed fills, recovery and cash/OFZ/unchanged comparators per window. Retrospective lifecycle labels are excluded from each decision universe; dated visible events alone alter lifecycle. Prior terminal refs are carried forward as exclusions, so a defaulted/recovered or matured first-window issue cannot silently reactivate in the second. The retained full corpus includes matured, defaulted/recovered, delisted, restructured and illiquid issues.

Both windows and the aggregate wrapper remain `INSUFFICIENT_EVIDENCE`. Cash is only a zero-yield deposit proxy. Sparse annualized headline, expected shortfall and calibration are `UNDEFINED`, not a cross-window profitability finding. The new package has no owner route, actual historical market data, live source permission, unseen-regime proof, shadow mode, production backup, recommendation, or order authority. It does not replace the older one-window `bondctl backtest` contract. See [M7h operation](../m7h-synthetic-multiwindow-replay.md).

## M5c counterfactual operation (2026-10-29)

The linked hypothetical decision artifact is built only by an explicitly guarded CLI call for a previously published native synthetic run; daily and on-demand owner analysis do not build it. Browser access is read-only and requires both a run ID and synthetic-fixture opt-in. Counterfactual trade legs are not broker orders, and all final M5c classifications abstain. A positive optimizer terminal-wealth comparison is not a paper proposal or shadow-mode result. The artifact can be disabled by omitting the build command; a failed optional build cannot invalidate the parent run. Its checksum is not a signature or production backup control. Owner account reconciliation, complete credit evidence, held-portfolio comparators, and RFC 0005 promotion remain open.

## Multi-user release

Sharing with others adds tenant-isolated storage and encryption, consent and revocation, token deletion, data export/deletion, role-based access, quotas, source redistribution rights, support and incident communication, and jurisdiction-specific review of investment-advice, brokerage, tax, privacy, and advertising obligations. Public claims use live, net, time-stamped evidence and never imply guaranteed returns.

User strategy/configuration is versioned per recommendation. Aggregate analytics require explicit consent and safe anonymization. One user's portfolio, credentials, research, and recommendations must never enter another user's context.

## Feedback loop

Record fills and mark subsequent outcomes at fixed horizons. Attribute result to carry, curve, spread, FX, credit event, execution, fees/taxes, and residual model error. Use this data for monitoring and later model development, with leakage-safe training splits. Do not automatically reinforce recommendations from realized profit: assess whether the forecast was calibrated and the process followed its constraints.
