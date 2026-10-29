# M5b synthetic portfolio optimizer research preview

M5b adds an inspectable comparison for one frozen, explicitly reconciled **hypothetical** portfolio. It is independent of the captured owner accounts. The owner-facing `bondctl proposals` and `/proposals` continue to return `ABSTAIN` with no actionable lots or orders. M5b does not persist a proposal, submit an order, or promote a strategy.

Run the native demo from the repository root:

```sh
go run ./cmd/bondctl optimizer-demo -synthetic-fixture
go run ./cmd/bondctl optimizer-demo -synthetic-fixture -json
go run ./cmd/bondctl serve -config configs/local.example.json
```

With the loopback server running, open `/optimizer-demo?synthetic_fixture=1` or `/api/optimizer-demo?synthetic_fixture=1`. The explicit fixture flag/query is required; a capture run ID is rejected. The same synthetic input hash and result hash should recur across invocations. No token, PostgreSQL, or Docker is needed for the demo. The original `/proposals` view is the owner-data gate and remains abstaining. To disable the demo, do not invoke its guarded command or URL; it has no background job.

The frozen case assumes 300,000 RUB cash at 2026-10-29 12:00 UTC, decision horizon 2027-12-31, one hypothetical corporate RUB bond and an OFZ benchmark, hypothetical executable dirty bid/ask, accrued interest, source-labeled depth and turnover, contractual principal/coupon components, and a provisional 15% tax calculation on supported fixture income. Quotes, cash flows, liquidity, tax references, and issuer mappings are **made-up fixture values**, never historical facts. Each buy or sell pays the provisional 0.04% operation fee. A new lot's tax basis is its dirty acquisition ask; historical mixed-basis additions are unsupported. Positive duration must have a consistent nonzero DV01 floor. The objective compares deterministic terminal wealth after modeled costs, not expected profit or probability-weighted return. The one-basis-point extra fee-and-slippage check is a narrow sensitivity, not general stability evidence.

The engine compares no trade, cash after priced liquidation, a duration- and invested-capital-matched OFZ where its synthetic price and terms pass the same gates, and a deposit only when a dated offer and owner-wide tax/insurance inputs are supplied. OFZ is a benchmark held outside the corporate search; its lot-rounded marked capital, actual opening cash outlay, and duration must match the selected corporate sleeve, or the comparison is unpriced and the result abstains. An absent deposit remains `UNPRICED`; a supplied net terminal number is never accepted as proof. The demo reports current, greedy, and bounded-enumeration portfolios, lot-rounded trade legs, turnover, net objective improvement, interim and terminal combined-stress losses, and signed constraint slack. It checks the 5% stress budget against the original consolidated NAV after trading costs, the 10% cash reserve, corporate issue/issuer/group/sector caps, currency and duration limits, and sourced five-day stressed liquidation. Immediate leg size is capped by visible side depth and same-day 10% turnover participation. Opening settled cash must fund all buys; same-snapshot sale proceeds cannot be reused. A current breach is an abstaining incident, not an authorized new buy. A post-horizon bond remains unpriced because the fixture has no defensible exit tax/slippage model.

The optimizer enumerates at most one million lot vectors and no more than eight instruments; these bounds are safety and reproducibility controls, not proof of a global market optimum. The policy profile is exactly the synthetic conservative limits from RFC 0003. A different profile needs a reviewed version change. Source references in the frozen fixture are hypothetical labels. Live proposals still need reconciled owner accounts and settled cash, actual dated bond cash flows, sourced horizon exits and quote depth, verified tax and bank terms, broader guarantor/common-factor risk, owner-approved limits, historical/shadow evaluation, and the promotion gates in RFC 0005. The M5b in-memory JSON contract adds no migration or broker/protobuf order contract.

Local checks:

```sh
go fmt ./...
go vet ./...
go test ./...
```
