package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func nativeCLI(t *testing.T, args ...string) []byte {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	callErr := run(args, logger)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if callErr != nil {
		t.Fatalf("%v: %v", args, callErr)
	}
	return body
}

func TestNativeCLIAnalyzeThenInspectPinnedRun(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var manifest workflow.Manifest
	if err := json.Unmarshal(nativeCLI(t, "analyze", "-config", path, "-json"), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.State != "COMPLETE_SYNTHETIC" || manifest.CaptureBundleSHA256 == "" {
		t.Fatalf("incomplete native run: %+v", manifest)
	}
	var portfolio app.PortfolioSnapshot
	if err := json.Unmarshal(nativeCLI(t, "portfolio", "summary", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &portfolio); err != nil {
		t.Fatal(err)
	}
	if portfolio.CaptureRunID != manifest.CaptureRunID || !portfolio.Synthetic || portfolio.RecommendationsAllowed {
		t.Fatalf("wrong pinned portfolio: %+v", portfolio)
	}
	var preview app.ProposalPreview
	if err := json.Unmarshal(nativeCLI(t, "proposals", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.CaptureRunID != manifest.CaptureRunID || preview.RecommendationsAllowed || preview.State != "ABSTAIN" {
		t.Fatalf("unsafe preview: %+v", preview)
	}
	var issuers app.DossierIndex
	if err := json.Unmarshal(nativeCLI(t, "issuers", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &issuers); err != nil {
		t.Fatal(err)
	}
	if len(issuers.Dossiers) == 0 {
		t.Fatal("issuer index empty")
	}
	var memo app.MemoReport
	if err := json.Unmarshal(nativeCLI(t, "memo", "-config", path, "-run-id", manifest.CaptureRunID, "-issuer-ref", issuers.Dossiers[0].IssuerRef, "-json"), &memo); err != nil {
		t.Fatal(err)
	}
	if memo.CaptureRunID != manifest.CaptureRunID || memo.Result.Action != "ABSTAIN" {
		t.Fatalf("unsafe memo: %+v", memo)
	}
}

func TestPauseRejectsPostgresBackendBeforeOpeningDatabase(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "postgres", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500}
	path := filepath.Join(t.TempDir(), "config.json")
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	err := run([]string{"analysis-pause", "-config", path}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "native mock file mode") {
		t.Fatalf("postgres pause was not rejected cleanly: %v", err)
	}
	if _, err := os.Stat(workflow.PausePath(cfg.StatePath)); !os.IsNotExist(err) {
		t.Fatalf("pause marker created for postgres backend: %v", err)
	}
}
