package optimizer

import (
	"fmt"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/dated"
)

// DatedSyntheticFixture is independent invented evidence, never an M1e observation.
func DatedSyntheticFixture() (DatedInput, error) {
	base := SyntheticFixture()
	base.CaptureRef = "hypothetical-m5d-not-owner-capture"
	base.PortfolioRef = "hypothetical-m5d-reconciled-cash"
	base.CostModelRef = "hypothetical-m5d-provisional-costs"
	known := base.Current.AsOf.Add(-time.Hour)
	issue := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	firstCoupon := time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC)
	schedules := make([]dated.Input, 0, len(base.Instruments))
	for i := range base.Instruments {
		x := &base.Instruments[i]
		x.MaxLots, x.BuyDepthLots, x.SellDepthLots = 1, 1, 1
		rate := int64(1000)
		maturity := time.Date(2028, 10, 1, 0, 0, 0, 0, time.UTC)
		coupons := []time.Time{firstCoupon, maturity}
		if x.Position.IsOFZ {
			rate = 500
			maturity = firstCoupon
			coupons = []time.Time{maturity}
		}
		principal := []bond.PrincipalPayment{{ID: "principal-final", Date: maturity, AmountKopecks: 300000}}
		if !x.Position.IsOFZ {
			principal = []bond.PrincipalPayment{{ID: "principal-2027-amortization", Date: firstCoupon, AmountKopecks: 270000}, {ID: "principal-final", Date: maturity, AmountKopecks: 30000}}
		}
		terms := bond.Terms{InstrumentRef: x.Position.InstrumentRef, Currency: "RUB", FaceKopecks: 300000, CouponRateBPS: rate, IssueDate: issue, MaturityDate: maturity, CouponDates: coupons, PrincipalPayments: principal, DayCount: bond.ACT365F, BusinessDayConvention: bond.Unadjusted, Calendar: bond.Calendar{Version: "hypothetical-open-day-2026-10-29-v1", Days: map[string]bool{"2026-10-29": true}}, Version: "hypothetical-m5d-terms-v1"}
		accrued, err := bond.Accrued(terms, time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC))
		if err != nil {
			return DatedInput{}, err
		}
		x.AccruedKopecks = accrued
		x.AskCleanKopecks, x.BidCleanKopecks = 300000-accrued, 299000-accrued
		schedule := dated.Input{AsOf: base.Current.AsOf, Horizon: base.Current.Horizon,
			Terms:      dated.Pin(x.TermsSourceRef, "hypothetical-terms-v1", terms, known, known, issue),
			Settlement: dated.Pin("hypothetical-settlement-"+x.Position.InstrumentRef, "v1", dated.Settlement{LagBusinessDays: 0, PiecesPerLot: 1}, known, known, issue),
			Basis:      dated.Pin("hypothetical-dirty-basis-"+x.Position.InstrumentRef, "v1", dated.Basis{DirtyAcquisitionKopecks: 300000}, known, known, issue),
			Liquidity:  dated.Pin(x.Position.LiquiditySourceRef, "v1", dated.CurrentLiquidity{ObservedAt: known, BaseLiquidationDays: 1, ParticipationBPS: 1000}, known, known, issue),
		}
		if !x.Position.IsOFZ {
			schedule.Exit = pointer(dated.Pin("hypothetical-2027-exit-"+x.Position.InstrumentRef, "v1", dated.ExitAssumption{HorizonDate: base.Current.Horizon, DirtyBidKopecks: 30000, StressedDirtyBidKopecks: 29000, SlippageKopecks: 20, DepthLots: 1, TurnoverLotsPerDay: 20, BaseLiquidationDays: 2, StressedLiquidationDays: 4, HypotheticalFutureBidOnly: true}, known, known, issue))
		}
		p, err := dated.Project(schedule)
		if err != nil || p.State != "PRICED_HYPOTHETICAL" {
			return DatedInput{}, fmt.Errorf("fixture projection %s: %v %s", x.Position.InstrumentRef, err, p.Reason)
		}
		applyProjection(x, p)
		schedules = append(schedules, schedule)
	}
	return DatedInput{Base: base, Schedules: schedules}, nil
}

func pointer[T any](v T) *T { return &v }
