package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
)

func TestOptimizerDemoCLIRequiresExplicitFixtureAndNoCapture(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"optimizer-demo", "-config", "../../configs/local.example.json"},
		{"optimizer-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-run-id", "owner-run"},
	} {
		if err := run(args, logger); err == nil || !strings.Contains(err.Error(), "requires -synthetic-fixture") {
			t.Fatalf("unguarded command %v: %v", args, err)
		}
	}
	var demo app.OptimizerDemo
	if err := json.Unmarshal(nativeCLI(t, "optimizer-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-json"), &demo); err != nil {
		t.Fatal(err)
	}
	if !demo.Synthetic || demo.RecommendationAllowed || demo.OrdersAllowed || demo.Result.ResultSHA256 == "" {
		t.Fatalf("unsafe CLI result: %+v", demo)
	}
	var out bytes.Buffer
	if err := writeOptimizerDemo(&out, demo, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Hypothetical synthetic optimizer", "Recommendations and orders: disabled", "Best bounded fixture allocation", "Constraint slack LIQUIDATION_DAYS:", demo.Result.ResultSHA256} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("CLI text missing %q: %s", want, out.String())
		}
	}
}

func TestOptimizerDemoDoesNotOpenConfiguredBrokerStore(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "postgres", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var demo app.OptimizerDemo
	if err := json.Unmarshal(nativeCLI(t, "optimizer-demo", "-config", path, "-synthetic-fixture", "-json"), &demo); err != nil || !demo.Synthetic || demo.RecommendationAllowed {
		t.Fatalf("optimizer demo touched configured store or lost synthetic boundary: %+v %v", demo, err)
	}
}
