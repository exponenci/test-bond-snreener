# Owner Decisions and Open Questions

The owner decisions below supersede earlier suggested defaults. Unanswered items may use conservative, reversible implementation defaults, but cannot be silently treated as permission for live recommendations or orders.

## Decisions recorded on 2026-10-28

| Topic | Decision |
|---|---|
| Audience | Personal, single-user MVP. |
| Interfaces and cadence | Browser and CLI; full analysis once per day in server mode and on demand through one action. |
| Accounts | Multiple ordinary T-Invest brokerage accounts, consolidated and individually visible. Historical operation reports/exports must be ingestible when broker history is insufficient. |
| Execution | Read-only analysis and proposed orders first; owner places orders manually. Future automation requires RFC 0005 promotion gates and a separate authorizing RFC. |
| Capital and risk | Start around 300,000 RUB and support growth to 1,500,000 RUB. Proposed portfolio combined-stress loss budget is 5% of consolidated NAV across all included accounts, with separate interim-drawdown and horizon-loss gates; it is not a guarantee of maximum realized loss. |
| Horizon | Fixed end-of-2027 decision horizon, configurable for later decisions. |
| Costs | Owner-supplied 0.04% commission for each operation and provisional 15% income-tax assumption; actual tariff and tax treatment require verification. |
| Financing | No credit, margin, borrowing, leverage, or short positions. |
| Universe | Inventory all bonds accessible to the account and mark eligibility/support explicitly. Prioritize fully validated fixed-rate RUB analytics; qualified-only bonds are optional and never assumed eligible. |
| Alternatives | Compare a proposed bond trade with hold, cash, duration-matched OFZ, and a bank deposit when dated deposit terms are available. Deposit placement is manual and outside the broker order path. |
| Deployment | This computer has no Docker or Docker Compose. Native local development is required; portability to a later Docker host is desirable. |
| Credentials | None available until implementation is complete. Use labeled mocks and fixtures; live connector and financial outcomes remain unverified. |

The system may suggest buying for expected price appreciation, holding for coupons/terminal value, selling when forward risk/return weakens, or making no bond trade. Financial assumptions and position limits must be justified and evaluated; examples from the original draft are not owner-approved allocations.

## Decisions still needed before live recommendation use

1. How much cash must remain outside the investable portfolio for emergencies or near-term spending? Which ordinary brokerage accounts are included in consolidated NAV for the 5% stress budget?
2. Confirm tax residency, taxable income categories, exemptions, loss offsets, and whether the 15% estimate is intended as a flat planning rate across accounts and years. Actual broker withholding and tax-lot data may differ.
3. Which accounts are in scope, and are any IIS or other account types later required? Are all accounts owned by the same tax person?
4. Is the owner a qualified investor? Should eligible qualified-only issues be analyzed when data permits, or merely inventoried?
5. Which issuers, sectors, maturities, currencies, ratings, and structures are prohibited? What cash reserve, liquidity horizon, and single-name exposure are acceptable?
6. May bonds maturing after 2027 be bought when a plausible exit is liquid? What should happen if market depth cannot support the modeled exit by the horizon?
7. Which bank deposits are realistically available, at what amount/term/withdrawal conditions, and how should deposit insurance and reinvestment risk be represented? Without verifiable dated offers, show the deposit comparator as unavailable.
8. Which historical broker reports or exports can be supplied, and what earliest operation date is needed for an opening-balance reconciliation?
9. What minimum expected net improvement should justify two-sided turnover and model uncertainty? Should a risk-limit breach ever allow a documented owner override?
10. What freshness and data-coverage thresholds are acceptable for prices, bond terms, issuer reports, and deposit quotes?
11. What data subscriptions or source-document storage budget is acceptable? May an AI provider receive issuer documents and rounded portfolio weights, or should research remain local?
12. What access model should the browser use on a later always-on host? Native local access is the initial assumption; remote exposure needs authentication and secret handling.

## Gates independent of owner answers

Provider documentation, licensing, current account capabilities, historical operation coverage, price conventions, tax fields, MOEX/CBR coverage, and five cross-source instrument mappings still require live verification. The mock implementation can be reviewed without those inputs; it cannot be called production ready or generate actionable live trades. See [provider capabilities](docs/provider-capabilities.md) and [implementation plan](docs/implementation-plan.md).
