# RFC 0001: Product Objective and Safety

- Status: Accepted
- Date: 2026-10-16

## Decision

Build a portfolio decision system whose objective is to maximize expected net terminal wealth subject to explicit risk, liquidity, suitability, and evidence constraints. The initial horizon is configurable and defaults to 24 months. Targets such as 18–22% annual return are aspirations used for comparison, not constraints the system may satisfy by hiding risk.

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

Defaults from the draft remain configurable: 15% maximum high-yield exposure, 3–5% maximum long-duration exposure, 15–25% FX exposure, and rating-sensitive issuer limits. These are hypotheses. Before real use, the owner must define drawdown tolerance, emergency cash needs, tax status, qualified-investor status, prohibited issuers, and maximum acceptable loss under stress.

Hard gates include unsupported investor eligibility, unknown redemption cash flow, stale or absent executable price, breached issuer/group limit, insufficient liquidity for the proposed size, and unavailable account state. A rating is evidence, never a substitute for credit analysis.

## Scope

MVP includes read-only account synchronization, fixed-rate RUB bonds, portfolio accounting, OFZ-relative screening, issuer-group risk, and human-reviewed proposals.

Deferred work includes autonomous trading, leverage, derivatives, intraday strategies, personalized public advice, and performance promises. Multi-user release requires a separate legal, privacy, suitability, and operational review for the target jurisdictions.

## Success measures

Product quality is measured by data reconciliation, calculation error, freshness, recommendation coverage/abstention, limit violations prevented, and decision reproducibility. Strategy quality is measured out of sample against declared benchmarks using net return, volatility, maximum drawdown, expected shortfall, default loss, turnover, hit rate, and calibration. Production promotion requires the evaluation gates in RFC 0005, not a single attractive backtest.
