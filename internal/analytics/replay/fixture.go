package replay

import "time"

// SyntheticFixture is hypothetical and deliberately contains unsuccessful and
// disappeared issues; it is never historical evidence or a promotion sample.
func SyntheticFixture() Input {
	utc := func(y int, m time.Month, d, hour, minute, second int) time.Time {
		return time.Date(y, m, d, hour, minute, second, 0, time.UTC)
	}
	train := utc(2026, time.October, 31, 0, 0, 0)
	start := utc(2026, time.November, 2, 7, 0, 0)
	startFill := start.Add(5 * time.Second)
	middle := utc(2027, time.February, 1, 7, 0, 0)
	middleFill := middle.Add(5 * time.Second)
	end := utc(2027, time.June, 30, 7, 0, 0)
	available := func(at time.Time, ref string) Availability {
		return Availability{PublishedAt: at.Add(-time.Minute), EffectiveAt: at.Add(-time.Minute), RetrievedAt: at.Add(-time.Second), SourceRef: "hypothetical:" + ref + ":" + at.Format("20060102T150405Z")}
	}
	quote := func(at time.Time, ref string, bid, ask, depth, turnover int64) Quote {
		return Quote{InstrumentRef: ref, Available: available(at, "quote:"+ref), BidKopecks: bid, AskKopecks: ask, BidDepthLots: depth, AskDepthLots: depth, TurnoverLots: turnover}
	}
	event := func(at time.Time, ref, kind string, amount int64) Event {
		return Event{ID: "hypothetical:event:" + ref + ":" + kind + ":" + at.Format("20060102T150405Z"), InstrumentRef: ref, Kind: kind, AmountKopecks: amount, Available: available(at, "event:"+ref+":"+kind)}
	}
	makeQuotes := func(at time.Time, healthy, distressed, ofz int64, includeDistressed bool) []Quote {
		qs := []Quote{quote(at, "HYP-HEALTHY", healthy, healthy+500, 500, 10000), quote(at, "HYP-OFZ", ofz, ofz+500, 1000, 10000), quote(at, "HYP-ILLIQUID", 120000, 122000, 0, 0)}
		if includeDistressed {
			qs = append(qs, quote(at, "HYP-DEFAULT", distressed, distressed+2000, 100, 1000))
		}
		return qs
	}
	return Input{
		Synthetic: true, From: start, To: end, TrainingEnd: train, ParametersFrozenAt: train.Add(-24 * time.Hour), ParameterVersion: "hypothetical-frozen-v1",
		InitialCashKopecks: 30000000,
		InitialHoldings:    []Holding{{InstrumentRef: "HYP-HEALTHY", Lots: 1, TaxBasisKopecksLot: 100000}, {InstrumentRef: "HYP-DEFAULT", Lots: 1, TaxBasisKopecksLot: 100000}},
		Instruments: []Instrument{
			{Ref: "HYP-HEALTHY", Kind: "CORPORATE", Lifecycle: "ACTIVE", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 10000},
			{Ref: "HYP-DEFAULT", Kind: "CORPORATE", Lifecycle: "DEFAULTED", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 10000},
			{Ref: "HYP-MATURED", Kind: "CORPORATE", Lifecycle: "MATURED", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 8000},
			{Ref: "HYP-DELISTED", Kind: "CORPORATE", Lifecycle: "DELISTED", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 9000},
			{Ref: "HYP-RESTRUCTURED", Kind: "CORPORATE", Lifecycle: "RESTRUCTURED", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 11000},
			{Ref: "HYP-ILLIQUID", Kind: "CORPORATE", Lifecycle: "ILLIQUID", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 12000},
			{Ref: "HYP-OFZ", Kind: "OFZ", Lifecycle: "ACTIVE", LotSize: 1, FaceKopecksPerLot: 100000, DurationBPSYears: 10000},
		},
		Observations: []Observation{
			{At: start, Quotes: makeQuotes(start, 100000, 98000, 99000, true)},
			{At: startFill, Quotes: makeQuotes(startFill, 100100, 97000, 99100, true)},
			{At: middle, Quotes: makeQuotes(middle, 101000, 20000, 100000, false), Events: []Event{event(middle, "HYP-DEFAULT", "DEFAULT", 0), event(middle, "HYP-MATURED", "PRINCIPAL", 100000), event(middle, "HYP-DELISTED", "DELIST", 0), event(middle, "HYP-RESTRUCTURED", "RESTRUCTURE", 0), event(middle, "HYP-OFZ", "COUPON", 5000)}},
			{At: middleFill, Quotes: makeQuotes(middleFill, 101100, 20000, 100100, false)},
			{At: end, Quotes: makeQuotes(end, 102000, 20000, 101000, false), Events: []Event{event(end, "HYP-DEFAULT", "RECOVERY", 20000), event(end, "HYP-OFZ", "COUPON", 5000)}},
		},
		Orders: []Order{
			{DecisionAt: start, InstrumentRef: "HYP-HEALTHY", Side: "SELL", Lots: 1, EvidenceRefs: []string{available(start, "quote:HYP-HEALTHY").SourceRef}},
			{DecisionAt: start, InstrumentRef: "HYP-OFZ", Side: "BUY", Lots: 2, EvidenceRefs: []string{available(start, "quote:HYP-OFZ").SourceRef}},
			{DecisionAt: start, InstrumentRef: "HYP-ILLIQUID", Side: "BUY", Lots: 1, EvidenceRefs: []string{available(start, "quote:HYP-ILLIQUID").SourceRef}},
		},
		Assumptions: Assumptions{CommissionBPS: 4, IncomeTaxBPS: 1500, SlippageBPS: 5, ImpactBPS: 5, ParticipationBPS: 1000, LatencySeconds: 5, MaxQuoteAgeSeconds: 60, CashYieldBPS: 0, RecoveryBPS: 2000, RecoveryDelayDays: 149, MaxOFZDurationGapBPSYears: 1000},
	}
}

// RunSynthetic accepts only the fixture's full frozen evaluation window. A
// partial interval would otherwise need a separately pinned opening portfolio.
func RunSynthetic(from, to time.Time) (Report, error) {
	in := SyntheticFixture()
	if from.Format("2006-01-02") != in.From.Format("2006-01-02") || to.Format("2006-01-02") != in.To.Format("2006-01-02") {
		return Report{}, ErrUnsupportedWindow
	}
	return Run(in)
}

var ErrUnsupportedWindow = &windowError{}

type windowError struct{}

func (*windowError) Error() string {
	return "synthetic replay supports only its full frozen evaluation window"
}
