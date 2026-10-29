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

func TestPinnedAnalysisReadbackCLI(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	service := workflow.New(cfg, nil)
	first, err := service.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Run(context.Background(), time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var runs []workflow.Manifest
	if err := json.Unmarshal(nativeCLI(t, "analysis-runs", "-config", path, "-json"), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("verified run count = %d", len(runs))
	}
	runJSON := nativeCLI(t, "analysis-run", "-config", path, "-run-id", first.RunID, "-json")
	for _, marker := range []string{"statement_csv", "opening_csv", "account_ref,event_ref,version,supersedes"} {
		if strings.Contains(string(runJSON), marker) {
			t.Fatalf("raw report input in CLI readback: %s", marker)
		}
	}
	var archived workflow.RunArchive
	if err := json.Unmarshal(runJSON, &archived); err != nil {
		t.Fatal(err)
	}
	if archived.Manifest.RunID != first.RunID || archived.Manifest.ResultSHA256 != first.ResultSHA256 || !archived.Manifest.Synthetic || archived.Manifest.RecommendationsAllowed || archived.Manifest.OrdersAllowed {
		t.Fatalf("wrong pinned archive: %+v", archived.Manifest)
	}
	var compared map[string]any
	if err := json.Unmarshal(nativeCLI(t, "analysis-compare", "-config", path, "-left-run-id", first.RunID, "-right-run-id", second.RunID, "-json"), &compared); err != nil || len(compared) == 0 {
		t.Fatalf("comparison unavailable: %v %+v", err, compared)
	}
	var replayed workflow.Manifest
	if err := json.Unmarshal(nativeCLI(t, "analysis-replay", "-config", path, "-run-id", first.RunID, "-json"), &replayed); err != nil || replayed.ResultSHA256 != first.ResultSHA256 {
		t.Fatalf("frozen deterministic replay mismatch: %v %+v", err, replayed)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{
		{"analysis-run", "-config", path},
		{"analysis-compare", "-config", path, "-left-run-id", first.RunID},
		{"analysis-run", "-config", path, "-run-id", "../escape"},
	} {
		if err := run(args, logger); err == nil {
			t.Fatalf("accepted invalid readback arguments: %v", args)
		}
	}
	drift := cfg
	drift.CommissionBPS = 5
	driftData, err := json.Marshal(drift)
	if err != nil {
		t.Fatal(err)
	}
	driftPath := filepath.Join(t.TempDir(), "drift.json")
	if err := os.WriteFile(driftPath, driftData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"analysis-replay", "-config", driftPath, "-run-id", first.RunID}, logger); err == nil || !strings.Contains(err.Error(), "configuration drift") {
		t.Fatalf("replay accepted changed current assumptions: %v", err)
	}
	if err := os.WriteFile(workflow.BundleFile(cfg.StatePath, first.RunID), []byte(`{"tampered":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"analysis-run", "-config", path, "-run-id", first.RunID}, logger); err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("tampered archive accepted: %v", err)
	}
}

func TestLegacySyntheticArchiveHasUpgradeInstruction(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	archiveDir := cfg.StatePath + ".analysis-runs"
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archiveDir, "123.manifest.json"), []byte(`{"run_id":"123","version":"m7-native-synthetic-v1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{{"analysis-run", "-config", path, "-run-id", "123"}, {"analysis-runs", "-config", path}} {
		err := run(args, logger)
		if err == nil || !strings.Contains(err.Error(), "LEGACY_ARCHIVE_UNSUPPORTED") || !strings.Contains(err.Error(), "rerun") {
			t.Fatalf("legacy archive message unavailable: %v", err)
		}
	}
}
