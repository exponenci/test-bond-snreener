package app

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/csv"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/policy/ownerprofile"
	"github.com/sigaziev/bond-screener/internal/store"
)

func screenReader() portfolioReaderFixture {
	r := fullBondReader()
	when := fixtureDate("2026-10-28T22:00:00Z")
	r.facts = append(r.facts,
		fact("account", store.Account, "", "a", map[string]any{"account_ref": "a"}, when),
		fact("universe", store.BondUniverse, "", "bond", map[string]any{"instrument_ref": "bond", "accessible_account_refs": []string{"a"}, "required_qualification": "NONE", "trading_status": "TRADING", "venue": "MOEX", "buy_available": true, "sell_available": true, "required_tests": []string{}}, when),
		fact("book", store.OrderBook, "", "bond", map[string]any{"instrument_ref": "bond", "currency": "RUB", "lot_size": 2, "bid_price_kopecks": "99000", "bid_depth_lots": "5", "ask_price_kopecks": "100000", "ask_depth_lots": "10", "quote_convention": "CLEAN", "price_unit": "KOPECKS_PER_BOND", "is_consistent": true}, when),
		fact("liquidity", store.Liquidity, "", "bond", map[string]any{"instrument_ref": "bond", "window_days": 20, "traded_days": 18, "zero_trade_days": 2, "turnover_lots": "1800", "observed_through": "2026-10-28"}, when),
		fact("coverage", store.SourceCoverage, "", "MOEX_BONDS", map[string]any{"scope": "MOEX_BONDS", "coverage_state": "SYNTHETIC_PARTIAL", "accessible_count": 1, "source_limitations": []string{"test fixture"}}, when),
	)
	for _, x := range []struct{ days, yield int }{{30, 700}, {180, 750}, {365, 800}} {
		r.facts = append(r.facts, fact(fmt.Sprintf("curve-%d", x.days), store.BenchmarkCurve, "", "curve", map[string]any{"curve_ref": "CBR_SYN", "tenor_days": x.days, "yield_bps": x.yield}, when))
	}
	return r
}

func TestScreenCaptureAndTemporalSafety(t *testing.T) {
	r := screenReader()
	service := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	snapshot, err := service.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil {
		t.Fatal(err)
	}
	dirtyLot := snapshot.Rows[0].Analysis.DirtyKopecks * 2
	expectedFee := (dirtyLot*4 + 9999) / 10000
	if snapshot.CaptureRunID != "capture-bond" || snapshot.InventoryCount != 1 || snapshot.EligibleCount != 1 || snapshot.RecommendationsAllowed || !snapshot.Synthetic || snapshot.Rows[0].Cost.BuyFeeKopecks != expectedFee {
		t.Fatalf("snapshot %+v", snapshot)
	}
	if snapshot.Rows[0].Curve.State != "OK" {
		t.Fatalf("curve %+v", snapshot.Rows[0].Curve)
	}
	second, err := service.Screen(context.Background(), "capture-bond", screener.DefaultFilters())
	if err != nil || snapshot.FactSetSHA256 != second.FactSetSHA256 {
		t.Fatal("pinning changed")
	}
	future := fact("later-book", store.OrderBook, "", "bond", map[string]any{"instrument_ref": "bond", "lot_size": 2, "bid_price_kopecks": "100000", "bid_depth_lots": "5", "ask_price_kopecks": "101000", "ask_depth_lots": "5", "quote_convention": "CLEAN", "price_unit": "KOPECKS_PER_BOND"}, r.capture.Cycle.AsOf.Add(time.Minute))
	r.facts = append(r.facts, future)
	service.Reader = r
	third, err := service.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || third.FactSetSHA256 != snapshot.FactSetSHA256 || third.Rows[0].Ask.PriceKopecks != 100000 {
		t.Fatalf("future leaked: %+v %v", third, err)
	}
}

func TestOwnerEligibilityIsExplicitButReadOnly(t *testing.T) {
	cases := []struct {
		name          string
		qualification string
		tests         []string
		want          screener.Reason
	}{
		{"qualified-only", "QUALIFIED", nil, screener.QualifiedForbidden},
		{"required investor test", "NONE", []string{"test-1"}, screener.RequiredTestUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := screenReader()
			for i := range r.facts {
				if r.facts[i].Kind == store.BondUniverse {
					r.facts[i].Data, _ = json.Marshal(map[string]any{"instrument_ref": "bond", "accessible_account_refs": []string{"a"}, "required_qualification": tc.qualification, "trading_status": "TRADING", "venue": "MOEX", "buy_available": true, "sell_available": true, "required_tests": tc.tests})
				}
			}
			s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
			snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
			if err != nil || len(snapshot.Rows) != 1 {
				t.Fatalf("screen %+v %v", snapshot, err)
			}
			row := snapshot.Rows[0]
			if row.Eligible || !slices.Contains(row.Reasons, tc.want) || snapshot.OwnerProfile.InvestorClass != ownerprofile.NonQualified || snapshot.OwnerProfile.OwnerReady || snapshot.RecommendationsAllowed {
				t.Fatalf("unsafe eligibility %+v profile %+v", row, snapshot.OwnerProfile)
			}
		})
	}
}

func TestThirty360CannotEnterScreenRanking(t *testing.T) {
	r := screenReader()
	for i := range r.facts {
		if r.facts[i].Kind == store.BondTerms {
			r.facts[i].Data = []byte(`{"instrument_ref":"bond","face_kopecks":"100000","currency":"RUB","coupon_type":"FIXED","coupon_rate_bps":"1000","issue_date":"2026-01-01","maturity_date":"2027-01-01","coupon_dates":["2027-01-01"],"day_count":"30/360","business_day_convention":"UNADJUSTED","settlement_lag_business_days":0,"ex_coupon_business_days":0}`)
		}
	}
	s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || len(snapshot.Rows) != 1 {
		t.Fatalf("screen unavailable: %+v, %v", snapshot, err)
	}
	row := snapshot.Rows[0]
	if row.Eligible || row.Rank != 0 || row.ScoreBPS != nil || row.Analysis != nil || !slices.Contains(row.Reasons, screener.Thirty360Unverified) || !slices.Contains(row.Reasons, screener.UnsupportedAnalytics) || row.AnalyticsReason != bond.ErrUnverifiedThirty360.Error() {
		t.Fatalf("unverified convention ranked: %+v", row)
	}
}

func TestScreenConflictingIdentifierAndCoverage(t *testing.T) {
	r := screenReader()
	when := fixtureDate("2026-10-28T22:00:00Z")
	r.facts = append(r.facts, store.Fact{ID: "id-conflict", Kind: store.Identifier, IdentifierType: "ISIN", IdentifierValue: "OTHER-ISIN", MappedInstrumentKey: "bond", PublishedAt: when, ObservedAt: when, RetrievedAt: when, EffectiveFrom: when})
	s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || snapshot.Rows[0].Eligible || !slices.Contains(snapshot.Rows[0].Reasons, screener.IdentifierConflict) {
		t.Fatalf("identifier conflict: %+v %v", snapshot, err)
	}
	r = screenReader()
	r.facts = append(r.facts, fact("coverage-conflict", store.SourceCoverage, "", "MOEX_BONDS", map[string]any{"scope": "MOEX_BONDS", "coverage_state": "COMPLETE", "accessible_count": 1}, when))
	s.Reader = r
	if _, err = s.Screen(context.Background(), "", screener.DefaultFilters()); err == nil {
		t.Fatal("coverage conflict accepted")
	}
	r = screenReader()
	for i := range r.facts {
		if r.facts[i].Kind == store.SourceCoverage {
			r.facts[i].Data = []byte(`{"scope":"MOEX_BONDS","coverage_state":"SYNTHETIC_PARTIAL","accessible_count":2,"source_limitations":["test fixture"]}`)
		}
	}
	s.Reader = r
	snapshot, err = s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || snapshot.CoverageState != "CONFLICT" || snapshot.Rows[0].Eligible {
		t.Fatalf("coverage mismatch: %+v %v", snapshot, err)
	}
}

func TestScreenRejectsUnverifiedBookConsistencyAndCurrency(t *testing.T) {
	r := screenReader()
	for i := range r.facts {
		if r.facts[i].Kind == store.OrderBook {
			r.facts[i].Data = []byte(`{"instrument_ref":"bond","currency":"USD","lot_size":2,"bid_price_kopecks":"99000","bid_depth_lots":"5","ask_price_kopecks":"100000","ask_depth_lots":"10","quote_convention":"CLEAN","price_unit":"KOPECKS_PER_BOND"}`)
		}
	}
	s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || snapshot.Rows[0].Eligible || !slices.Contains(snapshot.Rows[0].Reasons, screener.OrderBookInconsistent) || !slices.Contains(snapshot.Rows[0].Reasons, screener.QuoteCurrencyMismatch) {
		t.Fatalf("book accepted %+v %v", snapshot, err)
	}
}

func TestScreenInputAndViewHashesChangeWithAssumptions(t *testing.T) {
	r := screenReader()
	s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	a, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil {
		t.Fatal(err)
	}
	s.Config.CommissionBPS = 5
	b, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil {
		t.Fatal(err)
	}
	if a.FactSetSHA256 != b.FactSetSHA256 || a.AnalysisInputSHA256 == b.AnalysisInputSHA256 || b.CommissionBPS != 5 {
		t.Fatalf("fee assumption not versioned: %s %s", a.AnalysisInputSHA256, b.AnalysisInputSHA256)
	}
	f := screener.DefaultFilters()
	f.MaxQuoteAgeSeconds = 1800
	c, err := s.Screen(context.Background(), "", f)
	if err != nil {
		t.Fatal(err)
	}
	if b.AnalysisInputSHA256 == c.AnalysisInputSHA256 {
		t.Fatal("filter assumption not versioned")
	}
	view1 := DisplayScreen(a, ScreenRequest{Filters: screener.DefaultFilters(), IncludeExcluded: true, Sort: "score"})
	view2 := DisplayScreen(a, ScreenRequest{Filters: screener.DefaultFilters(), IncludeExcluded: true, Sort: "isin"})
	if view1.AnalysisInputSHA256 != view2.AnalysisInputSHA256 || view1.ViewInputSHA256 == view2.ViewInputSHA256 {
		t.Fatal("view sort not versioned")
	}
}

func TestConflictingIssuerGroupMappingBlockedRegardlessOfOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		r := screenReader()
		when := fixtureDate("2026-10-28T22:00:00Z")
		r.facts = append(r.facts, fact("instrument", store.Instrument, "", "bond", map[string]any{"instrument_ref": "bond", "issuer_ref": "issuer-1"}, when))
		a := fact("group-a", store.IssuerGroupMembership, "", "issuer-1:a", map[string]any{"issuer_ref": "issuer-1", "group_ref": "group-a"}, when)
		b := fact("group-b", store.IssuerGroupMembership, "", "issuer-1:b", map[string]any{"issuer_ref": "issuer-1", "group_ref": "group-b"}, when)
		if reverse {
			a, b = b, a
		}
		r.facts = append(r.facts, a, b)
		s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
		snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
		if err != nil || snapshot.Rows[0].Eligible || snapshot.Rows[0].GroupRef != "" || !slices.Contains(snapshot.Rows[0].Reasons, screener.MappingConflict) {
			t.Fatalf("mapping accepted reverse=%t: %+v %v", reverse, snapshot, err)
		}
	}
}

func TestMissingCoverageMarkerBlocksRanking(t *testing.T) {
	r := screenReader()
	visible := r.facts[:0]
	for _, f := range r.facts {
		if f.Kind != store.SourceCoverage {
			visible = append(visible, f)
		}
	}
	r.facts = visible
	s := ScreenerService{Reader: r, Config: config.Config{DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500}}
	snapshot, err := s.Screen(context.Background(), "", screener.DefaultFilters())
	if err != nil || snapshot.CoverageState != "UNKNOWN" || snapshot.Rows[0].Eligible || !slices.Contains(snapshot.Rows[0].Reasons, screener.CoverageUnverified) {
		t.Fatalf("missing coverage accepted: %+v %v", snapshot, err)
	}
}

func TestScreenViewAndCSVParitySafety(t *testing.T) {
	snapshot := ScreenerSnapshot{CaptureRunID: "capture", CaptureAsOf: time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), CoverageState: "SYNTHETIC_PARTIAL", InventoryCount: 2, Rows: []screener.Row{{Candidate: screener.Candidate{ISIN: "B", InstrumentRef: "bond-b"}, Eligible: false}, {Candidate: screener.Candidate{ISIN: "  =IMPORT(1)", InstrumentRef: "\t@bad"}, Eligible: true}}}
	request, err := ParseScreenRequest(url.Values{"include_excluded": {"false"}, "sort": {"isin"}})
	if err != nil {
		t.Fatal(err)
	}
	shown := DisplayScreen(snapshot, request)
	if len(shown.Rows) != 1 || shown.InventoryCount != 2 {
		t.Fatalf("display %+v", shown)
	}
	var buf bytes.Buffer
	if err := WriteScreenCSV(&buf, shown); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(&buf).ReadAll()
	if err != nil || len(records) != 2 || !strings.HasPrefix(records[1][5], "'") || !strings.HasPrefix(records[1][6], "'") {
		t.Fatalf("CSV %q %v", records, err)
	}
}

func TestExplicitZeroTradeDayFilterIsStrict(t *testing.T) {
	request, err := ParseScreenRequest(url.Values{"max_zero_trade_days": {"0"}})
	if err != nil || request.Filters.MaxZeroTradeDays != 0 {
		t.Fatalf("explicit zero filter: %+v %v", request.Filters, err)
	}
	defaultRequest, err := ParseScreenRequest(url.Values{})
	if err != nil || defaultRequest.Filters.MaxZeroTradeDays != screener.DefaultFilters().MaxZeroTradeDays {
		t.Fatalf("default zero-trade filter: %+v %v", defaultRequest.Filters, err)
	}
}
