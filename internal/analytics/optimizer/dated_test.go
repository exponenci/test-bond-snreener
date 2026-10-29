package optimizer

import (
	"slices"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
	"github.com/sigaziev/bond-screener/internal/analytics/scenario"
)

func TestDatedComparisonPostHorizonCouponAndExit(t *testing.T) {
	in, err := DatedSyntheticFixture()
	if err != nil {
		t.Fatal(err)
	}
	r, err := EvaluateDated(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "SYNTHETIC_DATED_RESEARCH_ONLY" || !r.Synthetic || r.RecommendationAllowed || r.Comparison == nil || r.Comparison.RecommendationAllowed || r.Comparison.Version != DatedVersion || len(r.Projections) != 2 {
		t.Fatalf("dated comparison unsafe or missing: %+v", r)
	}
	corp := r.Projections[0]
	if corp.MaturityDate.Before(in.Base.Current.Horizon) || corp.ReceiptsKopecks != 300000 || corp.PrincipalCashKopecks != 270000 || corp.ResidualPrincipalKopecks != 30000 || corp.ExitGrossKopecks != 30000 || corp.ExitStressKopecks != 29000 || corp.ExitFeeKopecks != 12 || corp.ExitSlippageKopecks != 20 || corp.ProvisionalTaxKopecks != 4500 || corp.HorizonNetKopecks != 325468 {
		t.Fatalf("post-horizon economics: %+v", corp)
	}
	// 300000 at 337 days and 33000 at 703 days: the zero-discount upper
	// bound rounds to 10227 bps-years, with 31 kopecks/bp on the dirty basis.
	if corp.DurationBPSYears != 10227 || corp.DV01KopecksPerBP != 31 || corp.ExitDurationBPSYears != 7535 || corp.ExitDV01KopecksPerBP != 3 {
		t.Fatalf("amortized rate risk: %+v", corp)
	}
	ofz := r.Projections[1]
	if ofz.DurationBPSYears != 9233 || ofz.DV01KopecksPerBP != 28 || ofz.ExitDV01KopecksPerBP != 0 {
		t.Fatalf("OFZ rate-risk comparator: %+v", ofz)
	}
	if r.Comparison.Proposed.Lots[corp.InstrumentRef] != 1 || r.Comparison.ImprovementKopecks <= 0 || r.Comparison.Proposed.CombinedInterimLossKopecks > 1500000 || r.Comparison.Proposed.CombinedTerminalLossKopecks > 1500000 {
		t.Fatalf("optimizer limits or improvement: %+v", r.Comparison)
	}
	var matchedOFZ bool
	for _, alternative := range r.Comparison.Alternatives {
		if alternative.Kind == "OFZ" {
			matchedOFZ = alternative.Priced && alternative.SourceRef == "hypothetical-quote-hypothetical-ofz"
		}
	}
	if !matchedOFZ {
		t.Fatal("synthetic OFZ lacked validated capital/duration match")
	}
	again, err := EvaluateDated(in)
	if err != nil || r.InputSHA256 != again.InputSHA256 || r.ResultSHA256 != again.ResultSHA256 || r.Comparison.ResultSHA256 != again.Comparison.ResultSHA256 {
		t.Fatal("dated comparison not reproducible")
	}
	if _, err := Evaluate(in.Base); err == nil {
		t.Fatal("direct legacy optimizer accepted post-horizon aggregate")
	}
	p := in.Base.Current
	p.Positions = []scenario.Position{in.Base.Instruments[0].Position}
	p.CashKopecks -= p.Positions[0].CurrentValueKopecks
	if _, err := scenario.Evaluate(p); err == nil {
		t.Fatal("legacy scenario accepted post-horizon aggregate")
	}
	if _, err := scenario.EvaluateDated(p, map[string]dated.Verified{}); err == nil {
		t.Fatal("dated scenario accepted absent proof")
	}
	proof, err := dated.Verify(in.Schedules[0])
	if err != nil {
		t.Fatal(err)
	}
	proofs := map[string]dated.Verified{corp.InstrumentRef: proof}
	if _, err := scenario.EvaluateDated(p, proofs); err != nil {
		t.Fatalf("valid direct dated scenario: %v", err)
	}
	for name, change := range map[string]func(*scenario.Position){
		"liquidation_days": func(x *scenario.Position) { x.BaseLiquidationDays-- },
		"maturity":         func(x *scenario.Position) { x.Maturity = x.Maturity.AddDate(0, 0, 1) },
		"exit_ref":         func(x *scenario.Position) { x.ExitSourceRef = "forged-exit" },
		"duration":         func(x *scenario.Position) { x.DurationBPSYears-- },
		"dv01":             func(x *scenario.Position) { x.DV01KopecksPerBP-- },
		"principal_risk":   func(x *scenario.Position) { x.PrincipalRiskKopecks++ },
	} {
		t.Run(name, func(t *testing.T) {
			forged := p
			forged.Positions = append([]scenario.Position(nil), p.Positions...)
			change(&forged.Positions[0])
			if _, err := scenario.EvaluateDated(forged, proofs); err == nil {
				t.Fatal("verified source proof accepted a caller override")
			}
		})
	}
	forged := p
	forged.Synthetic = false
	if _, err := scenario.EvaluateDated(forged, proofs); err == nil {
		t.Fatal("synthetic proof was relabeled non-synthetic")
	}
}

func TestDatedComparisonMissingExitAndOverridesAbstain(t *testing.T) {
	in, err := DatedSyntheticFixture()
	if err != nil {
		t.Fatal(err)
	}
	in.Schedules[0].Exit = nil
	r, err := EvaluateDated(in)
	if err != nil || r.State != "ABSTAIN" || r.Comparison != nil || !slices.Contains(r.ReasonCodes, "hypothetical-corporate:HORIZON_EXIT_EVIDENCE_MISSING") {
		t.Fatalf("missing exit not abstained: %+v %v", r, err)
	}
	in, _ = DatedSyntheticFixture()
	in.Base.Instruments[0].Position.FutureReceiptsKopecks++
	if _, err := EvaluateDated(in); err == nil {
		t.Fatal("caller aggregate overrode dated receipts")
	}
	in, _ = DatedSyntheticFixture()
	in.Base.Instruments[0].FutureExitCostKopecks--
	if _, err := EvaluateDated(in); err == nil {
		t.Fatal("caller exit costs overrode dated proof")
	}
	in, _ = DatedSyntheticFixture()
	in.Schedules[0].Terms.PublishedAt = in.Base.Current.AsOf.Add(1)
	if _, err := EvaluateDated(in); err == nil {
		t.Fatal("future correction leaked into comparison")
	}
	in, _ = DatedSyntheticFixture()
	in.Base.Instruments[0].MaxLots = 2
	if _, err := EvaluateDated(in); err == nil {
		t.Fatal("multi-lot future cost rounding silently scaled")
	}
	in, _ = DatedSyntheticFixture()
	in.Base.Instruments[0].Position.DurationBPSYears--
	if _, err := EvaluateDated(in); err == nil {
		t.Fatal("caller risk input overrode dated terms")
	}
}
