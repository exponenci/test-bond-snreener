package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/policy/riskreview"
)

func TestRiskReviewCLIIsSyntheticOnly(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"risk-review-demo", "-config", "../../configs/local.example.json"},
		{"risk-review-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-run-id", "owner"},
	} {
		if err := run(args, logger); err == nil || !strings.Contains(err.Error(), "native mock mode") {
			t.Fatalf("unguarded command %v: %v", args, err)
		}
	}
	if err := run([]string{"risk-review-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-as-of", "not-a-date"}, logger); err == nil {
		t.Fatal("invalid as-of accepted")
	}
	var report riskreview.Report
	if err := json.Unmarshal(nativeCLI(t, "risk-review-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-json"), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Synthetic || report.RecommendationAllowed || report.OrdersAllowed || len(report.Entries) != 4 || report.Entries[0].State != "ACTIVE_DENY" {
		t.Fatalf("unsafe report: %+v", report)
	}
	for _, e := range report.Entries {
		if !e.BuyBlocked || e.DecisionReady {
			t.Fatalf("unsafe entry: %+v", e)
		}
	}
}
