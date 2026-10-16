# RFC 0005: Evaluation, Execution, and Operations

- Status: Accepted
- Date: 2026-10-16

## Point-in-time evaluation

Backtests replay immutable snapshots and only information published by each decision time. The universe includes matured, delisted, defaulted, restructured, and illiquid issues. Corporate actions and identifier changes are applied as known then. Train/calibration and evaluation periods are separated with walk-forward testing; parameters are frozen before each evaluation window.

Every result declares universe, dates, benchmark, rebalance rule, latency, price side, fill model, lot rounding, fees, taxes, accrued interest, slippage, market impact, missed fills, recovery assumptions, cash yield, and data exclusions. Compare at least with cash/deposit proxy where available, a duration-matched OFZ portfolio, and the unchanged starting portfolio.

Report annualized net return, maximum drawdown, expected shortfall, volatility, downside capture, turnover, liquidity consumption, default loss, calibration, and performance by regime. Statistical uncertainty and sensitivity ranges accompany headline return.

## Promotion gates

A strategy progresses through fixture testing, historical replay, unseen walk-forward evaluation, live shadow mode, paper proposals, and only then limited human-approved orders. Promotion requires:

- no look-ahead or reconciliation defects;
- zero hard-policy violations;
- stable performance across plausible cost and recovery assumptions;
- adequate performance in more than one market regime;
- acceptable drawdown and tail loss for the owner's declared budget;
- explainable attribution and no dependence on a few unrepeatable trades;
- an operational rollback and kill-switch drill.

Numeric thresholds are set before evaluation from the owner's risk policy and sample size. If evidence is insufficient, remain in the current stage.

## Order lifecycle

Initial production output is a proposed order only. A proposal includes account, instrument UID, side, lots, limit price, maximum slippage, validity, rationale, input snapshot, and approval expiry. Immediately before submission, revalidate account state, trading status, quote freshness, lot size, cash/quantity, pending orders, investor eligibility, limits, and material new evidence.

If broker submission is later enabled, use a stable idempotency key and persist intent before calling the broker. States are `PROPOSED`, `APPROVED`, `SUBMITTING`, `OPEN`, `PARTIAL`, `FILLED`, `CANCELLED`, `REJECTED`, and `UNKNOWN`. Timeouts produce `UNKNOWN` and reconciliation, never blind retry. Partial fills update the portfolio before any replacement order. A global kill switch disables submission without disabling observation and reconciliation.

## Operations

Track data freshness/completeness, connector errors and limits, reconciliation breaks, analytics failures, recommendation latency, abstention and policy-block rates, open-order divergence, realized slippage, and outcome attribution. Alert by user impact and preserve correlation from raw snapshot to recommendation and order.

Daily controls reconcile broker state and stale evidence. Release controls run migrations, fixtures, contract tests, backtest regression, security scanning, and rollback verification. Backups are encrypted and restore-tested. Incident procedures cover provider outage, leaked token, corrupted terms, duplicated order, stale quote, faulty model release, and incorrect recommendation.

## Multi-user release

Sharing with others adds tenant-isolated storage and encryption, consent and revocation, token deletion, data export/deletion, role-based access, quotas, source redistribution rights, support and incident communication, and jurisdiction-specific review of investment-advice, brokerage, tax, privacy, and advertising obligations. Public claims use live, net, time-stamped evidence and never imply guaranteed returns.

User strategy/configuration is versioned per recommendation. Aggregate analytics require explicit consent and safe anonymization. One user's portfolio, credentials, research, and recommendations must never enter another user's context.

## Feedback loop

Record fills and mark subsequent outcomes at fixed horizons. Attribute result to carry, curve, spread, FX, credit event, execution, fees/taxes, and residual model error. Use this data for monitoring and later model development, with leakage-safe training splits. Do not automatically reinforce recommendations from realized profit: assess whether the forecast was calibrated and the process followed its constraints.
