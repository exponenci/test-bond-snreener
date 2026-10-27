# Implementation Plan and Milestones

- Status: Proposed
- Planning unit: milestone exit criteria, not calendar promises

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

- Answer the blocking questions in `questions.md` and encode the initial risk policy.
- Create the Go module, configuration schema, local PostgreSQL setup, migrations, and CI checks.
- Scaffold `bondctl`, beginning with provider diagnostics and machine-readable output alongside human-readable tables.
- Scaffold the browser application, shared design primitives, session/security boundary, and read-only health/data-source status page.
- Build throwaway/read-only probes for T-Invest accounts, operations, portfolio, positions, bonds, coupons, events, quotes, order books, trading status, and user tariff.
- Probe MOEX history/listing data and CBR curve retrieval for a small set of known bonds and dates.
- Produce a capability matrix: fields, history, identifiers, timestamps, quotas, gaps, licensing/storage/redistribution terms, and fallback source.
- Select decimal, migration, job, telemetry, and test-fixture libraries with small proof tests.

Exit criteria: a real account can be read without secrets entering logs; five representative bonds map across sources; unknowns and source terms are recorded; architecture option is selected; the browser shows connector and snapshot health without exposing credentials.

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

- Reconstruct holdings and cash from operations, including accrued interest, coupons, amortization, fees, and transfers.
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

- Build the T-Invest-tradable MOEX bond universe and qualification/trading-status filters.
- Ingest bid/ask, depth, turnover, zero-trade days, and data freshness.
- Ingest the CBR/MOEX benchmark curve and calculate duration-matched spread with fit diagnostics.
- Add configurable maturity, currency, coupon, rating, liquidity, lot, duration, and concentration filters.
- Add DV01 and maturity/duration buckets to portfolio risk reporting.
- Rank candidates after spread, slippage, fees, taxes where known, and confidence penalties.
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

- Define rate, curve, spread, default/recovery, FX, and liquidity scenarios.
- Implement issuer/group/sector/currency/duration/liquidity limits and stress loss budgets.
- Estimate replacement-trade benefit after both legs' costs and lot rounding.
- Add a transparent baseline optimizer; compare it with greedy ranking before considering a complex solver.
- Emit hold/current/proposed portfolios, trades, constraint slack, scenario results, and a no-trade alternative.
- Add browser proposal comparison with current/proposed weights, trade rationale, scenario deltas, binding limits, and drill-down to evidence.

Exit criteria: proposals obey all hard constraints after rounding, improve the declared objective under stated assumptions, and remain stable under reasonable perturbations.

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
- Run scheduled live recommendations without orders; capture freshness, drift, failures, and later outcomes.
- Add dashboards, alerts, backups/restore, incident procedures, and kill-switch drill.

Exit criteria: predeclared risk and performance gates from RFC 0005 pass out of sample and in shadow mode; operational recovery is demonstrated. A profitable backtest alone does not pass the gate.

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

Every milestone includes schema migrations, fixtures, metrics, structured/redacted logs, provenance, operator documentation, and failure-mode tests. Maintain an assumption register and architecture decision log. Benchmark before adding caches, services, streaming, or specialized databases.

## Explicitly deferred

- Autonomous trading before M7 evidence and a separate authorization decision.
- Microservices, Kafka, Kubernetes, and a feature store without demonstrated scale.
- Complex machine-learned ranking before a deterministic baseline is measured.
- Short-horizon rise/fall forecasting until its target, economic mechanism, transaction-cost hurdle, calibration method, and incremental out-of-sample value are approved in a new RFC.
- Full tax optimization until account type and reliable operation/tax data are known.
- Intraday strategies, leverage, derivatives, and short selling.
