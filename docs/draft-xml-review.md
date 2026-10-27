# Review of `draft.xml` Suggestions

- Status: Reviewed
- Review date: 2026-10-27
- Authority: Advisory input; accepted RFCs remain authoritative

## Summary

`draft.xml` is a YAML-like design proposal despite its filename and leading `yaml`/`Copy` text. It usefully adds implementation slices, performance measures, DV01, alert candidates, CLI/API examples, and fixture ideas. It also mixes MVP and later scope, current facts and hypothetical 2026 events, canonical data and derived snapshots, and observations with trade actions. The project adopts the useful concepts below with corrections.

## Disposition

| Suggestion | Decision | How it is incorporated |
|---|---|---|
| XIRR and time-weighted return | Adopt | M2 and RFC 0003 now require both, with explicit external-flow classification and failure states |
| Return attribution | Adopt incrementally | M2 begins with income, pull-to-par, rate/spread residual, FX, trades, and costs; stronger curve/spread attribution follows validated curves |
| DV01 and duration buckets | Adopt | Added to M3 and RFC 0003 alongside duration |
| CLI commands | Adopt | `portfolio summary`, `bond analyze`, `screener`, and `alerts` are milestone slices; `backtest` waits for a safe replay layer |
| Versioned HTTP endpoints | Correct | Build versioned application services first; finalize HTTP schemas only after canonical identifiers, money, provenance, and pagination are settled |
| Issuer-wide breadth, spread, and volume alerts | Adopt with constraints | Store configurable observations with coverage and evidence; they trigger review/policy checks, never direct trades |
| Credit state `NORMAL/WATCH/DISTRESS` | Adopt as a view, not truth | Derive a versioned state from evidence and policy while retaining underlying events and uncertainty |
| Fixed and floating bonds in foundation fixtures | Narrow | Fixed-rate RUB bonds remain the validated baseline; floaters require reference-rate fixing and scenario conventions before production support |
| Probabilistic 1–20 day forecasting | Defer | Requires a separate RFC and incremental out-of-sample value after deterministic screening and execution costs |
| Detailed domain/schema sketch | Correct | Use normalized effective-dated records; ratings and group membership are histories, not issuer scalars; offers/calls are events, not date arrays |
| Cash-flow key `(instrument, payment_date)` | Reject | Multiple coupon, amortization, correction, and source-version components may share a date; use stable event identity/version |
| Position values as canonical mutable rows | Correct | Operations are ledger truth; positions and market values are timestamped reconciliation/valuation snapshots |
| T-Invest market data “via Finam bridge” | Reject | No verified basis and it contradicts the direct T-Invest connector boundary; any Finam integration would be a separately researched provider |
| Scraping rating agencies | Defer/restrict | Prefer official/licensed feeds and permitted documents; Phase 0 must verify access, storage, and redistribution terms before automation |
| Alert action “technical default ⇒ SELL immediately” | Reject | A confirmed event blocks unsafe actions and opens urgent review; liquidity, recovery value, executable price, and policy still determine a recommendation |
| “Covenant breach ⇒ REDUCE” | Correct | Treat as evidence and a configurable policy trigger, not a universal action |
| OFAC/sanctions filtering as written | Generalize | Before external release, determine applicable jurisdictions and obligations; do not hardcode an unexplained foreign regime into analytics |

## Corrections to examples

The named Baltic Leasing, Etalon Finance, RUSAL, dates, prices, defaults, covenant events, and ISIN mappings in `draft.xml` are not accepted as historical facts. Some examples appear synthetic, future-dated relative to the original project material, internally mismatched, or unsupported by citations. They may inspire test shapes only after being replaced with clearly synthetic identifiers or verified point-in-time source records.

The phrase “bond YTM minus O/N” is not the selected spread definition. The baseline remains yield relative to a duration-matched OFZ curve, with later Z-spread work as described in RFC 0003.

## Fixture plan derived from the draft

Create neutral synthetic fixtures instead of copying apparent real-world claims:

1. `SYNTH_FIXED_PREMIUM`: premium fixed-rate bond with regular coupons.
2. `SYNTH_AMORT_OFFER`: amortization and investor offer, including two event components on one date.
3. `SYNTH_ISSUER_BREADTH`: several issues widen and fall together with controlled missing quotes.
4. `SYNTH_CREDIT_EVENT`: verified-like payment delay followed by cure/default branches and recovery scenarios.
5. `SYNTH_FX_SHOCK`: foreign-currency cash flows translated through timestamped CBR rates.
6. `SYNTH_EXTERNAL_FLOW`: deposits and withdrawals demonstrating XIRR versus TWR behavior.

Fixtures must state calendar, day count, settlement, accrued-interest convention, clean/dirty quote convention, fees, taxes, and expected independently calculated outputs.

## New implementation notes

- Alert definitions need version, lookback window, threshold, minimum issue coverage, price side, stale-data handling, severity, evidence references, and cooldown/deduplication.
- Performance APIs need separate portfolio value, external flow, income, trade, fee, and tax events; transaction type `DIVIDEND` is not a bond-ledger substitute for generic cash-flow classification.
- Instrument APIs should accept stable internal/provider identifiers and return ISIN as a mapped identifier; ISIN alone is not the canonical route key.
- Recommendation responses need snapshot ID, policy result, confidence semantics, alternatives, scenarios, provenance, and model/config versions beyond the short draft response.
- News or disclosure ingestion must preserve publication time, effective time, document checksum, retrieval time, issuer mapping, and verification state.
