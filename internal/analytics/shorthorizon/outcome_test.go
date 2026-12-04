package shorthorizon

import (
	"encoding/json"
	"testing"
	"time"
)

func TestOutcomeVisitsMissesAndPending(t *testing.T) {
	for _, tc := range []struct {
		mode, state string
		highs       []int64
		complete    []bool
	}{
		{"swing", "VISITED", []int64{10200, 10000}, []bool{true, true}},
		{"swing", "NOT_VISITED", []int64{10100, 10100}, []bool{true, true}},
		{"swing", "PENDING", []int64{10100}, []bool{true}},
		{"intraday", "VISITED", []int64{10200}, []bool{false}},
		{"intraday", "NOT_VISITED", []int64{10100}, []bool{true}},
	} {
		t.Run(tc.mode+tc.state, func(t *testing.T) {
			in, s := fixture(tc.mode)
			signal, err := Evaluate(in, s)
			if err != nil {
				t.Fatal(err)
			}
			observedAt := signal.AsOf.Add(72 * time.Hour)
			if tc.state == "PENDING" {
				observedAt = signal.AsOf.Add(36 * time.Hour)
			}
			observed := Input{AsOf: observedAt, SourceRef: "fixture-outcome", Synthetic: true, Calendar: in.Calendar, Bonds: []Bond{{InstrumentRef: in.Bonds[0].InstrumentRef, ISIN: in.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "fixture-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf}}}
			for i, high := range tc.highs {
				at := signal.AsOf.Add(time.Duration(i+1) * 24 * time.Hour)
				if tc.mode == "intraday" {
					at = signal.AsOf.Add(time.Hour)
				}
				observed.Bonds[0].Bars = append(observed.Bonds[0].Bars, Bar{StartAt: at.Add(-time.Minute), At: at, PublishedAt: at.Add(time.Minute), MarketDate: at.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: high, VolumeLots: 10, SourceRef: "fixture-outcome-bar", BarComplete: true, SessionComplete: tc.complete[i]})
			}
			out, err := CheckOutcome(signal, in, observed)
			if err != nil {
				t.Fatal(err)
			}
			if out.Rows[0].State != tc.state || out.DecisionReady {
				t.Fatalf("state %s, want %s: %+v", out.Rows[0].State, tc.state, out)
			}
		})
	}
}

func TestOutcomeRejectsLatePublicationAndHistoryCapture(t *testing.T) {
	in, s := fixture("swing")
	signal, _ := Evaluate(in, s)
	at := signal.AsOf.Add(24 * time.Hour)
	observed := Input{AsOf: at.Add(time.Hour), SourceRef: "fixture-outcome", Synthetic: true, Calendar: in.Calendar, Bonds: []Bond{{InstrumentRef: in.Bonds[0].InstrumentRef, ISIN: in.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "fixture-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf, Bars: []Bar{{StartAt: at.Add(-time.Minute), At: at, PublishedAt: at.Add(2 * time.Hour), MarketDate: at.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10200, VolumeLots: 10, SourceRef: "fixture-outcome-bar", BarComplete: true, SessionComplete: true}}}}}
	out, err := CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" {
		t.Fatalf("late bar should not verify visit: %+v", out.Rows[0])
	}
	observed.Bonds[0].Bars[0].PublishedAt = at.Add(time.Minute)
	observed.Bonds[0].HistoryRetrievedAt = observed.AsOf.Add(time.Second)
	out, err = CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" || out.Rows[0].Reason != "missing or mismatched outcome evidence" {
		t.Fatalf("late history capture should not verify visit: %+v", out.Rows[0])
	}
}

func TestOutcomeRejectsBarCrossingSignal(t *testing.T) {
	in, s := fixture("intraday")
	signal, err := Evaluate(in, s)
	if err != nil {
		t.Fatal(err)
	}
	at := signal.AsOf.Add(time.Hour)
	observed := Input{AsOf: at.Add(time.Hour), SourceRef: "fixture-outcome", Synthetic: true, Calendar: in.Calendar, Bonds: []Bond{{InstrumentRef: in.Bonds[0].InstrumentRef, ISIN: in.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "fixture-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf, Bars: []Bar{{StartAt: signal.AsOf.Add(-time.Minute), At: at, PublishedAt: at.Add(time.Minute), MarketDate: at.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10200, VolumeLots: 10, SourceRef: "fixture-outcome-bar", BarComplete: true, SessionComplete: true}}}}}
	out, err := CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" {
		t.Fatalf("straddling high was counted: %+v", out.Rows[0])
	}
}

func TestOutcomeDoesNotShiftPastMissingSession(t *testing.T) {
	in, s := fixture("swing")
	signal, err := Evaluate(in, s)
	if err != nil || signal.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("invalid signal: %+v %v", signal.Rows, err)
	}
	second := signal.AsOf.Add(48 * time.Hour)
	bar := Bar{StartAt: second.Add(-time.Minute), At: second, PublishedAt: second.Add(time.Minute), MarketDate: second.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10200, VolumeLots: 10, SourceRef: "fixture-second-session", BarComplete: true, SessionComplete: true}
	observed := Input{AsOf: second.Add(time.Hour), SourceRef: "fixture-outcome", Synthetic: true, Calendar: in.Calendar, Bonds: []Bond{{InstrumentRef: in.Bonds[0].InstrumentRef, ISIN: in.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "fixture-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf, Bars: []Bar{bar}}}}
	out, err := CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" || !out.Rows[0].VisitBarAt.IsZero() {
		t.Fatalf("later high used after missing first session: %+v", out.Rows[0])
	}
	// A changed exchange schedule also cannot silently rewrite the dates
	// attached to the saved signal.
	observed.Calendar.Dates = append(observed.Calendar.Dates[:12:12], observed.Calendar.Dates[13:]...)
	out, err = CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" || out.Rows[0].Reason != "session calendar missing or changed since signal" {
		t.Fatalf("changed schedule accepted: %+v", out.Rows[0])
	}
}

func TestZeroTradeSessionOccupiesSwingHorizon(t *testing.T) {
	in, s := fixture("swing")
	signal, err := Evaluate(in, s)
	if err != nil || signal.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("invalid signal: %+v %v", signal.Rows, err)
	}
	first := signal.AsOf.Add(24 * time.Hour)
	second := signal.AsOf.Add(48 * time.Hour)
	bars := []Bar{
		{StartAt: first.Add(-time.Minute), At: first, PublishedAt: first.Add(time.Minute), MarketDate: first.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10000, VolumeLots: 0, SourceRef: "fixture-zero-trade-coverage", BarComplete: true, SessionComplete: true},
		{StartAt: second.Add(-time.Minute), At: second, PublishedAt: second.Add(time.Minute), MarketDate: second.In(moscow()).Format("2006-01-02"), CloseKopecks: 10000, HighKopecks: 10100, VolumeLots: 10, SourceRef: "fixture-second-session", BarComplete: true, SessionComplete: true},
	}
	observed := Input{AsOf: second.Add(time.Hour), SourceRef: "fixture-outcome", Synthetic: true, Calendar: in.Calendar, Bonds: []Bond{{InstrumentRef: in.Bonds[0].InstrumentRef, ISIN: in.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "fixture-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf, Bars: bars}}}
	out, err := CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "NOT_VISITED" || out.Rows[0].ObservedSessions != 2 || out.Rows[0].MaxHighKopecks != 10100 || !out.Rows[0].VisitBarAt.IsZero() {
		t.Fatalf("zero-trade high was treated as print: %+v", out.Rows[0])
	}
	observed.Bonds[0].Bars[0].HighKopecks = 10300
	out, err = CheckOutcome(signal, in, observed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].State != "UNVERIFIED" {
		t.Fatalf("invented high in zero-trade bar accepted: %+v", out.Rows[0])
	}
}

func TestOutcomeRequiresReproducibleOriginalSignal(t *testing.T) {
	original, settings := fixture("swing")
	signal, err := Evaluate(original, settings)
	if err != nil || signal.Rows[0].State != "RESEARCH_CANDIDATE" {
		t.Fatalf("invalid signal: %+v %v", signal.Rows, err)
	}
	observed := original
	observed.AsOf = signal.AsOf.Add(time.Hour)
	observed.SourceRef = "invented-later-review"
	savedBytes, err := json.Marshal(signal)
	if err != nil {
		t.Fatal(err)
	}
	var saved Report
	if err := json.Unmarshal(savedBytes, &saved); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckOutcome(saved, original, observed); err != nil {
		t.Fatalf("unmodified original failed replay: %v", err)
	}
	tampered := signal
	tampered.Rows = append([]Row(nil), signal.Rows...)
	changedTarget := *signal.Rows[0].TargetKopecks + 1
	tampered.Rows[0].TargetKopecks = &changedTarget
	if _, err := CheckOutcome(tampered, original, observed); err == nil {
		t.Fatal("edited target passed signal replay")
	}
	original.Bonds[0].AskKopecks++
	if _, err := CheckOutcome(signal, original, observed); err == nil {
		t.Fatal("changed original market input passed signal replay")
	}
}

func TestDatedTargetsAndPriceVisitsStayOnTheirSessions(t *testing.T) {
	original, settings := fixture("swing")
	for i := range original.Bonds[0].Bars {
		original.Bonds[0].Bars[i].HighKopecks = 10100 + int64(i)*10
	}
	signal, err := Evaluate(original, settings)
	if err != nil {
		t.Fatal(err)
	}
	row := signal.Rows[0]
	if row.State != "RESEARCH_CANDIDATE" || len(row.SessionTargets) != 2 || row.SessionTargets[0].TargetKopecks == nil || row.SessionTargets[1].TargetKopecks == nil || *row.SessionTargets[0].TargetKopecks != 10150 || *row.SessionTargets[1].TargetKopecks != 10160 || row.SessionTargets[0].MarketDate != signal.ExpectedSessions[0] || row.SessionTargets[1].MarketDate != signal.ExpectedSessions[1] {
		t.Fatalf("dated peak targets changed: %+v", row)
	}
	first := signal.AsOf.Add(24 * time.Hour)
	second := signal.AsOf.Add(48 * time.Hour)
	bars := []Bar{
		{StartAt: first.Add(-time.Minute), At: first, PublishedAt: first.Add(time.Minute), MarketDate: signal.ExpectedSessions[0], CloseKopecks: 10000, HighKopecks: 10150, VolumeLots: 10, SourceRef: "invented-first-session", BarComplete: true, SessionComplete: true},
		{StartAt: second.Add(-time.Minute), At: second, PublishedAt: second.Add(time.Minute), MarketDate: signal.ExpectedSessions[1], CloseKopecks: 10000, HighKopecks: 10150, VolumeLots: 10, SourceRef: "invented-second-session", BarComplete: true, SessionComplete: true},
	}
	observed := Input{AsOf: second.Add(time.Hour), SourceRef: "invented-dated-review", Synthetic: true, Calendar: original.Calendar, Bonds: []Bond{{InstrumentRef: original.Bonds[0].InstrumentRef, ISIN: original.Bonds[0].ISIN, PriceConvention: "DIRTY_KOPECKS_PER_BOND", HistoryComplete: true, HistorySourceRef: "invented-history", HistoryPublishedAt: signal.AsOf, HistoryRetrievedAt: signal.AsOf, Bars: bars}}}
	out, err := CheckOutcome(signal, original, observed)
	if err != nil {
		t.Fatal(err)
	}
	days := out.Rows[0].SessionOutcomes
	if len(days) != 2 || days[0].State != "VISITED" || days[1].State != "NOT_VISITED" || days[0].VisitBarAt.IsZero() || !days[1].VisitBarAt.IsZero() || days[1].MaxHighKopecks != 10150 {
		t.Fatalf("day-one print was attributed to the wrong target: %+v", days)
	}
}
