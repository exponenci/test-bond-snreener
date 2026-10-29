package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func TestHypotheticalDecisionCLIRequiresPinnedExplicitFixture(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	path := filepath.Join(t.TempDir(), "config.json")
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	m, err := workflow.New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"hypothetical-decision-build", "-config", path, "-run-id", m.RunID},
		{"hypothetical-decision", "-config", path, "-synthetic-fixture"},
		{"hypothetical-decision", "-config", path, "-synthetic-fixture", "-run-id", "../escape"},
	} {
		if err := run(args, logger); err == nil {
			t.Fatalf("unguarded hypothetical command accepted: %v", args)
		}
	}
	var d workflow.SyntheticDecision
	if err := json.Unmarshal(nativeCLI(t, "hypothetical-decision-build", "-config", path, "-synthetic-fixture", "-run-id", m.RunID, "-json"), &d); err != nil || d.ParentRunID != m.RunID || d.RecommendationAllowed || d.OrdersAllowed {
		t.Fatalf("build failed or unsafe: %v %+v", err, d)
	}
	var read workflow.SyntheticDecision
	if err := json.Unmarshal(nativeCLI(t, "hypothetical-decision", "-config", path, "-synthetic-fixture", "-run-id", m.RunID, "-json"), &read); err != nil || read.SHA256 != d.SHA256 {
		t.Fatalf("pinned readback mismatch: %v", err)
	}
	if err := json.Unmarshal(nativeCLI(t, "hypothetical-decision-replay", "-config", path, "-synthetic-fixture", "-run-id", m.RunID, "-json"), &read); err != nil || read.SHA256 != d.SHA256 {
		t.Fatalf("decision replay mismatch: %v", err)
	}
	drift := cfg
	drift.CommissionBPS++
	b, _ = json.Marshal(drift)
	driftPath := filepath.Join(t.TempDir(), "drift.json")
	if err := os.WriteFile(driftPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"hypothetical-decision-replay", "-config", driftPath, "-synthetic-fixture", "-run-id", m.RunID}, logger); err == nil || !strings.Contains(err.Error(), "drift") {
		t.Fatalf("replay accepted configuration drift: %v", err)
	}
	if err := run([]string{"hypothetical-decision", "-config", driftPath, "-synthetic-fixture", "-run-id", m.RunID}, logger); err != nil {
		t.Fatalf("pinned readback failed after configuration change: %v", err)
	}
}
