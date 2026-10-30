package strategy

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/dated"
)

func fixture(t *testing.T) Input {
	t.Helper()
	in, err := SyntheticFixture()
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestSyntheticAlternatives(t *testing.T) {
	in := fixture(t)
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "ABSTAIN" || r.RecommendationAllowed || r.OrdersAllowed || len(r.Alternatives) != 7 {
		t.Fatalf("unsafe or incomplete result: %+v", r)
	}
	// Constants are hand-derived from the invented dirty quotes, two unequal bases,
	// 4 bp trade fees, 15% positive-gain/coupon estimate, and dated cash flows.
	want := []struct {
		kind                                    string
		cash, terminal, interim, terminalStress int64
	}{
		{"HOLD", 59402000, 60052186, 598000, 598000},
		{"BUY", 59101860, 60077515, 898140, 898140},
		{"REDUCE", 59700260, 60025728, 299740, 299740},
		{"SELL_TO_CASH", 59999120, 59999120, 880, 880},
		{"CASH", 59999120, 59999120, 880, 880},
		{"OFZ", 59398840, 60024340, 26320, 0},
		{"DEPOSIT", 6000000, 60004489, 880, 0},
	}
	for i, a := range r.Alternatives {
		w := want[i]
		if a.Kind != w.kind || !a.Priced || !a.PolicyPass || a.PostTradeCashKopecks != w.cash || a.TerminalNetKopecks != w.terminal || a.InterimStressLossKopecks != w.interim || a.TerminalStressLossKopecks != w.terminalStress {
			t.Errorf("%s mismatch: %+v want %+v", a.Kind, a, w)
		}
		if a.StressCapKopecks != 3000000 {
			t.Errorf("%s stress denominator changed", a.Kind)
		}
	}
	if r.BestNumericKind != "BUY" || !slices.Contains(r.ReasonCodes, "SELL_CASH_BENCHMARK_TIE") {
		t.Fatalf("best/tie diagnostics: %+v", r)
	}
	if r.Alternatives[2].Trades[0].TaxKopecks != 600 || r.Alternatives[3].Trades[0].FeeKopecks != 240 || r.Alternatives[1].Trades[0].FeeKopecks != 120 {
		t.Fatal("per-leg fee or unequal-basis positive-gain tax changed")
	}
}

func repinQuote(in *Input, ofz bool, mutate func(*Quote)) {
	x := &in.Corporate
	if ofz {
		x = &in.OFZ
	}
	var q Quote
	_ = json.Unmarshal(x.Quote.Raw, &q)
	mutate(&q)
	x.Quote = Pin(x.Quote.Ref, x.Quote.Version, q, x.Quote.PublishedAt, x.Quote.RetrievedAt, x.Quote.EffectiveFrom)
}

func TestFailClosedInputsAndCompleteness(t *testing.T) {
	t.Run("missing historical lot", func(t *testing.T) {
		in := fixture(t)
		in.HeldLots[0].ID = ""
		if _, err := Evaluate(in); err == nil {
			t.Fatal("missing lot accepted")
		}
	})
	t.Run("unknown pending orders", func(t *testing.T) {
		in := fixture(t)
		in.PendingOrdersKnown = false
		if _, err := Evaluate(in); err == nil {
			t.Fatal("unknown pending orders accepted")
		}
	})
	t.Run("unsettled opening cash", func(t *testing.T) {
		in := fixture(t)
		in.OpeningSettledKopecks--
		if _, err := Evaluate(in); err == nil {
			t.Fatal("unsettled opening cash accepted")
		}
	})
	t.Run("later settlement", func(t *testing.T) {
		in := fixture(t)
		repinQuote(&in, false, func(q *Quote) { q.SettlementAt = q.SettlementAt.Add(24 * time.Hour) })
		if _, err := Evaluate(in); err == nil {
			t.Fatal("future settlement funded buy")
		}
	})
	t.Run("missing deposit terms", func(t *testing.T) {
		in := fixture(t)
		in.Deposit = nil
		r, err := Evaluate(in)
		if err != nil || r.State != "ABSTAIN" || r.BestNumericKind != "" || r.Alternatives[6].Priced || !slices.Contains(r.ReasonCodes, "COMPARATOR_UNPRICED_DEPOSIT") {
			t.Fatalf("incomplete comparator promoted: %v %+v", err, r)
		}
	})
	t.Run("missing OFZ quote retains other comparators", func(t *testing.T) {
		in := fixture(t)
		in.OFZ.Quote.SHA256 = "invalid"
		r, err := Evaluate(in)
		if err != nil || !r.Alternatives[0].Priced || r.Alternatives[5].Priced || r.BestNumericKind != "" || !slices.Contains(r.Alternatives[5].ReasonCodes, "MATCHED_OFZ_UNPRICED") {
			t.Fatalf("OFZ gap erased other alternatives: %v %+v", err, r)
		}
	})
	t.Run("thin pre-horizon OFZ", func(t *testing.T) {
		in := fixture(t)
		repinQuote(&in, true, func(q *Quote) { q.BidDepthLots = 1 })
		r, err := Evaluate(in)
		if err != nil || r.Alternatives[5].PolicyPass || !slices.Contains(r.Alternatives[5].ReasonCodes, "STRESSED_EXIT_CAPACITY_UNPRICED") {
			t.Fatalf("thin current OFZ passed: %v %+v", err, r.Alternatives[5])
		}
	})
	t.Run("missing future exit", func(t *testing.T) {
		in := fixture(t)
		in.Corporate.Schedule.Exit = nil
		r, err := Evaluate(in)
		if err != nil || r.State != "ABSTAIN" || r.BestNumericKind != "" {
			t.Fatalf("missing exit promoted: %v %+v", err, r)
		}
	})
	t.Run("quote tamper", func(t *testing.T) {
		in := fixture(t)
		in.Corporate.Quote.Raw[0] ^= 1
		if _, err := Evaluate(in); err == nil {
			t.Fatal("tampered source accepted")
		}
	})
	t.Run("duplicate source key", func(t *testing.T) {
		in := fixture(t)
		in.Corporate.Quote.Raw = append([]byte(`{"observed_at":"2026-10-29T00:00:00Z",`), in.Corporate.Quote.Raw[1:]...)
		in.Corporate.Quote.SHA256 = hash(in.Corporate.Quote.Raw)
		if _, err := Evaluate(in); err == nil {
			t.Fatal("ambiguous source accepted")
		}
	})
	t.Run("duplicate dated exit key", func(t *testing.T) {
		in := fixture(t)
		exit := in.Corporate.Schedule.Exit
		exit.Raw = append([]byte(`{"depth_lots":3,`), exit.Raw[1:]...)
		exit.SHA256 = hash(exit.Raw)
		if _, err := Evaluate(in); err == nil {
			t.Fatal("ambiguous dated exit accepted")
		}
	})
	t.Run("overflow quote", func(t *testing.T) {
		in := fixture(t)
		repinQuote(&in, false, func(q *Quote) {
			q.BidDirtyKopecks = math.MaxInt64
			q.AskDirtyKopecks = math.MaxInt64
			q.BidCleanKopecks = math.MaxInt64 - q.AccruedKopecks
			q.AskCleanKopecks = q.BidCleanKopecks
		})
		if _, err := Evaluate(in); err == nil {
			t.Fatal("overflow accepted")
		}
	})
}

func TestStressOneKopeckBoundaryAndOverflow(t *testing.T) {
	cap, err := bpsFloor(10000, 500)
	if err != nil || cap != 500 {
		t.Fatalf("cap %d %v", cap, err)
	}
	for _, tc := range []struct {
		wealth, loss int64
		pass         bool
	}{{9500, 500, true}, {9499, 501, false}} {
		loss, err := shortfall(10000, tc.wealth)
		if err != nil || loss != tc.loss || (loss <= cap) != tc.pass {
			t.Fatalf("one-kopeck gate: %d %d %v", tc.wealth, loss, err)
		}
	}
	if _, err := shortfall(math.MaxInt64, math.MinInt64); err == nil {
		t.Fatal("shortfall overflow accepted")
	}
	if _, err := multiply(math.MaxInt64, 2); err == nil {
		t.Fatal("multiply overflow accepted")
	}
	if !interimCapacity(Quote{BidDepthLots: math.MaxInt64, TurnoverLotsPerDay: math.MaxInt64}, 2, SyntheticLimits()) {
		t.Fatal("large turnover capacity overflowed")
	}
}

func TestEngineStressOneKopeckBoundary(t *testing.T) {
	for _, tc := range []struct {
		nav    int64
		breach bool
	}{{11960000, false}, {11959999, true}} {
		in := fixture(t)
		in.OpeningNAVKopecks = tc.nav
		in.OpeningCashKopecks = tc.nav - 598000
		in.OpeningSettledKopecks = in.OpeningCashKopecks
		r, err := Evaluate(in)
		if err != nil {
			t.Fatal(err)
		}
		hold := r.Alternatives[0]
		if hold.InterimStressLossKopecks != 598000 || slices.Contains(hold.ReasonCodes, "INTERIM_STRESS_BREACH") != tc.breach || slices.Contains(hold.ReasonCodes, "TERMINAL_STRESS_BREACH") != tc.breach {
			t.Fatalf("one-kopeck engine gate nav=%d: %+v", tc.nav, hold)
		}
	}
}

func TestPartialReduceLotIDIsOrderInvariant(t *testing.T) {
	in := fixture(t)
	a, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	in.HeldLots[0], in.HeldLots[1] = in.HeldLots[1], in.HeldLots[0]
	b, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 1, 2, 3, 4, 5, 6} {
		if a.Alternatives[i].TerminalNetKopecks != b.Alternatives[i].TerminalNetKopecks || a.Alternatives[i].PostTradeCashKopecks != b.Alternatives[i].PostTradeCashKopecks {
			t.Fatalf("lot slice order changed %s economics", a.Alternatives[i].Kind)
		}
	}
	if b.Alternatives[2].Trades[0].TaxKopecks != 600 {
		t.Fatal("wrong lot was sold")
	}
	in.ReduceSaleLotID = "missing"
	if _, err := Evaluate(in); err == nil {
		t.Fatal("unresolved sale-lot policy accepted")
	}
}

func TestPerAlternativeExitAndDepositStress(t *testing.T) {
	in := fixture(t)
	var exit dated.ExitAssumption
	if err := json.Unmarshal(in.Corporate.Schedule.Exit.Raw, &exit); err != nil {
		t.Fatal(err)
	}
	exit.DepthLots = 2
	old := *in.Corporate.Schedule.Exit
	in.Corporate.Schedule.Exit = pointer(dated.Pin(old.SourceRef, old.Version, exit, old.PublishedAt, old.RetrievedAt, old.EffectiveFrom))
	r, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Alternatives[0].PolicyPass || r.Alternatives[1].PolicyPass || !slices.Contains(r.Alternatives[1].ReasonCodes, "STRESSED_EXIT_CAPACITY_UNPRICED") || !r.Alternatives[3].PolicyPass {
		t.Fatalf("global exit gate erased valid comparators: %+v", r.Alternatives)
	}

	in = fixture(t)
	var d DepositOffer
	if err := json.Unmarshal(in.Deposit.Raw, &d); err != nil {
		t.Fatal(err)
	}
	d.EarlyWithdrawalHaircutBPS = 600
	*in.Deposit = Pin(in.Deposit.Ref, in.Deposit.Version, d, in.Deposit.PublishedAt, in.Deposit.RetrievedAt, in.Deposit.EffectiveFrom)
	r, err = Evaluate(in)
	if err != nil || r.Alternatives[6].PolicyPass || !slices.Contains(r.Alternatives[6].ReasonCodes, "INTERIM_STRESS_BREACH") {
		t.Fatalf("early withdrawal haircut omitted: %v %+v", err, r.Alternatives[6])
	}
}

func TestProvisionalCapitalTaxIsNotNetOfSaleFriction(t *testing.T) {
	in := fixture(t)
	var q Quote
	if err := json.Unmarshal(in.Corporate.Quote.Raw, &q); err != nil {
		t.Fatal(err)
	}
	lot := TaxLot{ID: "near-flat", InstrumentRef: "hypothetical-corporate", BasisKopecks: q.BidDirtyKopecks - 1}
	trade, proceeds, err := sale(in, in.Corporate, q, []TaxLot{lot})
	if err != nil || trade.TaxKopecks != 1 || trade.FeeKopecks != 120 || trade.SlipKopecks != 20 || proceeds != 298859 {
		t.Fatalf("provisional tax/friction edge: %v %+v %d", err, trade, proceeds)
	}
	if proceeds >= lot.BasisKopecks {
		t.Fatal("edge fixture failed to create net-of-friction loss")
	}
}
