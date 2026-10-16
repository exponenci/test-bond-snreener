# Bond Screener — Product Requirements & MVP Specification

**Project:** Bond Screener / Bond Portfolio Intelligence  
**Primary market:** Russian bonds (MOEX)  
**Primary broker:** T-Investments  
**Implementation:** Go, Protocol Buffers, PostgreSQL  
**Initial mode:** Read-only analytics and recommendations  
**Target:** Automated bond portfolio management and decision support

## 1. Product vision

Build a system that continuously analyzes a bond portfolio and the broader bond market to answer five questions:

1. **What do I own, and what risks am I taking?**
2. **Should I buy, hold, reduce, or sell each bond?**
3. **Are there better bonds available for the same or lower risk?**
4. **What could happen to my portfolio under different macroeconomic and credit scenarios?**
5. **Are there early warning signals of a significant price decline, issuer distress, or an investment opportunity?**

The product should replicate and eventually improve upon the analysis we performed manually throughout this conversation.

The central principle:

> A bond should be evaluated based on its expected future risk-adjusted return, not its historical purchase price, nominal coupon rate, or unrealized P&L.

### Investment assumptions

The initial configuration should reflect our current strategy:

| Parameter | Initial value | Notes |
|---|---|---|
| Investment horizon | 24 months | Configurable |
| Target annual return | 18–22% | Aspirational, not guaranteed |
| Target monthly return | 1.7% | Equivalent to 22.4% compounded annually |
| Primary currency | RUB | Report everything in RUB |
| Foreign currency exposure | 15–25% | USD/CNY-linked instruments |
| Maximum high-yield exposure | 15% | Initial risk budget |
| Maximum long-duration exposure | 3–5% | Portfolio-level limit |
| Preferred maturity | 2027–2029 | Rolling horizon |
| Trading approach | Relative-value rotation | Not simple take-profit |
| Execution | Manual approval | No autonomous trading in MVP |

These values must be configuration parameters, not hardcoded trading rules.

---

## 2. What we learned from analyzing the portfolio

The product requirements come from several concrete problems.

| Case | Observation | Required functionality |
|---|---|---|
| **Baltic Leasing** | Bond prices collapsed across multiple issues despite a relatively high formal rating | Issuer-level credit monitoring, cross-issue stress detection |
| **Etalon Finance** | Price declined amid sector weakness and credit deterioration | Sector analysis, rating changes, refinancing risk |
| **OFZ 26254** | Long-duration government bond lost value despite low credit risk | Duration analysis, investment-horizon matching |
| **VIS Finance** | Multiple issues created excessive issuer concentration | Consolidated issuer exposure |
| **VIS P08** | 24% coupon looked attractive, but remaining YTM was much lower | Correct cash-flow-based YTM |
| **PET PLAST** | Very high YTM came with substantial default risk | Credit-risk-adjusted yield |
| **Baltic Leasing after collapse** | Lower price increased potential yield but did not necessarily justify averaging down | Expected return, default scenarios, position sizing |
| **Fixed vs floating bonds** | Portfolio was heavily exposed to falling interest rates | Interest-rate sensitivity and allocation |
| **USD/CNY bonds** | Currency returns cannot be compared directly with RUB yields | Currency normalization and FX scenarios |
| **CBR meetings** | Market prices already incorporate rate expectations | Scenario analysis and market-implied expectations |
| **Partial restructuring** | Some orders were executed, others remained open | Portfolio synchronization and pending-order awareness |
| **Historical losses** | Selling below purchase price does not necessarily mean a negative total investment result | Coupon-adjusted P&L, accrued interest, taxes |
| **Price recovery** | A bond can appreciate as its yield decreases, creating rotation opportunities | Relative-value screening and switching analysis |

The product should treat these as acceptance-test scenarios.

---

# 3. Functional requirements

## Module A — Portfolio Analytics

**Priority: P0 — MVP**

Automatically retrieve positions across all connected T-Investment accounts.

For every bond, display:

| Field | Description |
|---|---|
| Issuer | Legal entity / consolidated credit group |
| Bond | Issue name |
| ISIN / FIGI / UID | Instrument identifiers |
| Account | Brokerage account |
| Quantity | Current position |
| Average purchase price | Historical acquisition price |
| Current bid / ask | Executable market prices |
| Market value | Current position value |
| Portfolio weight | Percentage of total NAV |
| Nominal value | Redemption principal |
| Currency | RUB, USD, CNY, etc. |
| Coupon type | Fixed, floating, variable, indexed |
| Coupon formula | Fixed rate, key rate + spread, RUONIA + spread |
| Coupon frequency | Monthly, quarterly, semiannual, etc. |
| Next coupon | Date and expected payment |
| Maturity | Contractual maturity |
| Put / call | Optional or mandatory redemption events |
| YTM / YTP / YTW | Relevant yield metrics |
| Duration | Macaulay and modified duration |
| Convexity | Second-order price sensitivity |
| Credit rating | Rating, agency, date, outlook |
| Sector | Industry |
| Liquidity | Spread, turnover, order-book depth |
| Realized P&L | Realized investment result |
| Unrealized P&L | Mark-to-market result |
| Total P&L | Including coupons and relevant cash flows |
| Portfolio contribution | Contribution to return and risk |

### Required calculations

**1. Accurate bond yield**

Calculate yield from actual future cash flows, including:

- Coupon payments.
- Principal repayments.
- Amortization.
- Accrued coupon income.
- Purchase price.
- Relevant redemption dates.

Support fixed-coupon bonds first.

For floaters, calculate scenario-dependent yields using projected reference rates.

**2. Total investment return**

Historical performance must account for:

\[
PnL_{\text{total}}
=
V_{\text{current}}
+
CF_{\text{received}}
-
CF_{\text{invested}}
-
Costs
\]

Where:

- \(V_{\text{current}}\): current position market value.
- \(CF_{\text{received}}\): received coupons, redemptions and other distributions.
- \(CF_{\text{invested}}\): actual acquisition cash flows, including accrued interest paid.
- \(Costs\): fees and taxes, where applicable.

Avoid double-counting accrued interest and coupon payments.

**3. Consolidation**

Aggregate positions across accounts and multiple bond issues of the same issuer.

Example:

```text
VIS Finance
  P08: 0%
  P11: 3%
  P13: 2%

Total issuer exposure: 5%
Issuer limit: 5%
Status: AT LIMIT
```

The system must distinguish legal issuers, parent groups, guarantors and shared risk factors.

### Acceptance criteria

The MVP can reproduce a complete portfolio table from T-Investments data without manually entering quantities, prices or coupon schedules.

All yield calculations must be validated against independent reference calculations, with differences explained.

---

## Module B — Portfolio Risk Analysis

**Priority: P0 — MVP**

The screener must analyze the portfolio along multiple dimensions.

| Dimension | Required analytics |
|---|---|
| Credit quality | AAA / AA / A / BBB / B / unrated |
| Issuer concentration | Aggregated exposure |
| Group concentration | Parent/guarantor exposure |
| Sector concentration | Leasing, construction, energy, etc. |
| Currency | RUB / USD / CNY |
| Coupon type | Fixed / floating |
| Maturity | <1y, 1–2y, 2–3y, 3–5y, >5y |
| Duration | Weighted duration, duration contribution |
| Liquidity | Estimated liquidation cost |
| Credit spread | Premium over comparable OFZ |
| Yield | Portfolio yield by segment |
| Cash flow | Monthly coupon and redemption schedule |

### Risk constraints

Support configurable constraints:

```yaml
portfolio:
  investment_horizon_months: 24
  max_high_yield_weight: 0.15
  max_long_duration_weight: 0.05
  min_fx_weight: 0.15
  max_fx_weight: 0.25

issuer_limits:
  AAA: 0.12
  AA: 0.08
  A: 0.06
  BBB: 0.035
  B: 0.01
  NR: 0.03
```

The system should flag violations, but not automatically sell positions.

**Important:** Ratings are not sufficient to determine credit quality. Baltic Leasing demonstrated that ratings can lag behind market-implied distress.

---

## Module C — Bond Market Screener

**Priority: P0/P1**

Discover alternative bonds available on MOEX.

### Filters

- Currency.
- Issuer and sector.
- Rating.
- Maturity / put date.
- Coupon type.
- Yield.
- Duration.
- Liquidity.
- Investor eligibility.
- Amortization.
- Callable / puttable structure.
- Trading status.

### Relative-value analysis

Compare each corporate bond against:

1. Comparable-duration OFZ.
2. Bonds with similar ratings.
3. Bonds in the same sector.
4. Other issues of the same issuer.
5. Available alternatives within the portfolio's risk limits.

Core metric:

\[
GSpread_i=YTM_i-Y_{\text{OFZ}}(D_i)
\]

Where:

- \(YTM_i\): yield to maturity of bond \(i\).
- \(D_i\): modified duration of bond \(i\).
- \(Y_{\text{OFZ}}(D_i)\): interpolated OFZ yield at comparable duration.

This is a practical benchmark spread, not a fully model-consistent credit spread. A more sophisticated implementation can use zero-coupon curves and Z-spreads.

### Example output

| Bond | YTM | Duration | Rating | OFZ spread | Liquidity | Recommendation |
|---|---:|---:|---|---:|---|---|
| Bond A | 15.8% | 1.7 | AAA | +120 bp | High | BUY candidate |
| Bond B | 17.2% | 1.8 | AA | +250 bp | High | BUY candidate |
| Bond C | 24.0% | 1.9 | BBB | +900 bp | Low | CREDIT REVIEW |
| Bond D | 35.0% | 1.6 | B | +2,000 bp | Low | DISTRESSED |

All values in this example are illustrative.

---