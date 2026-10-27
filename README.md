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

The primary product interface is a browser application. It should make the portfolio, screener, issuer dossiers, evidence, scenarios, recommendations, and data-quality problems easy to inspect. `bondctl` remains available for diagnostics, batch work, and reproducible testing.

## First useful release

The MVP is successful when it can:

1. Import all configured T-Investments accounts and reconcile positions, cash, operations, and pending orders.
2. Build fixed-rate bond cash flows and independently validated YTM/YTW, accrued interest, duration, and total-return figures.
3. Aggregate exposure by issue, issuer group, guarantor, sector, currency, coupon type, maturity, and rating.
4. Screen a tradable MOEX universe using executable prices, liquidity, investor eligibility, and configurable constraints.
5. Compare each candidate with duration-matched OFZ and peer bonds.
6. Produce a buy/hold/reduce/sell/watch recommendation with timestamped sources, assumptions, confidence, downside scenarios, and a proposed position size.
7. Record the decision and later attribute realized outcome to carry, rates, spread, FX, defaults, costs, and model error.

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

The original requirements are retained in [draft.md](draft.md), and later suggestions are retained in [draft.xml](draft.xml). They are advisory inputs. Where either conflicts with an accepted RFC, the RFC wins.

## Development status

The repository currently contains the product and architecture specification. No production code exists yet. Start with the Phase 0 provider spike described in RFC 0002; do not begin with an autonomous agent or trading strategy.

Configuration belongs in versioned files with a schema. Credentials belong in environment variables or a secret manager and must never be committed. Once the Go module exists, the standard local checks will be `go fmt ./...`, `go vet ./...`, and `go test ./...`; integration tests should use recorded/redacted fixtures by default.
