package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/policyvariants"
)

func TestPolicyVariantsCLIRequiresExplicitMockFixture(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"policy-variants-demo", "-config", "../../configs/local.example.json"},
		{"policy-variants-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-run-id", "owner"},
	} {
		if err := run(args, logger); err == nil || !strings.Contains(err.Error(), "requires native mock mode") {
			t.Fatalf("unguarded command %v: %v", args, err)
		}
	}
	var report policyvariants.Report
	if err := json.Unmarshal(nativeCLI(t, "policy-variants-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture", "-json"), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Synthetic || report.RecommendationAllowed || report.OrdersAllowed || len(report.Results) != 26 {
		t.Fatalf("unsafe report: %+v", report)
	}
	human := string(nativeCLI(t, "policy-variants-demo", "-config", "../../configs/local.example.json", "-synthetic-fixture"))
	if !strings.Contains(human, "5% modeled stress is fixed") || !strings.Contains(human, "DURATION_0_6Y") || !strings.Contains(human, "No real market data") {
		t.Fatal("misleading human output")
	}
}
