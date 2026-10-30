package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/store"
)

type portfolioReaderFixture struct {
	capture  store.CaptureRecord
	facts    []store.Fact
	progress []store.SourceProgress
}

func (f portfolioReaderFixture) LatestStatus(context.Context) (store.CycleStatus, error) {
	return store.CycleStatus{LastComplete: &f.capture.Cycle}, nil
}
func (f portfolioReaderFixture) Capture(_ context.Context, runID string) (store.CaptureRecord, error) {
	if runID != f.capture.Cycle.RunID {
		return store.CaptureRecord{}, context.Canceled
	}
	return f.capture, nil
}
func (f portfolioReaderFixture) Replay(_ context.Context, runID string) ([]store.Fact, error) {
	if runID != f.capture.Cycle.RunID {
		return nil, context.Canceled
	}
	return f.facts, nil
}
func (f portfolioReaderFixture) Progress(_ context.Context, runID string) ([]store.SourceProgress, error) {
	if runID != f.capture.Cycle.RunID {
		return nil, context.Canceled
	}
	return f.progress, nil
}

func fixtureDate(s string) time.Time {
	t, e := time.Parse(time.RFC3339, s)
	if e != nil {
		panic(e)
	}
	return t
}
func fact(id string, kind store.FactKind, account, key string, payload any, when time.Time) store.Fact {
	b, e := json.Marshal(payload)
	if e != nil {
		panic(e)
	}
	return store.Fact{ID: id, Kind: kind, AccountRef: account, EntityKey: key, Version: "1", Data: b, EffectiveFrom: when, ObservedAt: when, PublishedAt: when, RetrievedAt: when, Provider: "synthetic-v1"}
}

func TestPortfolioPinsCaptureAndShowsMissingOpening(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	observed := fixtureDate("2026-10-28T10:00:00Z")
	future := fixtureDate("2026-10-30T10:00:00Z")
	r := portfolioReaderFixture{
		capture: store.CaptureRecord{Cycle: store.CycleSummary{RunID: "capture-1", State: "MOCK_ONLY", Mode: "mock", AsOf: asOf}, InputSHA256: "manifest-hash"},
		facts: []store.Fact{
			fact("account", store.Account, "", "synthetic-a", map[string]string{"account_ref": "synthetic-a"}, observed),
			fact("cash", store.Cash, "synthetic-a", "synthetic-a:RUB", map[string]string{"currency": "RUB", "amount_kopecks": "100000"}, observed),
			fact("position", store.Position, "synthetic-a", "synthetic-a:bond", map[string]string{"instrument_ref": "bond", "quantity_lots": "2", "blocked_lots": "0"}, observed),
			fact("buy", store.Operation, "synthetic-a", "buy", map[string]string{"event_ref": "buy", "kind": "BUY", "instrument_ref": "bond", "lots": "2", "cash_kopecks": "-190000", "currency": "RUB"}, observed),
			fact("future", store.Operation, "synthetic-a", "future", map[string]string{"event_ref": "future", "kind": "DEPOSIT", "cash_kopecks": "200000", "currency": "RUB"}, future),
		},
		progress: []store.SourceProgress{{Source: "positions", AccountRef: "synthetic-a", Complete: true}, {Source: "pending_orders", AccountRef: "synthetic-a", Complete: true}},
	}
	service := PortfolioService{Reader: r}
	a, e := service.Summary(context.Background(), "capture-1")
	if e != nil {
		t.Fatal(e)
	}
	if a.Report.Reconciled || a.Report.OperationCount != 1 || a.RecommendationsAllowed || !a.Synthetic {
		t.Fatalf("snapshot: %+v", a)
	}
	if a.Report.Accounts[0].CashKopecks != nil {
		t.Fatal("missing opening must not produce guessed cash")
	}
	if len(a.Report.Incidents) == 0 {
		t.Fatal("missing history must be visible")
	}
	b, e := service.Summary(context.Background(), "capture-1")
	if e != nil || a.FactSetSHA256 != b.FactSetSHA256 {
		t.Fatal("same run must replay deterministically")
	}
}

func TestBondAnalysisRejectsIncompleteTerms(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	observed := fixtureDate("2026-10-28T10:00:00Z")
	r := portfolioReaderFixture{capture: store.CaptureRecord{Cycle: store.CycleSummary{RunID: "capture-1", State: "MOCK_ONLY", Mode: "mock", AsOf: asOf}}, facts: []store.Fact{
		{ID: "id", Kind: store.Identifier, IdentifierType: "ISIN", IdentifierValue: "SYNTHETIC0001", MappedInstrumentKey: "bond", PublishedAt: observed, ObservedAt: observed, RetrievedAt: observed, EffectiveFrom: observed},
		fact("terms", store.BondTerms, "", "bond:terms", map[string]string{"instrument_ref": "bond", "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED"}, observed),
		fact("price", store.Price, "", "bond:ask", map[string]string{"instrument_ref": "bond", "side": "ASK", "price_kopecks": "98500", "clean_dirty": "CLEAN"}, observed),
	}}
	result, e := (PortfolioService{Reader: r}).AnalyzeBond(context.Background(), "capture-1", "SYNTHETIC0001")
	if e != nil || result.State != "UNSUPPORTED" || result.Reason == "" {
		t.Fatalf("bond result: %+v, %v", result, e)
	}
}

func fullBondReader() portfolioReaderFixture {
	asOf := fixtureDate("2026-10-28T22:30:00Z") // 2026-10-29 in Moscow.
	observed := fixtureDate("2026-10-28T22:00:00Z")
	return portfolioReaderFixture{capture: store.CaptureRecord{Cycle: store.CycleSummary{RunID: "capture-bond", State: "MOCK_ONLY", Mode: "mock", AsOf: asOf}}, facts: []store.Fact{
		{ID: "id", Kind: store.Identifier, IdentifierType: "ISIN", IdentifierValue: "SYNTHETIC0001", MappedInstrumentKey: "bond", PublishedAt: observed, ObservedAt: observed, RetrievedAt: observed, EffectiveFrom: observed},
		fact("terms", store.BondTerms, "", "bond:terms", map[string]any{"instrument_ref": "bond", "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED", "coupon_rate_bps": "1000", "issue_date": "2026-01-01", "maturity_date": "2027-01-01", "coupon_dates": []string{"2027-01-01"}, "day_count": "ACT/365F", "business_day_convention": "UNADJUSTED", "settlement_lag_business_days": 0, "ex_coupon_business_days": 0}, observed),
		fact("principal", store.BondEvent, "", "bond:principal", map[string]string{"instrument_ref": "bond", "event_ref": "principal", "component": "PRINCIPAL", "payment_date": "2027-01-01", "amount_kopecks": "100000"}, observed),
		fact("quote", store.Price, "", "bond:ask", map[string]string{"instrument_ref": "bond", "side": "ASK", "price_kopecks": "100000", "clean_dirty": "CLEAN"}, observed),
	}}
}

func TestBondMarketDateAndQuoteSource(t *testing.T) {
	r := fullBondReader()
	result, err := (PortfolioService{Reader: r}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.State != "OK" {
		t.Fatalf("analysis: %+v, %v", result, err)
	}
	if got := result.Analysis.SettlementDate.Format("2006-01-02"); got != "2026-10-29" {
		t.Fatalf("market date %s", got)
	}
	if result.Analysis.Quote.Side != "ASK" || result.Analysis.Quote.Source != "quote" {
		t.Fatalf("quote provenance: %+v", result.Analysis.Quote)
	}
}

func TestBondThirty360OwnerAnalysisGate(t *testing.T) {
	r := fullBondReader()
	r.facts[1].Data = []byte(`{"instrument_ref":"bond","face_kopecks":"100000","currency":"RUB","coupon_type":"FIXED","coupon_rate_bps":"1000","issue_date":"2026-01-01","maturity_date":"2027-01-01","coupon_dates":["2027-01-01"],"day_count":"30/360","business_day_convention":"UNADJUSTED","settlement_lag_business_days":0,"ex_coupon_business_days":0}`)
	got, err := (PortfolioService{Reader: r}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || got.State != "UNSUPPORTED" || got.ReasonCode != bond.Thirty360UnverifiedCode || got.Analysis != nil || got.Reason != bond.ErrUnverifiedThirty360.Error() {
		t.Fatalf("owner analysis leaked uncertified metrics: %+v, %v", got, err)
	}
	raw, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"reason_code":"DAY_COUNT_30_360_UNVERIFIED"`) || strings.Contains(string(raw), `"analysis":`) {
		t.Fatalf("machine-readable gate missing: %s, %v", raw, err)
	}
}

func TestBondRequiresSourcedSettlementLagAtCouponBoundary(t *testing.T) {
	r := fullBondReader()
	r.capture.Cycle.AsOf = fixtureDate("2026-10-28T12:00:00Z")
	observed := fixtureDate("2026-10-28T11:00:00Z")
	for i := range r.facts {
		r.facts[i].ObservedAt = observed
		r.facts[i].PublishedAt = observed
		r.facts[i].RetrievedAt = observed
		r.facts[i].EffectiveFrom = observed
	}
	r.facts[1].Data, _ = json.Marshal(map[string]any{"instrument_ref": "bond", "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED", "coupon_rate_bps": "1000", "issue_date": "2025-10-29", "maturity_date": "2027-10-29", "coupon_dates": []string{"2026-10-29", "2027-10-29"}, "day_count": "ACT/365F", "business_day_convention": "UNADJUSTED", "settlement_lag_business_days": 1, "ex_coupon_business_days": 0})
	r.facts[2].Data, _ = json.Marshal(map[string]string{"instrument_ref": "bond", "event_ref": "principal", "component": "PRINCIPAL", "payment_date": "2027-10-29", "amount_kopecks": "100000"})
	r.facts = append(r.facts, fact("calendar", store.Calendar, "", "MOEX:2026-10-29", map[string]any{"date": "2026-10-29", "business_day": true}, observed))
	result, err := (PortfolioService{Reader: r}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.State != "OK" {
		t.Fatalf("settled analysis: %+v, %v", result, err)
	}
	if got := result.TradeDate.Format("2006-01-02"); got != "2026-10-28" {
		t.Fatalf("trade date %s", got)
	}
	if got := result.Analysis.SettlementDate.Format("2006-01-02"); got != "2026-10-29" {
		t.Fatalf("settlement date %s", got)
	}
	if result.Analysis.AccruedKopecks != 0 {
		t.Fatalf("coupon boundary accrued %d", result.Analysis.AccruedKopecks)
	}
	deleteTerms := map[string]any{"instrument_ref": "bond", "face_kopecks": "100000", "currency": "RUB", "coupon_type": "FIXED", "coupon_rate_bps": "1000", "issue_date": "2025-10-29", "maturity_date": "2027-10-29", "coupon_dates": []string{"2026-10-29", "2027-10-29"}, "day_count": "ACT/365F", "business_day_convention": "UNADJUSTED", "ex_coupon_business_days": 0}
	r.facts[1].Data, _ = json.Marshal(deleteTerms)
	result, err = (PortfolioService{Reader: r}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.State != "UNSUPPORTED" || !strings.Contains(result.Reason, "settlement lag unavailable") {
		t.Fatalf("missing lag: %+v, %v", result, err)
	}
}

func TestBondConflictsAndStalenessBlock(t *testing.T) {
	base := fullBondReader()
	modified := base.facts[1]
	modified.ID = "conflict"
	modified.Data = []byte(`{"instrument_ref":"bond","coupon_type":"FIXED","face_kopecks":"200000"}`)
	base.facts = append(base.facts, modified)
	result, err := (PortfolioService{Reader: base}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.State != "UNSUPPORTED" || result.Reason != "conflicting bond terms in pinned capture" {
		t.Fatalf("terms conflict: %+v, %v", result, err)
	}
	base = fullBondReader()
	base.facts[3].ObservedAt = fixtureDate("2026-10-26T22:00:00Z")
	result, err = (PortfolioService{Reader: base}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.State != "UNSUPPORTED" || result.Reason != "ask quote is stale or later than capture" {
		t.Fatalf("stale quote: %+v, %v", result, err)
	}
	base = fullBondReader()
	conflict := base.facts[3]
	conflict.ID = "other-quote"
	conflict.Data = []byte(`{"instrument_ref":"bond","side":"ASK","price_kopecks":"99000","clean_dirty":"CLEAN"}`)
	base.facts = append(base.facts, conflict)
	result, err = (PortfolioService{Reader: base}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.Reason != "conflicting simultaneous ask quotes" {
		t.Fatalf("quote conflict: %+v, %v", result, err)
	}
	base = fullBondReader()
	observed := fixtureDate("2026-10-28T22:00:00Z")
	base.facts = append(base.facts, fact("coupon", store.BondEvent, "", "bond:coupon", map[string]string{"instrument_ref": "bond", "event_ref": "coupon", "component": "COUPON", "payment_date": "2027-01-01", "amount_kopecks": "9999"}, observed))
	result, err = (PortfolioService{Reader: base}).AnalyzeBond(context.Background(), "capture-bond", "SYNTHETIC0001")
	if err != nil || result.Reason != "provider coupon schedule disagrees with calculated coupon" {
		t.Fatalf("coupon disagreement: %+v, %v", result, err)
	}
}

func TestReportPreviewAfterCaptureIsNotHistoricalReplay(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	observed := fixtureDate("2026-10-28T10:00:00Z")
	r := portfolioReaderFixture{capture: store.CaptureRecord{Cycle: store.CycleSummary{RunID: "capture-1", State: "MOCK_ONLY", Mode: "mock", AsOf: asOf}}, facts: []store.Fact{
		fact("account", store.Account, "", "synthetic-a", map[string]string{"account_ref": "synthetic-a"}, observed),
		fact("cash", store.Cash, "synthetic-a", "synthetic-a:RUB", map[string]string{"currency": "RUB", "amount_kopecks": "10000"}, observed),
	}, progress: []store.SourceProgress{{Source: "positions", AccountRef: "synthetic-a", Complete: true}, {Source: "pending_orders", AccountRef: "synthetic-a", Complete: true}}}
	statement := strings.Join([]string{
		"account_ref,event_ref,version,supersedes,kind,instrument_ref,units,cash_kopecks,principal_per_unit_kopecks,currency,effective_at,published_at,transfer_ref",
		"synthetic-a,deposit,1,,DEPOSIT,,,10000,,RUB,2026-01-01T00:00:00Z,2026-10-28T00:00:00Z,",
	}, "\n")
	opening := strings.Join([]string{
		"account_ref,opening_at,cash_kopecks,complete,instrument_ref,lot_event_ref,acquired_at,units,basis_kopecks,principal_per_unit_kopecks",
		"synthetic-a,2025-01-01T00:00:00Z,0,true,,,,,,",
	}, "\n")
	retrieved := fixtureDate("2026-10-30T00:00:00Z")
	snapshot, err := (PortfolioService{Reader: r}).SummaryWithReports(context.Background(), "capture-1", []byte(statement), []byte(opening), retrieved)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.HistoricalReplay || !snapshot.ImportPreview || snapshot.AnalysisAsOf != retrieved || snapshot.FreshnessWarning == "" {
		t.Fatalf("preview timing: %+v", snapshot)
	}
	if snapshot.Report.Consolidated.CashKopecks == nil || *snapshot.Report.Consolidated.CashKopecks != 10000 {
		t.Fatalf("report cash: %+v", snapshot.Report)
	}
}
