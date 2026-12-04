package shorthorizon

import (
	"slices"
	"testing"
	"time"
)

func fixture(mode string) (Input, Settings) {
	s := Settings{Mode: mode, HorizonSessions: 2, LookbackSamples: 20, MinSamples: 2, MinHitRateBPS: 5000, MinNetKopecks: 1, MaxQuoteAgeSec: 300, MaxBarAgeSec: 86400, MinTurnoverLots: 10, MaxSpreadBPS: 100, SlippageBPS: 10, CommissionBPS: 4, CapitalGainTaxBPS: 1500}
	if mode == "intraday" {
		s.HorizonSessions = 1
		s.MaxBarAgeSec = 3600
	}
	start := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	var bars []Bar
	for i := 0; i < 12; i++ {
		day := start.AddDate(0, 0, i)
		bars = append(bars, Bar{StartAt: day.Add(-5 * time.Minute), At: day, PublishedAt: day.Add(time.Minute), MarketDate: day.In(time.FixedZone("MSK", 3*3600)).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10000, VolumeLots: 10, SourceRef: "fixture-bar", BarComplete: true, SessionComplete: mode == "swing"})
		if mode == "intraday" && i < 11 {
			bars = append(bars, Bar{StartAt: day.Add(time.Hour - time.Minute), At: day.Add(time.Hour), PublishedAt: day.Add(time.Hour + time.Minute), MarketDate: day.Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10200, VolumeLots: 10, SourceRef: "fixture-bar", BarComplete: true, SessionComplete: true})
		} else {
			bars[len(bars)-1].HighKopecks = 10200
		}
	}
	asOf := start.AddDate(0, 0, 11).Add(2 * time.Hour)
	if mode == "intraday" {
		asOf = start.AddDate(0, 0, 11).Add(30 * time.Minute)
	}
	b := Bond{InstrumentRef: "fixture-bond", ISIN: "RU000FIXTURE", Currency: "RUB", CouponType: "FIXED", LotSize: 1, Trading: true, BuyAvailable: true, SellAvailable: true, TermsVerified: true, CreditReviewed: true, HistoryComplete: true, EligibilitySourceRef: "fixture-eligibility", EligibilityPublishedAt: start, EligibilityRetrievedAt: start, EligibilityEffectiveAt: start, HistorySourceRef: "fixture-history", HistoryPublishedAt: start, HistoryRetrievedAt: start, PriceConvention: "DIRTY_KOPECKS_PER_BOND", NoCashflowOrOptionEvent: true, EventCoverageThrough: start.AddDate(0, 0, 14).Format("2006-01-02"), EventSourceRef: "fixture-event-schedule", EventPublishedAt: start, EventRetrievedAt: start, AskKopecks: 10000, BidKopecks: 9990, AskDepthLots: 20, BidDepthLots: 20, QuoteAt: asOf.Add(-time.Minute), QuotePublishedAt: asOf.Add(-30 * time.Second), QuoteSourceRef: "fixture-book", Bars: bars}
	dates := make([]string, 15)
	for i := range dates {
		dates[i] = start.AddDate(0, 0, i).In(moscow()).Format("2006-01-02")
	}
	calendar := Calendar{SourceRef: "invented-calendar", PublishedAt: start.Add(-24 * time.Hour), RetrievedAt: start.Add(-23 * time.Hour), Complete: true, Dates: dates}
	return Input{AsOf: asOf, SourceRef: "fixture-source", Synthetic: true, Calendar: calendar, Bonds: []Bond{b}}, s
}

func TestResearchCandidateAndVisitValidation(t *testing.T) {
	for _, mode := range []string{"swing", "intraday"} {
		t.Run(mode, func(t *testing.T) {
			in, s := fixture(mode)
			r, err := Evaluate(in, s)
			if err != nil {
				t.Fatal(err)
			}
			row := r.Rows[0]
			// Independent one-piece arithmetic: 10200 - 5 sell fee - 11 sell slip
			// - 10000 ask - 4 buy fee - 10 buy slip = 170;
			// provisional 26 tax leaves 144.
			if row.State != "RESEARCH_CANDIDATE" || row.TargetKopecks == nil || *row.TargetKopecks != 10200 || row.ValidationSamples < 2 || row.ObservedVisits != row.ValidationSamples || row.EstimatedNetKopecks == nil || *row.EstimatedNetKopecks != 144 || r.DecisionReady {
				t.Fatalf("unexpected report: %+v", r)
			}
			again, _ := Evaluate(in, s)
			if again.InputSHA256 != r.InputSHA256 {
				t.Fatal("nonreproducible input hash")
			}
		})
	}
}

func TestFailClosedEvidenceAndCosts(t *testing.T) {
	tests := []struct {
		name, reason string
		change       func(*Input, *Settings)
	}{
		{"future publication", "BAR_PROVENANCE_OR_VALUES_INVALID", func(in *Input, _ *Settings) { in.Bonds[0].Bars[0].PublishedAt = in.AsOf.Add(time.Second) }},
		{"unfinished bar", "BAR_PROVENANCE_OR_VALUES_INVALID", func(in *Input, _ *Settings) { in.Bonds[0].Bars[0].BarComplete = false }},
		{"restricted", "QUALIFIED_ONLY", func(in *Input, _ *Settings) { in.Bonds[0].QualifiedOnly = true }},
		{"stale book", "QUOTE_INVALID_OR_STALE", func(in *Input, _ *Settings) { in.Bonds[0].QuoteAt = in.AsOf.Add(-time.Hour) }},
		{"missing history", "HISTORY_COVERAGE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].HistoryComplete = false }},
		{"future eligibility", "ELIGIBILITY_PROVENANCE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EligibilityPublishedAt = in.AsOf.Add(time.Second) }},
		{"eligibility retrieved after signal", "ELIGIBILITY_PROVENANCE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EligibilityRetrievedAt = in.AsOf.Add(time.Second) }},
		{"eligibility retrieved before publication", "ELIGIBILITY_PROVENANCE_UNVERIFIED", func(in *Input, _ *Settings) {
			in.Bonds[0].EligibilityRetrievedAt = in.Bonds[0].EligibilityPublishedAt.Add(-time.Second)
		}},
		{"future effectiveness", "ELIGIBILITY_PROVENANCE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EligibilityEffectiveAt = in.AsOf.Add(time.Second) }},
		{"history retrieved after signal", "HISTORY_COVERAGE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].HistoryRetrievedAt = in.AsOf.Add(time.Second) }},
		{"history retrieved before publication", "HISTORY_COVERAGE_UNVERIFIED", func(in *Input, _ *Settings) {
			in.Bonds[0].HistoryRetrievedAt = in.Bonds[0].HistoryPublishedAt.Add(-time.Second)
		}},
		{"future quote publication", "QUOTE_INVALID_OR_STALE", func(in *Input, _ *Settings) { in.Bonds[0].QuotePublishedAt = in.AsOf.Add(time.Second) }},
		{"known scheduled event", "EVENT_WINDOW_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].NoCashflowOrOptionEvent = false }},
		{"event source missing", "EVENT_WINDOW_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EventSourceRef = "" }},
		{"event review retrieved after signal", "EVENT_WINDOW_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EventRetrievedAt = in.AsOf.Add(time.Second) }},
		{"event coverage ends before horizon", "EVENT_WINDOW_UNVERIFIED", func(in *Input, _ *Settings) {
			in.Bonds[0].EventCoverageThrough = in.AsOf.In(moscow()).Format("2006-01-02")
		}},
		{"event coverage date malformed", "EVENT_WINDOW_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].EventCoverageThrough = "2026-99-99" }},
		{"overlapping bars", "BAR_PROVENANCE_OR_VALUES_INVALID", func(in *Input, _ *Settings) { in.Bonds[0].Bars[1].StartAt = in.Bonds[0].Bars[0].At.Add(-time.Minute) }},
		{"unfinished old session", "HISTORY_COVERAGE_UNVERIFIED", func(in *Input, _ *Settings) { in.Bonds[0].Bars[0].SessionComplete = false }},
		{"expensive exit", "NEGATIVE_NET_AFTER_COSTS", func(_ *Input, s *Settings) { s.SlippageBPS = 500 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in, s := fixture("swing")
			tc.change(&in, &s)
			r, err := Evaluate(in, s)
			if err != nil {
				t.Fatal(err)
			}
			if r.Rows[0].State == "RESEARCH_CANDIDATE" {
				t.Fatal("unsafe candidate")
			}
			found := false
			for _, v := range r.Rows[0].Reasons {
				if v == tc.reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %s: %+v", tc.reason, r.Rows[0])
			}
		})
	}
}

func TestQuoteRetrievalPreservesUnknownPublication(t *testing.T) {
	in, s := fixture("swing")
	b := &in.Bonds[0]
	b.QuoteRetrievedAt = b.QuotePublishedAt
	b.QuotePublishedAt = time.Time{}
	r, err := Evaluate(in, s)
	if err != nil || r.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("captured quote was rejected: %+v %v", r.Rows, err)
	}
	b.QuoteRetrievedAt = in.AsOf.Add(time.Second)
	r, err = Evaluate(in, s)
	if err != nil || r.Rows[0].State == "RESEARCH_CANDIDATE" || !slices.Contains(r.Rows[0].Reasons, "QUOTE_INVALID_OR_STALE") {
		t.Fatalf("future-retrieved quote passed: %+v %v", r.Rows, err)
	}
	b.QuoteRetrievedAt = b.QuoteAt.Add(-time.Second)
	r, err = Evaluate(in, s)
	if err != nil || r.Rows[0].State == "RESEARCH_CANDIDATE" || !slices.Contains(r.Rows[0].Reasons, "QUOTE_INVALID_OR_STALE") {
		t.Fatalf("quote retrieved before exchange time passed: %+v %v", r.Rows, err)
	}
}

func TestHitRateAndSessionGate(t *testing.T) {
	in, s := fixture("swing")
	s.MinHitRateBPS = 10000
	for i := 10; i < 12; i++ {
		in.Bonds[0].Bars[i].HighKopecks = 10000
	}
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" || r.Rows[0].ObservedHitRateBPS == nil || *r.Rows[0].ObservedHitRateBPS >= 10000 {
		t.Fatalf("missed historical target passed: %+v", r.Rows[0])
	}
	in, s = fixture("intraday")
	in.Bonds[0].Bars[len(in.Bonds[0].Bars)-1].SessionComplete = true
	r, err = Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" {
		t.Fatal("intraday candidate after session completed")
	}
}

func TestOneLotNetCostRounding(t *testing.T) {
	for _, tc := range []struct{ pieces, net int64 }{{1, 144}, {10, 1459}} {
		in, s := fixture("swing")
		in.Bonds[0].LotSize = tc.pieces
		r, err := Evaluate(in, s)
		if err != nil {
			t.Fatal(err)
		}
		if r.Rows[0].EstimatedNetKopecks == nil || *r.Rows[0].EstimatedNetKopecks != tc.net {
			t.Fatalf("lot pieces %d net %+v, want %d", tc.pieces, r.Rows[0].EstimatedNetKopecks, tc.net)
		}
	}
}

func TestZeroNetCannotPassAZeroMinimum(t *testing.T) {
	in, s := fixture("swing")
	s.MinNetKopecks = 0
	s.CapitalGainTaxBPS = 10000
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" || !slices.Contains(r.Rows[0].Reasons, "NONPOSITIVE_NET_AFTER_COSTS") {
		t.Fatalf("zero after-tax gain passed candidate gate: %+v", r.Rows[0])
	}
	for _, day := range r.Rows[0].SessionTargets {
		if day.TargetKopecks != nil && !slices.Contains(day.Reasons, "NONPOSITIVE_NET_AFTER_COSTS") {
			t.Fatalf("zero-net dated target passed: %+v", day)
		}
	}
}

func TestDatedTargetsMustClearOneLotCosts(t *testing.T) {
	in, s := fixture("swing")
	s.MinNetKopecks = 100
	for i := range in.Bonds[0].Bars {
		if i%2 == 0 {
			in.Bonds[0].Bars[i].HighKopecks = 10200
		} else {
			in.Bonds[0].Bars[i].HighKopecks = 10100
		}
	}
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	row := r.Rows[0]
	if row.State == "RESEARCH_CANDIDATE" || row.EstimatedNetKopecks == nil || *row.EstimatedNetKopecks <= s.MinNetKopecks || !slices.Contains(row.Reasons, "NO_VALIDATED_SESSION_TARGET") || len(row.SessionTargets) != 2 {
		t.Fatalf("window gain hid unprofitable dated targets: %+v", row)
	}
	for _, day := range row.SessionTargets {
		if day.TargetKopecks == nil || *day.TargetKopecks != 10100 || day.EstimatedNetKopecks == nil || *day.EstimatedNetKopecks != 59 || !slices.Contains(day.Reasons, "NET_BELOW_THRESHOLD") {
			t.Fatalf("dated cost gate missing: %+v", day)
		}
	}
}

func TestIntradayHistoricalClockMatchesSignal(t *testing.T) {
	in, s := fixture("intraday")
	early, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if early.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("early signal unexpectedly blocked: %+v", early.Rows[0])
	}
	in.AsOf = in.AsOf.Add(time.Hour)
	in.Bonds[0].QuoteAt = in.AsOf.Add(-time.Minute)
	in.Bonds[0].QuotePublishedAt = in.AsOf.Add(-30 * time.Second)
	s.MaxBarAgeSec = 7200
	late, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if late.Rows[0].State == "RESEARCH_CANDIDATE" || late.Rows[0].TrainingSamples != 0 {
		t.Fatalf("late signal reused morning excursions: %+v", late.Rows[0])
	}
}

func TestRetrievedArchiveCannotBackdateWalkForward(t *testing.T) {
	in, s := fixture("swing")
	for i := range in.Bonds[0].Bars {
		in.Bonds[0].Bars[i].PublishedAt = time.Time{}
		in.Bonds[0].Bars[i].RetrievedAt = in.AsOf.Add(-time.Minute)
	}
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" || r.Rows[0].TrainingSamples != 0 || r.Rows[0].ValidationSamples != 0 {
		t.Fatalf("recently retrieved archive was backdated: %+v", r.Rows[0])
	}
}

func TestMissingTradingSessionCannotShiftSwingHorizon(t *testing.T) {
	in, s := fixture("swing")
	baseline, err := Evaluate(in, s)
	if err != nil || baseline.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("invalid baseline: %+v %v", baseline.Rows, err)
	}
	// A missing zero-trade session has no high, but it still occupies one of
	// the next two session slots. Omitting the dated bar must not shift the
	// window to the following day's high.
	in.Bonds[0].Bars = append(in.Bonds[0].Bars[:6:6], in.Bonds[0].Bars[7:]...)
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" || !slices.Contains(r.Rows[0].Reasons, "HISTORY_COVERAGE_UNVERIFIED") || r.Rows[0].TargetKopecks != nil {
		t.Fatalf("missing session shifted training horizon: %+v", r.Rows[0])
	}
}

func TestZeroTradeCoverageBarIsNotHistoricalEntry(t *testing.T) {
	in, s := fixture("swing")
	zero := &in.Bonds[0].Bars[4]
	zero.VolumeLots = 0
	zero.HighKopecks = zero.CloseKopecks
	entryAt := zero.PublishedAt
	ops := opportunities(in.Bonds[0].Bars, in.Calendar, s, in.AsOf)
	for _, op := range ops {
		if op.at.Equal(entryAt) {
			t.Fatalf("zero-trade carry-forward close became entry: %+v", op)
		}
	}
}

func TestZeroTradeFutureSessionRemainsInDatedSample(t *testing.T) {
	in, s := fixture("swing")
	entryAt := in.Bonds[0].Bars[4].PublishedAt
	zero := &in.Bonds[0].Bars[5]
	zero.VolumeLots = 0
	zero.HighKopecks = zero.CloseKopecks
	ops := opportunities(in.Bonds[0].Bars, in.Calendar, s, in.AsOf)
	found := false
	for _, op := range ops {
		if op.at.Equal(entryAt) {
			found = true
			if len(op.dailyHigh) != 2 || op.dailyHigh[0] != 0 || op.dailyBPS[0] != 0 || op.high <= 0 {
				t.Fatalf("zero-print session disappeared from dated outcome: %+v", op)
			}
		}
	}
	if !found {
		t.Fatal("completed window with a zero-print session was dropped")
	}
	in.Bonds[0].Bars[6].VolumeLots = 0
	in.Bonds[0].Bars[6].HighKopecks = in.Bonds[0].Bars[6].CloseKopecks
	found = false
	for _, op := range opportunities(in.Bonds[0].Bars, in.Calendar, s, in.AsOf) {
		if op.at.Equal(entryAt) {
			found = true
			if op.high != 0 || op.bps != 0 || op.dailyHigh[0] != 0 || op.dailyHigh[1] != 0 {
				t.Fatalf("all-zero-trade window gained a peak: %+v", op)
			}
		}
	}
	if !found {
		t.Fatal("all-zero-trade completed window was dropped")
	}
}

func TestSwingUsesLastPrintBeforeAttestedZeroTradeTail(t *testing.T) {
	in, s := fixture("swing")
	traded := in.Bonds[0].Bars[4]
	trail := Bar{StartAt: traded.At, At: traded.At.Add(time.Minute), RetrievedAt: traded.At.Add(2 * time.Minute), MarketDate: traded.MarketDate, CloseKopecks: traded.CloseKopecks, HighKopecks: traded.CloseKopecks, VolumeLots: 0, SourceRef: "invented-attested-zero-trade-tail", BarComplete: true, SessionComplete: true}
	in.Bonds[0].Bars[4].SessionComplete = false
	in.Bonds[0].Bars = append(in.Bonds[0].Bars[:5:5], append([]Bar{trail}, in.Bonds[0].Bars[5:]...)...)
	ops := opportunities(in.Bonds[0].Bars, in.Calendar, s, in.AsOf)
	found := false
	for _, op := range ops {
		if op.at.Equal(trail.RetrievedAt) {
			found = true
			if op.entryPrice != traded.CloseKopecks {
				t.Fatalf("coverage bar used as swing entry: %+v", op)
			}
		}
	}
	if !found {
		t.Fatal("attested sparse session did not create a historical window")
	}
	// An old last print cannot stand in for a close price indefinitely.
	s.MaxBarAgeSec = 30
	for _, op := range opportunities(in.Bonds[0].Bars, in.Calendar, s, in.AsOf) {
		if op.at.Equal(trail.RetrievedAt) {
			t.Fatalf("stale historical entry accepted: %+v", op)
		}
	}
}

func TestCalendarRetrievedAfterHistoricalDecisionCannotTrain(t *testing.T) {
	in, s := fixture("swing")
	in.Calendar.RetrievedAt = in.AsOf.Add(-time.Minute)
	r, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows[0].State == "RESEARCH_CANDIDATE" || r.Rows[0].TrainingSamples != 0 || r.Rows[0].ValidationSamples != 0 {
		t.Fatalf("late calendar was backdated: %+v", r.Rows[0])
	}
}

func TestInvalidConfiguration(t *testing.T) {
	in, s := fixture("intraday")
	s.HorizonSessions = 2
	if _, err := Evaluate(in, s); err == nil {
		t.Fatal("intraday must end in same session")
	}
}

func TestDelayedPublicationDoesNotLeakIntoWalkForward(t *testing.T) {
	in, s := fixture("swing")
	baseline, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	in.Bonds[0].Bars[2].PublishedAt = in.Bonds[0].Bars[6].At
	delayed, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	if delayed.Rows[0].ValidationSamples >= baseline.Rows[0].ValidationSamples {
		t.Fatalf("late high was available to early fold: before=%d after=%d", baseline.Rows[0].ValidationSamples, delayed.Rows[0].ValidationSamples)
	}
}
