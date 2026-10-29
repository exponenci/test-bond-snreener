package proposal

import (
	"slices"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
)

func fixture() Input {
	asof := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	horizon := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	current := scenario.Portfolio{AsOf: asof, Horizon: horizon, CashKopecks: 30000000, VerifiedNAVKopecks: 30000000, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Synthetic: true}
	position := scenario.Position{InstrumentRef: "hypothetical-bond", IssuerRef: "hypothetical-issuer", GroupRef: "hypothetical-group", Sector: "hypothetical-sector", Currency: "RUB", Lots: 1, CurrentValueKopecks: 299000, FutureReceiptsKopecks: 420000, PrincipalRiskKopecks: 300000, DV01KopecksPerBP: 0, DurationBPSYears: 5000, BaseLiquidationDays: 1, BaseParticipationBPS: 1000, LiquidityAsOf: asof, LiquiditySourceRef: "synthetic-liquidity", Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), SourceRefs: []string{"synthetic-quote", "synthetic-cashflows"}}
	proposed := scenario.Portfolio{AsOf: asof, Horizon: horizon, CashKopecks: 29699880, VerifiedNAVKopecks: 29998880, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Synthetic: true, Positions: []scenario.Position{position}}
	ofzPosition := scenario.Position{InstrumentRef: "hypothetical-ofz", IssuerRef: "sovereign", GroupRef: "sovereign", Sector: "sovereign", Currency: "RUB", IsOFZ: true, Lots: 1, CurrentValueKopecks: 300000, FutureReceiptsKopecks: 320120, PrincipalRiskKopecks: 300000, DV01KopecksPerBP: 0, DurationBPSYears: 5000, BaseLiquidationDays: 1, BaseParticipationBPS: 1000, LiquidityAsOf: asof, LiquiditySourceRef: "synthetic-ofz-liquidity", Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), SourceRefs: []string{"synthetic-ofz-quote", "synthetic-ofz-cashflows"}}
	ofz := scenario.Portfolio{AsOf: asof, Horizon: horizon, CashKopecks: 29699880, VerifiedNAVKopecks: 29999880, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Synthetic: true, Positions: []scenario.Position{ofzPosition}}
	return Input{Current: current, Proposed: proposed, Trade: Trade{Side: Buy, InstrumentRef: position.InstrumentRef, IssuerRef: position.IssuerRef, GroupRef: position.GroupRef, Sector: position.Sector, Currency: position.Currency, VerifiedReferenceRef: "synthetic-reviewed-reference", PriceKopecksPerLot: 300000, CommissionBPS: 4, QuoteAt: asof, QuoteSourceRef: "synthetic-ask"}, Gates: Gates{AllAccountsComplete: true, Reconciled: true, PendingOrdersKnown: true, NoPendingOrders: true, SnapshotFresh: true, SourceCoverageComplete: true, EvidenceReviewed: true, GroupReviewed: true, InvestorEligible: true, TradingEnabled: true, TermsComplete: true, LiquiditySourced: true, CostModelReviewed: true, MarginDisabled: true, ShortDisabled: true, FlowAdjustedHighWaterAvailable: true, Synthetic: true, EvidenceRefs: []string{"synthetic-evidence"}}, Limits: ConservativeLimits(), CurrentFutureCostsKopecks: 0, ProposedFutureCostsKopecks: 5000, CostModelRef: "synthetic-cost-model", Alternatives: []Alternative{{Kind: "OFZ", Priced: true, SourceRef: "synthetic-ofz", QuoteSourceRef: "synthetic-ofz-quote", CashflowSourceRef: "synthetic-ofz-cashflows", EligibilityVerified: true, LiquidityVerified: true, CostModelReviewed: true, Scenario: &ofz, DecisionCapitalKopecks: 30000000, EntryDirtyPriceKopecksPerLot: 300000, AsOf: asof}, {Kind: "DEPOSIT", Priced: false}}}
}

func TestSyntheticOneLotPolicyPassNoRecommendation(t *testing.T) {
	in := fixture()
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.PolicyPass || r.RecommendationAllowed || !r.Synthetic || len(r.ReasonCodes) != 0 {
		t.Fatalf("unexpected policy state: %+v", r)
	}
	if r.BuyOrSellFeeKopecks != 120 || r.StressCapKopecks != 1500000 || r.CombinedInterimLossKopecks != 300120 || r.CombinedTerminalLossKopecks != 305120 {
		t.Fatalf("cost-inclusive stress: %+v", r)
	}
	if r.ProposedBaseTerminalNetKopecks != 30114880 || r.BestAlternativeKind != "OFZ" || r.ImprovementKopecks != 94880 {
		t.Fatalf("net comparison: %+v", r)
	}
}

func TestHardDataGatesAndNoBenefit(t *testing.T) {
	in := fixture()
	in.Gates.GroupReviewed = false
	in.Gates.PendingOrdersKnown = false
	in.Gates.MarginDisabled = false
	in.Gates.CostModelReviewed = false
	in.Trade.QuoteAt = in.Current.AsOf.Add(-time.Hour)
	in.ProposedFutureCostsKopecks = 110000
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"GROUP_MAPPING_UNREVIEWED", "PENDING_ORDERS_UNKNOWN", "MARGIN_NOT_DISABLED", "COST_MODEL_UNREVIEWED", "QUOTE_STALE_OR_UNSOURCED", "NO_NET_BENEFIT_OVER_ALTERNATIVE"} {
		if !slices.Contains(r.ReasonCodes, code) {
			t.Errorf("missing %s: %v", code, r.ReasonCodes)
		}
	}
	if r.PolicyPass {
		t.Fatal("unsafe candidate passed")
	}
}

func TestCostInclusiveStressBoundary(t *testing.T) {
	in := fixture()
	// The only corporate group defaults. 1.49m nominal is under 5% before costs.
	in.Trade.PriceKopecksPerLot = 1490000
	in.Proposed.Positions[0].CurrentValueKopecks = 1490000
	in.Proposed.Positions[0].PrincipalRiskKopecks = 1490000
	in.Proposed.Positions[0].FutureReceiptsKopecks = 1600000
	in.Proposed.CashKopecks = 28509404 // 1,490,000 + 596 commission.
	in.Proposed.VerifiedNAVKopecks = 29999404
	in.ProposedFutureCostsKopecks = 11000
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.CombinedInterimLossKopecks != 1490596 || r.CombinedTerminalLossKopecks != 1501596 || !slices.Contains(r.ReasonCodes, "TERMINAL_STRESS_BUDGET_BREACH") {
		t.Fatalf("future costs must breach stress: %+v", r)
	}
}

func TestOneLotCashAndPositionIntegrity(t *testing.T) {
	for _, mutate := range []func(*Input){
		func(in *Input) { in.Proposed.CashKopecks++ },
		func(in *Input) {
			in.Proposed.Positions[0].Lots = 2
			in.Proposed.Positions[0].CurrentValueKopecks *= 2
			in.Proposed.VerifiedNAVKopecks += 299000
		},
		func(in *Input) { in.Proposed.Positions[0].GroupRef = "other" },
		func(in *Input) {
			in.Proposed.Positions = append(in.Proposed.Positions, in.Proposed.Positions[0])
			in.Proposed.Positions[1].InstrumentRef = "other"
			in.Proposed.VerifiedNAVKopecks += 299000
		},
	} {
		in := fixture()
		mutate(&in)
		if _, err := Evaluate(in); err == nil {
			t.Fatal("accepted manipulated rounded portfolio")
		}
	}
}

func TestConservativeLimitsAndAlternatives(t *testing.T) {
	l := ConservativeLimits()
	if l.MinCashReserveBPS != 1000 || l.MaxCorporateIssueBPS != 200 || l.MaxCorporateGroupBPS != 300 || l.MaxCorporateSectorBPS != 1500 || l.MaxWeightedDurationBPSYears != 10000 || l.MaxLongDurationBPS != 0 || l.MaxParticipationBPS != 1000 || l.MaxLiquidityAgeDays != 7 {
		t.Fatalf("wrong preview defaults: %+v", l)
	}
	in := fixture()
	in.Alternatives = nil
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE") || r.RecommendationAllowed {
		t.Fatalf("missing OFZ comparison: %+v", r)
	}
	if len(r.Alternatives) != 3 || r.Alternatives[2].Kind != "DEPOSIT" && r.Alternatives[2].Kind != "OFZ" {
		t.Fatalf("alternatives not explicit: %+v", r.Alternatives)
	}
}

func TestUnverifiedDepositAndOFZNeverBecomeBest(t *testing.T) {
	in := fixture()
	in.Alternatives[0].Scenario = nil
	in.Alternatives[0].TerminalNetKopecks = 999999999
	in.Alternatives[1] = Alternative{Kind: "DEPOSIT", Priced: true, TerminalNetKopecks: 999999999, SourceRef: "generic label", AsOf: in.Current.AsOf}
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE") || r.BestAlternativeKind != "NO_TRADE" {
		t.Fatalf("unverified alternatives selected: %+v", r)
	}
	for _, a := range r.Alternatives {
		if (a.Kind == "OFZ" || a.Kind == "DEPOSIT") && a.Priced {
			t.Fatalf("unverified priced alternative: %+v", a)
		}
	}
}

func TestCashAndOFZUnpricedWhenExistingHoldingsNeedLiquidation(t *testing.T) {
	in := fixture()
	in.Current = in.Proposed
	in.Proposed.Positions = append([]scenario.Position(nil), in.Proposed.Positions...)
	in.Proposed.CashKopecks = in.Current.CashKopecks - 300120
	in.Proposed.Positions[0].Lots = 2
	in.Proposed.Positions[0].CurrentValueKopecks *= 2
	in.Proposed.Positions[0].FutureReceiptsKopecks *= 2
	in.Proposed.Positions[0].PrincipalRiskKopecks *= 2
	in.Proposed.Positions[0].BaseLiquidationDays = 2
	in.Proposed.VerifiedNAVKopecks = in.Proposed.CashKopecks + in.Proposed.Positions[0].CurrentValueKopecks
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range r.Alternatives {
		if (a.Kind == "CASH" || a.Kind == "OFZ") && a.Priced {
			t.Fatalf("free liquidation assumed: %+v", a)
		}
	}
	if !slices.Contains(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE") {
		t.Fatalf("missing comparison gap: %+v", r)
	}
}

func TestPolicyHashHighWaterAndLiquidity(t *testing.T) {
	in := fixture()
	r1, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r1.InputSHA256 == "" || r1.InputSHA256 != r2.InputSHA256 {
		t.Fatal("same input not reproducible")
	}
	in.Gates.FlowAdjustedHighWaterAvailable = false
	in.Gates.FlowAdjustedDrawdownBPS = 501
	in.Proposed.MaxExitDays = 20
	in.Proposed.Positions[0].BaseLiquidationDays = 6
	r3, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r3.InputSHA256 == r1.InputSHA256 {
		t.Fatal("changed input hash unchanged")
	}
	for _, code := range []string{"FLOW_ADJUSTED_HIGH_WATER_UNAVAILABLE", "FLOW_ADJUSTED_DRAWDOWN_BREACH", "PORTFOLIO_LIQUIDITY_LIMIT_BREACH"} {
		if !slices.Contains(r3.ReasonCodes, code) {
			t.Errorf("missing %s: %v", code, r3.ReasonCodes)
		}
	}
}

func TestOneAndHalfMillionRUBStressBoundary(t *testing.T) {
	in := fixture()
	in.Current.CashKopecks = 150000000 // Consolidated 1.5m RUB NAV, not an account-local budget.
	in.Current.VerifiedNAVKopecks = 150000000
	in.Trade.PriceKopecksPerLot = 7497001 // Plus 2,999 kopecks fee = 75,000 RUB.
	in.Proposed.CashKopecks = 142500000
	in.Proposed.Positions[0].CurrentValueKopecks = 7497001
	in.Proposed.Positions[0].PrincipalRiskKopecks = 7497001
	in.Proposed.Positions[0].FutureReceiptsKopecks = 8000000
	in.Proposed.VerifiedNAVKopecks = 149997001
	in.ProposedFutureCostsKopecks = 0
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.StressCapKopecks != 7500000 || r.CombinedInterimLossKopecks != 7500000 || r.CombinedTerminalLossKopecks != 7500000 || slices.Contains(r.ReasonCodes, "INTERIM_STRESS_BUDGET_BREACH") {
		t.Fatalf("stress equality should pass: %+v", r)
	}
	in.Trade.PriceKopecksPerLot++
	in.Proposed.CashKopecks--
	in.Proposed.Positions[0].CurrentValueKopecks++
	in.Proposed.Positions[0].PrincipalRiskKopecks++
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.CombinedInterimLossKopecks != 7500001 || !slices.Contains(r.ReasonCodes, "INTERIM_STRESS_BUDGET_BREACH") {
		t.Fatalf("one kopeck over must fail: %+v", r)
	}
}

func TestCurrentBreachBlocksBuyAndLabelsRiskReducingSell(t *testing.T) {
	in := fixture()
	holding := in.Proposed.Positions[0]
	holding.Lots = 3
	holding.CurrentValueKopecks *= 3
	holding.FutureReceiptsKopecks *= 3
	holding.PrincipalRiskKopecks *= 3
	in.Current.Positions = []scenario.Position{holding}
	in.Current.CashKopecks = 29103000
	in.Current.VerifiedNAVKopecks = 30000000
	in.Proposed.Positions[0].Lots = 4
	in.Proposed.Positions[0].CurrentValueKopecks *= 4
	in.Proposed.Positions[0].FutureReceiptsKopecks *= 4
	in.Proposed.Positions[0].PrincipalRiskKopecks *= 4
	in.Proposed.Positions[0].BaseLiquidationDays = 2
	in.Proposed.CashKopecks = in.Current.CashKopecks - 300120
	in.Proposed.VerifiedNAVKopecks = in.Proposed.CashKopecks + in.Proposed.Positions[0].CurrentValueKopecks
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.CurrentBreachCodes, "ISSUE_LIMIT_BREACH") || !slices.Contains(r.ReasonCodes, "CURRENT_PORTFOLIO_BREACH_BLOCKS_BUY") {
		t.Fatalf("current breach hidden: %+v", r)
	}
	in.Trade.Side = Sell
	in.Trade.PriceKopecksPerLot = 299000
	in.Current.Positions[0] = holding
	in.Proposed.Positions[0] = holding
	in.Proposed.Positions[0].Lots = 2
	in.Proposed.Positions[0].CurrentValueKopecks = 598000
	in.Proposed.Positions[0].FutureReceiptsKopecks = 840000
	in.Proposed.Positions[0].PrincipalRiskKopecks = 600000
	in.Proposed.CashKopecks = in.Current.CashKopecks + 298880
	in.Proposed.VerifiedNAVKopecks = in.Proposed.CashKopecks + 598000
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.RiskReductionPreview || r.RecommendationAllowed || slices.Contains(r.ReasonCodes, "CURRENT_PORTFOLIO_BREACH_BLOCKS_BUY") {
		t.Fatalf("sell not identified as non-actionable reduction: %+v", r)
	}
}

func TestExpectedCommissionAndKnownPendingOrderGate(t *testing.T) {
	in := fixture()
	in.Trade.CommissionBPS = 0
	in.Proposed.CashKopecks += 120
	in.Proposed.VerifiedNAVKopecks += 120
	if _, err := Evaluate(in); err == nil {
		t.Fatal("zero-fee trade accepted against expected four basis points")
	}
	in = fixture()
	in.Gates.NoPendingOrders = false
	r, err := Evaluate(in)
	if err != nil || r.PolicyPass || !slices.Contains(r.ReasonCodes, "PENDING_ORDERS_PRESENT") {
		t.Fatalf("known open order did not reserve buying authority: %+v %v", r, err)
	}
	in = fixture()
	in.CurrentFutureCostsKopecks = 100000
	if _, err := Evaluate(in); err == nil {
		t.Fatal("invented cash baseline cost accepted")
	}
}

func TestOFZComparatorCannotLoseCapitalOrUseInventedCosts(t *testing.T) {
	for _, mutate := range []func(*Alternative){
		func(a *Alternative) { a.DecisionCapitalKopecks-- },
		func(a *Alternative) { a.Scenario.CashKopecks--; a.Scenario.VerifiedNAVKopecks-- },
		func(a *Alternative) {
			a.Scenario.Positions[0].CurrentValueKopecks = 1
			a.Scenario.VerifiedNAVKopecks = a.Scenario.CashKopecks + 1
		},
		func(a *Alternative) { a.EntrySlippageKopecks = 100000 },
		func(a *Alternative) { a.FutureCostsKopecks = 100000 },
	} {
		in := fixture()
		mutate(&in.Alternatives[0])
		r, err := Evaluate(in)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE") || r.BestAlternativeKind != "NO_TRADE" {
			t.Fatalf("understated OFZ benchmark accepted: %+v", r)
		}
	}
}

func TestLegalIssuerAndFractionalDurationCaps(t *testing.T) {
	in := fixture()
	x := in.Proposed.Positions[0]
	x.CurrentValueKopecks = 600000
	y := x
	y.InstrumentRef = "second-issue"
	y.GroupRef = "second-group"
	p := in.Proposed
	p.Positions = []scenario.Position{x, y}
	slack, err := exposureSlack(p, 30000000, ConservativeLimits())
	if err != nil || slack["ISSUER_LIMIT_BREACH"] >= 0 || slack["ISSUE_LIMIT_BREACH"] < 0 || slack["GROUP_LIMIT_BREACH"] < 0 {
		t.Fatalf("same legal issuer escaped cap: %+v %v", slack, err)
	}
	x.CurrentValueKopecks = 29999999
	x.DurationBPSYears = 10001
	p.Positions = []scenario.Position{x}
	slack, err = exposureSlack(p, 30000000, ConservativeLimits())
	if err != nil || slack["WEIGHTED_DURATION_BREACH"] >= 0 {
		t.Fatalf("fractional duration breach rounded down: %+v %v", slack, err)
	}
}

func TestAddedLotRecomputesLiquidityCapacity(t *testing.T) {
	in := fixture()
	before := in.Proposed.Positions[0]
	before.BaseLiquidationDays = 3
	after := before
	after.Lots = 2
	after.CurrentValueKopecks *= 2
	after.FutureReceiptsKopecks *= 2
	after.PrincipalRiskKopecks *= 2
	if samePerLot(before, after) {
		t.Fatal("unchanged liquidation days accepted after lot increase")
	}
	after.BaseLiquidationDays = 6
	if !samePerLot(before, after) || !liquidityLimitBreach(scenario.Portfolio{Positions: []scenario.Position{after}, MaxExitDays: 20, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000}, ConservativeLimits()) {
		t.Fatal("scaled liquidity breach not detected")
	}
}

func TestExistingIlliquidHoldingBlocksNewBuy(t *testing.T) {
	in := fixture()
	in.Current = in.Proposed
	in.Current.Positions = append([]scenario.Position(nil), in.Current.Positions...)
	in.Current.MaxExitDays = 20
	in.Current.Positions[0].BaseLiquidationDays = 6
	in.Proposed = in.Current
	in.Proposed.Positions = append([]scenario.Position(nil), in.Current.Positions...)
	in.Proposed.MaxExitDays = 30
	in.Proposed.Positions[0].Lots = 2
	in.Proposed.Positions[0].CurrentValueKopecks *= 2
	in.Proposed.Positions[0].FutureReceiptsKopecks *= 2
	in.Proposed.Positions[0].PrincipalRiskKopecks *= 2
	in.Proposed.Positions[0].BaseLiquidationDays = 12
	in.Proposed.CashKopecks -= 300120
	in.Proposed.VerifiedNAVKopecks = in.Proposed.CashKopecks + in.Proposed.Positions[0].CurrentValueKopecks
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.CurrentBreachCodes, "PORTFOLIO_LIQUIDITY_LIMIT_BREACH") || !slices.Contains(r.ReasonCodes, "CURRENT_PORTFOLIO_BREACH_BLOCKS_BUY") {
		t.Fatalf("held liquidity breach ignored: %+v", r)
	}
}
