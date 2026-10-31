package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/fundcash"
)

func TestFundCashCLIRequiresExplicitSyntheticFixture(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"fund-cash-demo", "-config", "../../configs/local.example.json"},
		{"fund-cash-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-run-id", "owner"},
	} {
		if err := run(args, logger); err == nil || !strings.Contains(err.Error(), "requires native mock mode") {
			t.Fatalf("unguarded command %v: %v", args, err)
		}
	}
	var report fundcash.ResearchReport
	if err := json.Unmarshal(nativeCLI(t, "fund-cash-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-json"), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Synthetic || report.RecommendationAllowed || report.OrdersAllowed || len(report.Scenarios) != 4 || report.Scenarios[0].State != "ABSTAIN" {
		t.Fatalf("unsafe CLI report: %+v", report)
	}
	output := string(nativeCLI(t, "fund-cash-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture"))
	if !strings.Contains(output, "purchase gross 15000.00 RUB") || !strings.Contains(output, "hypothetical exit gross 15600.00 RUB") || !strings.Contains(output, "no real TMON return") {
		t.Fatalf("misleading human output: %s", output)
	}
}
