# Owner Questions

These questions change architecture, risk policy, data cost, or release scope. Suggested defaults let implementation begin without waiting; replace them with your decisions.

## Blocking before M0 is complete

1. Is the first release only for your own portfolio, and may it remain a local application? Suggested: personal, local, single-user MVP.
2. Must it run continuously when your laptop is off, or is a scheduled/manual daily refresh enough? Suggested: daily refresh plus manual rerun.
3. Which T-Invest account types must be supported: ordinary brokerage, IIS, both, or multiple accounts of each type? What tax residency and tax treatment should calculations assume?
4. Is the initial universe RUB fixed-rate MOEX bonds available through T-Invest, or must MVP include floaters, amortizing bonds, offers, FX-linked bonds, and qualified-investor instruments? Suggested: RUB fixed-rate, including amortization and offers; no qualified-only instruments.
5. What cash may be invested, what cash reserve must remain, and are deposits/money-market funds legitimate alternatives to a bond?
6. What is the actual decision horizon: a fixed date, rolling 24 months, or liability dates? May bonds mature beyond it if an exit is liquid?
7. What loss can you tolerate over one year and in a severe stress scenario, in RUB and percent? Is there a hard drawdown at which the system must recommend reducing risk?
8. Confirm or replace the draft limits: 15% high yield, 3–5% long duration, 15–25% FX, and rating-based issuer limits. How should unrated, subordinated, structured, and replacement bonds be capped?
9. Are leverage, margin, short positions, and borrowing categorically forbidden? Suggested: forbid all four.
10. Should recommendations optimize expected terminal wealth, worst-case/expected-shortfall-adjusted return, or a required return with minimum risk? Suggested: maximize conservative expected return subject to a hard stress-loss budget.

## Data and research choices

11. What monthly budget is acceptable for market, ratings, financial-statement, and news data: zero, modest, or commercial? May the project store source documents locally?
12. Is Russian-only evidence acceptable, and which sources do you already trust or subscribe to?
13. May an AI provider receive issuer documents and pseudonymized portfolio weights? May it receive exact holdings/account values? Suggested: documents and rounded weights only; no account identifiers or tokens.
14. How fresh must prices and issuer evidence be for a recommendation during market hours and outside them?
15. Do you have historical broker reports or operation exports that should seed the ledger and validate T-Invest history coverage?

## Recommendation and execution policy

16. How often should the system screen and recommend: on demand, daily, weekly, or after material events?
17. Should it recommend only rotations among bonds, or also recommend holding cash and reducing total bond exposure?
18. What minimum expected improvement must justify turnover, tax realization, and analysis uncertainty?
19. Which execution path is acceptable for the first useful version: analysis only, proposed orders copied manually, or API submission after explicit approval? Suggested: proposed orders copied manually.
20. Should the system ever issue an urgent sell recommendation from a credit event outside a normal review cycle? Which channels should notify you?
21. Who can override a hard limit, if anyone? Suggested: hard eligibility and data-quality limits cannot be overridden; risk limits require a recorded owner override.

## Evaluation and sharing

22. Which benchmark reflects success: OFZ portfolio of matching duration, deposit/key-rate proxy, a bond index, or a blend? Suggested: report all available, make duration-matched OFZ primary.
23. What evaluation period and shadow-mode duration would make you comfortable acting on recommendations?
24. Are you willing to include defaults, delistings, restructurings, and periods with incomplete data even when this materially lowers measured performance? Suggested: yes; otherwise results are not decision-grade.
25. If shared, do you imagine open-source self-hosting, a hosted private tool for friends, or a commercial service? Will users connect their own T-Invest tokens?
26. Should users receive the same model with configurable risk limits, or personalized recommendations based on goals and finances? The latter materially increases product and legal complexity.
27. The browser application is now the primary interface and CLI remains an operator tool. Which access model should the first version use: local browser only, private remote login, or public accounts? Suggested: local browser only.

## Architecture selection

28. Select a starting architecture from `docs/architecture-options.md`: Solution 1 (recommended local modular monolith), Solution 2 (monolith plus workers), or Solution 3 (event-driven services).
29. Select a data strategy: A (T-Invest only), B (recommended T-Invest + MOEX + CBR + official evidence), or C (commercial normalized data).
30. Select a deployment: local Docker Compose, one private server, or managed cloud.

Record answers beneath each question or in a dated decision section. Unanswered questions use the suggested default only for reversible implementation work; money movement and external-user release require explicit answers.
