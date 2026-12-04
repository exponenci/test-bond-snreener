# RFC 0001: Product Objective and Safety

- Status: Accepted
- Date: 2026-10-16

## Decision

Build a portfolio decision system whose objective is to maximize expected net terminal wealth subject to explicit risk, liquidity, suitability, and evidence constraints. The initial owner decision horizon ends on 2027-12-31 (Europe/Moscow market date); keep it configurable for later decisions. There is no required return target and no promise of profit.

For a proposed portfolio \(w\), the conceptual objective is:

\[
\max_w E[W_T(w)]-\lambda\,Risk(w)-Costs(w)-Penalty_{constraints}(w)
\]

The implementation may use scenario expected return, expected shortfall, or another documented approximation. It must present expected gain together with plausible loss; yield alone is never the objective.

## Product principles

1. Use forward cash flows and current opportunity cost. Purchase price matters for accounting and taxes, not for deciding whether a position remains attractive.
2. Separate facts, estimates, and judgments. Every output carries as-of time, provenance, freshness, and confidence.
3. Prefer abstention to a recommendation based on stale prices, unknown cash flows, unresolved corporate actions, or inadequate issuer evidence.
4. Apply risk policy before ranking and again before producing a portfolio proposal.
5. Keep humans accountable for trades in the first release. Recommendations are advisory and must explain their downside.
6. Learn from outcomes without allowing recent profit to validate a faulty process.

## Required decision output

Each recommendation contains:

- action: `BUY`, `HOLD`, `REDUCE`, `SELL`, or `WATCH`;
- instrument and issuer-group identifiers;
- proposed quantity or maximum portfolio weight;
- decision horizon and as-of time;
- expected return in RUB after estimated fees, accrued interest, tax assumptions, slippage, and FX;
- base, upside, and downside/default scenarios with probabilities or clearly labeled stress weights;
- risk-budget effect and all policy checks;
- alternatives considered, including cash and a duration-matched OFZ;
- evidence links, publication/effective times, data gaps, confidence, and invalidation triggers;
- deterministic engine, policy, model, prompt, and configuration versions.

## Initial policy defaults

The owner starts with approximately 300,000 RUB of investable budget, with a planned increase toward 1,500,000 RUB. The hard planning gate is modeled combined-stress loss of no more than 5% of consolidated NAV across all included owner accounts at the decision snapshot. Evaluate interim drawdown and terminal loss at the end-of-2027 horizon separately; a proposal must pass both gates. This is a scenario budget, not a guarantee or a stop-loss: defaults, gaps, and illiquidity can cause a larger realized loss. Show the RUB stress amount, scenario definitions, coverage, and sensitivity for every proposal. If a scenario cannot be priced credibly, abstain from the affected trade. The owner excludes funds outside the brokerage investment portfolio from this NAV; this does not remove the need for uncommitted brokerage cash. Preserve room for an owner-defined cash reserve; until specified, show investable cash explicitly and never infer that all account cash may be invested.

The owner has multiple ordinary T-Invest brokerage accounts owned by one tax person; IIS and other account types are out of current scope. Model a configurable 0.04% commission on each buy or sell operation and a provisional flat 15% planning income-tax rate through the end-of-2027 horizon. Where supported, show 17% as a separately labeled conservative hypothetical sensitivity, not an alternative legal conclusion. These are owner-supplied planning assumptions, not verified broker tariff or tax determinations. Distinguish estimated tax from actual withheld tax, expose uncertainty, and never assert a precise after-tax advantage when taxable basis or treatment is unknown. Forbid margin, credit, borrowing, and short positions in policy and proposed orders.

Initial concentration, duration, rating, liquidity, and issuer limits remain configurable hypotheses to be set by documented financial judgment and compared with explicit risk/return tradeoffs. The draft's 15% high-yield, 3–5% long-duration, and 15–25% FX ranges are not accepted risk allocations for the owner. The 5% combined-stress budget does not replace those independent limits. The owner is not a qualified investor: qualified-only issues may remain visible in inventory but cannot pass purchase eligibility. “Super-high risk” is a prohibition in intent, not yet an operational definition or approved blacklist. Before live recommendations, resolve exact account scope and opening basis, tax treatment, reserve and limits, and evidence-backed prohibited issuers/structures. The exploratory 5–10% money-market-fund range is not a required allocation or a substitute for uncommitted brokerage cash; funds such as TMON must be evaluated as securities with their own risks, costs, liquidity and settlement.

Hard gates include unsupported investor eligibility, unknown redemption cash flow, stale or absent executable price, breached issuer/group limit, insufficient liquidity for the proposed size, and unavailable account state. A rating is evidence, never a substitute for credit analysis.

## Scope

The personal, single-user MVP includes read-only synchronization of all configured ordinary brokerage accounts, historical operation reporting, portfolio accounting, an inventory of accessible bonds, fixed-rate RUB bond analytics, OFZ-relative screening, issuer-group risk, cash/deposit comparison, and human-reviewed proposals in both CLI and browser interfaces. The engine may propose a buy for expected price appreciation, a buy-and-hold income position, a sale or reduction when forward risk/return deteriorates, or no bond trade. Deposit placement remains a manual external action; quote a deposit only when dated rate, term, withdrawal and tax assumptions are available, otherwise show an explicit unpriced alternative. A bond maturing after the horizon needs a stressed exit price and liquidity estimate or must be excluded from actionable proposals. Every decision compares terminal wealth at the horizon after modeled costs and risks. Do not present an unsupported bond as analyzed merely because it appears in the inventory.

Deferred owner decision and execution capabilities include autonomous trading, leverage, derivatives, live intraday strategies, personalized public advice, and performance promises. An isolated, read-only short-horizon price-visit research command is permitted under the evidence and promotion limits in RFC 0003; it cannot recommend or place a trade. Multi-user release requires a separate legal, privacy, suitability, and operational review for the target jurisdictions.

## Success measures

Product quality is measured by data reconciliation, calculation error, freshness, recommendation coverage/abstention, limit violations prevented, and decision reproducibility. Strategy quality is measured out of sample against declared benchmarks using net return, volatility, maximum drawdown, expected shortfall, default loss, turnover, hit rate, and calibration. Production promotion requires the evaluation gates in RFC 0005, not a single attractive backtest.
