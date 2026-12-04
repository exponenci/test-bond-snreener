package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/shorthorizon"
	"github.com/sigaziev/bond-screener/internal/config"
)

func TestShortHorizonCLIConfigFlagAndOutcome(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{Mode: "mock", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(dir, "state.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000, ShortHorizon: &shorthorizon.Settings{Mode: "swing", HorizonSessions: 1, LookbackSamples: 4, MinSamples: 2, MaxQuoteAgeSec: 300, MaxBarAgeSec: 86400, MinTurnoverLots: 1, MaxSpreadBPS: 100, SlippageBPS: 10, CommissionBPS: 4, CapitalGainTaxBPS: 1500}}
	write := func(name string, v any) string {
		t.Helper()
		path := filepath.Join(dir, name)
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cfgPath := write("config.json", cfg)
	asOf := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	calendar := shorthorizon.Calendar{SourceRef: "synthetic-calendar", PublishedAt: asOf.Add(-24 * time.Hour), RetrievedAt: asOf.Add(-23 * time.Hour), Complete: true, Dates: []string{"2026-01-05", "2026-01-06"}}
	marketPath := write("market.json", shorthorizon.Input{AsOf: asOf, SourceRef: "synthetic-empty", Synthetic: true, Calendar: calendar, Bonds: []shorthorizon.Bond{}})
	body := nativeCLI(t, "short-horizon", "-config", cfgPath, "-market-file", marketPath, "-strategy", "intraday", "-json")
	var report shorthorizon.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if report.Mode != "intraday" || report.DecisionReady || len(report.Rows) != 0 || report.InputSHA256 == "" {
		t.Fatalf("bad report: %+v", report)
	}
	signalPath := filepath.Join(dir, "signal.json")
	if err := os.WriteFile(signalPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	later := write("later.json", shorthorizon.Input{AsOf: asOf.Add(time.Hour), SourceRef: "synthetic-outcome", Synthetic: true, Calendar: calendar, Bonds: []shorthorizon.Bond{}})
	var outcome shorthorizon.OutcomeReport
	if err := json.Unmarshal(nativeCLI(t, "short-horizon-check", "-config", cfgPath, "-signal-file", signalPath, "-signal-market-file", marketPath, "-market-file", later, "-json"), &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.SignalInputSHA256 != report.InputSHA256 || outcome.DecisionReady {
		t.Fatalf("bad outcome: %+v", outcome)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := run([]string{"short-horizon", "-config", cfgPath, "-market-file", marketPath, "-strategy", "unknown"}, logger); err == nil {
		t.Fatal("unknown strategy accepted")
	}
}

func TestShortHorizonDocumentedExample(t *testing.T) {
	var report shorthorizon.Report
	signalBytes := nativeCLI(t, "short-horizon", "-config", "../../configs/local.example.json", "-market-file", "../../configs/short-horizon.synthetic.json", "-json")
	if err := json.Unmarshal(signalBytes, &report); err != nil {
		t.Fatal(err)
	}
	if !report.Synthetic || report.DecisionReady || len(report.Rows) != 1 || report.Rows[0].State != "RESEARCH_CANDIDATE" || report.Rows[0].TargetKopecks == nil || *report.Rows[0].TargetKopecks != 10200 || len(report.Rows[0].SessionTargets) != 3 {
		t.Fatalf("documented synthetic example changed: %+v", report)
	}
	signalPath := filepath.Join(t.TempDir(), "signal.json")
	if err := os.WriteFile(signalPath, signalBytes, 0600); err != nil {
		t.Fatal(err)
	}
	var outcome shorthorizon.OutcomeReport
	if err := json.Unmarshal(nativeCLI(t, "short-horizon-check", "-config", "../../configs/local.example.json", "-signal-file", signalPath, "-signal-market-file", "../../configs/short-horizon.synthetic.json", "-market-file", "../../configs/short-horizon.synthetic.later.json", "-json"), &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.DecisionReady || len(outcome.Rows) != 1 || outcome.Rows[0].State != "VISITED" || outcome.Rows[0].TargetKopecks != 10200 || outcome.Rows[0].MaxHighKopecks != 10200 || outcome.Rows[0].VisitBarAt.IsZero() || len(outcome.Rows[0].SessionOutcomes) != 3 || outcome.Rows[0].SessionOutcomes[0].State != "VISITED" || outcome.Rows[0].SessionOutcomes[1].State != "PENDING" || outcome.Rows[0].SessionOutcomes[2].State != "PENDING" {
		t.Fatalf("documented synthetic outcome changed: %+v", outcome)
	}
}
