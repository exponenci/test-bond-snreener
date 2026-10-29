# Provider Capability and Verification Register

- Status: Unverified for live use
- Updated: 2026-10-29
- Evidence available: synthetic fixtures and the prior source survey in [architecture options](architecture-options.md); no account token, live account read, five-bond mapping, or terms review in this milestone

M1 adds durable synthetic two-account capture and replay. This exercises connector and storage behavior only; every live capability in the table remains unverified.

M1b adds an isolated **offline loopback** REST contract probe for four account-side methods. It does not connect to T-Invest or join the owner workflow. The current official T-Bank documentation supports the request/field mapping in [M1b contract notes](m1b-provider-contracts.md), but there is no live response, token, observed quota, account reconciliation, or bond coverage proof. Synthetic `httptest` success is not interoperability evidence.

M1c adds a separate, one-UID **offline bond/market fixture probe** for documented bond lists/terms/events/accruals and order book/status shapes. It confirms only our deterministic normalization and refusal behavior against invented HTTP responses, not live field compatibility, complete bond coverage, account eligibility, or executable pricing. See [M1c contract notes](m1c-bond-market-contracts.md).

M1d adds isolated **offline MOEX/CBR reference fixtures**. The MOEX `securitieslisting` path and `start` pagination are documentary, but its authenticated response columns and investment-use license are unverified; no live listing is captured. The caller-supplied ISIN comparison is not a pinned T-Invest UID/source-hash join or cross-provider mapping proof. CBR's dated 12-tenor `% p.a.` table is normalized only from a synthetic typed transcription, not a SOAP/HTML response. Both remain non-decision-ready. See [M1d contract notes](m1d-reference-coverage.md).

M1f composes the offline account and bond probes into a guarded three-ordinary-account synthetic fixture. It checks bounded source presence and hashes, cursor pages, repeated/conflicting mutable operation IDs, BASE/ALL UID inventory, and one detailed bond. This is fixture collection, not a live T-Invest account-roster, all-owner-account, owner eligibility, complete MOEX, or historical ledger proof. The output remains `COVERAGE_UNKNOWN`. See [M1f coverage contract](m1f-capture-coverage.md).

M3 extends the synthetic capture with six hypothetical accessible bonds, per-bond qualification/trading flags, bid/ask depth, 20-day liquidity windows, and three hypothetical curve tenors. Its `SYNTHETIC_PARTIAL` coverage marker explicitly means neither the live T-Invest accessible inventory nor the complete MOEX bond universe has been checked. Unknown owner qualification/test status and absent bid/ask remain blocking gaps, not inferred permission or executable prices. Apply migration `0004_market_sources.up.sql` after migration 0003 before running this fixture with PostgreSQL.

This is a checklist for the M0 provider spike, not a claim that a source is complete or licensed for production. Record each probe's request shape, observation time, response checksum or redacted fixture, provider documentation version, and unresolved issue. Never place a token, account identifier, personal data, or unredacted sensitive response in this file.

| Capability | Intended source | Current proof | Required live check and fallback |
|---|---|---|---|
| Ordinary accounts, portfolio, cash, blocked positions, pending orders | T-Invest | Offline four-method REST-shape probe only | Read every configured ordinary account and reconcile account-level and consolidated totals. Probe excludes non-ordinary accounts and rejects unrepresented derivatives; no atomic multi-account capture. Block recommendations on incomplete state. |
| Historical operations, coupon, amortization, commissions, tax withholding, transfers | T-Invest; owner report/export | Offline cursor-pagination shape test only | Establish earliest available date, pagination, mutable IDs/corrections, units, and opening balance. Import a report when history is insufficient; mark unresolved cost basis and duplicate conflicts. |
| Bond identifiers, terms, schedule, offers, qualification, trading state | T-Invest with MOEX/reference cross-check | One-UID T-Invest and bounded MOEX offline fixture normalization; no live cross-source mapping | Obtain licensed MOEX schema/response, map at least five representative issues across sources, then check current/historical terms, amortization, multiple cash flows, delists/defaults and account eligibility. Unsupported structures remain inventory-only. |
| Executable quotes, depth, lot size, turnover, historical liquidity | T-Invest and MOEX | One synthetic unary order-book/status shape; exact indicative quote arithmetic, not an executable price | Check bid/ask timestamps, quantity, clean/dirty convention, units, history gaps, rate limits, accrued synchronization, and storage terms. Last trade alone cannot justify a proposed order. |
| OFZ benchmark curve and market calendar | CBR and/or MOEX | Offline transcription of CBR 12-tenor table shape only; no calendar adapter | Verify actual CBR response, historical retrieval, publication time, revisions, holiday coverage, curve fit, and permitted storage. Missing decision-grade curve blocks relative-value claims. |
| Issuer statements, ratings, payment/covenant events | Official issuer, exchange, regulator, rating sources | Mock only | Verify permitted retrieval and storage, publication/effective dates, identity and period. Keep coverage gaps and contradictions visible. |
| Bank deposit comparator | Owner-selected dated public/bank offer or supplied terms | No source selected | Verify rate, term, minimum, early-withdrawal conditions, tax treatment, availability, and as-of date. Otherwise show deposit as unpriced; no automatic deposit opening. |
| Provider quotas, retention, redistribution, and pricing | Current official terms for each source | Unverified | Review before live ingestion and again before any external-user deployment. Do not infer redistribution rights from public access. |

## Live exit evidence

M0 implementation may exit its mock-scaffold gate with a native Go server/CLI, configuration schema, deterministic fixtures, tests, and explicit `mock` status. It cannot pass the separate live-data gate until the owner supplies read-only access and any historical reports needed for reconciliation. The live gate requires a redacted account read, five representative cross-source bond mappings, documented source terms, observed quotas and date/price conventions, and a failure-mode test for gaps. Record the probe result and any RFC changes before enabling live recommendations.

Representative mappings should include a plain OFZ, a corporate fixed-rate bond, an amortizing issue, an issue with an offer, and a currently restricted or unsupported issue where available. These are coverage categories, not claims that a particular instrument exists or is available to the owner.
