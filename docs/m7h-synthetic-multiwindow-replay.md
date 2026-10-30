# M7h frozen synthetic multi-window replay

M7h is a library-only evaluation exercise. It never reads a brokerage token or owner account, and it does not change `bondctl backtest`, daily analysis, browser views, proposals, or orders. Every output is `INSUFFICIENT_EVIDENCE`.

`internal/analytics/walkforward/testdata/windows.json` is the retained source byte fixture. `RunFrozen` checks its exact SHA-256 before parsing it, rejects unknown fields and trailing data, and runs `replay.Run` independently for two disjoint windows. Each window freezes training end, parameter version, assumptions, opening cash, holdings and tax basis, quotes, events, publication/effective/retrieval timestamps, source-ref prefix, and orders. Its source byte hash, replay input hash, replay version, opening NAV, costs, fills, per-window benchmark results and lifecycle event outcomes are returned with the exact source bytes. Changing the fixture requires a reviewed fixture-version and seal update; a hash is a regression guard, not an authenticity signature.

The compact fixture rows are explicitly invented. A quote tuple is `[instrument, bid_kopecks_per_lot, ask_kopecks_per_lot, bid_or_ask_depth_lots, turnover_lots]`; an event tuple is `[instrument, kind, amount_kopecks_per_lot]`. Every observation carries its own pinned source publication, effective and retrieval times plus a source-ref prefix; row refs are unique suffixes under that prefix. These are not provider timestamps. Every instrument entering the first window starts `ACTIVE`; dated, visible events change replay lifecycle. Terminal refs from an earlier window are recorded as prior exclusions and cannot silently re-enter a later replay as active. The second window therefore omits the first window's defaulted/recovered and matured refs, while the retained first-window source and outcome remain available for audit. A final retrospective label cannot enter a decision universe. The corpus includes a principal maturity, default and next-day recovery, delisting, restructuring, zero-depth illiquidity, and missed fills. A missing required lifecycle category, held mark, depth, or source chronology fails closed.

Each window starts from its own hypothetical net-liquidation NAV. Cash is a zero-yield broker-cash/deposit *proxy*, not an actual deposit offer. The duration-constrained OFZ comparator and unchanged portfolio start at that same window NAV; the OFZ comparator uses the engine's hypothetical opening liquidation and lot-rounding convention, not an actual broker switch. Per-window returns and observed-snapshot drawdown, turnover, liquidity consumption, commission, provisional tax, slippage/impact, missed fills, default basis loss and recovery remain inspectable. Annualized headline return, expected shortfall and calibration are explicitly `UNDEFINED`: two two-day invented windows cannot establish those statistics or a performance regime. The source has no measured accrued interest, realistic holiday settlement, actual tax law, default probability, or market-impact calibration. The current replay engine cannot represent an already-defaulted or delisted opening holding; this corpus excludes prior terminal refs rather than pretending they are active, and live historical replay remains blocked until that state is modeled. Corporate actions in the months-long gap between windows are not observed, so the guard cannot prove that shared surviving refs stayed active; real point-in-time eligibility needs continuous as-known history.

Independent kopeck goldens pin the financial outputs, not just the JSON hash:

| Window | Start NAV | Strategy end | Cash end | OFZ end | Unchanged end | Fee | Tax | Slip/impact | Default loss |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 2026 Nov | 30,197,722 | 30,121,747 | 30,197,722 | 30,199,595 | 30,121,572 | 80 | 150 | 201 | 80,000 |
| 2027 Feb | 40,198,150 | 40,161,658 | 40,198,150 | 40,198,322 | 40,104,853 | 82 | 300 | 204 | 0 |

For example, November opening NAV is 30,000,000 cash + (100,000 bid − 100 slippage − 40 fee) + (98,000 bid − 98 slippage − 40 fee). February opening NAV additionally subtracts 285 and 286 provisional positive-gain tax on its two bid-liquidation marks. November's filled sell executes at 100,100 − 101 = 99,999; its filled OFZ buy at 99,600 + 100 = 99,700. February's sell is 102,100 − 103 = 101,997 with 300 provisional gain tax; its OFZ buy is 100,100 + 101 = 100,201. The zero-depth illiquid buy misses in both windows. These are invented accounting checks, not attainable returns.

Run the isolated exercise without Docker, PostgreSQL, or credentials:

```sh
GOCACHE=/tmp/bond-m7h-go-cache go test -count=1 ./internal/analytics/walkforward
GOCACHE=/tmp/bond-m7h-go-cache go test -race ./internal/analytics/walkforward
```

To disable it, do not invoke `walkforward.RunFrozen`; there is no scheduled job, CLI flag, or owner route. A fixture failure is an engineering regression, not a live-market incident. Historical owner operation reconciliation, a licensed point-in-time universe including disappeared bonds and corporate actions, multiple unseen regimes, tax/cost/recovery validation, shadow mode, policy and operational drills, and human approval remain RFC 0005 gates. No profit claim or promotion follows from this corpus.
