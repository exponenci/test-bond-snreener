package replay

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSyntheticFixtureIsFrozenAndInsufficient(t *testing.T) {
	in := SyntheticFixture()
	r, err := Run(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != StateInsufficient || !r.Synthetic || r.InputSHA256 == "" || r.ParameterVersion == "" {
		t.Fatalf("unsafe replay status: %+v", r)
	}
	if len(r.Universe) != 7 || r.MissedFills != 1 || r.DefaultLossKopecks != 80000 {
		t.Fatalf("missing survivorship/fill/default evidence: universe=%d missed=%d default=%d", len(r.Universe), r.MissedFills, r.DefaultLossKopecks)
	}
	if r.Strategy.State != StateOK || r.Strategy.ExpectedShortfall.State != StateUndefined || r.Strategy.Calibration.State != StateUndefined {
		t.Fatalf("metrics overclaim: %+v", r.Strategy)
	}
	if r.Strategy.StartNAVKopecks != 30197722 {
		t.Fatalf("independent opening net-liquidation fixture mismatch: got %d", r.Strategy.StartNAVKopecks)
	}
	if r.CashBenchmark.StartNAVKopecks != r.Strategy.StartNAVKopecks || r.OFZBenchmark.StartNAVKopecks != r.Strategy.StartNAVKopecks || r.UnchangedBenchmark.StartNAVKopecks != r.Strategy.StartNAVKopecks {
		t.Fatal("benchmarks do not share net starting capital")
	}
	r2, err := Run(SyntheticFixture())
	if err != nil {
		t.Fatal(err)
	}
	if r.InputSHA256 != r2.InputSHA256 || r.Strategy.EndNAVKopecks != r2.Strategy.EndNAVKopecks {
		t.Fatal("same input not reproducible")
	}
}

func TestTemporalLeakageAndFrozenWindow(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Input)
	}{
		{"late publication", func(in *Input) { in.Observations[0].Quotes[0].Available.PublishedAt = in.From.Add(time.Second) }},
		{"late retrieval", func(in *Input) { in.Observations[0].Quotes[0].Available.RetrievedAt = in.From.Add(time.Second) }},
		{"future effective", func(in *Input) { in.Observations[0].Quotes[0].Available.EffectiveAt = in.From.Add(time.Second) }},
		{"publication after retrieval", func(in *Input) { in.Observations[0].Quotes[0].Available.PublishedAt = in.From.Add(-time.Millisecond) }},
		{"unfrozen parameters", func(in *Input) { in.ParametersFrozenAt = in.From.Add(time.Second) }},
		{"unseen decision citation", func(in *Input) { in.Orders[0].EvidenceRefs = []string{"hypothetical:future"} }},
		{"wrong instrument citation", func(in *Input) {
			in.Orders[0].EvidenceRefs = []string{in.Observations[0].Quotes[1].Available.SourceRef}
		}},
		{"old effective quote freshly retrieved", func(in *Input) { in.Observations[0].Quotes[0].Available.EffectiveAt = in.From.Add(-24 * time.Hour) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := SyntheticFixture()
			tc.change(&in)
			if _, err := Run(in); err == nil {
				t.Fatal("accepted look-ahead or unpinned evidence")
			}
		})
	}
	in := SyntheticFixture()
	if _, err := RunSynthetic(in.From.AddDate(0, 0, 1), in.To); err != ErrUnsupportedWindow {
		t.Fatalf("partial fixture window accepted: %v", err)
	}
}

func TestEventIdentityAndLifecycleGate(t *testing.T) {
	t.Run("duplicate event id", func(t *testing.T) {
		in := SyntheticFixture()
		e := in.Observations[2].Events[0]
		in.Observations[4].Events = append(in.Observations[4].Events, e)
		if _, err := Run(in); err == nil {
			t.Fatal("duplicate event credited twice")
		}
	})
	t.Run("defaulted unheld instrument buy", func(t *testing.T) {
		in := SyntheticFixture()
		at := in.Observations[2].At
		in.Orders = append(in.Orders, Order{DecisionAt: at, InstrumentRef: "HYP-DEFAULT", Side: "BUY", Lots: 1, EvidenceRefs: []string{in.Observations[2].Events[0].Available.SourceRef}})
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		f := r.Fills[len(r.Fills)-1]
		if f.Status != "MISSED" || f.Reason != "INSTRUMENT_LIFECYCLE_BLOCKED" {
			t.Fatalf("post-default buy not blocked: %+v", f)
		}
	})
	t.Run("delisted unheld instrument buy", func(t *testing.T) {
		in := SyntheticFixture()
		at := in.Observations[2].At
		in.Observations[3].Quotes = append(in.Observations[3].Quotes, Quote{InstrumentRef: "HYP-DELISTED", Available: Availability{PublishedAt: at, EffectiveAt: at, RetrievedAt: at, SourceRef: "hypothetical:stale-delist"}, BidKopecks: 100000, AskKopecks: 101000, BidDepthLots: 10, AskDepthLots: 10, TurnoverLots: 100})
		in.Orders = append(in.Orders, Order{DecisionAt: at, InstrumentRef: "HYP-DELISTED", Side: "BUY", Lots: 1, EvidenceRefs: []string{in.Observations[2].Events[2].Available.SourceRef}})
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		f := r.Fills[len(r.Fills)-1]
		if f.Status != "MISSED" || f.Reason != "INSTRUMENT_LIFECYCLE_BLOCKED" {
			t.Fatalf("post-delist buy not blocked: %+v", f)
		}
	})
}

func TestRecoveryTimingAndNoRecovery(t *testing.T) {
	t.Run("no recovery by horizon", func(t *testing.T) {
		in := SyntheticFixture()
		in.Observations[4].Events = nil
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		if r.DefaultLossKopecks != 100000 {
			t.Fatalf("credited unavailable recovery: %d", r.DefaultLossKopecks)
		}
	})
	t.Run("recovery after delay", func(t *testing.T) {
		r, err := Run(SyntheticFixture())
		if err != nil {
			t.Fatal(err)
		}
		if r.DefaultLossKopecks != 80000 {
			t.Fatalf("wrong realized recovery loss: %d", r.DefaultLossKopecks)
		}
	})
	t.Run("premature recovery", func(t *testing.T) {
		in := SyntheticFixture()
		in.Assumptions.RecoveryDelayDays = 150
		if _, err := Run(in); err == nil || !strings.Contains(err.Error(), "recovery before") {
			t.Fatalf("accepted premature recovery: %v", err)
		}
	})
	t.Run("recovery without default", func(t *testing.T) {
		in := SyntheticFixture()
		in.Observations[2].Events = in.Observations[2].Events[1:]
		if _, err := Run(in); err == nil {
			t.Fatal("accepted unsourced recovery")
		}
	})
	t.Run("recovery amount disagreement", func(t *testing.T) {
		in := SyntheticFixture()
		in.Observations[4].Events[0].AmountKopecks++
		if _, err := Run(in); err == nil {
			t.Fatal("accepted arbitrary recovery amount")
		}
	})
}

func TestAmortizationAndSameDayPayments(t *testing.T) {
	t.Run("partial principal rejected", func(t *testing.T) {
		in := SyntheticFixture()
		in.Observations[2].Events[1].AmountKopecks = 50000
		if _, err := Run(in); err == nil || !strings.Contains(err.Error(), "partial amortization") {
			t.Fatalf("silently retired remaining principal: %v", err)
		}
	})
	t.Run("coupon plus full principal order independent", func(t *testing.T) {
		in := SyntheticFixture()
		at := in.Observations[2].At
		coupon := Event{ID: "hypothetical:matured-coupon", InstrumentRef: "HYP-MATURED", Kind: "COUPON", AmountKopecks: 1000, Available: Availability{PublishedAt: at.Add(-time.Minute), EffectiveAt: at.Add(-time.Minute), RetrievedAt: at.Add(-time.Second), SourceRef: "hypothetical:matured-coupon"}}
		in.InitialHoldings = append(in.InitialHoldings, Holding{InstrumentRef: "HYP-MATURED", Lots: 1, TaxBasisKopecksLot: 100000})
		for i := range in.Observations {
			in.Observations[i].Quotes = append(in.Observations[i].Quotes, Quote{InstrumentRef: "HYP-MATURED", Available: Availability{PublishedAt: in.Observations[i].At.Add(-time.Minute), EffectiveAt: in.Observations[i].At.Add(-time.Minute), RetrievedAt: in.Observations[i].At.Add(-time.Second), SourceRef: "hypothetical:matured-quote"}, BidKopecks: 100000, AskKopecks: 100500, BidDepthLots: 1000, AskDepthLots: 1000, TurnoverLots: 10000})
		}
		in.Observations[2].Events = append(in.Observations[2].Events, coupon)
		r1, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		es := in.Observations[2].Events
		es[1], es[len(es)-1] = es[len(es)-1], es[1]
		r2, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		if r1.Strategy.EndNAVKopecks != r2.Strategy.EndNAVKopecks {
			t.Fatal("same-day coupon/principal depends on provider order")
		}
	})
}

func TestFillAndComparatorCapacity(t *testing.T) {
	t.Run("missed fill", func(t *testing.T) {
		r, err := Run(SyntheticFixture())
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range r.Fills {
			if f.InstrumentRef == "HYP-ILLIQUID" && f.Status == "MISSED" {
				found = true
			}
		}
		if !found {
			t.Fatal("illiquid buy filled")
		}
	})
	t.Run("OFZ opening depth", func(t *testing.T) {
		in := SyntheticFixture()
		for i := range in.Observations[0].Quotes {
			if in.Observations[0].Quotes[i].InstrumentRef == "HYP-OFZ" {
				in.Observations[0].Quotes[i].AskDepthLots = 0
			}
		}
		if _, err := Run(in); err == nil || !strings.Contains(err.Error(), "OFZ benchmark purchase exceeds") {
			t.Fatalf("OFZ comparator ignored depth: %v", err)
		}
	})
	t.Run("held bid depth", func(t *testing.T) {
		in := SyntheticFixture()
		for i := range in.Observations[0].Quotes {
			if in.Observations[0].Quotes[i].InstrumentRef == "HYP-HEALTHY" {
				in.Observations[0].Quotes[i].BidDepthLots = 0
			}
		}
		if _, err := Run(in); err == nil || !strings.Contains(err.Error(), "bid capacity") {
			t.Fatalf("illiquid NAV priced: %v", err)
		}
	})
	t.Run("aggregate fee", func(t *testing.T) {
		in := SyntheticFixture()
		in.InitialHoldings[0].Lots = 10
		in.InitialHoldings[1].Lots = 10
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		ofz := r.OFZBenchmark
		if ofz.EndNAVKopecks <= 0 {
			t.Fatal("OFZ benchmark unpriced")
		}
		price := int64(99600) // Opening ask 99,500 plus ten-basis-point adverse execution.
		gross, err := mul(ofz.OpeningLots, price)
		if err != nil {
			t.Fatal(err)
		}
		fee, err := bpsCeil(gross, 4)
		if err != nil {
			t.Fatal(err)
		}
		per, err := bpsCeil(price, 4)
		if err != nil {
			t.Fatal(err)
		}
		if ofz.OpeningFeeKopecks != fee || fee >= per*ofz.OpeningLots {
			t.Fatalf("aggregate fee mismatch: lots=%d actual=%d expected=%d per-lot-total=%d", ofz.OpeningLots, ofz.OpeningFeeKopecks, fee, per*ofz.OpeningLots)
		}
		if math.IsNaN(ofz.AnnualizedNetReturn.Value) {
			t.Fatal("invalid benchmark metric")
		}
		if ofz.OpeningLots >= int64(r.Strategy.StartNAVKopecks/price)-1 {
			t.Fatal("OFZ comparator invested cash reserve instead of starting bond sleeve")
		}
	})
	t.Run("held turnover cap", func(t *testing.T) {
		in := SyntheticFixture()
		for i := range in.Observations[0].Quotes {
			if in.Observations[0].Quotes[i].InstrumentRef == "HYP-HEALTHY" {
				in.Observations[0].Quotes[i].TurnoverLots = 1
			}
		}
		if _, err := Run(in); err == nil || !strings.Contains(err.Error(), "bid capacity") {
			t.Fatalf("held turnover ignored: %v", err)
		}
	})
}

func TestExecutionWindowAndOverflow(t *testing.T) {
	t.Run("expired execution observation", func(t *testing.T) {
		in := SyntheticFixture()
		in.Observations = append(in.Observations[:1], in.Observations[2:]...)
		in.Orders = in.Orders[:1]
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Fills) != 1 || r.Fills[0].Reason != "EXECUTION_WINDOW_EXPIRED" {
			t.Fatalf("months-late fill accepted: %+v", r.Fills)
		}
	})
	t.Run("no borrowing", func(t *testing.T) {
		in := SyntheticFixture()
		in.Orders = []Order{{DecisionAt: in.From, InstrumentRef: "HYP-OFZ", Side: "BUY", Lots: 500, EvidenceRefs: []string{in.Observations[0].Quotes[1].Available.SourceRef}}}
		r, err := Run(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Fills) != 1 || r.Fills[0].Status != "MISSED" || r.Fills[0].Reason != "INSUFFICIENT_CASH_NO_BORROWING" {
			t.Fatalf("borrowed cash in replay: %+v", r.Fills)
		}
	})
	t.Run("money overflow", func(t *testing.T) {
		in := SyntheticFixture()
		in.InitialCashKopecks = math.MaxInt64
		if _, err := Run(in); err == nil {
			t.Fatal("money overflow accepted")
		}
	})
}

func TestSameInstantDifferentTimezoneOrder(t *testing.T) {
	baseline, err := Run(SyntheticFixture())
	if err != nil {
		t.Fatal(err)
	}
	in := SyntheticFixture()
	in.Orders[0].DecisionAt = in.Orders[0].DecisionAt.In(time.FixedZone("MSK", 3*60*60))
	r, err := Run(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Fills) != len(baseline.Fills) || r.Fills[0].Status != "FILLED" || r.Strategy.EndNAVKopecks != baseline.Strategy.EndNAVKopecks {
		t.Fatalf("same instant lost timezone order: %+v", r.Fills)
	}
}

func TestSharedQuoteLiquidity(t *testing.T) {
	in := SyntheticFixture()
	a := in.Assumptions
	at := in.Observations[1].At
	q := in.Observations[1].Quotes[0]
	q.BidDepthLots = 1
	q.AskDepthLots = 1
	q.TurnoverLots = 20 // 10% cap = two lots, shared across sides.
	quotes := map[string]Quote{q.InstrumentRef: q}
	cap := map[string]*quoteCapacity{q.InstrumentRef: {bidLots: 1, askLots: 1, turnoverLots: 2, initialTurnoverLots: 2}}
	positions := map[string]*position{q.InstrumentRef: {lots: 2, basis: 100000}}
	state := map[string]string{q.InstrumentRef: "ACTIVE"}
	cash := int64(30000000)
	sell := Order{InstrumentRef: q.InstrumentRef, Side: "SELL", Lots: 1}
	f1, _, _, _, _, _, err := execute(sell, at, quotes, cap, positions, state, &cash, a)
	if err != nil {
		t.Fatal(err)
	}
	f2, _, _, _, _, _, err := execute(sell, at, quotes, cap, positions, state, &cash, a)
	if err != nil {
		t.Fatal(err)
	}
	if f1.Status != "FILLED" || f2.Status != "MISSED" || cap[q.InstrumentRef].bidLots != 0 || cap[q.InstrumentRef].turnoverLots != 1 {
		t.Fatalf("bid depth reused: first=%+v second=%+v cap=%+v", f1, f2, cap[q.InstrumentRef])
	}
	buy := Order{InstrumentRef: q.InstrumentRef, Side: "BUY", Lots: 1}
	// The remaining held lot forbids a second tax lot; clear it solely to
	// isolate the shared bid/ask turnover budget in this unit test.
	positions[q.InstrumentRef].lots = 0
	f3, _, _, _, _, _, err := execute(buy, at, quotes, cap, positions, state, &cash, a)
	if err != nil {
		t.Fatal(err)
	}
	if f3.Status != "FILLED" || cap[q.InstrumentRef].turnoverLots != 0 {
		t.Fatalf("joint turnover not consumed: %+v %+v", f3, cap[q.InstrumentRef])
	}
	positions[q.InstrumentRef].lots = 0
	f4, _, _, _, _, _, err := execute(buy, at, quotes, cap, positions, state, &cash, a)
	if err != nil {
		t.Fatal(err)
	}
	if f4.Status != "MISSED" || cap[q.InstrumentRef].turnoverLots != 0 {
		t.Fatalf("turnover reused: %+v %+v", f4, cap[q.InstrumentRef])
	}
}

func TestOFZDiscountRedemptionTaxAndSameDayCoupon(t *testing.T) {
	in := SyntheticFixture()
	at := in.To
	principal := Event{ID: "hypothetical:ofz-full-redemption", InstrumentRef: "HYP-OFZ", Kind: "PRINCIPAL", AmountKopecks: 100000, Available: Availability{PublishedAt: at.Add(-time.Minute), EffectiveAt: at.Add(-time.Minute), RetrievedAt: at.Add(-time.Second), SourceRef: "hypothetical:ofz-redemption"}}
	in.Observations[4].Events = append([]Event{principal}, in.Observations[4].Events...)
	r1, err := Run(in)
	if err != nil {
		t.Fatal(err)
	}
	if r1.OFZBenchmark.OpeningLots != 1 {
		t.Fatalf("maturity erased opening lots: %d", r1.OFZBenchmark.OpeningLots)
	}
	openingPrice := int64(99600)
	openingCost, err := mul(r1.OFZBenchmark.OpeningLots, openingPrice)
	if err != nil {
		t.Fatal(err)
	}
	openingCost, err = add(openingCost, r1.OFZBenchmark.OpeningFeeKopecks)
	if err != nil {
		t.Fatal(err)
	}
	couponNet := int64(2*(5000-750)) * r1.OFZBenchmark.OpeningLots
	principalGross := int64(100000) * r1.OFZBenchmark.OpeningLots
	principalBasis := openingPrice * r1.OFZBenchmark.OpeningLots
	capitalTax, err := bpsCeil(principalGross-principalBasis, 1500)
	if err != nil {
		t.Fatal(err)
	}
	expected := r1.OFZBenchmark.StartNAVKopecks - openingCost + couponNet + principalGross - capitalTax
	if r1.OFZBenchmark.EndNAVKopecks != expected {
		t.Fatalf("OFZ maturity omitted coupon or capital tax: got %d want %d", r1.OFZBenchmark.EndNAVKopecks, expected)
	}
	es := in.Observations[4].Events
	es[0], es[len(es)-1] = es[len(es)-1], es[0]
	r2, err := Run(in)
	if err != nil {
		t.Fatal(err)
	}
	if r1.OFZBenchmark.EndNAVKopecks != r2.OFZBenchmark.EndNAVKopecks {
		t.Fatal("OFZ coupon/principal depends on provider event order")
	}
}
