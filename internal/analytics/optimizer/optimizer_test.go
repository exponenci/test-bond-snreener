package optimizer

import (
	"math"
	"slices"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
)

func TestSyntheticPortfolioComparison(t *testing.T) {
	in := SyntheticFixture()
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "SYNTHETIC_RESEARCH_PREVIEW" || r.RecommendationAllowed || !r.Synthetic || r.ImprovementKopecks <= 0 || r.StatesEvaluated != 3 || !r.OneBPSCostCheckPass {
		t.Fatalf("unexpected comparison: %+v", r)
	}
	if len(r.Proposed.Trades) != 1 || r.Proposed.Lots["hypothetical-corporate"] != 2 || r.Proposed.Lots["hypothetical-ofz"] != 0 {
		t.Fatalf("wrong rounded portfolio: %+v", r.Proposed)
	}
	if r.Proposed.BaseTerminalNetKopecks < r.Greedy.BaseTerminalNetKopecks || r.Proposed.CombinedInterimLossKopecks > 1500000 || r.Proposed.CombinedTerminalLossKopecks > 1500000 {
		t.Fatalf("objective or stress violation: %+v", r)
	}
	if r.Alternatives[2].Kind != "DEPOSIT" || r.Alternatives[2].Priced {
		t.Fatalf("undocumented deposit was priced: %+v", r.Alternatives)
	}
	if !r.Alternatives[3].Priced || r.Alternatives[3].Kind != "OFZ" {
		t.Fatal("equal-capital duration-matched OFZ missing")
	}
	other, err := Evaluate(in)
	if err != nil || other.InputSHA256 != r.InputSHA256 || other.ResultSHA256 != r.ResultSHA256 {
		t.Fatal("same snapshot did not reproduce")
	}
}

func TestMissingEvidenceAndOwnerStateFailClosed(t *testing.T) {
	for _, change := range []func(*Input){func(in *Input) { in.Gates.Reconciled = false }, func(in *Input) { in.Gates.NoPendingOrders = false }, func(in *Input) { in.Gates.FlowAdjustedHighWaterAvailable = false }, func(in *Input) { in.Instruments[0].QuoteSourceRef = "" }, func(in *Input) { in.Current.Synthetic = false }} {
		in := SyntheticFixture()
		change(&in)
		r, err := Evaluate(in)
		if err == nil && r.State != "ABSTAIN" {
			t.Fatalf("unsafe input passed: %+v", r)
		}
	}
}

func TestFeeAccruedAndSellTaxArithmetic(t *testing.T) {
	in := SyntheticFixture()
	x := in.Instruments[0]
	x.CurrentLots = 1
	x.AvailableSellLots = 1
	x.MaxLots = 1
	x.TaxBasisKopecks = 200000
	x.FutureTaxKopecks = 18750
	in.Current.Positions = []scenario.Position{x.Position}
	in.Current.CashKopecks -= x.Position.CurrentValueKopecks
	in.Instruments[0] = x
	if _, err := Evaluate(in); err != nil {
		t.Fatal(err)
	}
	lots := []int64{0, 0}
	view, ok, _ := build(in, lots, 0)
	if !ok {
		t.Fatalf("sell portfolio failed: %+v", view)
	}
	if len(view.Trades) != 1 || view.Trades[0].DirtyPriceKopecksPerLot != 299000 || view.Trades[0].FeeKopecks != 120 || view.Trades[0].SlippageKopecks != 20 || view.Trades[0].TaxKopecks != 14832 || view.CashKopecks != 29985028 {
		t.Fatalf("sell cash/cost mismatch: %+v", view)
	}
}

func TestUnpricedDepositCannotWin(t *testing.T) {
	in := SyntheticFixture()
	in.Deposit = &Deposit{RateBPS: 10000, SourceRef: "hypothetical-offer"}
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Alternatives[2].Priced || r.BestAlternativeKind == "DEPOSIT" {
		t.Fatalf("unverified deposit selected: %+v", r)
	}
}

func TestStateBoundAndMultiGroup(t *testing.T) {
	in := SyntheticFixture()
	in.MaxStates = 2
	if _, err := Evaluate(in); err == nil {
		t.Fatal("unbounded search accepted")
	}
	in = SyntheticFixture()
	in.MaxStates = 3
	in.Instruments[1].MaxLots = 100 // The benchmark is fixed, not enumerated.
	r, err := Evaluate(in)
	if err != nil || r.StatesEvaluated != 3 {
		t.Fatalf("fixed OFZ inflated state bound: %d %v", r.StatesEvaluated, err)
	}
	in = SyntheticFixture()
	in.Instruments[0].MaxLots = 3
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Proposed.Lots["hypothetical-corporate"] > 2 {
		t.Fatal("post-rounding issue or stressed liquidity cap missed")
	}
	in = SyntheticFixture()
	x := in.Instruments[0]
	x.Position.InstrumentRef = "hypothetical-other"
	x.Position.GroupRef = "other-group"
	x.QuoteSourceRef = "other-quote"
	x.Position.SourceRefs = append(x.Position.SourceRefs, "other-quote")
	in.Instruments = append(in.Instruments, x)
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Proposed.Lots["hypothetical-corporate"] > 0 && r.Proposed.Lots["hypothetical-other"] > 0 {
		t.Fatal("unmodeled common factor passed")
	}
	if slices.Contains(r.ReasonCodes, "HARD_LIMIT_BREACH") {
		t.Fatal("search should reject invalid vector and keep valid preview")
	}
}

func TestDepthAndSameDayParticipation(t *testing.T) {
	in := SyntheticFixture()
	in.Instruments[0].BuyDepthLots = 1
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Proposed.Lots["hypothetical-corporate"] > 1 {
		t.Fatal("multi-lot fill exceeded visible ask depth")
	}
	in = SyntheticFixture()
	in.Instruments[0].TurnoverLotsPerDay = 10
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Proposed.Lots["hypothetical-corporate"] > 1 {
		t.Fatal("multi-lot fill exceeded same-day participation")
	}
}

func TestOpeningSettledCashAndInputPermutation(t *testing.T) {
	in := SyntheticFixture()
	corp := in.Instruments[0]
	corp.CurrentLots = 1
	corp.AvailableSellLots = 1
	in.Current.Positions = []scenario.Position{corp.Position}
	in.Current.CashKopecks -= corp.Position.CurrentValueKopecks
	in.Instruments[0] = corp
	first, ok, why := build(in, []int64{0, 1}, 0)
	if !ok {
		t.Fatalf("replacement rejected: %s", why)
	}
	in.Instruments[0], in.Instruments[1] = in.Instruments[1], in.Instruments[0]
	second, ok, why := build(in, []int64{1, 0}, 0)
	if !ok {
		t.Fatalf("permuted replacement rejected: %s", why)
	}
	if first.CashKopecks != second.CashKopecks || first.BaseTerminalNetKopecks != second.BaseTerminalNetKopecks {
		t.Fatalf("input order changed economics: %+v %+v", first, second)
	}
	in.Current.CashKopecks = 100000
	in.Current.VerifiedNAVKopecks = 399000
	_, ok, why = build(in, []int64{1, 0}, 0)
	if ok || why != "SETTLED_CASH_INSUFFICIENT" {
		t.Fatalf("sale proceeds funded same-snapshot buy: %s", why)
	}
}

func TestComputedDepositAndTaxReconciliation(t *testing.T) {
	in := SyntheticFixture()
	in.Deposit = &Deposit{AsOf: in.Current.AsOf, SourceRef: "hypothetical-dated-offer", BankRef: "hypothetical-bank", RateBPS: 1000, Maturity: in.Current.Horizon, EarlyWithdrawalTermsRef: "hypothetical-early-terms", OwnerBankExposureRef: "hypothetical-exposure", InsuranceReviewRef: "hypothetical-insurance", AggregateTaxRef: "hypothetical-2027-tax", VerifiedInsuranceLimitKopecks: 50000000, OtherInterest2027Kopecks: 0, ExemptInterest2027Kopecks: 0, InterestPaymentAtMaturity: true}
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	d := r.Alternatives[2]
	if !d.Priced || d.TerminalNetKopecks <= in.Current.VerifiedNAVKopecks {
		t.Fatalf("dated deposit not calculated: %+v", d)
	}
	in.Deposit.ExemptInterest2027Kopecks = math.MaxInt64
	r2, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Alternatives[2].TerminalNetKopecks <= d.TerminalNetKopecks {
		t.Fatal("aggregate exemption did not change incremental tax")
	}
	in.Deposit.VerifiedInsuranceLimitKopecks = 1000000
	r3, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r3.Alternatives[2].Priced {
		t.Fatal("uninsured exposure priced")
	}
	in.Deposit.VerifiedInsuranceLimitKopecks = in.Current.CashKopecks
	r4, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r4.Alternatives[2].Priced || r4.Alternatives[2].Reason != "BANK_EXPOSURE_EXCEEDS_VERIFIED_INSURANCE_LIMIT" {
		t.Fatal("accrued interest over insurance cap was priced")
	}
	in = SyntheticFixture()
	in.Instruments[0].FutureTaxKopecks = 0
	if _, err := Evaluate(in); err == nil {
		t.Fatal("invented zero coupon tax accepted")
	}
}

func TestExactStressAndOverflowArithmetic(t *testing.T) {
	if !withinBPS(1500000, 30000000, 500) || withinBPS(1500001, 30000000, 500) {
		t.Fatal("5% stress boundary wrong")
	}
	if !atLeastBPS(3000000, 30000000, 1000) || atLeastBPS(2999999, 30000000, 1000) {
		t.Fatal("cash reserve boundary wrong")
	}
	if !withinBPS(math.MaxInt64/2, math.MaxInt64, 5000) || withinBPS(math.MaxInt64/2+1, math.MaxInt64, 5000) {
		t.Fatal("large integer BPS comparison overflowed")
	}
}

func TestCurrentBreachVisibleAndNoNewBuy(t *testing.T) {
	in := SyntheticFixture()
	x := in.Instruments[0]
	x.CurrentLots = 2
	x.AvailableSellLots = 2
	in.Instruments[0] = x
	position, ok := scale(x.Position, 2)
	if !ok {
		t.Fatal("fixture scale")
	}
	in.Current.Positions = []scenario.Position{position}
	in.Current.CashKopecks = 9402000
	in.Current.VerifiedNAVKopecks = 10000000
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "ABSTAIN" || !slices.Contains(r.ReasonCodes, "CURRENT_PORTFOLIO_POLICY_BREACH") || r.Proposed.Lots[x.Position.InstrumentRef] != 2 || r.Current.ConstraintSlackBPS["ISSUE"] >= 0 {
		t.Fatalf("current incident obscured: %+v", r)
	}
}

func TestPolicyProfileAndLongExitEvidence(t *testing.T) {
	for _, change := range []func(*Input){func(in *Input) { in.Limits.MinCashReserveBPS = 0 }, func(in *Input) { in.Limits.MaxCorporateIssueBPS = 10000 }, func(in *Input) { in.Limits.MaxWeightedDurationBPSYears = 100000 }} {
		in := SyntheticFixture()
		change(&in)
		if _, err := Evaluate(in); err == nil {
			t.Fatal("unreviewed loosened limit accepted")
		}
	}
	in := SyntheticFixture()
	x := in.Instruments[0].Position
	x.DurationBPSYears = 35000
	x.ExitSourceRef = "hypothetical-horizon-exit"
	x.HorizonExitKopecks = 1
	x.FutureReceiptsKopecks = 0
	x.Maturity = in.Current.Horizon.AddDate(1, 0, 0)
	in.Instruments[0].Position = x
	in.Instruments[0].FuturePrincipalKopecks = 0
	in.Instruments[0].FutureCouponKopecks = 0
	in.Instruments[0].FutureTaxKopecks = 0
	p := in.Current
	p.Positions = []scenario.Position{x}
	p.CashKopecks -= x.CurrentValueKopecks
	p.VerifiedNAVKopecks = in.Current.VerifiedNAVKopecks
	v := PortfolioView{ConstraintSlackBPS: map[string]int64{}, CombinedInterimLossKopecks: 0, CombinedTerminalLossKopecks: 0}
	if hardPass(in, p, v) {
		t.Fatal("source label alone certified long horizon exit")
	}
	in.Gates.HorizonExitVerified = true
	in.Gates.HorizonExitEvidenceRef = x.ExitSourceRef
	if !hardPass(in, p, v) {
		t.Fatal("reviewed horizon exit failed conservative long limit")
	}
}

func TestScenarioLiquidityLimitsCannotLoosenPolicy(t *testing.T) {
	for _, change := range []func(*Input){
		func(in *Input) { in.Current.MaxExitDays = 100 },
		func(in *Input) { in.Current.MaxLiquidityAgeDays = 100 },
		func(in *Input) { in.Current.MaxParticipationBPS = 10000 },
	} {
		in := SyntheticFixture()
		change(&in)
		if _, err := Evaluate(in); err == nil {
			t.Fatal("scenario policy limit was loosened")
		}
	}
	in := SyntheticFixture()
	in.Instruments[0].Position.BaseLiquidationDays = 5
	_, ok, reason := build(in, []int64{1, 0}, 0)
	if ok || reason != "SCENARIO_STRESSED_LIQUIDATION_CAPACITY_UNPRICED" {
		t.Fatalf("ten-day stressed exit passed five-day policy: %s", reason)
	}
}

func TestAcquisitionBasisDV01AndUnpricedHorizonExit(t *testing.T) {
	in := SyntheticFixture()
	in.Instruments[0].TaxBasisKopecks = 325000
	in.Instruments[0].FutureCouponKopecks = 0
	in.Instruments[0].FuturePrincipalKopecks = 325000
	in.Instruments[0].FutureTaxKopecks = 0
	if _, err := Evaluate(in); err == nil {
		t.Fatal("caller-supplied inflated basis hid future gain tax")
	}
	in = SyntheticFixture()
	in.Instruments[0].Position.DV01KopecksPerBP = 0
	if _, err := Evaluate(in); err == nil {
		t.Fatal("positive duration with zero rate sensitivity passed")
	}
	in = SyntheticFixture()
	in.Instruments[0].Position.LiquiditySourceRef = "unlisted-liquidity"
	if _, err := Evaluate(in); err == nil {
		t.Fatal("unlisted liquidity source passed lineage check")
	}
	in = SyntheticFixture()
	in.Instruments[0].Position.Maturity = in.Current.Horizon.AddDate(1, 0, 0)
	in.Instruments[0].Position.HorizonExitKopecks = 325000
	in.Instruments[0].Position.ExitSourceRef = "hypothetical-exit"
	in.Instruments[0].Position.FutureReceiptsKopecks = 0
	in.Instruments[0].FuturePrincipalKopecks = 0
	in.Instruments[0].FutureCouponKopecks = 0
	in.Instruments[0].FutureTaxKopecks = 0
	in.Instruments[0].FutureExitCostKopecks = 1
	if _, err := Evaluate(in); err == nil {
		t.Fatal("unreviewed horizon exit costs or tax passed")
	}
}

func TestOFZMustMatchChosenSleeve(t *testing.T) {
	in := SyntheticFixture()
	in.Instruments[1].MaxLots = 1
	in.Instruments[1].BuyDepthLots = 1
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Alternatives[3].Priced || r.State != "ABSTAIN" || !slices.Contains(r.ReasonCodes, "OFZ_COMPARISON_UNAVAILABLE") {
		t.Fatalf("undersized OFZ falsely compared: %+v", r)
	}
	in = SyntheticFixture()
	in.Instruments[1].Position.DurationBPSYears = 10000
	in.Instruments[1].Position.DV01KopecksPerBP = 30
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Alternatives[3].Priced || r.State != "ABSTAIN" {
		t.Fatalf("duration-mismatched OFZ falsely compared: %+v", r)
	}
	in = SyntheticFixture()
	in.Instruments[1].AskCleanKopecks++
	in.Instruments[1].TaxBasisKopecks++
	r, err = Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Alternatives[3].Priced || r.State != "ABSTAIN" {
		t.Fatalf("OFZ with different opening cash outlay falsely compared: %+v", r)
	}
}
