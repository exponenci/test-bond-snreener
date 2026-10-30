package dated

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
)

func d(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func fixture(terms bond.Terms, at string) Input {
	asOf := d(at).Add(12 * time.Hour)
	known := asOf.Add(-time.Hour)
	if terms.Calendar.Version == "" {
		terms.Calendar.Version = "fixture-trading-calendar-v1"
	}
	if terms.Calendar.Days == nil {
		terms.Calendar.Days = map[string]bool{}
	}
	terms.Calendar.Days[at] = true
	return Input{
		AsOf: asOf, Horizon: d("2027-12-31"),
		Terms:      Pin("fixture://terms", "v1", terms, known, known, d("2026-01-01")),
		Settlement: Pin("fixture://settlement", "v1", Settlement{LagBusinessDays: 0, PiecesPerLot: 1}, known, known, d("2026-01-01")),
		Basis:      Pin("fixture://basis", "v1", Basis{DirtyAcquisitionKopecks: 100000}, known, known, d("2026-01-01")),
		Liquidity:  Pin("fixture://liquidity", "v1", CurrentLiquidity{ObservedAt: known, BaseLiquidationDays: 1, ParticipationBPS: 1000}, known, known, d("2026-01-01")),
	}
}

func terms(maturity string) bond.Terms {
	return bond.Terms{InstrumentRef: "fixture-bond", Currency: "RUB", FaceKopecks: 100000, CouponRateBPS: 1000, IssueDate: d("2026-01-01"), MaturityDate: d(maturity), CouponDates: []time.Time{d(maturity)}, PrincipalPayments: []bond.PrincipalPayment{{ID: "redemption", Date: d(maturity), AmountKopecks: 100000}}, DayCount: bond.ACT365F, BusinessDayConvention: bond.Unadjusted, Version: "fixture-v1"}
}

func exit(in *Input, gross, stress int64) {
	known := in.AsOf.Add(-time.Hour)
	in.Exit = ptr(Pin("fixture://hypothetical-exit", "v1", ExitAssumption{HorizonDate: in.Horizon, DirtyBidKopecks: gross, StressedDirtyBidKopecks: stress, SlippageKopecks: 10, DepthLots: 1, TurnoverLotsPerDay: 20, BaseLiquidationDays: 2, StressedLiquidationDays: 4, HypotheticalFutureBidOnly: true}, known, known, d("2026-01-01")))
}

func ptr[T any](x T) *T { return &x }

func TestGoldenWithinHorizonAndHash(t *testing.T) {
	in := fixture(terms("2027-01-01"), "2026-10-29")
	p, err := Project(in)
	if err != nil {
		t.Fatal(err)
	}
	// 365 days on 1,000 RUB at 10%: 100 RUB coupon and 1,000 RUB principal.
	if p.State != "PRICED_HYPOTHETICAL" || p.CouponKopecks != 10000 || p.PrincipalCashKopecks != 100000 || p.ReceiptsKopecks != 110000 || p.ProvisionalTaxKopecks != 1500 || p.HorizonNetKopecks != 108500 || p.ResidualPrincipalKopecks != 0 || p.DecisionReady || p.InputSHA256 == "" || p.ResultSHA256 == "" {
		t.Fatalf("golden mismatch: %+v", p)
	}
	again, err := Project(in)
	if err != nil || p.ResultSHA256 != again.ResultSHA256 {
		t.Fatal("same pinned input changed output")
	}
	proof, err := Verify(in)
	if err != nil {
		t.Fatal(err)
	}
	exposed, err := proof.Projection()
	if err != nil || len(exposed.Receivable) == 0 || exposed.Receivable[0].AccrualStart == nil {
		t.Fatalf("coupon proof unavailable: %+v %v", exposed, err)
	}
	*exposed.Receivable[0].AccrualStart = d("1900-01-01")
	untouched, err := proof.Projection()
	if err != nil || !untouched.Receivable[0].AccrualStart.Equal(d("2026-01-01")) {
		t.Fatalf("returned projection mutated private proof: %+v %v", untouched, err)
	}
}

func TestThirty360CannotEnterDatedStrategyProjection(t *testing.T) {
	x := terms("2027-01-01")
	x.DayCount = bond.Thirty360
	in := fixture(x, "2026-10-29")
	if _, err := Project(in); !errors.Is(err, bond.ErrUnverifiedThirty360) {
		t.Fatalf("unverified convention projected: %v", err)
	}
	if _, err := Verify(in); !errors.Is(err, bond.ErrUnverifiedThirty360) {
		t.Fatalf("unverified convention verified: %v", err)
	}
}

func TestAmortizationSameDayAndPostHorizonExit(t *testing.T) {
	x := terms("2028-10-01")
	x.CouponDates = []time.Time{d("2027-01-01"), d("2028-10-01")}
	x.PrincipalPayments = []bond.PrincipalPayment{{ID: "p1", Date: d("2027-01-01"), AmountKopecks: 40000}, {ID: "p2", Date: d("2027-01-01"), AmountKopecks: 10000}, {ID: "p3", Date: d("2028-10-01"), AmountKopecks: 50000}}
	in := fixture(x, "2026-10-29")
	p, err := Project(in)
	if err != nil || p.State != "UNPRICED" || p.Reason != "HORIZON_EXIT_EVIDENCE_MISSING" || p.CouponKopecks != 10000 || p.PrincipalPaidKopecks != 50000 || p.ResidualPrincipalKopecks != 50000 {
		t.Fatalf("amortization conservation: %+v %v", p, err)
	}
	exit(&in, 50000, 45000)
	p, err = Project(in)
	if err != nil || p.State != "PRICED_HYPOTHETICAL" || p.ExitFeeKopecks != 20 || p.ExitSlippageKopecks != 10 || p.PrincipalPaidKopecks+p.ResidualPrincipalKopecks != x.FaceKopecks || p.HorizonNetKopecks != 108470 {
		t.Fatalf("exit arithmetic: %+v %v", p, err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var public struct {
		Receivable []map[string]json.RawMessage `json:"receivable"`
	}
	if err := json.Unmarshal(raw, &public); err != nil {
		t.Fatal(err)
	}
	for _, flow := range public.Receivable {
		var component string
		_ = json.Unmarshal(flow["component"], &component)
		if component == "PRINCIPAL" && (flow["accrual_start"] != nil || flow["accrual_end"] != nil) {
			t.Fatalf("principal published fabricated accrual dates: %s", raw)
		}
	}
}

func TestHolidayPaymentBeyondHorizonAndExCoupon(t *testing.T) {
	x := terms("2027-12-31")
	x.BusinessDayConvention = bond.Following
	x.Calendar = bond.Calendar{Version: "holiday-v1", Days: map[string]bool{"2027-12-31": false, "2028-01-01": false, "2028-01-02": false, "2028-01-03": true}}
	in := fixture(x, "2026-10-29")
	p, err := Project(in)
	if err != nil || p.State != "UNPRICED" || p.ReceiptsKopecks != 0 || p.ResidualPrincipalKopecks != 100000 {
		t.Fatalf("holiday payment leaked: %+v %v", p, err)
	}
	exit(&in, 100000, 90000)
	p, err = Project(in)
	if err != nil || p.Reason != "DELAYED_REDEMPTION_RECEIVABLE_UNPRICED" || p.ExitGrossKopecks != 0 {
		t.Fatalf("holiday receivable treated as tradable bond: %+v %v", p, err)
	}
	x = terms("2027-10-01")
	x.ExCouponBusinessDays = 1
	x.Calendar = bond.Calendar{Version: "ex-v1", Days: map[string]bool{"2027-09-30": true}}
	in = fixture(x, "2027-09-30")
	p, err = Project(in)
	if err != nil || p.CouponKopecks != 0 || p.PrincipalCashKopecks != 100000 || len(p.ExcludedCouponIDs) != 1 {
		t.Fatalf("ex-date coupon leaked: %+v %v", p, err)
	}
}

func TestSameDayAmortizationEntitlementBlocked(t *testing.T) {
	x := terms("2028-10-01")
	x.CouponDates = []time.Time{d("2027-10-01"), d("2028-10-01")}
	x.PrincipalPayments = []bond.PrincipalPayment{{ID: "amortization", Date: d("2027-10-01"), AmountKopecks: 50000}, {ID: "maturity", Date: d("2028-10-01"), AmountKopecks: 50000}}
	in := fixture(x, "2027-10-01")
	if _, err := Project(in); err == nil || !strings.Contains(err.Error(), "same-day principal entitlement") {
		t.Fatalf("intraday principal entitlement invented: %v", err)
	}
}

func TestFullPremiumCallAndUncertainPut(t *testing.T) {
	x := terms("2028-01-01")
	x.CouponDates = []time.Time{d("2027-01-01"), d("2028-01-01")}
	x.Offers = []bond.Offer{{ID: "call", Date: d("2027-06-01"), Kind: "CALL", RedeemedPrincipalKopecks: 100000, RedemptionKopecks: 105000, AdditionalCouponKopecks: 3000}}
	in := fixture(x, "2026-10-29")
	p, err := Project(in)
	if err != nil || p.Reason != "UNRESOLVED_OFFER" {
		t.Fatalf("unnoticed call priced: %+v %v", p, err)
	}
	known := in.AsOf.Add(-time.Hour)
	in.Call = ptr(Pin("fixture://call-notice", "v1", CallNotice{OfferID: "call", EffectiveDate: d("2027-06-01")}, known, known, d("2027-06-01")))
	p, err = Project(in)
	if err != nil || p.State != "PRICED_HYPOTHETICAL" || p.PrincipalCashKopecks != 105000 || p.CouponKopecks != 13000 || p.ResidualPrincipalKopecks != 0 || p.ReceiptsKopecks != 118000 || p.ProvisionalTaxKopecks != 2700 {
		t.Fatalf("premium call: %+v %v", p, err)
	}
	x.Offers[0].Kind = "PUT"
	in = fixture(x, "2026-10-29")
	p, err = Project(in)
	if err != nil || p.Reason != "UNRESOLVED_OFFER" {
		t.Fatalf("optional put became adverse certain path: %+v %v", p, err)
	}
}

func TestDefaultRecoveryTimingAndPIT(t *testing.T) {
	x := terms("2028-01-01")
	in := fixture(x, "2027-03-01")
	known := in.AsOf.Add(-time.Hour)
	in.Default = ptr(Pin("fixture://known-default", "v1", DefaultEvent{EffectiveDate: d("2027-02-01")}, known, known, d("2027-02-01")))
	in.Recovery = ptr(Pin("fixture://recovery", "v1", Recovery{PaymentDate: d("2028-01-01"), AmountKopecks: 20000}, known, known, d("2028-01-01")))
	p, err := Project(in)
	if err != nil || p.State != "ABSTAIN" || p.ReceiptsKopecks != 0 || p.ResidualPrincipalKopecks != 100000 {
		t.Fatalf("delayed recovery leaked: %+v %v", p, err)
	}
	in.Recovery = ptr(Pin("fixture://recovery", "v2", Recovery{PaymentDate: d("2027-12-31"), AmountKopecks: 20000}, known, known, d("2027-12-31")))
	p, err = Project(in)
	if err != nil || p.State != "ABSTAIN" || p.ReceiptsKopecks != 20000 {
		t.Fatalf("dated recovery missing: %+v %v", p, err)
	}
	in.Recovery.PublishedAt = in.AsOf.Add(time.Second)
	if _, err := Project(in); err == nil {
		t.Fatal("later-published recovery leaked")
	}
	in = fixture(terms("2027-01-01"), "2026-10-29")
	in.Terms.RetrievedAt = in.AsOf.Add(time.Second)
	if _, err := Project(in); err == nil {
		t.Fatal("later-retrieved terms leaked")
	}
	in = fixture(terms("2027-01-01"), "2026-10-29")
	in.Terms.PublishedAt = time.Time{}
	if _, err := Project(in); err == nil {
		t.Fatal("unknown publication promoted")
	}
}

func TestTamperNegativeOverflowAndMoscowDate(t *testing.T) {
	in := fixture(terms("2027-01-01"), "2026-10-29")
	in.AsOf = d("2026-10-29").Add(22 * time.Hour) // Already 2026-10-30 in Moscow.
	x := terms("2027-01-01")
	x.Calendar = bond.Calendar{Version: "moscow-fixture", Days: map[string]bool{"2026-10-30": true}}
	in.Terms = Pin("fixture://terms", "v1", x, d("2026-10-29"), d("2026-10-29"), d("2026-01-01"))
	p, err := Project(in)
	if err != nil || p.TradeDate != d("2026-10-30") {
		t.Fatalf("Moscow market date: %+v %v", p, err)
	}
	in = fixture(terms("2027-01-01"), "2026-10-29")
	in.Terms.Raw = append(in.Terms.Raw, ' ')
	if _, err := Project(in); err == nil {
		t.Fatal("tampered source bytes accepted")
	}
	in = fixture(terms("2027-01-01"), "2026-10-29")
	in.Basis = Pin("fixture://basis", "v1", Basis{DirtyAcquisitionKopecks: -1}, in.AsOf, in.AsOf, d("2026-01-01"))
	if _, err := Project(in); err == nil {
		t.Fatal("negative acquisition basis accepted")
	}
	in = fixture(terms("2027-01-01"), "2026-10-29")
	in.Basis = Pin("fixture://basis", "v1", Basis{DirtyAcquisitionKopecks: 105000}, in.AsOf, in.AsOf, d("2026-01-01"))
	p, err = Project(in)
	if err != nil || p.ProvisionalTaxKopecks != 1500 {
		t.Fatalf("high basis should suppress gain only: %+v %v", p, err)
	}
	in.Basis = Pin("fixture://basis", "v1", Basis{DirtyAcquisitionKopecks: 200000}, in.AsOf, in.AsOf, d("2026-01-01"))
	if _, err := Project(in); err == nil || !strings.Contains(err.Error(), "nonnegative-yield") {
		t.Fatalf("negative-yield sensitivity was not blocked: %v", err)
	}
	x = terms("2027-01-01")
	x.FaceKopecks = math.MaxInt64
	x.PrincipalPayments[0].AmountKopecks = math.MaxInt64
	in = fixture(x, "2026-10-29")
	if _, err := Project(in); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("overflow accepted: %v", err)
	}
}
