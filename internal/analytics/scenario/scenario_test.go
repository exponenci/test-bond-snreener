package scenario

import (
	"errors"
	"math"
	"testing"
	"time"
)

func dates() (time.Time, time.Time) {
	return time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
}

func fixturePortfolio() Portfolio {
	at, horizon := dates()
	return Portfolio{AsOf: at, Horizon: horizon, CashKopecks: 28500000, VerifiedNAVKopecks: 30000000, MaxExitDays: 5, MaxLiquidityAgeDays: 7, MaxParticipationBPS: 1000, Synthetic: true, Positions: []Position{{InstrumentRef: "hypothetical-corp", IssuerRef: "synthetic-issuer", GroupRef: "synthetic-group", Sector: "industry", Currency: "RUB", Lots: 1, CurrentValueKopecks: 1500000, FutureReceiptsKopecks: 1600000, PrincipalRiskKopecks: 1500000, DV01KopecksPerBP: 0, DurationBPSYears: 5000, BaseLiquidationDays: 1, BaseParticipationBPS: 1000, LiquidityAsOf: at, LiquiditySourceRef: "synthetic-liquidity", Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), SourceRefs: []string{"synthetic-quote", "synthetic-contract"}}}}
}

func outcome(result Result, code string) Outcome {
	for _, o := range result.Outcomes {
		if o.Shock.Code == code {
			return o
		}
	}
	return Outcome{}
}

func TestCombinedStressAtFivePercentBoundary(t *testing.T) {
	p := fixturePortfolio()
	r, err := Evaluate(p)
	if err != nil {
		t.Fatal(err)
	}
	combined := outcome(r, "COMBINED_STRESS")
	if r.LargestCorporateGroup != "synthetic-group" || combined.InterimLossKopecks != 1500000 || combined.TerminalLossKopecks != 1500000 {
		t.Fatalf("%+v", combined)
	}
	if r.BaseTerminalGrossKopecks != 30100000 || len(r.Sensitivity) != 4 || !r.Synthetic || combined.TerminalDownsideVersusBaseKopecks != 1600000 {
		t.Fatalf("%+v", r)
	}
	p.Positions[0].CurrentValueKopecks++
	p.VerifiedNAVKopecks++
	r, err = Evaluate(p)
	if err != nil || outcome(r, "COMBINED_STRESS").InterimLossKopecks != 1500001 {
		t.Fatalf("one-kopek boundary: %+v %v", r, err)
	}
}

func TestRateCurveSpreadFXAndNoDoubleCountOnDefault(t *testing.T) {
	p := fixturePortfolio()
	p.CashKopecks = 10000000
	p.Positions = append(p.Positions, Position{InstrumentRef: "hypothetical-ofz", IssuerRef: "sovereign", GroupRef: "sovereign", Sector: "sovereign", Currency: "RUB", IsOFZ: true, Lots: 1, CurrentValueKopecks: 10000000, FutureReceiptsKopecks: 11000000, PrincipalRiskKopecks: 10000000, DV01KopecksPerBP: 1000, DurationBPSYears: 20000, BaseLiquidationDays: 1, BaseParticipationBPS: 1000, LiquidityAsOf: p.AsOf, LiquiditySourceRef: "synthetic-liquidity", Maturity: time.Date(2027, 10, 1, 0, 0, 0, 0, time.UTC), SourceRefs: []string{"ofz-quote", "ofz-flows"}})
	p.VerifiedNAVKopecks = 21500000
	r, err := Evaluate(p)
	if err != nil {
		t.Fatal(err)
	}
	rate := outcome(r, "RATE_PARALLEL_UP_200")
	curve := outcome(r, "CURVE_FRONT_UP_300_BACK_UP_100")
	if rate.InterimLossKopecks != 200000 || curve.InterimLossKopecks != 100000 {
		t.Fatalf("rate/curve %+v %+v", rate, curve)
	}
	defaultOnly := outcome(r, "LARGEST_GROUP_DEFAULT_ZERO_RECOVERY")
	combined := outcome(r, "COMBINED_STRESS")
	if defaultOnly.InterimLossKopecks != 1500000 || combined.InterimLossKopecks != 1900000 {
		t.Fatalf("default must replace spread on defaulted group: %+v %+v", defaultOnly, combined)
	}
	if combined.TerminalWealthKopecks != 21000000 {
		t.Fatalf("matured OFZ terminal value should not get price shock: %+v", combined)
	}
}

func TestHorizonExitAndFXProvenance(t *testing.T) {
	p := fixturePortfolio()
	p.Positions[0].Maturity = time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := Evaluate(p); err == nil {
		t.Fatal("unsourced post-horizon exit accepted")
	}
	p.Positions[0].HorizonExitKopecks = 1000000
	p.Positions[0].ExitSourceRef = "hypothetical-stressed-exit"
	p.Positions[0].FutureReceiptsKopecks = 600000
	if _, err := Evaluate(p); err == nil {
		t.Fatal("undated post-horizon receipts accepted alongside exit")
	}
	p.Positions[0].FutureReceiptsKopecks = 0
	if _, err := Evaluate(p); err != nil {
		t.Fatal(err)
	}
	p.Positions[0].Currency = "USD"
	if _, err := Evaluate(p); err == nil {
		t.Fatal("FX conversion source missing")
	}
	p.Positions[0].FXSourceRef = "hypothetical-fx-rate"
	r, err := Evaluate(p)
	if err != nil || outcome(r, "FX_RUB_APPRECIATION_20PCT").InterimLossKopecks != 300000 {
		t.Fatalf("FX stress %+v %v", r, err)
	}
}

func TestOverflowAndReconciliation(t *testing.T) {
	p := fixturePortfolio()
	p.VerifiedNAVKopecks--
	if _, err := Evaluate(p); err == nil {
		t.Fatal("unreconciled NAV accepted")
	}
	p = fixturePortfolio()
	p.Positions[0].FutureReceiptsKopecks = math.MaxInt64
	if _, err := Evaluate(p); err == nil {
		t.Fatal("terminal wealth overflow accepted")
	}
	p = fixturePortfolio()
	p.Positions[0].Lots = -1
	if _, err := Evaluate(p); err == nil {
		t.Fatal("short position accepted")
	}
}

func TestRecoveryOnlyAtHorizon(t *testing.T) {
	p := fixturePortfolio()
	r, err := Evaluate(p)
	if err != nil {
		t.Fatal(err)
	}
	zero := outcome(r, "COMBINED_STRESS")
	partial := r.Sensitivity[0]
	delayed := r.Sensitivity[1]
	if partial.Shock.RecoveryBPS != 2000 || partial.InterimWealthKopecks != zero.InterimWealthKopecks || partial.TerminalWealthKopecks != zero.TerminalWealthKopecks+300000 || !delayed.Shock.RecoveryAfterHorizon || delayed.TerminalWealthKopecks != zero.TerminalWealthKopecks {
		t.Fatalf("recovery timing: zero=%+v partial=%+v", zero, partial)
	}
}

func TestHalfTurnoverMakesHorizonExitUnexecutable(t *testing.T) {
	p := fixturePortfolio()
	p.Positions[0].Maturity = time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC)
	p.Positions[0].FutureReceiptsKopecks = 0
	p.Positions[0].HorizonExitKopecks = 1000000
	p.Positions[0].ExitSourceRef = "synthetic-exit"
	p.Positions[0].BaseLiquidationDays = 3 // Half turnover needs six days, beyond the five-day window.
	if _, err := Evaluate(p); err == nil {
		t.Fatal("unexecutable stressed horizon exit accepted")
	} else if !errors.Is(err, ErrStressedLiquidationCapacity) {
		t.Fatalf("capacity failure lacks diagnostic code: %v", err)
	}
	if _, err := apply(p, Shock{Code: "DEFAULT_WITHOUT_EXIT", DefaultGroupRef: "synthetic-group", LiquidityTurnoverBPS: 5000}); err != nil {
		t.Fatalf("default extinguished exit; capacity should not block it: %v", err)
	}
	p.Positions[0].BaseLiquidationDays = 0
	if _, err := Evaluate(p); err == nil {
		t.Fatal("missing sourced liquidity accepted")
	}
}

func TestHalfTurnoverBlocksUnliquidatableInterimMarkBeforeMaturity(t *testing.T) {
	p := fixturePortfolio() // Maturity and all contractual receipts fall before the horizon.
	p.Positions[0].BaseLiquidationDays = 3
	if _, err := apply(p, Shock{Code: "NO_LIQUIDITY_STRESS"}); err != nil {
		t.Fatalf("hold-to-maturity cash flow should remain valid: %v", err)
	}
	if _, err := apply(p, Shock{Code: "HALF_TURNOVER", LiquidityTurnoverBPS: 5000}); err == nil {
		t.Fatal("interim mark pretended a six-day exit fit a five-day window")
	}
	if _, err := Evaluate(p); err == nil {
		t.Fatal("combined scenario accepted unliquidatable interim holding")
	}
	p.Positions[0].BaseLiquidationDays = 2 // Doubles to four days under half turnover.
	if _, err := Evaluate(p); err != nil {
		t.Fatalf("feasible stressed liquidation rejected: %v", err)
	}
}

func TestSovereignOnlyHasNoCorporateDefaultScenario(t *testing.T) {
	p := fixturePortfolio()
	p.Positions[0].IsOFZ = true
	r, err := Evaluate(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.LargestCorporateGroup != "" || outcome(r, "LARGEST_GROUP_DEFAULT_ZERO_RECOVERY").Shock.Code != "" {
		t.Fatalf("fictitious corporate default: %+v", r)
	}
}

func TestLiquidityObservationMustBeDatedAndWithinParticipation(t *testing.T) {
	p := fixturePortfolio()
	p.Positions[0].LiquidityAsOf = p.AsOf.Add(-8 * 24 * time.Hour)
	if _, err := Evaluate(p); err == nil {
		t.Fatal("stale liquidity accepted")
	}
	p.Positions[0].LiquidityAsOf = p.AsOf
	p.Positions[0].BaseParticipationBPS = 1001
	if _, err := Evaluate(p); err == nil {
		t.Fatal("participation above sourced cap accepted")
	}
}
