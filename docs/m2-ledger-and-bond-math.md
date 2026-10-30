# M2 portfolio ledger and fixed-rate bond math

M2 adds a reproducible, read-only accounting and fixed-rate RUB analytics path over one completed synthetic capture. It does not enable recommendations or orders. The M1 fixture remains deliberately unreconciled: account A lacks a complete opening balance and operation history, and its bond lacks terms needed to establish redemption. These become visible incidents and `UNSUPPORTED` states, never inferred zeros or cash flows.

## Run locally

Apply `migrations/0001_foundation.up.sql`, `0002_ingestion.up.sql`, and `0003_portfolio_analysis.up.sql` to a disposable native PostgreSQL database. Set `BOND_SCREENER_DB_DSN` in the environment and select `ingestion_backend=postgres` in `configs/ingestion.example.json`. No Docker runtime is needed.

```sh
go run ./cmd/bondctl run -config configs/ingestion.example.json
go run ./cmd/bondctl portfolio summary -config configs/ingestion.example.json -json
go run ./cmd/bondctl bond analyze -config configs/ingestion.example.json -isin SYNTHETIC0001 -json
go run ./cmd/bondctl serve -config configs/ingestion.example.json
```

The browser exposes `/portfolio`, `/bond?isin=...`, `/api/portfolio`, and `/api/bond?isin=...`. The CLI and browser call one versioned application service. `run` and server startup capture and persist an immutable portfolio analysis; server mode repeats the cycle daily at the configured Moscow time. Stop the server with Ctrl+C. Revert `ingestion_backend` to `file` to disable PostgreSQL capture and portfolio analysis without deleting stored evidence.

The service pins a completed capture run, filters facts by publication, retrieval, observation, and effective time, and hashes selected fact IDs. A saved analysis includes capture ID, engine version, input hash, fact-set hash, result hash, and JSON result. Rows are append-only. Logs contain capture and analysis IDs, reconciliation state, and incident count; they omit account references, reports, and tokens.

## Historical account reports

Two versioned synthetic CSV adapters accept operations and explicit opening cash/lots. Both use integer kopecks, UTC timestamps, stable event IDs, publication times, and SHA-256 of the exact source bytes. The opening has an explicit `complete` assertion. Without it, calculated cash and basis remain undefined. Duplicate/conflicting events and unpaired account transfers cause incidents. Account transfers cancel in consolidated external flow. Actual commission and tax operations are distinct expenses; configured 0.04% and 15% rates remain planning assumptions. Signed tax corrections are supported; fee refunds and coupon reversals currently raise invalid-operation incidents and block reconciliation rather than altering cash silently.

Pass both `-statement-file` and `-opening-file` to `bondctl portfolio summary` for a local, nonpersistent preview. Preview files are read but never stored or logged. A report retrieved after the market/broker capture yields an analysis at retrieval time with `historical_replay=false` and an explicit warning; it cannot change what was known earlier. Retain the original files yourself. Real personal reports remain gated on encrypted storage, retention policy, and provider history validation. The current CSV schema is for labeled synthetic fixtures only.

## Calculation conventions

The bond engine requires complete versioned fixed-rate RUB terms: face value, coupon dates/rate, day count, every principal component, business-day rule, and calendar coverage when adjustment is needed. Multiple principal components can share a date. Coupon on an amortization date accrues on the outstanding principal through that period. Each coupon rounds to one kopeck, half away from zero. The priced analysis path accepts ACT/365F and ACT/ACT by calendar year. Generic 30/360 remains available only as lower-level research arithmetic: its market variant is unresolved, so `bond analyze` returns `UNSUPPORTED` with `DAY_COUNT_30_360_UNVERIFIED`, no calculated price/yield/duration, and no recommendation input. The screener carries the same exclusion code; the dated strategy projector rejects it. The app requires an explicit sourced ex-coupon business-day rule, including an explicit zero when no ex-window applies. Buyer entitlement is checked per coupon against its contractual date and ex-window, including when payment is delayed by a holiday; it never follows the sign of rounded accrued interest. The application converts capture time to the Europe/Moscow market date before analysis.

The app uses an `ASK` quote with explicit `CLEAN` or `DIRTY` convention. It blocks unknown conventions, conflicting simultaneous asks, and quotes more than 24 hours old at capture time. Last trade cannot stand in for an ask. A sourced settlement lag is required, even when it is explicitly zero; positive lag also requires calendar coverage. Missing convention leaves executable yield `UNSUPPORTED`. Clean plus accrued yields dirty at the settlement date. Engine YTM is an annual effective ACT/365 discounted-cash-flow root and may differ from broker/MOEX display methods. Source coupon amounts are checked against generated coupons; disagreement blocks analysis. The browser shows buyer-entitled future flows and separately identifies excluded contractual coupons. Adverse YTW takes the minimum of maturity and explicit full-principal issuer-call scenarios; holder-put yields remain separate because the holder may decline the put. Offer cash redemption may differ from the principal extinguished. Exercise remains uncertain; partial-principal redemption remains unsupported until surviving flows are modeled.

XIRR uses investor-signed dated flows and reports `AMBIGUOUS` for nonconventional sign sequences, including the two-root fixture. TWR requires valuation at each external-flow boundary. Missing marks, opening history, basis, or terminal price leave total P&L, forward return, and attribution undefined. The engine does not manufacture historical market values or a 2027 exit price.

## Verification and open gates

Run `go fmt ./...`, `go vet ./...`, `go test ./...`, and `go test -race ./...`. Synthetic fixtures include the 10% par bond and duration, 400 RUB amortization, 73-day accrued interest, two-root XIRR, account A/B cash, holiday adjustment, irregular coupon, same-date components, premium/discount, offers, malformed terms, FIFO sales, duplicate/corrected operations, and missing history. Opt-in PostgreSQL tests use `BOND_TEST_DATABASE_URL` and a disposable schema.

The live M2 gate remains open until owner access and exports permit real all-account reconciliation, five cross-source instrument checks, source term/quote validation, and independent live yield comparison. Unsupported coupon structures remain inventory-only. Dated valuation history for TWR, full attribution, and forward scenario returns require additional sources or later milestone work. The synthetic capture cannot prove live data quality or profitability.
