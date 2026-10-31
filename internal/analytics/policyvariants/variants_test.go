package policyvariants

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"
)

func has(r Result, code string) bool { return slices.Contains(r.TaxCases[0].ReasonCodes, code) }

func setTestQuoteAge(x *Input, age time.Duration) {
	x.Evidence.QuoteAt = x.AsOf.Add(-age)
	x.Evidence.QuotePublishedAt = x.Evidence.QuoteAt.Add(-time.Minute)
	x.Evidence.QuoteRetrievedAt = x.Evidence.QuoteAt.Add(time.Minute)
}

func TestSyntheticReportDeterministicAndFixedStress(t *testing.T) {
	a, err := BuildSyntheticReport()
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildSyntheticReport()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || !a.Synthetic || a.RecommendationAllowed || a.OrdersAllowed || len(a.Results) != 26 {
		t.Fatalf("unsafe or unstable report: %+v", a)
	}
	for _, r := range a.Results {
		if r.RecommendationAllowed || r.OrdersAllowed || r.StressCapKopecks != r.NAVKopecks/20 || len(r.InputSHA256) != 64 || len(r.ResultSHA256) != 64 {
			t.Fatalf("invalid hard boundary: %+v", r)
		}
		if r.NAVKopecks != 30000000 && r.NAVKopecks != 150000000 {
			t.Fatalf("unexpected budget: %d", r.NAVKopecks)
		}
	}
	seal := a.ReportSHA256
	a.ReportSHA256 = ""
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(raw)
	if seal != hex.EncodeToString(h[:]) {
		t.Fatal("report hash does not bind results")
	}
}

func TestMaturityReceiptHasNoMarketSellFee(t *testing.T) {
	x := SyntheticFixture()
	x.Variant.IssueLimitBPS = 300
	r, err := Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if r.EntryTurnoverKopecks != 700000 || r.BuyFeeKopecks != 280 || r.ForcedExitFeeKopecks != 280 || r.PostBuyCashKopecks != 9298720 {
		t.Fatalf("incorrect transaction accounting: %+v", r)
	}
	if r.TaxCases[0].EstimatedTaxKopecks == nil || *r.TaxCases[0].EstimatedTaxKopecks != 10500 || r.TaxCases[0].IncrementVsCashKopecks == nil || *r.TaxCases[0].IncrementVsCashKopecks != 58220 || r.TaxCases[0].ImprovementVsOFZKopecks == nil || *r.TaxCases[0].ImprovementVsOFZKopecks != 8220 {
		t.Fatalf("maturity cash was sold or taxed incorrectly: %+v", r.TaxCases[0])
	}
	if r.InterimStressLossKopecks == nil || *r.InterimStressLossKopecks != 1462560 || r.TerminalStressLossKopecks == nil {
		t.Fatalf("forced-exit stress not distinguished: %+v", r)
	}
}

func TestCouponTaxNotOffsetByPremiumPrincipalLoss(t *testing.T) {
	x := SyntheticFixture()
	x.Variant.IssueLimitBPS = 300
	x.CandidatePrincipalKopecks = 650000
	x.CandidateCouponKopecks = 120000
	r, err := Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if r.TaxCases[0].EstimatedCouponTaxKopecks == nil || *r.TaxCases[0].EstimatedCouponTaxKopecks != 18000 || r.TaxCases[0].EstimatedCapitalTaxKopecks == nil || *r.TaxCases[0].EstimatedCapitalTaxKopecks != 0 || r.TaxCases[0].EstimatedTaxKopecks == nil || *r.TaxCases[0].EstimatedTaxKopecks != 18000 {
		t.Fatalf("principal loss improperly offset coupon tax: %+v", r.TaxCases[0])
	}
	if r.TaxCases[1].EstimatedCouponTaxKopecks == nil || *r.TaxCases[1].EstimatedCouponTaxKopecks != 20400 {
		t.Fatalf("17%% coupon sensitivity incorrect: %+v", r.TaxCases[1])
	}
	x.CandidateCouponKopecks++
	if _, err := Evaluate(x); err == nil {
		t.Fatal("unreconciled principal/coupon accepted")
	}
}

func TestDurationUsesPostBuyMarkedNAVAndCeiling(t *testing.T) {
	x := SyntheticFixture()
	x.Variant.IssueLimitBPS = 300
	x.Variant.DurationLimitBPSYears = 6210
	r, err := Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if r.PostBuyMarkedNAVKopecks != 29998720 || r.WeightedDurationBPSYears != 6211 || !has(r, "DURATION_LIMIT_BREACH") {
		t.Fatalf("pre-trade denominator or truncation false pass: %+v", r)
	}
	x.Variant.DurationLimitBPSYears = 6211
	r, err = Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if has(r, "DURATION_LIMIT_BREACH") {
		t.Fatalf("equality should pass: %+v", r)
	}
}

func TestLimitsBindMonotonically(t *testing.T) {
	base := SyntheticFixture()
	r, err := Evaluate(base)
	if err != nil {
		t.Fatal(err)
	}
	if !has(r, "ISSUE_LIMIT_BREACH") || r.InterimStressLossKopecks == nil || *r.InterimStressLossKopecks <= 0 || *r.InterimStressLossKopecks > r.StressCapKopecks {
		t.Fatalf("baseline not informative: %+v", r)
	}
	base.Variant.IssueLimitBPS = 300
	r, err = Evaluate(base)
	if err != nil {
		t.Fatal(err)
	}
	if has(r, "ISSUE_LIMIT_BREACH") {
		t.Fatal("relaxed issue still binds")
	}
	checks := []struct {
		name, code string
		change     func(*Input)
	}{
		{"cash", "CASH_FLOOR_BREACH", func(x *Input) { x.Variant.CashFloorBPS = 3500 }},
		{"group", "GROUP_LIMIT_BREACH", func(x *Input) { x.Variant.GroupLimitBPS = 200 }},
		{"duration", "DURATION_LIMIT_BREACH", func(x *Input) { x.Variant.DurationLimitBPSYears = 6000 }},
		{"exit", "EXIT_DAYS_BREACH", func(x *Input) { x.Variant.MaxExitDays = 1 }},
		{"participation", "PARTICIPATION_BREACH", func(x *Input) { x.Variant.MaxParticipationBPS = 500 }},
		{"benefit", "MIN_NET_BENEFIT_NOT_MET", func(x *Input) { x.Variant.MinNetImprovementKopecks = 10000 }},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			x := base
			tc.change(&x)
			got, err := Evaluate(x)
			if err != nil {
				t.Fatal(err)
			}
			if !has(got, tc.code) {
				t.Fatalf("missing %s: %+v", tc.code, got)
			}
			if got.StressCapKopecks != 1500000 {
				t.Fatal("risk cap moved")
			}
		})
	}
}

func TestTaxReversalForcesAbstention(t *testing.T) {
	x := SyntheticFixture()
	x.Variant.IssueLimitBPS = 300
	x.OFZAlternativeIncrementKopecks = 57000
	r, err := Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if !r.TaxRankingReversal || r.TaxCases[0].ImprovementVsOFZKopecks == nil || *r.TaxCases[0].ImprovementVsOFZKopecks != 1220 || r.TaxCases[1].ImprovementVsOFZKopecks == nil || *r.TaxCases[1].ImprovementVsOFZKopecks != -180 {
		t.Fatalf("ranking reversal lost: %+v", r)
	}
	for _, c := range r.TaxCases {
		if c.ResearchState != "SYNTHETIC_RESEARCH_BLOCKED" || !slices.Contains(c.ReasonCodes, "TAX_SENSITIVITY_RANKING_REVERSAL") {
			t.Fatalf("unstable ranking permitted: %+v", c)
		}
	}
}

func TestResearchFreshnessNeverLoosensProposalGate(t *testing.T) {
	x := SyntheticFixture()
	x.Variant.IssueLimitBPS = 300
	x.OFZAlternativeIncrementKopecks = 50000
	setTestQuoteAge(&x, 30*time.Minute)
	r, err := Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if r.TaxCases[0].ResearchState != "SYNTHETIC_RESEARCH_PASS" || !slices.Contains(r.TaxCases[0].ProposalReasonCodes, "PROPOSAL_QUOTE_STALE_300S") || r.TaxCases[0].ProposalGateState != "HYPOTHETICAL_GATE_BLOCKED_NO_LIVE_PROPOSAL" {
		t.Fatalf("research freshness changed proposal gate: %+v", r)
	}
	x.Variant.ResearchMaxQuoteAgeSeconds = 900
	r, err = Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if !has(r, "RESEARCH_QUOTE_STALE") {
		t.Fatalf("15m threshold ignored: %+v", r)
	}
	setTestQuoteAge(&x, 300*time.Second)
	r, err = Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(r.TaxCases[0].ProposalReasonCodes, "PROPOSAL_QUOTE_STALE_300S") {
		t.Fatal("300s boundary should pass")
	}
	setTestQuoteAge(&x, 301*time.Second)
	r, err = Evaluate(x)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.TaxCases[0].ProposalReasonCodes, "PROPOSAL_QUOTE_STALE_300S") {
		t.Fatal("301s boundary should fail")
	}
}

func TestUnknownsAndEligibilityFailClosed(t *testing.T) {
	checks := []struct {
		name, code string
		change     func(*Input)
	}{
		{"basis", "TAX_BASIS_UNKNOWN", func(x *Input) { x.Evidence.TaxBasisKnown = false }},
		{"terms", "TERMS_UNKNOWN", func(x *Input) { x.Evidence.TermsKnown = false }},
		{"post-horizon", "POST_HORIZON_EXIT_UNPRICED", func(x *Input) { x.CandidateMaturity = x.Horizon.AddDate(1, 0, 0) }},
		{"qualification", "QUALIFIED_ONLY_OR_ELIGIBILITY_UNKNOWN", func(x *Input) { x.Evidence.InvestorEligible = false }},
		{"source", "QUOTE_UNSOURCED_OR_FUTURE", func(x *Input) { x.Evidence.QuoteRef = "" }},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			x := SyntheticFixture()
			x.Variant.IssueLimitBPS = 300
			tc.change(&x)
			r, err := Evaluate(x)
			if err != nil {
				t.Fatal(err)
			}
			if !has(r, tc.code) {
				t.Fatalf("missing %s: %+v", tc.code, r)
			}
			if tc.name != "qualification" && r.TaxCases[0].EstimatedTaxKopecks != nil {
				t.Fatal("unknowns must not print numeric tax")
			}
			if (tc.name == "post-horizon" || tc.name == "terms") && (r.InterimStressLossKopecks != nil || r.TerminalStressLossKopecks != nil) {
				t.Fatal("unpriced stress printed as zero")
			}
		})
	}
}

func TestRejectLiveAndOverflow(t *testing.T) {
	x := SyntheticFixture()
	x.Synthetic = false
	if _, err := Evaluate(x); err == nil {
		t.Fatal("live input accepted")
	}
	x = SyntheticFixture()
	x.CandidateMarkKopecks = 1 << 62
	if _, err := Evaluate(x); err == nil {
		t.Fatal("overflow accepted")
	}
}
