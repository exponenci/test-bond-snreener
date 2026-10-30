# Implementation Plan and Milestones

- Status: Accepted for sequential implementation; live-data gates remain open
- Planning unit: milestone exit criteria, not calendar promises

Each milestone is implemented and reviewed on its own branch with a commit for logic or new functionality. A later milestone starts from the reviewed predecessor. Synthetic fixtures allow development without credentials; they do not satisfy a live-data or trading gate.

## Dependency view

```text
 M0 decisions and provider proof
             |
             v
 M1 canonical data + snapshots
             |
             v
 M2 ledger + fixed-bond math
          /      \
         v        v
 M3 universe     M4 issuer evidence
 + screening     + credit features
          \      /
             v
 M5 scenarios + portfolio proposals
             |
             v
 M6 AI memo + owner workflow
             |
             v
 M7 shadow evaluation + operations
             |
             v
 M8 optional approved execution
             |
             v
 M9 multi-user product
```

M3 and M4 can proceed in parallel once identifiers and temporal rules from M1 are stable. All later milestones depend on reconciled data and validated bond math.

## M0: Resolve product choices and prove providers

Tasks:

- Record the owner's decisions in `questions.md`: single user, ordinary multi-account, end-2027 horizon, 5% modeled stress budget, no leverage, 0.04% fee per operation, provisional 15% income tax, and 300,000 to 1,500,000 RUB budget range. Keep unanswered live-use questions visible.
- Create the Go module, configuration schema, local PostgreSQL setup, migrations, and CI checks.
- Scaffold `bondctl run|serve|status`, with one on-demand workflow, a daily scheduled workflow, and machine-readable status alongside human-readable output. Both begin in explicitly labeled mock mode.
- Scaffold the loopback browser application, session/security boundary, and read-only health/data-source status page. A browser on a remote host requires a separate access design.
- Build throwaway/read-only probes for T-Invest accounts, operations, portfolio, positions, bonds, coupons, events, quotes, order books, trading status, and user tariff.
- Probe MOEX history/listing data and CBR curve retrieval for a small set of known bonds and dates.
- Maintain `docs/provider-capabilities.md`: fields, history, identifiers, timestamps, quotas, gaps, licensing/storage/redistribution terms, fallback source, and proof state.
- Select decimal, migration, job, telemetry, and test-fixture libraries with small proof tests.

Mock-scaffold exit criteria: native Go CLI/browser and daily/on-demand orchestration run without Docker, synthetic status is visibly labeled, configuration and tests cover owner policy inputs, and unknown source capabilities are recorded. Live-data exit criteria, pending credentials: a real account is read without secrets entering logs, five representative bonds map across sources, account history and source terms are checked, and browser health shows connector and snapshot state. Mock exit never authorizes live recommendations.

## M1: Immutable ingestion and point-in-time model

Tasks:

- Implement connector ports, rate limiting, deadlines, retries, pagination, checkpoints, and redacted raw-response storage.
- Add canonical instruments, identifier validity, bond terms/events, issuers/groups, prices, calendars, accounts, operations, positions, and pending orders.
- Represent observed, effective, publication, and retrieval times and enforce point-in-time queries.
- Add snapshot lifecycle (`BUILDING`, `READY`, `STALE`, `FAILED`) and data-quality findings.
- Archive calendars and source corrections; add replay from raw records.

Exit criteria: replay is deterministic; no later fact leaks into an earlier query; interrupted collection resumes; stale/partial snapshots cannot become decision-ready.

## M2: Portfolio ledger and fixed-rate bond engine

Tasks:

- Reconstruct account-level and consolidated holdings and cash from historical operations, including accrued interest, coupons, amortization, fees, tax withholding, and transfers. Support owner report/export import when broker history is incomplete and flag unresolved opening balances.
- Reconcile reconstructed state with broker positions, cash, blocked quantities, and pending orders.
- Generate fixed-rate contractual cash flows with business-day and settlement conventions.
- Calculate clean/dirty price, accrued interest, YTM/YTW, duration, convexity, total P&L, and forward return.
- Calculate money-weighted XIRR and time-weighted return with an explicit external-flow policy; attribute return initially to income, pull-to-par, rates/spread residual, FX, trades, and costs.
- Create independent golden fixtures for premium/discount, coupon boundary, amortization, offer, holiday, and malformed-data cases.
- Add `bondctl portfolio summary` and `bondctl bond analyze --isin ...`; expose equivalent versioned application services before committing to public HTTP schemas.
- Add browser portfolio summary, position detail, cash-flow calendar, calculation provenance, reconciliation status, and clear loading/empty/error states.

Exit criteria: selected real and synthetic portfolios reconcile within declared tolerances; every discrepancy is explained or blocks use; formulas match an independent implementation; the browser presents the same snapshot and results as the CLI.

## M3: Tradable universe and deterministic screener

Tasks:

- Inventory all bonds accessible through configured accounts, with explicit source coverage, qualification, trading status, analytics support, and exclusion reasons. Begin decision-grade screening with validated fixed-rate RUB issues; do not claim full analytics coverage from inventory coverage.
- Ingest bid/ask, depth, turnover, zero-trade days, and data freshness.
- Ingest the CBR/MOEX benchmark curve and calculate duration-matched spread with fit diagnostics.
- Add configurable maturity, currency, coupon, rating, liquidity, lot, duration, and concentration filters.
- Add DV01 and maturity/duration buckets to portfolio risk reporting.
- Rank candidates after spread, slippage, both operation fees, estimated taxes where supported, and confidence penalties.
- Implement `bondctl screener` and `bondctl alerts`, plus CLI/API portfolio and screener views with reason codes for every exclusion.
- Add browser screener with URL-addressable/saved filters, sorting, compare view, exclusion reasons, freshness, and CSV export of the displayed point-in-time result.

Exit criteria: a timestamped run is reproducible, every candidate/exclusion is explainable, and last price cannot masquerade as executable price.

## M4: Issuer research and credit evidence

Tasks:

- Create legal issuer, economic group, guarantor, and cross-issue mappings with review history.
- Implement a common evidence-acquisition contract for API/feed, direct-document, and web-agent adapters.
- Build constrained web-agent tasks that search official issuer/disclosure/exchange/regulator/rating sources, retrieve permitted HTML/PDF/XLS artifacts, and record citations, checksums, dates, and failures.
- Ingest official disclosures, financial statements, ratings, payment/covenant events, and document checksums without requiring issuer APIs.
- Extract period-aware leverage, coverage, cash flow, liquidity, debt maturity, and disclosure-freshness features.
- Build issuer dossiers and evidence coverage/conflict checks.
- Add browser issuer dossiers with source document viewer/link, claim-to-source navigation, period comparison, coverage gaps, conflicts, and manual correction/retry workflow.
- Add market stress signals across an issuer's issues and rating/sector peers.
- Add versioned, configurable observations for spread widening, falling-price breadth across issues, and price/volume anomalies. Treat them as review triggers rather than direct trade commands.

Exit criteria: every held issuer and top candidate has a dated dossier; material claims link to source evidence; missing/conflicting facts lower confidence or block recommendation; an issuer with no API can be researched end-to-end through the web-agent path and reviewed in the browser.

## M5: Scenarios, policy, and portfolio proposals

Tasks:

- Define rate, curve, spread, default/recovery, FX, and liquidity scenarios through the end-of-2027 horizon, with an explicit combined-stress loss amount and sensitivity to model assumptions.
- Implement issuer/group/sector/currency/duration/liquidity limits and stress loss budgets.
- Estimate replacement-trade benefit after both legs' costs and lot rounding.
- Add a transparent baseline optimizer; compare it with greedy ranking before considering a complex solver.
- Emit hold/current/proposed portfolios, trades, constraint slack, scenario results, and a no-trade alternative. Compare cash, duration-matched OFZ, and a verifiable dated deposit offer when available; deposit placement remains manual.
- Add browser proposal comparison with current/proposed weights, trade rationale, scenario deltas, binding limits, and drill-down to evidence.

Exit criteria: proposals obey all hard constraints after rounding, improve the declared objective under stated assumptions, and remain stable under reasonable perturbations.

M5b implements the bounded optimizer comparison only on an isolated reconciled hypothetical fixture, with a guarded CLI/browser research demo. It establishes deterministic cost, cash, depth, stress, and limit checks for that fixture. It does not meet the live M5 exit gate: owner reconciliation, verified market/issuer/tax inputs, wider perturbation evidence, and durable proposal persistence remain open. The captured owner proposal still abstains.

M5c adds an optional run-linked, create-only hypothetical counterfactual artifact and CLI/browser readback. It pins optimizer inputs, costs, alternatives, stress, source-labeled memo, and final evidence-gap abstention to a verified M7b run context without changing its six owner stages. It does not implement a positive evidence-qualified decision, held-portfolio OFZ comparison, or sell/reduce recommendation. Those require a separate validated evidence contract and optimizer redesign; the live M5 exit gate remains open.

M5d adds a separate guarded native CLI/browser research demo with SHA-pinned synthetic fixed-rate RUB schedules, buyer entitlement, actual adjusted payment dates, amortization, full-call and known-default handling, and an explicit hypothetical horizon exit or abstention. The dated scenario accepts only verified projection proofs; it does not promote M1e unknown-publication observations or modify M5c v1 archives. Integer money, conservatively rounded integer rate-risk bounds, 4 bp operation fees, provisional 15% tax, cash/depth/turnover and combined-stress limits are tested on an independently labeled one-lot fixture. The synthetic positive comparator does **not** meet the M5 exit criteria: real accounts, future exit evidence, multi-lot tax/fees, live source coverage, owner-approved risk assumptions, durable proposal provenance, and historical/out-of-sample evidence remain open. The owner proposal remains `ABSTAIN`.

M5e adds a separate library-only seven-way dated strategy comparison with explicit partial-sale tax-lot ID, two unequal bases, same original NAV/horizon, side-specific fees and slippage, strict invented same-instant settlement, current and horizon liquidation capacity, dated corporate/OFZ receipts, and a documented deposit comparator. Independent fixed fixtures and adversarial tests cover incomplete alternatives, one-kopeck stress, order-independent lot selection, and overflow. Its optional create-only plaintext synthetic audit freezes and replays both inputs and permanent abstention. This closes a bounded engineering gap, not the M5 exit criteria: no owner route or recommendation, no production audit, and no verified live cost, tax, settlement, deposit, or future-exit evidence. See [M5e operation](m5e-dated-strategy-audit.md).

## M6: Evidence-grounded AI decision memo

Tasks:

- Define the bounded evidence pack and versioned structured output.
- Generate bull/base/bear arguments, contradictions, unknowns, invalidation triggers, and cited explanations.
- Reject uncited facts, arithmetic disagreement, invalid actions, and attempts to override policy.
- Build an expert-reviewed evaluation set containing healthy, distressed, defaulted, and ambiguous issuers.

Exit criteria: deterministic validators accept every numeric/policy claim; citation and temporal-leakage tests pass; weak evidence produces abstention.

## M7: Historical replay and live shadow operation

Tasks:

- Build a survivorship-safe replay universe and walk-forward evaluation harness.
- Model bid/ask, fills, missed fills, latency, fees, taxes, recoveries, and liquidity sensitivity.
- Add `bondctl backtest --from ... --to ...` only after point-in-time and survivorship controls are enforced by the replay layer.
- Compare with cash, duration-matched OFZ, and unchanged-portfolio benchmarks.
- Run the same full analysis once daily in server mode and on demand from CLI/browser without orders; capture freshness, drift, failures, and later outcomes. Server startup may refresh state, but a mock status cycle is not a full live analysis.
- Add dashboards, alerts, backups/restore, incident procedures, and kill-switch drill.

Exit criteria: predeclared risk and performance gates from RFC 0005 pass out of sample and in shadow mode; operational recovery is demonstrated. A profitable backtest alone does not pass the gate.

M7c supplies a PostgreSQL-backed archive of the existing synthetic six-stage run with CLI/server/browser readback, fresh-only migration verification, atomic completion and cross-process nonoverlap. It does not pass M7's historical, live shadow, backup/restore, owner-data, or performance exit criteria. The native file v2 archive remains compatible; PG-native canonical ingestion is a later separately reviewed step. See [M7c operation](m7c-postgres-parity.md).

M7d adds a separate synthetic-only encrypted report-fixture vault and a linked-artifact restore drill. Versioned migration 0008 accepts fresh schemas or a verified v7→v8 upgrade; untracked/drifted schemas fail closed. This does not encrypt the preexisting frozen M7b/M7c package, ingest real owner reports, prove full-database recovery, detect rollback of a valid old snapshot, or satisfy the M7 backup/retention/promotion exit criteria. Browser/API expose metadata only; CLI authenticated preview remains ABSTAIN. See [M7d operation](m7d-encrypted-synthetic-report-vault.md).

M7e makes new native and PostgreSQL mock run packages v3 and raw report-input-free: exact invented CSV is replaced by source/version/retrieval/hash/length metadata and rehydrated only from compiled fixture bytes after verification. Exact v2 synthetic archives remain stored unchanged and replayable, while readback suppresses their CSV; unknown or changed inputs fail closed. Six-stage checksums, last-complete semantics, M7d vault links and ABSTAIN persist. Legacy v2 plaintext and derived account detail in new stage/capture archives remain, so real owner confidentiality, retention, live data and M7 promotion gates are still open. See [M7e operation](m7e-report-free-run-package.md).

## M8: Optional human-approved execution

Tasks:

- Build proposed-order review, expiry, and explicit approval.
- Revalidate portfolio, eligibility, evidence, quote, limits, cash, and lots immediately before submission.
- Implement idempotent submission, unknown-state reconciliation, partial fills, cancellation, and audit history.
- Start with strict notional/turnover caps and limit orders.

Exit criteria: repeated requests cannot duplicate an order; timeout recovery is proven; every live action traces to approval and snapshot; the kill switch blocks submission.

## M9: Multi-user readiness

Tasks:

- Add tenant isolation, authentication/authorization, encrypted user secrets, consent, retention, export/deletion, and support tooling.
- Resolve market-data and document redistribution rights and applicable investment-product obligations.
- Add per-tenant configuration, quotas, billing decision, onboarding, disclosures, and incident communication.
- Perform security and privacy review before inviting users.

Exit criteria: isolation tests pass, deletion is verified, legal/data rights are documented, and operations can support external users.

## Cross-cutting backlog

M1f adds a separate guarded, loopback-only synthetic T-Invest coverage probe for three invented ordinary accounts and bounded BASE/ALL inventory plus one detailed bond. Its versioned in-memory hash manifest and sanitized CLI/browser counts validate fixture source presence and correction visibility only; `COVERAGE_UNKNOWN` and `DecisionReady=false` remain. No live account roster, owner eligibility, historical ledger, checkpoint/resume, decision-grade fact, or order path is added. See [M1f capture coverage](m1f-capture-coverage.md).

M1g builds a separate, disabled authenticated read-transport contract for the official T-Invest HTTPS REST origin. Fake transport/token tests exercise bounded collection and redacted coverage without opening a live route or persisting owner bytes. Real-token default-field interoperability, full roster/history, token scope, observed GetUserTariff and rate limits, rights, encrypted retention, and point-in-time publication policy remain promotion gates. See [M1g adapter operation](m1g-readonly-adapter.md).

M1h adds an in-memory, fake-transport capability envelope for `GetAccounts(ALL)`, `GetInfo` and `GetUserTariff` with one pinned credential per cycle, explicit open/closed roster comparison, exact quota-field parsing, source hashes/times and sanitized diagnostics. Token visibility does not establish every owner account or complete closed-account history; user qualification/test access cannot establish per-bond eligibility, and observed quotas are not a safe pacing policy. Omitted defaults fail closed until live response behavior is verified. No owner CLI/browser route, canonical/PG publication, recommendation or order path is added. See [M1h operation](m1h-account-capabilities.md).

M1i adds a separate unactivated fake-transport `Bonds(BASE/ALL)` inventory contract: up to 32 MiB and 100,000 rows per full response, no invented pagination, strict duplicate-key/UID and subset validation, per-response retrieval/hash lineage and redacted count/ambiguity diagnostics. The ordinary 4 MiB path and one-bond aggregate guard remain unchanged. A parsed pair of responses is not proof of full provider/MOEX coverage or owner access; `COVERAGE_UNKNOWN` and decision abstention remain. Actual catalog size, source/default behavior, quota/rights and account eligibility need independent live verification before promotion. See [M1i operation](m1i-universe-contract.md).

M1j adds a separate unactivated, in-memory `GetAccounts(ALL)` plus `GetOperationsByCursor` fake-transport contract for an explicitly expected open/closed ordinary roster. It pins one credential, bounds all pages/bytes/time, rejects cursor and JSON ambiguities without partial success, retains repeated mutable IDs and exact piece/money observations privately, and emits only deliberate owner-scoped aggregate diagnostics. The bounded page result remains `COVERAGE_UNKNOWN` and decision-disabled. Live account-number binding/defaults, closed history, broker report and opening-balance reconciliation, correction identity, encrypted retention, and historical ledger promotion remain open. See [M1j operation](m1j-history-contract.md).

M7f adds a synthetic-only encrypted full-dedicated-PostgreSQL-database export and fresh-target restore drill using native `pg_dump -Fc`/`pg_restore`, bounded in-memory plaintext, AES-GCM manifest authentication, exact source/target scope checks, and post-restore migration, replay, last-complete and vault verification. It is library-only and loopback-only; it does not supply production key custody, real owner confidentiality, cluster-global backup, RPO/RTO or live shadow readiness. See [M7f operation](m7f-encrypted-backup-drill.md).

Every milestone includes schema migrations, fixtures, metrics, structured/redacted logs, provenance, operator documentation, and failure-mode tests. Maintain an assumption register and architecture decision log. Benchmark before adding caches, services, streaming, or specialized databases.

## Explicitly deferred

- Autonomous trading before M7 evidence and a separate authorization decision.
- Microservices, Kafka, Kubernetes, and a feature store without demonstrated scale.
- Complex machine-learned ranking before a deterministic baseline is measured.
- Short-horizon rise/fall forecasting until its target, economic mechanism, transaction-cost hurdle, calibration method, and incremental out-of-sample value are approved in a new RFC.
- Full tax optimization until reliable operation/tax data and owner-specific treatment are known; the provisional 15% income-tax estimate is displayed with its assumptions.
- Intraday strategies, leverage, derivatives, and short selling.
