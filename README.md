# Bond Screener

Bond Screener is a decision-support system for Russian bonds and T-Investments portfolios. It combines portfolio accounting, bond analytics, issuer research, market screening, risk controls, and evidence-grounded AI analysis to answer:

- What do I own and what risks drive the result?
- Which bonds offer the best expected return for the risk and liquidity taken?
- Should an existing position be held, reduced, sold, or replaced?
- What evidence could invalidate that conclusion?

The goal is to improve net, risk-adjusted portfolio return. No screener can guarantee profit: defaults, rate shocks, poor liquidity, stale data, model error, taxes, and execution costs can turn an attractive quoted yield into a loss. The system therefore optimizes return subject to explicit loss, concentration, duration, liquidity, and evidence-quality constraints.

## Product boundary

The initial product is read-only. It imports accounts and market data, builds a point-in-time portfolio, researches issuers through available feeds and evidence-grounded web agents, filters and scores alternatives, and emits a proposed action with evidence. A human approves and places each order.

```mermaid
flowchart LR
    A[T-Investments and market data] --> B[Canonical snapshots]
    C[Issuer filings, ratings, news] --> B
    B --> D[Deterministic analytics]
    D --> E[Eligibility and risk policy]
    E --> F[Portfolio optimizer]
    B --> G[Evidence-grounded AI research]
    F --> H[Recommendation]
    G --> H
    H --> I[Human review]
    I --> J[Proposed or manual order]
    J --> K[Outcome and attribution]
```

AI does not calculate authoritative cash flows, yields, limits, or order sizes. It explains evidence, identifies gaps, challenges assumptions, and compares candidates that deterministic code has already validated.

Issuers are not required to provide APIs. Research adapters may consume official APIs or feeds when available, but web agents must also locate reports and disclosures on issuer, exchange, regulator, and rating-agency sites; download permitted documents; extract structured claims; and retain citations and snapshots. If a report cannot be retrieved or verified, the dossier shows the gap and confidence falls.

The MVP is for one owner and has both browser and `bondctl` interfaces. Both should expose the same versioned analysis. Server mode runs a full analysis daily, and one on-demand action runs the same workflow. The browser should make the portfolio, screener, issuer dossiers, evidence, scenarios, recommendations, and data-quality problems easy to inspect. Deposit placement and broker orders remain manual actions.

An opt-in [short-horizon price research command](docs/short-horizon-research.md) estimates an intraday target or dated targets for each of the next one to five sessions, compares them with earlier traded-price highs, and checks later visits from supplied bars. It is read-only and separate from the owner proposal path; no live market feed, executable future price, or trade is implied.

The owner has multiple ordinary T-Invest brokerage accounts belonging to one tax person, an initial budget near 300,000 RUB growing toward 1,500,000 RUB, and a decision horizon ending 2027-12-31. External emergency funds are outside this investment portfolio; uncommitted brokerage cash remains a distinct reserve and alternative. The planning assumptions are 0.04% commission per operation and 15% flat income tax through the horizon, subject to verification; 17% is a hypothetical sensitivity. Margin, credit, borrowing, and short positions are forbidden. The owner is not a qualified investor, so qualified-only bonds cannot pass purchase eligibility. Proposed portfolios must fit a modeled 5% combined-stress loss budget against consolidated NAV across all included accounts; realized losses can exceed a modeled scenario. The system compares buy, hold, reduce/sell, and no-trade choices with cash, OFZ, and a deposit when comparable deposit terms are known. A money-market fund may be examined as a separate risky security, not as risk-free cash or an insured deposit.

## First useful release

The MVP is successful when it can:

1. Import all configured T-Investments accounts and reconcile positions, cash, operations, and pending orders.
2. Build fixed-rate bond cash flows and independently validated YTM/YTW, accrued interest, duration, and total-return figures.
3. Aggregate exposure by issue, issuer group, guarantor, sector, currency, coupon type, maturity, and rating.
4. Inventory the bonds accessible through the configured accounts, then screen supported, eligible MOEX issues using executable prices, liquidity, and configurable constraints. Fixed-rate RUB bonds are the first fully validated analytics path; unsupported structures remain visible with explicit exclusion reasons.
5. Compare each candidate with duration-matched OFZ and peer bonds.
6. Produce a buy/hold/reduce/sell/watch recommendation with timestamped sources, assumptions, confidence, downside scenarios, and a proposed position size.
7. Record the decision and later attribute realized outcome to carry, rates, spread, FX, defaults, costs, and model error. Include historical operations and an owner-supplied report/export path when the broker history is incomplete.

Floaters, inflation-linked instruments, robust tax modeling, optimization, AI research, and order submission follow only after the fixed-rate accounting baseline passes its acceptance tests.

## Roadmap

| Phase | Deliverable | Exit gate |
|---|---|---|
| 0 | Data contracts and provider spike | Account and instrument snapshots reconcile; source limits documented |
| 1 | Fixed-rate portfolio ledger and analytics | Golden portfolios and independent yield fixtures match within declared tolerance |
| 2 | Browser portfolio, universe, OFZ curve, filters, and risk dashboard | Point-in-time screens are reproducible and stale data blocks decisions |
| 3 | Issuer evidence and credit scorecards | Every score links to dated evidence; contradictions and missing facts are visible |
| 4 | Portfolio proposals and AI investment memo | Policy-valid recommendations survive walk-forward paper evaluation |
| 5 | Approval workflow and optional broker orders | Idempotency, kill switch, reconciliation, and shadow-mode criteria pass |
| 6 | Multi-user product | Tenant isolation, consent, retention, quotas, support, and disclosures are ready |

## Documentation

The RFCs are the implementation plan and decision record:

- [RFC 0001: Product objective and safety](docs/rfcs/0001-product-objective-and-safety.md)
- [RFC 0002: Architecture and data model](docs/rfcs/0002-architecture-and-data.md)
- [RFC 0003: Analytics, screening, and portfolio construction](docs/rfcs/0003-analytics-screening-and-portfolio.md)
- [RFC 0004: Issuer research and AI decision support](docs/rfcs/0004-research-and-ai.md)
- [RFC 0005: Evaluation, execution, and operations](docs/rfcs/0005-evaluation-execution-and-operations.md)
- [Architecture options and tradeoffs](docs/architecture-options.md)
- [Implementation plan and milestones](docs/implementation-plan.md)
- [Review of draft.xml suggestions](docs/draft-xml-review.md)
- [Owner decisions](questions.md)
- [Provider capability and live-verification register](docs/provider-capabilities.md)

The original requirements are retained in [draft.md](draft.md), and later suggestions are retained in [draft.xml](draft.xml). They are advisory inputs. Where either conflicts with an accepted RFC, the RFC wins.

## Development status

The M0 command and browser scaffold runs with labeled synthetic data. It does not connect to a broker, calculate a real bond recommendation, or prove provider coverage. Live capabilities remain in the [verification register](docs/provider-capabilities.md). No credentials are required for the scaffold. A sandbox credential has been supplied for a separate opt-in read diagnostic, but its 2026-10-31 attempt failed at local TLS trust before a validated HTTP response; it proves neither token acceptance nor owner-account history. A real owner read-only token and historical reports/opening evidence are still pending.

M1 adds optional PostgreSQL-backed synthetic capture with immutable raw pages, point-in-time canonical facts, replay, and all-account cycle status. See [M1 ingestion and local operation](docs/m1-ingestion.md). Capture completeness does not imply a reconciled or decision-ready portfolio; recommendations remain disabled.

M2 adds a capture-pinned synthetic portfolio ledger, fixed-rate RUB cash-flow and yield engine, account-report preview adapters, and matching CLI/browser portfolio views. See [M2 ledger and bond-math operation](docs/m2-ledger-and-bond-math.md). The M1 fixture intentionally remains unreconciled and its bond lacks complete redemption terms; no recommendation is enabled.

M2b adds an [isolated synthetic observation/adjudication contract](docs/m2b-synthetic-observation-adjudication.md) for mock broker/report rows, corrections, transfers and multi-account reconciliation. It has no owner upload or decision route; even a reconciled fixture is never decision-ready.

M3b adds a bounded, sealed **offline synthetic** BASE/ALL catalog projection and a count-conserving T-Invest/MOEX identity cross-check over five invented representative bonds. It also adds independently calculated fixed-rate RUB bond goldens. The research report is never decision-ready, and unresolved publication time, owner eligibility, source rights, and real coverage remain live gates. See [M3b cross-source and golden operation](docs/m3b-cross-source-goldens.md).

M3c blocks generic `30/360` from owner-facing bond prices/yields, screener ranking and dated strategy inputs because its market variant has not been verified. A stable `DAY_COUNT_30_360_UNVERIFIED` code identifies the exclusion; lower-level arithmetic remains research-only. No market variant or live-term certification is implied.

M3d adds a versioned synthetic owner-profile gate: qualified-only inventory stays visible but explicitly ineligible for the non-qualified owner, and investor tests remain unverified. Unknown exact account roster, history, and opening basis appear as proposal gaps; no live recommendation is enabled. See [M3d owner profile and eligibility](docs/m3d-owner-profile-eligibility.md).

M3 adds a six-bond **partial synthetic** universe, order-book/liquidity and curve facts, a capture-pinned deterministic screen, reason codes, and CLI/browser/CSV views. See [M3 universe and screener operation](docs/m3-universe-and-screening.md). This is research only: it neither proves live market coverage nor enables recommendations.

M4b adds a library-only, in-memory **synthetic research rights and correction journal**. It tests exact purpose-scoped source grants, retained policy/artifact bytes, explicit search gaps, and dated claim corrections without changing live HTTPS acquisition or creating an owner decision path. Every projection remains non-decision-ready. See [M4b synthetic research journal](docs/m4b-synthetic-research-journal.md).

A separate [synthetic severe-risk review exercise](docs/synthetic-risk-review.md) shows evidence-backed blacklist proposals, an invented reviewer transition, expiry/revocation/correction and issuer-mapping conflicts in CLI/browser read-only views. Every state blocks synthetic buying; none is a live denylist, sell instruction, recommendation or order. Real severity criteria, reviewer authentication and durable evidence remain open.

M4 adds **synthetic, partial** issuer dossiers, source/claim provenance, period-aware credit features, mapping-review gates, and a rights-gated direct-document acquisition boundary. See [M4 issuer dossier operation](docs/m4-issuer-research.md) and [M4 acquisition boundary](docs/m4-acquisition.md). The browser and CLI show hypothetical evidence and explicit gaps; live web discovery, secure retained documents, durable corrections, and no-issuer-API end-to-end research remain open. Recommendations remain disabled.

M5 adds deterministic scenario and single-lot policy engines with isolated, labeled synthetic tests. The owner-facing `bondctl proposals` and `/proposals` views are deliberately **abstaining previews**: the captured accounts are synthetic and unreconciled, scenario inputs and future exit/cost evidence are not decision-ready, and no order is proposed. They show gate failures and unpriced/blocked cash, OFZ, deposit, hold, and replacement alternatives. The full portfolio optimizer, live proposal persistence, shadow evaluation, and actionable proposal gate remain open. See [M5 scenarios and proposal previews](docs/m5-scenarios-and-proposals.md).

M6 adds a bounded, capture-pinned **synthetic AI-memo preview** with structured bull/base/bear slots, citations, contradictions, unknowns, and invalidation triggers. Unsupported arguments remain empty rather than invented. A deterministic validator checks its claims against retrievable evidence and the blocked M5 policy result; weak evidence or model failure yields `WATCH`/abstention. The model is mock-only, and the case fixtures are provisional synthetic tests, not expert-reviewed historical evaluation. There is no live AI provider, recommendation, or order path. See [M6 evidence-grounded memo operation](docs/m6-ai-memo.md).

M6b freezes a separate ten-case, byte-backed **synthetic memo regression corpus** with line-anchored claims, point-in-time selection, pinned versions, expected states/citations and adversarial JSON/output tests. It is library-only and never decision-ready; it is not expert-reviewed historical evaluation. See [M6b frozen memo cases](docs/m6b-frozen-memo-cases.md).

M7 adds a native, no-Docker/no-PostgreSQL/no-credential **full synthetic analysis call** and the same once-daily/on-demand browser pipeline. It archives a checksum-verified synthetic capture and stage manifest so subsequent CLI/browser commands can inspect the same pinned run, and keeps prior completion separate from failure. `bondctl backtest` is limited to one frozen hypothetical window and reports `INSUFFICIENT_EVIDENCE`, not a historical profitability result. The operator can pause new analyses; no execution path exists. Live replay, shadow evaluation, encrypted production backup and promotion gates remain open. See [M7 native analysis and replay operation](docs/m7-native-analysis-and-replay.md).

M7h adds a separate, library-only **two-window frozen synthetic replay corpus** with retained source bytes, independent opening portfolios and same-start-NAV cash/OFZ/unchanged comparisons. It includes dated disappeared-bond events and illiquidity without feeding retrospective labels into decisions. Sparse headline/tail/calibration metrics stay undefined, and every result remains `INSUFFICIENT_EVIDENCE`; the owner CLI/browser and promotion gates are unchanged. See [M7h synthetic multi-window replay](docs/m7h-synthetic-multiwindow-replay.md).

M7b extends that mock-only workflow with a versioned run package containing the frozen analysis configuration, all six stage result payloads, and a dated two-account **hypothetical** report fixture. Run-ID inspection and comparison use those archived bytes; replay refuses changed analytical assumptions. One fixture account deliberately fails cash reconciliation, so the owner-facing proposal and every memo still abstain. The older M7 synthetic archive format is not silently upgraded; rerun with M7b for a new package. This does not accept or archive real owner reports.

M5b adds a separate, guarded **hypothetical synthetic optimizer demo** after M7. It compares no trade, cash, a priced synthetic OFZ, and any fully documented deposit against a bounded lot-rounded portfolio search and a greedy baseline. It reports costs, stress, and limit slack; it does not use the owner capture or enable recommendations or orders. The owner `proposals` path remains abstaining. See [M5b optimizer research preview](docs/m5b-optimizer.md).

M5c adds an optional, create-only **linked hypothetical counterfactual artifact** for a verified native run. It carries optimizer comparisons, provisional costs and stress, a citation-validated synthetic memo, and final evidence-gap abstention in CLI and browser views. Its invented prices and issuer note do not come from the parent owner capture, and the parent six stages remain unchanged. Counterfactual buy/sell patterns are not recommendations. See [M5c linked hypothetical decision research](docs/m5c-linked-hypothetical-decision.md).

M5d adds a separate, guarded **hypothetical dated-cash-flow research demo**. It counts only buyer-entitled fixed-rate RUB payments due by the Moscow end-2027 horizon, and requires an explicitly hypothetical, costed exit assumption for a surviving bond. A verified dated projection proof gates scenario and optimizer arithmetic; undated legacy fixture totals and M1e unknown-publication observations do not qualify. The demo remains one piece/lot, one lot/instrument, mock-only, and never produces owner proposals or orders. See [M5d dated-horizon research operation](docs/m5d-dated-horizon-cashflows.md).

M5e adds a separate, library-only **synthetic dated strategy comparison and replayable audit**. Seven invented HOLD/BUY/REDUCE/SELL_TO_CASH/CASH/OFZ/DEPOSIT alternatives share an opening NAV and 2027 horizon, with two explicit tax lots, side-specific costs, settled-cash and liquidity checks, dated receipts, and interim/terminal stress. A highest numeric counterfactual never becomes an owner recommendation: the result always `ABSTAIN`s and creates no order plan. Its optional create-only plaintext audit is for synthetic fixtures only. See [M5e dated strategy and synthetic audit](docs/m5e-dated-strategy-audit.md).

A separate opt-in [synthetic cash/fund sensitivity](docs/fund-cash-synthetic-sensitivity.md) compares invented lot-rounded money-market-fund and cash cases at 5%/10% of 300,000/1,500,000 RUB, with 15% planning and 17% hypothetical tax cases, spread, fees, 2% fund stress and reserve checks. This is not a TMON quote or forecast; every result abstains and the owner proposal path is unchanged.

A separate opt-in [synthetic policy-variant exercise](docs/synthetic-policy-variants.md) compares provisional cash, concentration, duration, liquidity, freshness and minimum-net-benefit thresholds at both planning budgets. The 5% modeled stress cap and 300-second hypothetical proposal quote gate remain fixed. Invented economics, including a 15%/17% tax ranking reversal case, are research diagnostics only; no owner limit is approved or recommendation enabled.

M1b adds an **offline-only** loopback T-Invest REST contract probe for ordinary accounts, positions/cash, active orders, and cursor-paginated operations. It is a developer test module, not wired to the CLI, browser, owner analysis, or live provider. Its partial snapshots always block decisions. Bond terms/quotes, MOEX/CBR adapters, live protocol validation, and account reconciliation remain open. See [M1b offline provider contracts](docs/m1b-provider-contracts.md).

M1c adds a separate **offline-only, one-bond** T-Invest REST contract probe for bond list/terms, dated coupon/event/accrual observations, and order book/trading status. Exact clean/dirty arithmetic can be displayed for a tightly gated RUB fixture but remains indicative only; unsupported terms, stale/missing data, and non-RUB without FX suppress even that display. Unverified principal history blocks every decision price. It has no CLI/browser/live/owner-order connection and never becomes decision-ready. See [M1c bond and market contracts](docs/m1c-bond-market-contracts.md).

M1d adds separate **offline-only MOEX/CBR reference fixtures**: bounded ISS listing pagination and identifier checks, plus exact basis-point normalization of a manually transcribed CBR 12-tenor curve row. MOEX's authenticated schema and profit-use rights are unresolved, the CBR fixture is not a SOAP/HTML adapter, and neither output is decision-ready or wired to the owner workflow. See [M1d reference coverage contracts](docs/m1d-reference-coverage.md).

M1e adds an **ephemeral synthetic research bridge** across those account, bond and reference fixture contracts. Unknown provider publication time stays unknown: no observation enters the decision-grade canonical store or historical backtests, and no raw account payload is persisted. Exact-unit and retrieval-time checks surface data gaps without enabling owner actions. See [M1e temporal bridge](docs/m1e-temporal-bridge.md).

M1f adds an explicitly guarded **synthetic coverage probe** for three invented ordinary accounts and bounded BASE/ALL bond inventory with one detailed issue. Run `go run ./cmd/bondctl coverage-probe -synthetic-fixture -json` in native mock mode, or visit `/coverage-probe?synthetic_fixture=1` and `/api/coverage-probe?synthetic_fixture=1`. The output is sanitized counts, gaps, and a hash of an in-memory raw-source manifest; it remains `COVERAGE_UNKNOWN`, does not establish all owner accounts or eligibility, and is never decision-ready. See [M1f capture coverage](docs/m1f-capture-coverage.md).

M1g adds a separate **disabled authenticated read transport** for the documented T-Invest REST methods, exercised only through fake HTTP/token tests. It has a pinned HTTPS origin, no order methods, no CLI/browser live invocation, and no owner-data persistence. Any future bounded coverage result still remains `COVERAGE_UNKNOWN` and non-decision-grade. Real response defaults, token scope, history, quotas and rights require verification before enabling it. See [M1g read-only adapter](docs/m1g-readonly-adapter.md).

M1h extends that unactivated adapter with a mock-backed capability observation for token-visible `GetAccounts(ALL)`, user-level `GetInfo`, and observed `GetUserTariff` unary limits. It compares an explicitly supplied open/closed ordinary roster in memory and returns only sanitized counts, source hashes/times, and gaps. A matching roster does not prove all owner accounts, closed-account history, per-bond eligibility, or stable quotas. It does not enter CLI/browser owner analysis, canonical/PG storage, proposals or orders; decisions remain disabled. See [M1h account capabilities](docs/m1h-account-capabilities.md).

M1i adds an unactivated, mock-only full-body `Bonds(BASE/ALL)` inventory contract with a separate 32 MiB per-response cap, bounded streaming JSON parsing, UID/subset and ambiguous-secondary-ID checks, and redacted counts/hashes/times. It cannot prove the provider or MOEX universe complete, nor owner eligibility; `COVERAGE_UNKNOWN` and `DecisionReady=false` remain. It has no live owner route or persistence. See [M1i universe contract](docs/m1i-universe-contract.md).

M1j adds an unactivated, fake-transport historical-operations contract for an explicitly expected open/closed ordinary roster. It preserves bounded cursor pages and repeated mutable provider IDs privately, while deliberate summary access yields owner-scoped aggregate diagnostics. No broker-report/opening-balance reconciliation or complete owner-history claim follows; `COVERAGE_UNKNOWN` and `DecisionReady=false` remain. There is no owner CLI/browser route or persistence. See [M1j history contract](docs/m1j-history-contract.md).

M1l adds a private fake-transport-only, same-process in-memory checkpoint/resume exercise for that history contract. It rechecks the roster after interruption, preserves raw-page hashes and retrieval-time correction visibility, and fails closed on partial, changed or stale fixture responses. This is neither durable owner-history capture nor an atomic provider snapshot; no owner-facing route or plaintext persistence is added. See [M1l guarded history sequence](docs/m1l-guarded-history-sequence.md).

M1m adds a separate, explicitly opt-in `bondctl sandbox-probe` command for **one read-only sandbox account-list request**. It pins the sandbox HTTPS host, emits only status/count/schema-presence diagnostics, and never enters the owner analysis, archive, browser, or recommendation path. M1n adds fixed redacted local failure-stage codes after an initial sandbox attempt ended without a usable status; its development tests still use mock tokens and fake transport. See [M1m sandbox read probe](docs/m1m-sandbox-read-probe.md).

Local development uses native Go and PostgreSQL tools; Docker and Docker Compose are unavailable on this computer. From the repository root, the current mock commands are:

```sh
go run ./cmd/bondctl run -config configs/local.example.json
go run ./cmd/bondctl status -config configs/local.example.json -json
go run ./cmd/bondctl analyze -config configs/local.example.json -json
go run ./cmd/bondctl analysis-status -config configs/local.example.json -json
go run ./cmd/bondctl serve -config configs/local.example.json
```

`run|status` remain the legacy M0 source-status check. `analyze` runs the full synthetic capture, portfolio, screen, issuer, proposal and memo chain; `analysis-status` shows its separate stage/failure/last-complete status. `serve` runs that full synthetic chain on startup, daily at the configured Moscow time, and from the loopback-only `/analysis` page. Stop the server with Ctrl+C. The configured `var/status.json` remains local M0 state; M7 synthetic capture bundles and manifests are stored alongside it with versioned hashes. None is live market evidence. M7c additionally stores the same six-stage synthetic analysis in PostgreSQL: compute remains private, transient native synthetic staging, while verified capture/package/manifest bytes are atomically archived in PostgreSQL. This is not live canonical ingestion or owner evidence; ABSTAIN remains. See [M7c PostgreSQL synthetic archive operation](docs/m7c-postgres-parity.md).

For M7c/M7d, install PostgreSQL natively and create a new empty database or isolated empty schema. Set `BOND_SCREENER_DB_DSN` and use `configs/ingestion.example.json`. First use applies ordered migrations 0001–0008; an attested M7c v7 schema upgrades atomically to v8, while untracked or drifted schemas are refused. An existing manually migrated 0001-only database is deliberately refused because its historical migration provenance is unverified. Do not stamp it as verified or point this synthetic path at owner data. No container runtime is needed.

M7d adds a separate, create-only encrypted vault for an exact invented historical-report fixture, with metadata-only browser/API views and an encrypted export/verification drill. Legacy v2 M7b/M7c synthetic packages contain those invented CSV bytes in plaintext, so this is **not** end-to-end report confidentiality or permission to ingest a real statement. Vault copies are created after their parent run and never retroactively become historical inputs or lift ABSTAIN. See [M7d synthetic report vault operation](docs/m7d-encrypted-synthetic-report-vault.md).

M7e writes a v3 **raw report-input-free synthetic run package**: invented CSV bytes become exact source/version/retrieval/hash/length metadata in new native and PostgreSQL archives. Exact old v2 synthetic packages stay stored as written and replayable, but their readback is a redacted projection. Six stage payloads and capture archives still contain derived synthetic account detail; neither v3 nor the vault makes this workflow safe for real owner reports. All runs remain ABSTAIN. See [M7e run-package operation](docs/m7e-report-free-run-package.md).

M7f adds a library-only, native PostgreSQL **synthetic encrypted backup/restore drill** for a dedicated test database: bounded custom-format dump, authenticated encrypted create-only export, fresh-target single-transaction restore, and migration/run-replay/vault-link verification. It has no owner CLI/browser route and is not a production backup or real-data confidentiality claim. Key custody, rotation, retention, source SQL trust, full RPO/RTO and live promotion remain open. See [M7f backup drill](docs/m7f-encrypted-backup-drill.md).

M7g adds a separate library-only **protected synthetic run archive**. Its mock capture, frozen configuration/report descriptor, and all six stages are computed in memory, validated, then sealed together into one create-only encrypted file without plaintext staging in this new path. Readback recomputes the stages; authenticated ciphertext can be copied to a fresh private directory, and retention eligibility is dry-run only. Existing native/PostgreSQL analysis and older archives remain plaintext synthetic workflows, and this is not permission to ingest owner data or a production key/backup policy. See [M7g protected synthetic archive](docs/m7g-protected-synthetic-archive.md).

Configuration belongs in versioned files with a schema. Credentials belong in environment variables or a secret manager and must never be committed, copied into fixtures, or logged. Root `.env`/`.end` and their local variants are ignored as a safety net; keep local token files readable only by their owner. Local checks are `go fmt ./...`, `go vet ./...`, and `go test ./...`; integration tests should use recorded/redacted fixtures by default.
