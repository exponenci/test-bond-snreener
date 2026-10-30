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

## M3b bounded offline consistency and golden fixtures (2026-10-30)

M3b adds a sealed, fake-transport-only projection of the bounded T-Invest BASE/ALL response bodies and an isolated synthetic MOEX identity reconciliation. It accounts for every parsed broker ALL row with one disjoint mapping state and separately counts MOEX rows without a broker match. Five selected synthetic bond probes exercise representative fixture labels; those labels do not authenticate OFZ/corporate classification or investor eligibility. Multiple boards for one MOEX security are allowed, while contradictory identifiers remain visible. All source retrievals must precede the common as-of, but unknown publication time still forbids historical decision use. The output is always non-decision-ready and has no owner route or persistence. See [M3b operation](../m3b-cross-source-goldens.md).

Frozen independent fixed-rate RUB goldens cover exact kopeck cash flows and accrued interest plus yield, duration and convexity for premium/discount, 40% amortization, leap-year irregular periods, ex-coupon, full call/put, holiday-adjusted payment, same-date components, zero and negative yields, and invalid inputs. They use the stated annual-effective ACT/365 discount convention. The current `30/360` branch lacks a sourced market-variant definition and month-end validation, so it is not certified for live terms. These arithmetic fixtures do not turn unverified T-Invest schedules or quotes into decision-grade bond analysis.

## M5 scenario and proposal decision

M5's first scenario engine uses integer RUB kopecks and versioned deterministic shocks. Its gross terminal baseline consists of sourced contractual receipts, explicitly sourced horizon exits, and cash. It does **not** silently include sell commission, capital-gain tax, accrued-interest adjustments, slippage, reinvestment, or deposit interest. Those items belong to a separately stated net proposal comparison and must be estimated from evidence or marked unavailable. A modeled scenario is a sensitivity, not a probability forecast or a guarantee of a maximum realized loss.

The default stress set includes +200 basis points on OFZ rates, a nonparallel curve shock, +300 basis points on corporate spread (+500 for weak credit), a RUB-appreciation FX shock, a 2% liquidity haircut with turnover halved, the largest corporate economic group's zero-recovery default, and their combined stress. Default replaces rate/spread loss on the defaulted group; a nonzero recovery sensitivity credits recovery only at the documented terminal date, not as immediately spendable cash. Delayed recovery beyond the horizon is a separate adverse sensitivity. An OFZ/cash-only portfolio has no invented corporate default. A bond extending beyond the decision horizon needs a sourced horizon exit value and stressed liquidation capacity; otherwise the affected action abstains. Loss is measured against *reconciled decision-time consolidated NAV*, not against foregone gross upside. The 5% modeled budget applies separately to combined-stress interim and terminal NAV shortfalls, with equality allowed; a one-kopeck breach fails. The proposal policy tests **net** stressed wealth: immediate trade costs have already reduced proposed cash, and separately reviewed future tax/exit costs reduce terminal wealth once. An unknown material cost model blocks the trade. A terminal comparison against the no-shock baseline may be shown as an additional diagnostic, but is not the hard budget denominator.

Until owner approval and calibration, the following are conservative, configurable planning hypotheses rather than claims about a suitable allocation: keep at least 10% of verified NAV in uncommitted cash; cap a corporate issue at 2% of NAV, a legal issuer and economic group each at 3%, and a sector at 15%; keep portfolio modified duration at or below one year; do not add a position above three years' duration without a verified, liquid horizon exit; and require liquidation within five business days at at most 10% of measured turnover. Turnover and liquidation estimates need a dated source within seven days of the decision. The synthetic policy binds both buy and sell examples to the owner's provisional four-basis-point commission per operation; a different live tariff needs verified evidence and a policy version change. OFZ sovereign exposure is assessed through rate and liquidity stress rather than the corporate group cap. Weak, unrated, or unmapped credit does not become a new buy on a yield number alone. Apply eligibility, source freshness, pending-order, available-quantity, no-borrowing, and all portfolio limits before ranking and after lot rounding. A current breach triggers an incident and a risk-reduction review, not a fictitious compliant buy.

The optimizer first retains an unchanged/no-trade benchmark and compares a transparent, lot-rounded greedy baseline before a more complex search is justified. Replacement benefit is measured from the present executable bid on the sell leg to the executable ask on the buy leg after both operation fees, accrued interest, slippage, tax uncertainty, and cash/reserve effects. A quoted yield gap is not a trading-profit forecast. Net terminal objective improvement must be positive under stated assumptions; instability under reasonable perturbations becomes a warning or abstention. Cash, an eligible duration-matched OFZ, and a dated deposit offer are separate alternatives. A deposit without verified rate, term, early-withdrawal terms, bank/exposure, and owner-wide tax inputs remains `UNPRICED`; it is never assigned a made-up return or silently treated as broker cash. The ordinary deposit-insurance limit is per depositor *per bank* and may be exceeded near the owner's 1.5 million RUB target; exceptional higher limits require separate verification ([Bank of Russia](https://www.cbr.ru/faq/bank_s)). Deposit-interest tax depends on annual aggregate interest and the applicable exempt amount, not a flat 15% deduction from each offer ([Federal Tax Service](https://www.nalog.gov.ru/rn62/news/activities_fts/16639281/)). These rules and terms must be rechecked for the actual decision date.

The 5% snapshot scenario gate can be passed repeatedly while cumulative wealth falls. A flow-adjusted high-water drawdown monitor must therefore halt new risk when verified contribution/withdrawal history and historical NAV exist. Until then its state is `UNAVAILABLE`, never a fabricated pass. The M1 owner fixture is synthetic, partial, and unreconciled, so its M5 screen must remain a blocked research preview with no actionable lots or live recommendation. An isolated, explicitly reconciled synthetic fixture may exercise the positive policy path in tests but cannot certify owner readiness. Immutable proposal records carry capture and portfolio references, selected evidence and timestamps, input/result hashes, scenario/policy/optimizer versions, gate results, alternatives, and output. The additive M5 persistence schema is synthetic-only until encrypted live retention, lineage checks, and a trusted write path are verified.

The initial synthetic scenario fixture represents forward receipts as an undated aggregate. It conservatively rejects positive aggregate receipts for any bond maturing after the horizon; dated, source-pinned payment schedules are required before those coupons can enter a horizon decision. Synthetic within-horizon maturity tests assume receipt by the horizon, but live settlement-date and holiday validation remain open. A half-turnover stress must test interim liquidation capacity for every nondefaulted holding, not only bonds needing a terminal horizon sale; an infeasible liquidation window causes abstention rather than an apparently executable stressed mark.

The first one-lot policy binds a provisional 4-basis-point operation fee, rejects known open pending orders, aggregates legal-issuer exposure separately from issue and economic group, and blocks multi-group corporate portfolios while guarantor/common-factor correlation remains unmodeled. Its priced OFZ comparator is restricted to a same-capital, all-cash starting portfolio with a reconciled one-lot dirty ask, known fee, and no invented slippage/tax discount. These restrictions are conservative synthetic-preview gates, not a substitute for the full exposure model or a live benchmark validator.

## M5b bounded synthetic portfolio comparison (2026-10-29)

The M5b follow-up adds a bounded, deterministic lot-vector search solely for an explicitly reconciled hypothetical synthetic portfolio. It reports the unchanged portfolio, a one-lot-at-a-time greedy baseline, the best fully checked vector within the declared state cap, trade legs, net terminal wealth, and signed constraint slack. It is a research demonstration, not a live recommendation or an order plan. The owner capture remains unreconciled and the owner-facing proposal path continues to abstain. No optimizer result has execution authority.

Each vector is rebuilt from pinned one-lot terms and sourced-as-of quote, depth, turnover, accrued interest, tax, and cost inputs. Buy and sell dirty prices are side-specific. Each operation pays the provisional four-basis-point fee; supported synthetic coupon and principal-gain tax inputs are checked against the stated 15% planning rate. A priced sale can reduce future tax-bearing holdings, but a buy must fit opening settled cash: same-snapshot sale proceeds are not presumed settled. Immediate fills cannot exceed visible side depth or same-day turnover at the participation cap. A multi-day fill would require fresh quotes and a separate proposal.

The objective is deterministic base terminal wealth after trade and reviewed future costs. It is not a probability-weighted return forecast. Every rounded portfolio is rechecked for consolidated NAV cash reserve, corporate issue/legal issuer/group/sector concentration, currency, duration, sourced liquidation, and both interim and terminal combined-stress loss against the original reconciled NAV. Current breaches produce an abstaining incident view, not permission for an additive buy. The search is exhaustive only within its explicit small state cap; the greedy baseline and a one-basis-point extra fee-and-slippage check make sensitivity visible without claiming general stability.

Cash, no-trade, OFZ, and deposit are distinct comparisons. Cash includes priced sale legs when existing positions must be liquidated. OFZ is held out of the corporate search and requires a duration- and invested-capital-matched lot-rounded synthetic portfolio with the same dated cost/depth/terms checks; unavailable matching causes abstention. A deposit is priced only from dated simple-interest terms ending at the decision horizon, verified bank exposure within a supplied insurance limit, and supplied owner-wide 2027 interest/exemption inputs; the model calculates incremental provisional tax rather than accepting a caller-supplied net return. Missing terms remain unpriced. This conservative synthetic convention does not establish a live tax or insurance determination.

No schema migration or protobuf order contract is introduced: this is an in-memory, synthetic-only comparison contract and a guarded read-only demo. Post-horizon bonds are unpriced in M5b because the synthetic aggregate does not support a defensible horizon-exit fee, slippage, and capital-gain tax calculation. Live use still requires account reconciliation, settled-funds and settlement chronology, dated actual cash flows and horizon exits, verified costs/taxes/deposit terms, broader correlation and guarantor modeling, owner-approved limits, and RFC 0005 evaluation gates.

## M5c linked counterfactual scope (2026-10-29)

The optional linked M5c artifact freezes several independently invented portfolio inputs beside a verified native run on the exact UTC decision date 2026-10-29. Other dates are rejected because static prices, accrued interest and future receipts cannot be safely rolled forward. Its optimizer outputs show after-cost candidate vectors and actual signed slacks, but they are counterfactual research patterns rather than owner decisions. The held cases cannot price the current M5b duration-matched OFZ comparator, and a sell-to-cash vector ties the same cash alternative. Thus the current optimizer cannot authorize held HOLD, SELL, or partial REDUCE from these fixtures. Positive arithmetic in the cash candidate is also not evidence-qualified credit analysis. Every final M5c classification abstains; a follow-on decision contract must address complete evidence, held-portfolio comparators, tax-lot/settlement differences, and sell/reduce objective semantics before positive classifications.

## M5d guarded dated-horizon research scope (2026-10-29)

M5d introduces a **separate** versioned, synthetic-only dated projection and optimizer demo. It does not alter M5c's archived format, replay, six owner stages, or final `ABSTAIN`. The legacy M5/M5b undated aggregate arithmetic remains an unqualified fixture and still rejects post-horizon bonds; it must not be mistaken for dated owner evidence. A M5d caller supplies retained, SHA-checked synthetic terms, trading calendar, settlement lag, dirty basis, liquidity, and any call/default/recovery/exit assumption, each with publication, retrieval, effective time, and explicit synthetic label. Publication and retrieval must precede decision as-of; the future payment date is not a publication date. A valid typed projection proof, rather than a caller's aggregate/hash string, gates the dated scenario and optimizer. M1e observations with unknown publication time cannot pass this boundary.

The projector derives buyer-entitled fixed-rate RUB coupon and principal components after the sourced settlement date, then includes only adjusted **payment dates** through the 2027-12-31 Moscow market-date horizon. Ex-coupon status follows the contractual coupon date and explicit ex-business-day rule, independent of accrued-interest rounding. Holiday-delayed principal whose contractual date precedes settlement, or principal whose contract date equals settlement without an intraday cutoff rule, is blocked because entitlement is unknown. A maturity or call before the horizon with payment delayed beyond it is an unpriced receivable, not a tradable residual bond. A known full issuer call requires a separately pinned notice, exact principal extinguishment, separate cash redemption price, and an explicit coupon-overlap rule. An unresolved option, partial call, or known default blocks the positive path; known recovery is displayed only if its dated payment falls by the horizon. Principal, coupon, receipt, and residual sums are checked and hashed.

A surviving post-horizon bond needs an explicitly **hypothetical** horizon dirty bid/stress mark, slippage, depth, turnover, and five-day liquidation capacity. It is not an executable future quote or decision-grade evidence. The M5d demo admits one piece per lot and at most one lot per instrument, so provisional 4-basis-point operation-fee rounding cannot be incorrectly multiplied across lots. Exit fee is rounded up to kopecks once, and provisional 15% tax is rounded up on supported coupon plus positive capital proceeds over dirty basis; this is not a verified owner tax calculation. Future receipt/cost aggregates are derived from the dated projection and checked against optimizer inputs. No reinvestment or default recovery probability is invented.

For modeled rate shock, M5d uses a conservative **upper bound**, not quoted modified duration or market DV01. If gross positive future receipts are at least dirty price, the implied yield is nonnegative; discounting then favors earlier flows, so zero-discount cash-weighted ACT/365 payment time upper-bounds modified duration. Integer arithmetic computes and rounds that duration and its kopecks-per-basis-point sensitivity upward. Negative-yield, excessive-term, or overflow cases block the dated comparison. The bound is separately derived at the hypothetical horizon exit for the remaining bond. This may overstate loss and cause abstention, but cannot understate the nonnegative-yield first-order rate sensitivity under the stated model. Neither the bounded scenario nor a positive synthetic comparison is a realized-loss guarantee, forecast, proposal, or order. Live owner linkage, verified source availability and future exit evidence, multi-lot tax/fee accounting, effective settlement/reinvestment, credit/default calibration, and RFC 0005 promotion remain open.

## M2b synthetic accounting projection (2026-10-30)

The separate M2b observation v1 projection uses integer kopecks, explicit signed postings and source-pinned logical events. It checks selected cash and positions against a complete mock broker snapshot before disclosing account or consolidated amounts. A paired inter-account cash transfer contributes zero consolidated external flow; a paired securities transfer carries FIFO units, acquisition dates, remaining basis and remaining principal without creating realized gain or external flow. Partial sales and amortization allocate known basis deterministically. Actual fee and tax rows are distinct signed postings, including tax refunds; the planning 4-basis-point commission and 15% tax rate are never inferred as historical postings. Overlapping cash-only results are tested against the existing M2 ledger, but this is a limited separate synthetic projection, not a replacement for that engine.

The v1 model does not establish tax-law basis, commission/refund semantics for all broker operations, corporate actions beyond simple principal amortization, accrued-coupon tax allocation, FX, settlement chronology, or document authenticity. Unknown basis, incomplete account scope, missing transfer halves, excess quantity, mismatched snapshots and contradictory rows block. Multiple selected events in one account with identical effective time also block: their logical names cannot supply a source-backed execution sequence, even when a particular pair would be arithmetically commutative. No owner proposal is unlocked; live use requires real report import, correction adjudication by an authorized person, complete history and account scope, encrypted storage and rights checks, and independently reviewed tax/settlement rules.
