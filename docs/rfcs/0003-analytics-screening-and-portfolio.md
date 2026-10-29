# RFC 0003: Analytics, Screening, and Portfolio Construction

- Status: Accepted
- Date: 2026-10-16

## Calculation contract

Generate contractual cash flows from bond terms, calendars, coupon formulas, amortization, calls, puts, and defaults. Fixed-rate RUB bonds come first. Support floaters, indexed bonds, FX-linked settlement, taxes, and complex options only after each convention has independent fixtures.

Calculate dirty price, accrued interest, YTM, yield to each material offer, yield to worst, Macaulay/modified duration, convexity, and cash-flow schedule. Root finding must have explicit bounds and failure states. For callable/puttable or uncertain cash flows, do not present a single YTM as certain.

The initial fixed-rate implementation quotes annual effective ACT/365 discounted-cash-flow yield and declares the convention with the result. Coupon accrual follows explicit issue day count and component rounding; source coupon amounts are checked rather than silently replaced. Buyer entitlement excludes coupons after their contractual or ex-date even when a holiday delays payment. The first adverse YTW path takes maturity and full-principal issuer calls; holder puts remain separately reported optional scenarios. Offer cash price may differ from extinguished principal. Partial-principal redemptions remain unsupported until surviving flows are modeled. Engine yields may differ from broker/MOEX display and require comparison before live use.

Historical total P&L equals current liquidation value plus received cash flows minus invested cash flows, fees, and modeled taxes. Report money-weighted XIRR for investor experience and time-weighted return for strategy comparison, with external-flow classification and undefined/error states made explicit. Decision return uses the current executable liquidation or acquisition price and future scenarios; it does not anchor on average purchase price.

## Curve and relative value

Build a timestamped OFZ benchmark curve from eligible, sufficiently liquid issues using a documented interpolation method. Record exclusions and fit quality. Initial corporate relative value may use duration-interpolated OFZ yield:

\[
GSpread_i=YTM_i-Y_{OFZ}(D_i)
\]

This is labeled a benchmark spread. Add zero-coupon and Z-spread analytics later. Compare each issue with its own curve history, same issuer, rating-duration cohort, sector, and investable portfolio alternatives. Winsorization or exclusions must never hide distressed observations.

## Screening pipeline

The pipeline is deliberately ordered:

1. Establish the point-in-time tradable universe and investor eligibility.
2. Reject missing terms, trading restrictions, stale data, and unpriceable cash flows.
3. Estimate executable buy/sell prices and liquidation capacity for the proposed size.
4. Apply hard portfolio, issuer-group, currency, duration, rating, maturity, and liquidity limits.
5. Compute net scenario returns and credit/rate/FX/liquidity risk.
6. Rank the survivors and compare replacement trades after both legs' costs and taxes.
7. Optimize position sizes, then rerun every hard constraint on the rounded-lot proposal.

Liquidity considers bid-ask spread, depth, turnover, zero-trade days, price staleness, and days to liquidate under a participation cap. Last price alone is not executable evidence.

Portfolio rate risk includes DV01 in RUB and maturity/duration buckets in addition to duration. Market alerts such as spread widening, cross-issue falling-price breadth, and price/volume anomalies are configurable observations with lookback, threshold, data coverage, and false-positive context. A disclosure-confirmed payment or covenant event may block new purchases and trigger urgent review, but no alert directly emits or executes an unconditional trade.

## Credit and scenario model

Issuer risk combines dated agency ratings with financial and market signals. Initial deterministic features include leverage, interest coverage, operating cash flow, short-term debt/refinancing need, cash, maturity wall, guarantees, covenant events, auditor qualifications, payment events, spread movement, cross-issue movement, and disclosure freshness. Definitions vary by sector and accounting standard, so raw ratios retain period and source.

At minimum, evaluate:

- parallel and nonparallel rate shocks;
- spread widening by rating/sector plus issuer-specific distress;
- default with configurable recovery and payment timing;
- RUB appreciation/depreciation for FX exposure;
- liquidity haircut and inability to exit immediately;
- combined stress and issuer-group correlation.

Probabilities are calibrated estimates and are shown as such. When calibration is weak, use stress weights and optimize for robustness rather than false precision.

## Portfolio proposal

The optimizer consumes current holdings, eligible candidates, scenario returns, transaction costs, taxes where reliable, lots, cash, pending orders, and limits. It emits the current portfolio, proposed portfolio, trades, objective improvement, constraint slack, scenario distribution, turnover, and reasons no trade may be preferable.

Concentration is aggregated by legal issuer, economic group, guarantor, sector, and common risk factor. Exposure includes principal at risk and scenario-sensitive market value; the chosen definition is displayed. Position limits may only become stricter when data confidence declines.

## Validation

- Golden fixtures cover premium/discount bonds, accrued interest around ex-coupon dates, amortization, offers, holidays, settlement, default, and missing data.
- Yield and duration are compared with an independent implementation and investigated outside declared tolerance.
- Invariants include cash-flow conservation, monotonic price/yield behavior for plain bonds, and portfolio totals matching positions.
- Replacement proposals beat hold/cash/OFZ alternatives after costs under the stated objective and obey limits after lot rounding.

## M3 synthetic implementation boundary

The first M3 screen is a read-only, synthetic research view. It inventories captured bonds, including excluded and unsupported issues, but its six-bond fixture does not prove complete live T-Invest/MOEX coverage. Source coverage and investor eligibility remain separate from analytics support. Qualified-investor and test-restricted issues are visible but do not pass the eligibility screen without owner status verification.

The first curve diagnostic interpolates a single dated/versioned synthetic CBR-style OFZ zero-curve tenor table. Coupon-bond YTM minus this duration-matched zero yield is labeled a *yield gap*, not a Z-spread or pure credit spread. Fit residual is unavailable because no issue-level OFZ fit has yet been performed; live decision-grade use still requires the eligible liquid-OFZ curve and diagnostics described above.

M3 does not combine a current bid-side exit cost with a contractual YTW path. Its provisional ranking, only for fixed-rate bonds with a complete cash-flow path ending within the owner's horizon and no uncertain offer, solves an illustrative hold yield from one-lot buyer cash flows after the buy fee and provisional coupon-only tax. It is not a verified after-tax return. Current bid/ask plus both operation fees is a separate immediate one-lot friction diagnostic. Horizon exit pricing, scenario trading benefit, capital-gain tax, and portfolio constraint satisfaction belong to M5. No M3 screen result is a trade recommendation.
