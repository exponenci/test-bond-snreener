package bond

import (
	"errors"
	"math"
	"math/big"
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func plain() Terms {
	return Terms{
		InstrumentRef: "synthetic-bond", Currency: "RUB", FaceKopecks: 100000, CouponRateBPS: 1000,
		IssueDate: d("2025-01-01"), MaturityDate: d("2027-01-01"),
		CouponDates:       []time.Time{d("2026-01-01"), d("2027-01-01")},
		PrincipalPayments: []PrincipalPayment{{ID: "redeem", Date: d("2027-01-01"), AmountKopecks: 100000}},
		DayCount:          ACT365F, BusinessDayConvention: Unadjusted, Version: "fixture-v1",
	}
}

func closeTo(t *testing.T, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("got %.12f, want %.12f", got, want)
	}
}

func TestParYieldAndDurationIndependentFixture(t *testing.T) {
	a, err := Analyze(plain(), Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	if a.YTM.State != "OK" || a.MacaulayDurationYears.State != "OK" {
		t.Fatalf("metric state: %+v", a)
	}
	closeTo(t, a.YTM.Value, 0.10, 1e-10)
	closeTo(t, a.MacaulayDurationYears.Value, 1.909090909, 1e-9)
	closeTo(t, a.ModifiedDurationYears.Value, 1.735537190, 1e-9)
	if a.DirtyKopecks != 100000 || a.AccruedKopecks != 0 {
		t.Fatalf("price: %+v", a)
	}
}

func TestAmortizationIndependentFixture(t *testing.T) {
	terms := plain()
	terms.PrincipalPayments = []PrincipalPayment{{ID: "part", Date: d("2026-01-01"), AmountKopecks: 40000}, {ID: "final", Date: d("2027-01-01"), AmountKopecks: 60000}}
	flows, err := CashFlows(terms)
	if err != nil {
		t.Fatal(err)
	}
	byDate := map[string]int64{}
	for _, f := range flows {
		byDate[dayKey(f.PaymentDate)] += f.AmountKopecks
	}
	if byDate["2026-01-01"] != 50000 || byDate["2027-01-01"] != 66000 {
		t.Fatalf("flows: %+v", byDate)
	}
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "DIRTY", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, a.YTM.Value, 0.10, 1e-10)
}

func TestAccruedACT365FIndependentFixture(t *testing.T) {
	terms := plain()
	terms.CouponRateBPS = 1200
	got, err := Accrued(terms, d("2025-03-15"))
	if err != nil {
		t.Fatal(err)
	}
	if got != 2400 {
		t.Fatalf("accrued %d kopecks, want 2400", got)
	}
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-03-15"), Source: "synthetic"}, d("2025-03-15"))
	if err != nil {
		t.Fatal(err)
	}
	if a.DirtyKopecks != 102400 {
		t.Fatalf("dirty %d", a.DirtyKopecks)
	}
}

func TestCouponBoundaryAndPremiumDiscount(t *testing.T) {
	terms := plain()
	accrued, err := Accrued(terms, d("2026-01-01"))
	if err != nil || accrued != 0 {
		t.Fatalf("boundary accrued %d: %v", accrued, err)
	}
	prices := []struct {
		kopecks int64
		lower   bool
	}{{95000, false}, {105000, true}}
	for _, p := range prices {
		a, err := Analyze(terms, Quote{Side: "ASK", Convention: "DIRTY", PriceKopecks: p.kopecks, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
		if err != nil {
			t.Fatal(err)
		}
		if p.lower && a.YTM.Value >= .10 || !p.lower && a.YTM.Value <= .10 {
			t.Fatalf("price %d yielded %f", p.kopecks, a.YTM.Value)
		}
	}
}

func TestHolidayAndMultipleSameDateComponents(t *testing.T) {
	terms := Terms{InstrumentRef: "synthetic-holiday", Currency: "RUB", FaceKopecks: 100000, CouponRateBPS: 1000,
		IssueDate: d("2026-01-02"), MaturityDate: d("2027-01-02"), CouponDates: []time.Time{d("2027-01-02")},
		PrincipalPayments: []PrincipalPayment{{ID: "p1", Date: d("2027-01-02"), AmountKopecks: 40000}, {ID: "p2", Date: d("2027-01-02"), AmountKopecks: 60000}},
		DayCount:          ACT365F, BusinessDayConvention: Following, Version: "fixture-v1", Calendar: Calendar{Version: "synthetic-calendar", Days: map[string]bool{"2027-01-02": false, "2027-01-03": false, "2027-01-04": false, "2027-01-05": true}}}
	flows, err := CashFlows(terms)
	if err != nil {
		t.Fatal(err)
	}
	if len(flows) != 3 {
		t.Fatalf("components %d", len(flows))
	}
	var sum int64
	for _, f := range flows {
		if dayKey(f.PaymentDate) != "2027-01-05" {
			t.Fatalf("unadjusted payment: %+v", f)
		}
		sum += f.AmountKopecks
	}
	if sum != 110000 {
		t.Fatalf("total payment %d", sum)
	}
}

func TestOfferScenarioAndMissingCalendar(t *testing.T) {
	terms := plain()
	terms.Offers = []Offer{{ID: "put-1", Date: d("2026-01-01"), Kind: "PUT", RedemptionKopecks: 100000}}
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.OfferYields) != 1 || a.OfferYields[0].Yield.State != "OK" {
		t.Fatalf("offer: %+v", a.OfferYields)
	}
	closeTo(t, a.OfferYields[0].Yield.Value, .10, 1e-10)
	terms.Offers[0].RedemptionKopecks = 50000
	if _, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01")); err == nil {
		t.Fatal("partial redemption cannot truncate surviving principal")
	}
	terms.Offers[0].RedemptionKopecks = 100000
	terms.BusinessDayConvention = Following
	terms.Calendar = Calendar{Version: "incomplete", Days: map[string]bool{}}
	if _, err := CashFlows(terms); err == nil {
		t.Fatal("missing calendar should block")
	}
}

func TestExCouponBuyerDoesNotReceiveNextCoupon(t *testing.T) {
	terms := plain()
	terms.ExCouponBusinessDays = 1
	terms.Calendar = Calendar{Version: "ex-coupon-fixture", Days: map[string]bool{"2025-12-31": true, "2026-12-31": true}}
	settlement := d("2025-12-31")
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: settlement, Source: "synthetic"}, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ExcludedFromBuyer) != 1 || a.ExcludedFromBuyer[0] != "coupon-1" {
		t.Fatalf("entitlement: %+v", a.ExcludedFromBuyer)
	}
	for _, f := range a.BuyerCashFlows {
		if f.ID == "coupon-1" {
			t.Fatal("excluded coupon shown as buyer cash flow")
		}
	}
	if a.AccruedKopecks >= 0 {
		t.Fatalf("ex-coupon accrued %d", a.AccruedKopecks)
	}
	phantom := Yield(a.CashFlows, settlement, a.DirtyKopecks)
	if a.YTM.State != "OK" || phantom.State != "OK" || a.YTM.Value >= phantom.Value {
		t.Fatalf("buyer YTM %+v, phantom %+v", a.YTM, phantom)
	}
	if a.MacaulayDurationYears.Value < 1 {
		t.Fatalf("duration still counts near coupon: %+v", a.MacaulayDurationYears)
	}
}

func TestHolidayDelayedCouponNotBuyerEntitled(t *testing.T) {
	terms := plain()
	terms.BusinessDayConvention = Following
	terms.Calendar = Calendar{Version: "synthetic-holiday-calendar", Days: map[string]bool{
		"2026-01-01": false, "2026-01-02": false, "2026-01-03": false, "2026-01-04": false, "2026-01-05": true,
		"2027-01-01": false, "2027-01-02": false, "2027-01-03": false, "2027-01-04": true,
	}}
	settlement := d("2026-01-02")
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: settlement, Source: "synthetic"}, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if a.AccruedKopecks < 0 {
		t.Fatalf("accrued unexpectedly negative %d", a.AccruedKopecks)
	}
	if len(a.ExcludedFromBuyer) != 1 || a.ExcludedFromBuyer[0] != "coupon-1" {
		t.Fatalf("holiday coupon entitlement %+v", a.ExcludedFromBuyer)
	}
	for _, f := range a.BuyerCashFlows {
		if f.ID == "coupon-1" {
			t.Fatal("delayed coupon shown as buyer receivable")
		}
	}
	phantom := Yield(a.CashFlows, settlement, a.DirtyKopecks)
	if a.YTM.State != "OK" || a.YTM.Value >= phantom.Value {
		t.Fatalf("holiday buyer YTM %+v, phantom %+v", a.YTM, phantom)
	}
}

func TestFullPremiumCallAndHolderPut(t *testing.T) {
	terms := plain()
	terms.Offers = []Offer{
		{ID: "holder-put", Date: d("2026-01-01"), Kind: "PUT", RedeemedPrincipalKopecks: 100000, RedemptionKopecks: 90000},
		{ID: "premium-call", Date: d("2026-01-01"), Kind: "CALL", RedeemedPrincipalKopecks: 100000, RedemptionKopecks: 105000},
	}
	a, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.OfferYields) != 2 {
		t.Fatalf("offer yields %+v", a.OfferYields)
	}
	closeTo(t, a.OfferYields[0].Yield.Value, 0, 1e-10)
	closeTo(t, a.OfferYields[1].Yield.Value, .15, 1e-10)
	closeTo(t, a.YTW.Value, .10, 1e-10) // The holder can decline the uneconomic put.
	terms.Offers[1].RedemptionKopecks = 95000
	a, err = Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, a.YTW.Value, .05, 1e-10)
}

func TestLastPriceCannotBecomeExecutableYield(t *testing.T) {
	_, err := Analyze(plain(), Quote{Side: "LAST", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d("2025-01-01"), Source: "synthetic"}, d("2025-01-01"))
	if err == nil {
		t.Fatal("last price must not be accepted as side-specific quote")
	}
}

func TestGenericThirty360ResearchArithmeticNeverPrices(t *testing.T) {
	// These are outputs of the existing generic rule, not certified market coupons.
	cases := []struct {
		name, start, end string
		genericDays      int64
		couponKopecks    int64
	}{
		{"January to February month-end", "2027-01-31", "2027-02-28", 28, 778},
		{"February to March month-end", "2027-02-28", "2027-03-31", 33, 917},
		{"leap February to March month-end", "2028-02-29", "2028-03-31", 32, 889},
		{"both day-31 boundaries", "2027-01-31", "2027-03-31", 60, 1667},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			terms := Terms{InstrumentRef: "synthetic-generic-30-360", Currency: "RUB", FaceKopecks: 100000, CouponRateBPS: 1000,
				IssueDate: d(tc.start), MaturityDate: d(tc.end), CouponDates: []time.Time{d(tc.end)},
				PrincipalPayments: []PrincipalPayment{{ID: "redeem", Date: d(tc.end), AmountKopecks: 100000}},
				DayCount:          Thirty360, BusinessDayConvention: Unadjusted, Version: "research-only-v1"}
			fraction, err := yearFraction(terms.IssueDate, terms.MaturityDate, terms.DayCount)
			if err != nil || fraction.Cmp(big.NewRat(tc.genericDays, 360)) != 0 {
				t.Fatalf("generic day count = %v, %v", fraction, err)
			}
			flows, err := CashFlows(terms)
			if err != nil || len(flows) != 2 || flows[0].AmountKopecks != tc.couponKopecks {
				t.Fatalf("research cash flows = %+v, %v", flows, err)
			}
			if _, err := Analyze(terms, Quote{Side: "ASK", Convention: "CLEAN", PriceKopecks: 100000, AsOf: d(tc.start), Source: "synthetic"}, d(tc.start)); !errors.Is(err, ErrUnverifiedThirty360) {
				t.Fatalf("unverified variant priced: %v", err)
			}
		})
	}
}

func TestIrregularPeriodAndMalformedSchedules(t *testing.T) {
	terms := plain()
	terms.CouponRateBPS = 1200
	terms.CouponDates = []time.Time{d("2025-04-01"), d("2027-01-01")}
	flows, err := CashFlows(terms)
	if err != nil {
		t.Fatal(err)
	}
	// 90 actual days times 12% of 1000, rounded to kopecks.
	if flows[0].AmountKopecks != 2959 {
		t.Fatalf("stub coupon %d", flows[0].AmountKopecks)
	}
	terms.PrincipalPayments = nil
	if _, err := CashFlows(terms); err == nil {
		t.Fatal("missing redemption should block")
	}
	terms = plain()
	terms.PrincipalPayments[0].AmountKopecks = -1
	if _, err := CashFlows(terms); err == nil {
		t.Fatal("negative principal should block")
	}
	if Yield(nil, d("2025-01-01"), 100000).State != "UNDEFINED" {
		t.Fatal("empty flow yield should be undefined")
	}
}
