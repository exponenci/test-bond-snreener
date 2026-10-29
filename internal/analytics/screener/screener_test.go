package screener

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
)

func marketFixture() Input {
	asOf := time.Date(2026, 10, 28, 10, 5, 0, 0, time.UTC)
	observed := asOf.Add(-5 * time.Minute)
	price := int64(99000)
	analysis := &bond.Analysis{DirtyKopecks: 100000, AccruedKopecks: 1000, SettlementDate: time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), Quote: bond.Quote{PriceKopecks: price, Convention: "CLEAN", AsOf: observed, Source: "price-fact"}, YTM: bond.Metric{State: "OK", Value: .12}, YTW: bond.Metric{State: "OK", Value: .11}, ModifiedDurationYears: bond.Metric{State: "OK", Value: .9}, BuyerCashFlows: []bond.CashFlow{{Component: "COUPON", PaymentDate: time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC), AmountKopecks: 10000}, {Component: "PRINCIPAL", PaymentDate: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), AmountKopecks: 100000}}}
	trueValue := true
	c := Candidate{InstrumentRef: "ofz", ISIN: "SYNTHOFZ", Currency: "RUB", CouponType: "FIXED", Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), Accessible: true, Trading: true, BuyAvailable: &trueValue, SellAvailable: &trueValue, LotSize: 2, Analysis: analysis, Ask: &Quote{PriceKopecks: price, DepthLots: 10, Convention: "CLEAN", PriceUnit: "KOPECKS_PER_BOND", ObservedAt: observed, SourceFactID: "book"}, Bid: &Quote{PriceKopecks: 98000, DepthLots: 20, Convention: "CLEAN", PriceUnit: "KOPECKS_PER_BOND", ObservedAt: observed, SourceFactID: "book"}, Liquidity: &Liquidity{WindowDays: 20, TradedDays: 18, ZeroTradeDays: 2, TurnoverLots: 1800, Through: time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), SourceFactID: "liquidity"}}
	curve := []CurvePoint{{CurveRef: "CBR-SYN", Version: "1", TenorDays: 180, YieldBPS: 750, PublishedAt: observed, ObservedAt: observed, SourceFactID: "curve180"}, {CurveRef: "CBR-SYN", Version: "1", TenorDays: 365, YieldBPS: 800, PublishedAt: observed, ObservedAt: observed, SourceFactID: "curve365"}, {CurveRef: "CBR-SYN", Version: "1", TenorDays: 730, YieldBPS: 850, PublishedAt: observed, ObservedAt: observed, SourceFactID: "curve730"}}
	return Input{AsOf: asOf, Horizon: time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), CommissionBPS: 4, IncomeTaxBPS: 1500, Filters: DefaultFilters(), Candidates: []Candidate{c}, Curve: curve}
}

func TestOneLotCostsAndCurve(t *testing.T) {
	in := marketFixture()
	rows, err := Evaluate(in)
	if err != nil || len(rows) != 1 || !rows[0].Eligible {
		t.Fatalf("rows %+v err %v", rows, err)
	}
	r := rows[0]
	// Dirty one-lot considerations: 200000 and 198000; each 0.04% fee rounds up to 80.
	if r.Cost.BuyNotionalKopecks != 200000 || r.Cost.SellNotionalKopecks != 198000 || r.Cost.BuyFeeKopecks != 80 || r.Cost.SellFeeKopecks != 80 || r.Cost.RoundTripKopecks != 2160 || r.Cost.CouponTaxKopecks != 3000 {
		t.Fatalf("cost %+v", r.Cost)
	}
	if r.DV01Kopecks == nil || *r.DV01Kopecks != 18 || r.DV01Basis == "" {
		t.Fatalf("dv01 %+v", r.DV01Kopecks)
	}
	if r.Curve.State != "OK" {
		t.Fatal("curve undefined")
	}
	if math.Abs(r.Curve.BenchmarkBPS-790.135135135) > 1e-5 {
		t.Fatalf("curve %.9f", r.Curve.BenchmarkBPS)
	}
	if r.ScoreBPS == nil || !slices.Contains(r.Warnings, TaxModelIncomplete) {
		t.Fatalf("score/warning %+v", r)
	}
}

func TestSafetyExclusions(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Input)
		reason Reason
	}{
		{"missing ask last trade cannot substitute", func(in *Input) { in.Candidates[0].Ask = nil }, QuoteMissing},
		{"ask depth below one lot", func(in *Input) { in.Candidates[0].Ask.DepthLots = 0 }, AskDepthInsufficient},
		{"future quote", func(in *Input) { in.Candidates[0].Ask.ObservedAt = in.AsOf.Add(time.Minute) }, QuoteFuture},
		{"analysis book mismatch", func(in *Input) { in.Candidates[0].Ask.PriceKopecks++ }, PriceSourceMismatch},
		{"missing source", func(in *Input) { in.Candidates[0].Ask.SourceFactID = "" }, ProvenanceMissing},
		{"qualified only", func(in *Input) { in.Candidates[0].QualifiedOnly = true }, QualifiedUnknown},
		{"sell unavailable", func(in *Input) { no := false; in.Candidates[0].SellAvailable = &no }, SellUnavailable},
		{"unsupported floater", func(in *Input) { in.Candidates[0].CouponType = "FLOATING" }, CouponFiltered},
		{"mixed curve dates", func(in *Input) { in.Curve[1].ObservedAt = in.Curve[1].ObservedAt.Add(-time.Hour) }, CurveUnavailable},
		{"mixed curve versions", func(in *Input) { in.Curve[1].Version = "2" }, CurveUnavailable},
		{"future curve publication", func(in *Input) { in.Curve[1].PublishedAt = in.AsOf.Add(time.Minute) }, CurveUnavailable},
		{"maturity beyond horizon", func(in *Input) { in.Candidates[0].Maturity = in.Horizon.AddDate(1, 0, 0) }, HorizonExitUnpriced},
		{"holiday pushes redemption cash beyond horizon", func(in *Input) {
			in.Candidates[0].Maturity = in.Horizon
			in.Candidates[0].Analysis.BuyerCashFlows[1].PaymentDate = in.Horizon.AddDate(0, 0, 3)
		}, HorizonExitUnpriced},
		{"unknown quote unit", func(in *Input) { in.Candidates[0].Ask.PriceUnit = "PERCENT_OF_PAR" }, QuoteInvalid},
		{"no trading in complete window", func(in *Input) {
			in.Candidates[0].Liquidity.TradedDays = 0
			in.Candidates[0].Liquidity.ZeroTradeDays = 20
			in.Candidates[0].Liquidity.TurnoverLots = 0
		}, LiquidityMissing},
		{"insufficient liquidation capacity", func(in *Input) { in.Candidates[0].Liquidity.TurnoverLots = 20 }, LiquidationCapacityInsufficient},
		{"explicit zero-trade days", func(in *Input) { in.Filters.MaxZeroTradeDays = 0 }, ZeroTradeFiltered},
		{"dirty payable one-lot cap", func(in *Input) { in.Filters.MaxLotKopecks = 200079 }, LotFiltered},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := marketFixture()
			tc.change(&in)
			rows, err := Evaluate(in)
			if err != nil || len(rows) != 1 || rows[0].Eligible || !slices.Contains(rows[0].Reasons, tc.reason) {
				t.Fatalf("rows %+v err %v", rows, err)
			}
		})
	}
}

func TestNegativeAccruedInExCouponWindow(t *testing.T) {
	in := marketFixture()
	in.Candidates[0].Analysis.AccruedKopecks = -500
	in.Candidates[0].Analysis.DirtyKopecks = 98500
	rows, err := Evaluate(in)
	if err != nil || len(rows) != 1 || !rows[0].Eligible {
		t.Fatalf("negative accrued rejected: %+v %v", rows, err)
	}
	if rows[0].Cost.BuyNotionalKopecks != 197000 || rows[0].Cost.SellNotionalKopecks != 195000 || rows[0].Cost.BuyFeeKopecks != 79 || rows[0].Cost.SellFeeKopecks != 78 {
		t.Fatalf("ex-coupon fee basis %+v", rows[0].Cost)
	}
}

func TestHighTurnoverStillNeedsOneBusinessDay(t *testing.T) {
	in := marketFixture()
	in.Candidates[0].Liquidity.TurnoverLots = 1000000
	rows, err := Evaluate(in)
	if err != nil || len(rows) != 1 || !rows[0].Eligible || rows[0].EstimatedLiquidationDays == nil || *rows[0].EstimatedLiquidationDays != 1 {
		t.Fatalf("liquidation day estimate: %+v %v", rows, err)
	}
}

func TestFeeAndCostOverflowBoundaries(t *testing.T) {
	if got, ok := fee(math.MaxInt64, 10000); !ok || got != math.MaxInt64 {
		t.Fatalf("maximum fee: %d %v", got, ok)
	}
	in := marketFixture()
	in.Candidates[0].LotSize = math.MaxInt64
	rows, err := Evaluate(in)
	if err != nil || len(rows) != 1 || rows[0].Eligible || !slices.Contains(rows[0].Reasons, QuoteInvalid) || rows[0].Cost != nil {
		t.Fatalf("overflow should exclude cost: %+v %v", rows, err)
	}
}

func TestZeroCouponCashFlowIsNotMissing(t *testing.T) {
	in := marketFixture()
	in.Candidates[0].Analysis.BuyerCashFlows[0].AmountKopecks = 0
	rows, err := Evaluate(in)
	if err != nil || len(rows) != 1 || !rows[0].Eligible || rows[0].ScoreBPS == nil || rows[0].Cost.CouponTaxKopecks != 0 {
		t.Fatalf("zero coupon: %+v %v", rows, err)
	}
}
