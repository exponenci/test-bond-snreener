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

## Owner answers received; original wording preserved

1. How much cash must remain outside the investable portfolio for emergencies or near-term spending? Which ordinary brokerage accounts are included in consolidated NAV for the 5% stress budget?
Answer: no need to consider money out of borokerage accounts; total focus of the project is for investment portfolio. in portfolio itself you may place 5-10% in money funds (risk-free funds like TMON).
2. Confirm tax residency, taxable income categories, exemptions, loss offsets, and whether the 15% estimate is intended as a flat planning rate across accounts and years. Actual broker withholding and tax-lot data may differ.
Answer: tax 15% is considered as flat planning rate across accounts and until the given date (the end of 2027); other money come from work or bank accounts (i expect that it will take from 13-15% during the year, so we can just take upper bound, or even take 17% as target).
3. Which accounts are in scope, and are any IIS or other account types later required? Are all accounts owned by the same tax person?
Answer: no at the moment, only ordinary accounts. all accounts are owned by the same tax person.
4. Is the owner a qualified investor? Should eligible qualified-only issues be analyzed when data permits, or merely inventoried?
Answer: no, he is not a qualified investor. Must be analyzed and screened issues that doesn't require such status.
5. Which issuers, sectors, maturities, currencies, ratings, and structures are prohibited? What cash reserve, liquidity horizon, and single-name exposure are acceptable?
Answer: super-high risk are surely prohibited. they must be analyzed and added to the blacklist via app. other stuff must be analyzed and suggested by financial agents: different variants with their tradeoffs, so we can choose the best. it may be done later.
6. May bonds maturing after 2027 be bought when a plausible exit is liquid? What should happen if market depth cannot support the modeled exit by the horizon?
Answer: they may, but plausible exit must exist. I can't answer to the second question at the moment.
7. Which bank deposits are realistically available, at what amount/term/withdrawal conditions, and how should deposit insurance and reinvestment risk be represented? Without verifiable dated offers, show the deposit comparator as unavailable.
Answer: must be analyzed by financial agents and different options with their tradeoffs provided.
8. Which historical broker reports or exports can be supplied, and what earliest operation date is needed for an opening-balance reconciliation?
Answer: you will be provided real read-only token for the T-investments, you will be able to read all history (since the november of 2025).
9. What minimum expected net improvement should justify two-sided turnover and model uncertainty? Should a risk-limit breach ever allow a documented owner override?
Answer: I expect that such decision would be analyzed and compared in terms of rist/rewards with help of financial agents.
10. What freshness and data-coverage thresholds are acceptable for prices, bond terms, issuer reports, and deposit quotes?
Answer: what are acceptable in our strategies? 1h maybe? and make limit orders or market depending on analysis and prices as well
11. What data subscriptions or source-document storage budget is acceptable? May an AI provider receive issuer documents and rounded portfolio weights, or should research remain local?
Answer: rephrase the question. as i understand ai provider surely would need some storage to read the documents.
12. What access model should the browser use on a later always-on host? Native local access is the initial assumption; remote exposure needs authentication and secret handling.
Answer: will be decided later, we work basic implementation now, that would analyze and send the suggestion and argument why.

## Interpretation for implementation (2026-10-31)

The answers above are the owner's wording, not a blanket approval of live recommendations. Confirmed scope is the investment portfolio in ordinary brokerage accounts owned by one tax person; external emergency funds and income are not part of portfolio NAV. The exact open/closed account roster, opening balances, tax lots, and complete operation history still need independent evidence. A read-only token, even if it reaches back to November 2025, cannot by itself prove that history or cost basis is complete.

The owner is not a qualified investor. Qualified-only issues may be inventoried with an exclusion reason, but cannot pass eligibility or receive a proposed purchase. Bonds beyond 2027 may be considered only with a credible, costed, stress-tested horizon exit and sufficient liquidity. If exit depth or timing cannot be evidenced, the affected proposal abstains; the unanswered preference about illiquid exits is not an exception to that safety gate.

Use 15% as an owner-supplied flat *planning* tax rate through the 2027 horizon and show 17% only as a hypothetical conservative sensitivity where the tax model supports it. Neither number is a determination of actual tax, and other income must not be silently modeled as known. Actual broker withholding, taxable basis, loss offsets, deposit-interest aggregation, and applicable law remain verification gates.

The owner permits exploring a 5–10% money-market-fund allocation, not a mandatory allocation or a cash-reserve approval. TMON or a similar fund is a security with market, liquidity, fee, and settlement risk; it is not risk-free, insured bank cash, or uncommitted brokerage cash. Its inclusion requires eligibility, dated pricing/terms, liquidity and risk evidence, and policy review. Uncommitted brokerage cash remains a separate alternative and reserve hypothesis.

“Super-high risk” needs a documented, reviewable definition. A proposed issuer/instrument blacklist should have source evidence, dated human review, versioned effects, and an appeal/correction trail; an AI label alone cannot create a hard exclusion or unconditional sale. Other concentration, liquidity, currency, structure, reserve, and minimum net-benefit choices remain provisional scenarios with tradeoffs for owner review, not approved live policy.

The suggested one-hour freshness is tentative research-candidate input, not approval of an actionable quote or a universal data threshold. It does not relax the current 300-second synthetic proposal-quote gate. Freshness must be source- and use-specific, with executable prices and depth checked at a tighter, evidence-supported decision time. The owner's mention of limit or market orders does not authorize order submission or market-order use; the initial proposed-order contract remains limit-priced and manual under RFC 0005.

No dated bank deposit offer, owner-wide deposit tax/insurance inputs, source subscription/retention rights, AI-provider document-sharing consent, or remote-browser authentication design was supplied. Deposit alternatives remain unpriced until verified. External AI document upload and remote browser exposure remain off. The privacy question should be asked plainly: *which document and portfolio fields may leave this machine, to which provider and region, under what retention/deletion terms, and with whose permission?* Provider storage for processing is not itself consent to transmit owner or licensed source data.

## Gates independent of owner answers

Provider documentation, licensing, current account capabilities, historical operation coverage, price conventions, tax fields, MOEX/CBR coverage, and five cross-source instrument mappings still require live verification. The mock implementation can be reviewed without those inputs; it cannot be called production ready or generate actionable live trades. See [provider capabilities](docs/provider-capabilities.md) and [implementation plan](docs/implementation-plan.md).
