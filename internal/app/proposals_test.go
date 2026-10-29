package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/ledger"
)

func TestProposalPreviewAbstainsAndHashesDeterministically(t *testing.T) {
	asOf := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	portfolio := PortfolioSnapshot{CaptureRunID: "hypothetical-run", CaptureAsOf: asOf, CaptureInputSHA256: "capture-hash", AnalysisInputSHA256: "portfolio-hash", Synthetic: true, Report: ledger.Report{Reconciled: false, Accounts: []ledger.AccountReport{{Ref: "private-test-account", PendingComplete: false}}}}
	r1, err := BuildProposalPreview(portfolio, ScreenerSnapshot{}, DossierIndex{}, "2027-12-31", []string{"SCREEN_LOAD_FAILED"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := BuildProposalPreview(portfolio, ScreenerSnapshot{}, DossierIndex{}, "2027-12-31", []string{"SCREEN_LOAD_FAILED"})
	if err != nil || !reflect.DeepEqual(r1, r2) {
		t.Fatalf("not reproducible: %v", err)
	}
	if r1.State != "ABSTAIN" || r1.RecommendationsAllowed || r1.OrdersAllowed || r1.ScenarioState != "UNAVAILABLE" || len(r1.Alternatives) != 5 || r1.InputSHA256 == "" || r1.ResultSHA256 == "" || r1.InputSHA256 == r1.ResultSHA256 {
		t.Fatalf("unsafe preview: %+v", r1)
	}
	for _, alternative := range r1.Alternatives {
		if alternative.NetKopecks != nil {
			t.Fatalf("fabricated alternative price: %+v", alternative)
		}
	}
	if reflect.DeepEqual(r1.Gaps, []string{}) {
		t.Fatal("missing gates hidden")
	}
	otherHorizon, err := BuildProposalPreview(portfolio, ScreenerSnapshot{}, DossierIndex{}, "2028-12-31", []string{"SCREEN_LOAD_FAILED"})
	if err != nil || otherHorizon.InputSHA256 == r1.InputSHA256 || otherHorizon.Horizon != "2028-12-31" {
		t.Fatalf("configured horizon omitted from input hash: %+v %v", otherHorizon, err)
	}
	portfolio.CaptureAsOf = time.Date(2027, 12, 31, 10, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	sameMarketDate, err := BuildProposalPreview(portfolio, ScreenerSnapshot{}, DossierIndex{}, "2027-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, gap := range sameMarketDate.Gaps {
		if gap == "DECISION_HORIZON_ELAPSED" {
			t.Fatal("same market date incorrectly expired")
		}
	}
	portfolio.AnalysisAsOf = portfolio.CaptureAsOf.Add(24 * time.Hour)
	laterReport, err := BuildProposalPreview(portfolio, ScreenerSnapshot{}, DossierIndex{}, "2027-12-31", nil)
	if err != nil || laterReport.PortfolioAnalysisAsOf != portfolio.AnalysisAsOf.UTC() || laterReport.InputSHA256 == sameMarketDate.InputSHA256 {
		t.Fatalf("later report provenance omitted: %+v %v", laterReport, err)
	}
	seenLater := false
	for _, gap := range laterReport.Gaps {
		seenLater = seenLater || gap == "PORTFOLIO_REPORT_LATER_THAN_MARKET_CAPTURE"
	}
	if !seenLater {
		t.Fatal("later report not marked non-historical")
	}
}
