package fundcash

import "time"

type ResearchReport struct {
	Version               string   `json:"version"`
	Synthetic             bool     `json:"synthetic"`
	RecommendationAllowed bool     `json:"recommendation_allowed"`
	OrdersAllowed         bool     `json:"orders_allowed"`
	Scenarios             []Result `json:"scenarios"`
}

func BuildSyntheticReport() ResearchReport {
	r := ResearchReport{Version: Version, Synthetic: true, Scenarios: make([]Result, 0, 4)}
	for _, budget := range []int64{30000000, 150000000} {
		for _, share := range []int64{500, 1000} {
			r.Scenarios = append(r.Scenarios, Compare(SyntheticFixture(budget, share)))
		}
	}
	return r
}

// SyntheticFixture is an invented sensitivity, not a TMON quote or fund forecast.
func SyntheticFixture(navKopecks, allocationBPS int64) Input {
	asOf := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	horizon := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	capital := navKopecks * allocationBPS / 10000
	return Input{
		Synthetic: true, AsOf: asOf, Horizon: horizon, NAVKopecks: navKopecks, OpeningCashKopecks: navKopecks,
		AllocationBPS: allocationBPS, CashFloorBPS: 1000, StressLimitBPS: 500, FundStressBPS: 200,
		CommissionBPS: 4, TaxBasisKnown: true, TaxBasisKopecks: capital, TaxBasisAssumptionRef: "invented-gross-acquisition-basis-excludes-fees",
		QuotePublishedAt: asOf.Add(-2 * time.Minute), QuoteRetrievedAt: asOf.Add(-time.Minute), QuoteAt: asOf.Add(-time.Minute),
		EvidencePublishedAt: asOf.Add(-time.Hour), EvidenceRetrievedAt: asOf.Add(-time.Minute),
		BidKopecksPerUnit: 9900, AskKopecksPerUnit: 10000, HypotheticalExitBidKopecksPerUnit: 10400, LotSizeUnits: 1,
		BidDepthUnits: navKopecks / 10000, AskDepthUnits: navKopecks / 10000, HypotheticalExitDepthUnits: navKopecks / 10000,
		DailyTurnoverUnits: navKopecks / 10000,
		ExitDays:           5, BuySettlesAt: asOf, SellSettlesAt: horizon,
		QuoteRef: "invented-fund-quote", FeeRef: "invented-four-bp-tariff", LiquidityRef: "invented-depth-and-exit",
		RiskRef: "invented-minus-two-percent-stress", SettlementRef: "invented-same-day-settlement", ScenarioRef: "invented-horizon-exit-bid",
		FundExpenseRef: "invented-exit-bid-net-of-internal-expenses", ExitBidNetOfFundExpenses: true,
	}
}
