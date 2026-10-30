package walkforward

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/replay"
)

func fixtureSources(t *testing.T) ([]byte, []json.RawMessage, []windowSource) {
	t.Helper()
	b, err := frozenFS.ReadFile("testdata/windows.json")
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := decodeStrict(b, &m); err != nil {
		t.Fatal(err)
	}
	var sources []windowSource
	for _, raw := range m.Windows {
		var s windowSource
		if err := decodeStrict(raw, &s); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, s)
	}
	return b, m.Windows, sources
}

func TestFrozenMultiWindowReplay(t *testing.T) {
	r, err := RunFrozen()
	if err != nil {
		t.Fatal(err)
	}
	if r.State != replay.StateInsufficient || r.SourceSHA256 != frozenSHA256 || hash(r.SourceBytes) != frozenSHA256 || r.ReplayVersion != replay.Version || len(r.Windows) != 2 {
		t.Fatalf("unsafe corpus status: %+v", r)
	}
	if r.Windows[0].OpeningNAVKopecks == r.Windows[1].OpeningNAVKopecks {
		t.Fatal("windows share an opening NAV")
	}
	goldens := []struct {
		id                                                string
		start, strategyEnd, cashEnd, ofzEnd, unchangedEnd int64
		fee, tax, slippageImpact, defaultLoss             int64
		sellPrice, buyPrice, sellFee, buyFee, sellTax     int64
	}{
		{"HYP-WINDOW-2026-NOV", 30197722, 30121747, 30197722, 30199595, 30121572, 80, 150, 201, 80000, 99999, 99700, 40, 40, 0},
		{"HYP-WINDOW-2027-FEB", 40198150, 40161658, 40198150, 40198322, 40104853, 82, 300, 204, 0, 101997, 100201, 41, 41, 300},
	}
	for i, w := range r.Windows {
		g := goldens[i]
		if w.ID != g.id || w.OpeningNAVKopecks != g.start || w.Report.Strategy.EndNAVKopecks != g.strategyEnd || w.Report.CashBenchmark.EndNAVKopecks != g.cashEnd || w.Report.OFZBenchmark.EndNAVKopecks != g.ofzEnd || w.Report.UnchangedBenchmark.EndNAVKopecks != g.unchangedEnd || w.Report.CommissionKopecks != g.fee || w.Report.TaxKopecks != g.tax || w.Report.SlippageImpactKopecks != g.slippageImpact || w.Report.DefaultLossKopecks != g.defaultLoss {
			t.Fatalf("window %s disagrees with independently calculated kopeck golden: %+v", w.ID, w.Report)
		}
		if len(w.Report.Fills) != 3 || w.Report.Fills[0].Status != "FILLED" || w.Report.Fills[0].Side != "SELL" || w.Report.Fills[0].PriceKopecksLot != g.sellPrice || w.Report.Fills[0].FeeKopecks != g.sellFee || w.Report.Fills[0].TaxKopecks != g.sellTax || w.Report.Fills[1].Status != "FILLED" || w.Report.Fills[1].Side != "BUY" || w.Report.Fills[1].PriceKopecksLot != g.buyPrice || w.Report.Fills[1].FeeKopecks != g.buyFee || w.Report.Fills[1].TaxKopecks != 0 || w.Report.Fills[2].Status != "MISSED" || w.Report.Fills[2].Reason != "NO_DEPTH_TURNOVER_OR_AVAILABLE_POSITION" {
			t.Fatalf("window %s disagrees with independently calculated fill golden: %+v", w.ID, w.Report.Fills)
		}
		if w.Report.State != replay.StateInsufficient || w.Report.Synthetic != true || w.Report.InputSHA256 == "" || w.SourceSHA256 == "" || w.Report.MissedFills == 0 {
			t.Fatalf("window omitted replay diagnostics: %+v", w)
		}
		if w.Report.Strategy.StartNAVKopecks != w.OpeningNAVKopecks || w.Report.CashBenchmark.StartNAVKopecks != w.OpeningNAVKopecks || w.Report.OFZBenchmark.StartNAVKopecks != w.OpeningNAVKopecks || w.Report.UnchangedBenchmark.StartNAVKopecks != w.OpeningNAVKopecks {
			t.Fatalf("benchmark starts diverged: %+v", w)
		}
		for _, s := range []replay.Summary{w.Report.Strategy, w.Report.CashBenchmark, w.Report.OFZBenchmark, w.Report.UnchangedBenchmark} {
			if s.AnnualizedNetReturn.State != replay.StateUndefined || s.ExpectedShortfall.State != replay.StateUndefined || s.Calibration.State != replay.StateUndefined {
				t.Fatalf("sparse metrics overclaim: %+v", s)
			}
		}
		if len(w.Report.Universe) < 5 || w.Report.Strategy.Turnover.State != replay.StateOK || w.Report.Strategy.LiquidityConsumption.State != replay.StateOK {
			t.Fatalf("missing cost/universe diagnostics: %+v", w)
		}
	}
	if len(r.Windows[0].Report.Universe) != 7 || len(r.Windows[1].Report.Universe) != 5 || !reflect.DeepEqual(r.Windows[1].PriorTerminalExcluded, []string{"HYP-DEFAULT", "HYP-MATURED"}) {
		t.Fatal("terminal instruments were not carried forward as excluded")
	}
	if r.Windows[0].Report.DefaultLossKopecks != 80000 || r.Windows[0].Report.CommissionKopecks <= 0 || r.Windows[0].Report.SlippageImpactKopecks <= 0 || r.Windows[1].Report.TaxKopecks <= 0 {
		t.Fatalf("missing costs or recovery attribution: %+v", r.Windows)
	}
	if r.AnnualizedHeadline.State != replay.StateUndefined || r.CrossWindowES.State != replay.StateUndefined || r.Calibration.State != replay.StateUndefined {
		t.Fatal("unqualified cross-window headline")
	}
	again, err := RunFrozen()
	if err != nil || !reflect.DeepEqual(r, again) {
		t.Fatalf("frozen replay is not deterministic: %v", err)
	}
}

func TestFrozenSourceAndWindowGuards(t *testing.T) {
	b, raws, sources := fixtureSources(t)
	tampered := append([]byte(nil), b...)
	tampered[len(tampered)-3] ^= 1
	if _, err := runBytes(tampered); err == nil || !strings.Contains(err.Error(), "bytes changed") {
		t.Fatalf("corrupt fixture accepted: %v", err)
	}
	caseRun := func(name string, mutate func([]windowSource), want string) {
		t.Run(name, func(t *testing.T) {
			copySources := append([]windowSource(nil), sources...)
			copySources[0] = sources[0]
			copySources[1] = sources[1]
			mutate(copySources)
			_, err := runSources(b, raws, copySources)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("unsafe window accepted: %v", err)
			}
		})
	}
	caseRun("overlap", func(ws []windowSource) { ws[1].From = ws[0].To }, "overlapping")
	caseRun("parameter freeze drift", func(ws []windowSource) { ws[1].ParametersFrozenAt = ws[1].From.Add(time.Second) }, "unfrozen")
	caseRun("reused opening", func(ws []windowSource) {
		ws[1].InitialCashKopecks = ws[0].InitialCashKopecks
		ws[1].InitialHoldings = ws[0].InitialHoldings
	}, "reused prior opening")
	caseRun("missing lifecycle", func(ws []windowSource) {
		ws[1].Observations = append([]observationSource(nil), ws[1].Observations...)
		ws[1].Observations[2].Events = nil
	}, "lacks DELIST")
	caseRun("missing held mark", func(ws []windowSource) {
		ws[1].Observations = append([]observationSource(nil), ws[1].Observations...)
		ws[1].Observations[3].Quotes = append([]quoteTuple(nil), ws[1].Observations[3].Quotes[1:]...)
	}, "missing fresh bid mark")
	caseRun("missing depth", func(ws []windowSource) {
		ws[0].Observations = append([]observationSource(nil), ws[0].Observations...)
		ws[0].Observations[0].Quotes = append([]quoteTuple(nil), ws[0].Observations[0].Quotes...)
		ws[0].Observations[0].Quotes[0].Depth = 0
	}, "bid capacity")
	caseRun("prior terminal reactivation", func(ws []windowSource) {
		ws[1].Instruments = append([]instrumentSource(nil), ws[1].Instruments...)
		ws[1].Instruments = append(ws[1].Instruments, instrumentSource{Ref: "HYP-DEFAULT", Kind: "CORPORATE", LotSize: 1, FaceKopecks: 100000, DurationBPSYears: 10000})
	}, "would reactivate")
	caseRun("later-published source", func(ws []windowSource) {
		ws[0].Observations = append([]observationSource(nil), ws[0].Observations...)
		ws[0].Observations[0].Available.PublishedAt = ws[0].From.Add(time.Second)
	}, "look-ahead quote")
	caseRun("later-retrieved source", func(ws []windowSource) {
		ws[0].Observations = append([]observationSource(nil), ws[0].Observations...)
		ws[0].Observations[2].Available.RetrievedAt = ws[0].To.Add(time.Second)
	}, "look-ahead quote")
}

func TestPointInTimeLifecycleAndLateFacts(t *testing.T) {
	_, _, sources := fixtureSources(t)
	in, err := build(sources[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range in.Instruments {
		if x.Lifecycle != "ACTIVE" {
			t.Fatalf("future lifecycle label leaked: %+v", x)
		}
	}
	base, err := replay.Run(in)
	if err != nil {
		t.Fatal(err)
	}
	// A later lifecycle outcome for an unheld issue cannot rewrite an earlier fill.
	changed, err := build(sources[0])
	if err != nil {
		t.Fatal(err)
	}
	changed.Observations[2].Events[1].Kind = "DELIST"
	changed.Observations[2].Events[1].AmountKopecks = 0
	other, err := replay.Run(changed)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(base.Fills, other.Fills) || base.Strategy.Points[0] != other.Strategy.Points[0] {
		t.Fatal("later unheld lifecycle changed earlier decision/fill")
	}
	malformed := bytes.Replace([]byte(`{"version":"x"}`), []byte(`"x"`), []byte(`"x","extra":1`), 1)
	var m manifest
	if err := decodeStrict(malformed, &m); err == nil {
		t.Fatal("unknown fixture field accepted")
	}
}
