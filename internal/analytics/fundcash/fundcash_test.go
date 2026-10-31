package fundcash

import (
	"math"
	"slices"
	"testing"
	"time"
)

func TestIndependentSyntheticBudgetGoldens(t *testing.T) {
	cases := []struct {
		name                                                                         string
		nav, share, capital, cash, interim, terminal, tax15, tax17, delta15, delta17 int64
	}{
		{"300k-5pct", 30000000, 500, 1500000, 28499400, 45883, 45924, 9000, 10200, 49776, 48576},
		{"300k-10pct", 30000000, 1000, 3000000, 26998800, 91765, 91848, 18000, 20400, 99552, 97152},
		{"1_5m-5pct", 150000000, 500, 7500000, 142497000, 229411, 229620, 45000, 51000, 248880, 242880},
		{"1_5m-10pct", 150000000, 1000, 15000000, 134994000, 458822, 459240, 90000, 102000, 497760, 485760},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Compare(SyntheticFixture(tc.nav, tc.share))
			if r.State != "ABSTAIN" || r.RecommendationAllowed || r.OrdersAllowed || r.CapitalKopecks != tc.capital || r.PostBuyCashKopecks != tc.cash || r.InterimStressLossKopecks != tc.interim || r.TerminalStressLossKopecks != tc.terminal || len(r.TaxCases) != 2 {
				t.Fatalf("bad cash/stress scenario: %+v", r)
			}
			if r.TaxCases[0].TaxKopecks != tc.tax15 || r.TaxCases[1].TaxKopecks != tc.tax17 || r.TaxCases[0].IncrementVsCashKopecks != tc.delta15 || r.TaxCases[1].IncrementVsCashKopecks != tc.delta17 {
				t.Fatalf("bad tax/cost result: %+v", r)
			}
		})
	}
}

func TestFundIsNotCashReserve(t *testing.T) {
	in := SyntheticFixture(30000000, 1000)
	in.OpeningCashKopecks = 3000000
	r := Compare(in)
	if r.State != "BLOCKED" || !slices.Contains(r.ReasonCodes, "CASH_FLOOR_BREACH") || r.PostBuyCashKopecks >= r.CashFloorKopecks {
		t.Fatalf("fund substituted for cash: %+v", r)
	}
}

func TestStressedHalfTurnoverBoundary(t *testing.T) {
	in := SyntheticFixture(30000000, 500) // 150 units.
	in.DailyTurnoverUnits = 599           // Current: 59/day, stressed: 29/day.
	r := Compare(in)
	if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, "STRESSED_LIQUIDITY_INSUFFICIENT") || slices.Contains(r.ReasonCodes, "INSUFFICIENT_LIQUIDITY") {
		t.Fatalf("normal capacity hid stressed failure: %+v", r)
	}
	in.DailyTurnoverUnits = 600 // Stressed: 30/day, exactly five days.
	r = Compare(in)
	if r.State != "ABSTAIN" || slices.Contains(r.ReasonCodes, "STRESSED_LIQUIDITY_INSUFFICIENT") {
		t.Fatalf("equal stressed boundary did not pass: %+v", r)
	}
	in.DailyTurnoverUnits = 299 // Current: 29/day, also beyond five days.
	r = Compare(in)
	if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, "INSUFFICIENT_LIQUIDITY") {
		t.Fatalf("normal-capacity failure not distinguished: %+v", r)
	}
}

func TestMissingEvidenceAndBasisAbstain(t *testing.T) {
	cases := []struct {
		name, code string
		change     func(*Input)
	}{
		{"bid-depth", "MISSING_DEPTH", func(in *Input) { in.BidDepthUnits = 0 }},
		{"ask-depth", "MISSING_DEPTH", func(in *Input) { in.AskDepthUnits = 0 }},
		{"exit-depth", "MISSING_DEPTH", func(in *Input) { in.HypotheticalExitDepthUnits = 0 }},
		{"fee", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.FeeRef = "" }},
		{"fund-expense", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.FundExpenseRef = "" }},
		{"fund-expense-not-net", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.ExitBidNetOfFundExpenses = false }},
		{"risk", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.RiskRef = "" }},
		{"settlement", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.SettlementRef = "" }},
		{"stale", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.QuoteAt = in.AsOf.Add(-301 * time.Second) }},
		{"stale-fee-risk", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.EvidencePublishedAt = in.AsOf.Add(-8 * 24 * time.Hour) }},
		{"future-publication", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.QuotePublishedAt = in.AsOf.Add(time.Second) }},
		{"future-retrieval", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.EvidenceRetrievedAt = in.AsOf.Add(time.Second) }},
		{"late-exit", "MISSING_OR_STALE_EVIDENCE", func(in *Input) { in.SellSettlesAt = in.Horizon.Add(24 * time.Hour) }},
		{"unknown-basis", "UNKNOWN_TAX_BASIS", func(in *Input) { in.TaxBasisKnown = false }},
		{"mismatched-basis", "UNKNOWN_TAX_BASIS", func(in *Input) { in.TaxBasisKopecks-- }},
		{"no-turnover", "INSUFFICIENT_LIQUIDITY", func(in *Input) { in.DailyTurnoverUnits = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := SyntheticFixture(30000000, 500)
			tc.change(&in)
			r := Compare(in)
			if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, tc.code) || len(r.TaxCases) != 0 {
				t.Fatalf("incomplete scenario appears priced: %+v", r)
			}
		})
	}
}

func TestTaxRankingReversalAbstains(t *testing.T) {
	in := SyntheticFixture(30000000, 500)
	in.HypotheticalExitBidKopecksPerUnit = 10067
	in.BuySlippageKopecks = 4000
	in.SellSlippageKopecks = 3250
	r := Compare(in)
	if r.State != "ABSTAIN" || r.RankingStable || !slices.Contains(r.ReasonCodes, "TAX_SENSITIVITY_RANKING_REVERSAL") || r.TaxCases[0].IncrementVsCashKopecks != 87 || r.TaxCases[1].IncrementVsCashKopecks != -114 {
		t.Fatalf("ranking reversal not exposed: %+v", r)
	}
}

func TestLotRoundingAndStressTax(t *testing.T) {
	in := SyntheticFixture(30000001, 500)
	in.LotSizeUnits = 7
	in.TaxBasisKopecks = 1470000 // 21 whole lots of seven units at 100 RUB.
	r := Compare(in)
	if r.State != "ABSTAIN" || r.Units != 147 || r.CapitalKopecks != 1470000 || r.BuyFeeKopecks != 588 {
		t.Fatalf("lot rounding failed: %+v", r)
	}
	in = SyntheticFixture(30000000, 500)
	in.BidKopecksPerUnit = 11000
	in.HypotheticalExitBidKopecksPerUnit = 11000
	in.OtherStressLossKopecks = 1490000
	r = Compare(in)
	// 150 units at 110 RUB less 2% = 16,170 RUB; provisional stress PIT is 17% of 1,170 RUB.
	if r.InterimStressLossKopecks != 1500600-1617000+647+19890+1490000 || r.TerminalStressLossKopecks != 1500600-1617000+660+19890+1490000 {
		t.Fatalf("stress PIT missing: %+v", r)
	}
}

func TestNegativeAndOverflowFailClosed(t *testing.T) {
	in := SyntheticFixture(30000000, 500)
	in.BuySlippageKopecks = -1
	r := Compare(in)
	if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, "INVALID_SYNTHETIC_SCENARIO") {
		t.Fatalf("negative cost passed: %+v", r)
	}
	in = SyntheticFixture(30000000, 500)
	in.AskKopecksPerUnit = math.MaxInt64
	in.LotSizeUnits = 2
	r = Compare(in)
	if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, "MONEY_OVERFLOW") {
		t.Fatalf("overflow passed: %+v", r)
	}
	in = SyntheticFixture(30000000, 500)
	in.HypotheticalExitBidKopecksPerUnit = 1
	r = Compare(in)
	if r.State != "BLOCKED" || !slices.Contains(r.ReasonCodes, "FIVE_PERCENT_STRESS_BREACH") {
		t.Fatalf("near-zero exit passed stress: %+v", r)
	}
	in = SyntheticFixture(0, 500)
	r = Compare(in)
	if r.State != "UNPRICED" || !slices.Contains(r.ReasonCodes, "INVALID_SYNTHETIC_SCENARIO") {
		t.Fatalf("zero NAV passed: %+v", r)
	}
}
