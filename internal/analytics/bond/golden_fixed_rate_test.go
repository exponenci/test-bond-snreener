package bond

import (
	"math"
	"testing"
	"time"
)

// These constants are derived in docs/m3b-bond-goldens.md, not from the engine.
func goldenMetric(t *testing.T, name string, got Metric, want float64) {
	t.Helper()
	if got.State != "OK" || math.Abs(got.Value-want) > 1e-9 {
		t.Fatalf("%s = %+v, want OK %.12f", name, got, want)
	}
}

func goldenQuote(price int64, convention string, asOf time.Time) Quote {
	return Quote{Side: "ASK", Convention: convention, PriceKopecks: price, AsOf: asOf, Source: "synthetic-golden"}
}

func TestGoldenPremiumDiscountYieldDuration(t *testing.T) {
	// Two annual receipts are 10,000 and 110,000 kopecks at t=1,2.
	cases := []struct {
		name      string
		price     int64
		yield     float64
		macaulay  float64
		modified  float64
		convexity float64
	}{
		{"discount", 95000, 0.129973131076775, 1.906844547892542, 1.687513176596925, 4.407272154870054},
		{"premium", 105000, 0.072258799588096, 1.911179935968182, 1.782386805034712, 4.909566494108452},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(plain(), goldenQuote(tc.price, "DIRTY", d("2025-01-01")), d("2025-01-01"))
			if err != nil {
				t.Fatal(err)
			}
			if a.CleanKopecks != tc.price || a.DirtyKopecks != tc.price || a.AccruedKopecks != 0 {
				t.Fatalf("price/accrual = %+v", a)
			}
			goldenMetric(t, "YTM", a.YTM, tc.yield)
			goldenMetric(t, "Macaulay", a.MacaulayDurationYears, tc.macaulay)
			goldenMetric(t, "modified", a.ModifiedDurationYears, tc.modified)
			goldenMetric(t, "convexity", a.ConvexityYearsSquared, tc.convexity)
		})
	}
}

func TestGoldenFortyPercentAmortization(t *testing.T) {
	terms := plain()
	terms.PrincipalPayments = []PrincipalPayment{
		{ID: "40-percent", Date: d("2026-01-01"), AmountKopecks: 40000},
		{ID: "60-percent", Date: d("2027-01-01"), AmountKopecks: 60000},
	}
	a, err := Analyze(terms, goldenQuote(100000, "DIRTY", d("2025-01-01")), d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, component, date string
		amount              int64
	}{
		{"coupon-1", "COUPON", "2026-01-01", 10000},
		{"40-percent", "PRINCIPAL", "2026-01-01", 40000},
		{"coupon-2", "COUPON", "2027-01-01", 6000},
		{"60-percent", "PRINCIPAL", "2027-01-01", 60000},
	}
	if len(a.CashFlows) != len(want) || len(a.BuyerCashFlows) != len(want) {
		t.Fatalf("cash-flow counts = %d, %d", len(a.CashFlows), len(a.BuyerCashFlows))
	}
	for i, w := range want {
		f := a.CashFlows[i]
		if f.ID != w.id || f.Component != w.component || f.PaymentDate.Format("2006-01-02") != w.date || f.AmountKopecks != w.amount {
			t.Fatalf("cash flow %d = %+v, want %+v", i, f, w)
		}
	}
	goldenMetric(t, "YTM", a.YTM, 0.1)
	goldenMetric(t, "Macaulay", a.MacaulayDurationYears, 1.545454545454545)
	goldenMetric(t, "modified", a.ModifiedDurationYears, 1.404958677685950)
}

func TestGoldenACTACTLeapIrregularStub(t *testing.T) {
	terms := Terms{
		InstrumentRef: "synthetic-actact-stub", Currency: "RUB", FaceKopecks: 100000,
		CouponRateBPS: 1200, IssueDate: d("2023-12-31"), MaturityDate: d("2025-01-01"),
		CouponDates:       []time.Time{d("2024-03-01"), d("2025-01-01")},
		PrincipalPayments: []PrincipalPayment{{ID: "redeem", Date: d("2025-01-01"), AmountKopecks: 100000}},
		DayCount:          ACTACT, BusinessDayConvention: Unadjusted, Version: "synthetic-golden-v1",
	}
	flows, err := CashFlows(terms)
	if err != nil {
		t.Fatal(err)
	}
	if len(flows) != 3 || flows[0].AmountKopecks != 2000 || flows[1].AmountKopecks != 10033 || flows[2].AmountKopecks != 100000 {
		t.Fatalf("ACT/ACT coupon components = %+v", flows)
	}
	accrued, err := Accrued(terms, d("2024-02-29"))
	if err != nil || accrued != 1967 {
		t.Fatalf("leap-day accrued = %d, err = %v; want 1967", accrued, err)
	}
	a, err := Analyze(terms, goldenQuote(100000, "CLEAN", d("2024-02-29")), d("2024-02-29"))
	if err != nil {
		t.Fatal(err)
	}
	if a.AccruedKopecks != 1967 || a.DirtyKopecks != 101967 {
		t.Fatalf("ACT/ACT price/accrual = %+v", a)
	}
}

func TestGoldenExCouponBoundary(t *testing.T) {
	terms := plain()
	terms.ExCouponBusinessDays = 1
	terms.Calendar = Calendar{Version: "synthetic-ex-v1", Days: map[string]bool{"2025-12-31": true, "2026-12-31": true}}
	a, err := Analyze(terms, goldenQuote(100000, "CLEAN", d("2025-12-31")), d("2025-12-31"))
	if err != nil {
		t.Fatal(err)
	}
	if a.AccruedKopecks != -27 || a.DirtyKopecks != 99973 || len(a.ExcludedFromBuyer) != 1 || a.ExcludedFromBuyer[0] != "coupon-1" {
		t.Fatalf("ex-coupon price/entitlement = %+v", a)
	}
	if len(a.BuyerCashFlows) != 2 || a.BuyerCashFlows[0].ID != "coupon-2" || a.BuyerCashFlows[1].ID != "redeem" {
		t.Fatalf("buyer flows = %+v", a.BuyerCashFlows)
	}
	goldenMetric(t, "buyer YTM", a.YTM, 0.100009777200624)
	goldenMetric(t, "Macaulay", a.MacaulayDurationYears, 1.002739726027397)
	goldenMetric(t, "modified", a.ModifiedDurationYears, 0.911573466718845)
}

func TestGoldenOffersFullRedemption(t *testing.T) {
	terms := plain()
	terms.Offers = []Offer{
		{ID: "low-call", Kind: "CALL", Date: d("2026-01-01"), RedeemedPrincipalKopecks: 100000, RedemptionKopecks: 95000},
		{ID: "holder-put", Kind: "PUT", Date: d("2026-01-01"), RedeemedPrincipalKopecks: 100000, RedemptionKopecks: 90000},
	}
	a, err := Analyze(terms, goldenQuote(100000, "DIRTY", d("2025-01-01")), d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.OfferYields) != 2 || a.OfferYields[0].OfferID != "low-call" || a.OfferYields[1].OfferID != "holder-put" {
		t.Fatalf("offer order = %+v", a.OfferYields)
	}
	goldenMetric(t, "maturity", a.YTM, 0.10)
	goldenMetric(t, "call", a.OfferYields[0].Yield, 0.05)
	goldenMetric(t, "put", a.OfferYields[1].Yield, 0)
	goldenMetric(t, "YTW", a.YTW, 0.05)
}

func TestGoldenHolidayAndSameDateComponents(t *testing.T) {
	terms := Terms{
		InstrumentRef: "synthetic-holiday", Currency: "RUB", FaceKopecks: 100000,
		CouponRateBPS: 1000, IssueDate: d("2026-01-02"), MaturityDate: d("2027-01-02"),
		CouponDates: []time.Time{d("2027-01-02")},
		PrincipalPayments: []PrincipalPayment{
			{ID: "part-40", Date: d("2027-01-02"), AmountKopecks: 40000},
			{ID: "part-60", Date: d("2027-01-02"), AmountKopecks: 60000},
		},
		DayCount: ACT365F, BusinessDayConvention: Following, Version: "synthetic-golden-v1",
		Calendar: Calendar{Version: "synthetic-holiday-v1", Days: map[string]bool{
			"2027-01-02": false, "2027-01-03": false, "2027-01-04": false, "2027-01-05": true,
		}},
	}
	a, err := Analyze(terms, goldenQuote(100000, "DIRTY", d("2026-01-02")), d("2026-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.CashFlows) != 3 || a.CashFlows[0].AmountKopecks != 10000 || a.CashFlows[1].AmountKopecks != 40000 || a.CashFlows[2].AmountKopecks != 60000 {
		t.Fatalf("same-date components = %+v", a.CashFlows)
	}
	for _, f := range a.CashFlows {
		if f.ContractDate != d("2027-01-02") || f.PaymentDate != d("2027-01-05") {
			t.Fatalf("holiday date = %+v", f)
		}
	}
	goldenMetric(t, "holiday YTM", a.YTM, 0.099145648274695)
	goldenMetric(t, "Macaulay", a.MacaulayDurationYears, 1.008219178082192)
	goldenMetric(t, "modified", a.ModifiedDurationYears, 0.917275321668945)
}

func TestGoldenZeroAndNegativeYieldEdges(t *testing.T) {
	terms := plain()
	terms.CouponDates = []time.Time{d("2026-01-01")}
	terms.MaturityDate = d("2026-01-01")
	terms.PrincipalPayments = []PrincipalPayment{{ID: "redeem", Date: d("2026-01-01"), AmountKopecks: 100000}}
	terms.CouponRateBPS = 0
	for _, tc := range []struct {
		name  string
		price int64
		yield float64
	}{
		{"zero coupon at par", 100000, 0},
		{"zero coupon at discount", 90000, 0.111111111111111},
		{"negative yield at premium", 110000, -0.090909090909091},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(terms, goldenQuote(tc.price, "DIRTY", d("2025-01-01")), d("2025-01-01"))
			if err != nil {
				t.Fatal(err)
			}
			if len(a.CashFlows) != 2 || a.CashFlows[0].AmountKopecks != 0 || a.CashFlows[1].AmountKopecks != 100000 {
				t.Fatalf("zero coupon components = %+v", a.CashFlows)
			}
			goldenMetric(t, "yield", a.YTM, tc.yield)
			goldenMetric(t, "Macaulay", a.MacaulayDurationYears, 1)
			if tc.price == 90000 {
				goldenMetric(t, "modified", a.ModifiedDurationYears, 0.9)
				goldenMetric(t, "convexity", a.ConvexityYearsSquared, 1.62)
			}
		})
	}
	if _, err := Analyze(terms, goldenQuote(0, "DIRTY", d("2025-01-01")), d("2025-01-01")); err == nil {
		t.Fatal("zero quote must fail closed")
	}
	if got := Yield([]CashFlow{{PaymentDate: d("2026-01-01"), AmountKopecks: -1}}, d("2025-01-01"), 100000); got.State != "UNSUPPORTED" {
		t.Fatalf("negative receipt must be unsupported: %+v", got)
	}
	if got := Yield(nil, d("2025-01-01"), 100000); got.State != "UNDEFINED" {
		t.Fatalf("no future receipts must be undefined: %+v", got)
	}
}

func TestGoldenMissingCalendarAndPartialCallFailClosed(t *testing.T) {
	terms := plain()
	terms.BusinessDayConvention = Following
	terms.Calendar = Calendar{Version: "synthetic-incomplete", Days: map[string]bool{}}
	if _, err := CashFlows(terms); err == nil {
		t.Fatal("missing holiday coverage must block")
	}
	terms = plain()
	terms.Offers = []Offer{{ID: "partial-call", Kind: "CALL", Date: d("2026-01-01"), RedeemedPrincipalKopecks: 40000, RedemptionKopecks: 40000}}
	if _, err := Analyze(terms, goldenQuote(100000, "DIRTY", d("2025-01-01")), d("2025-01-01")); err == nil {
		t.Fatal("partial call without surviving schedule must block")
	}
}
