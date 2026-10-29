package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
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
	defer r.Close()
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	type readResult struct {
		body []byte
		err  error
	}
	readDone := make(chan readResult, 1)
	go func() {
		body, err := io.ReadAll(r)
		readDone <- readResult{body, err}
	}()
	callErr := run(args, logger)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	read := <-readDone
	if read.err != nil {
		t.Fatal(read.err)
	}
	if callErr != nil {
		t.Fatalf("%v: %v", args, callErr)
	}
	return read.body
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
	if portfolio.CaptureRunID != manifest.CaptureRunID || portfolio.AnalysisInputSHA256 != manifest.PortfolioInputSHA256 || !portfolio.ImportPreview || portfolio.ReportRetrievedAt == nil || portfolio.Report.Reconciled || !portfolio.Synthetic || portfolio.RecommendationsAllowed {
		t.Fatalf("wrong pinned portfolio: %+v", portfolio)
	}
	var archivedPortfolio app.PortfolioSnapshot
	if _, err := workflow.PinnedStage(cfg.StatePath, manifest.RunID, "PORTFOLIO", &archivedPortfolio); err != nil || !reflect.DeepEqual(portfolio, archivedPortfolio) {
		t.Fatalf("ordinary portfolio differs from archived stage: %v", err)
	}
	var screen app.ScreenerSnapshot
	if err := json.Unmarshal(nativeCLI(t, "screener", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &screen); err != nil {
		t.Fatal(err)
	}
	if screen.AnalysisInputSHA256 != manifest.ScreenInputSHA256 || screen.AssumptionState != "FROZEN_RUN_CONFIG_ARCHIVED_STAGE" {
		t.Fatalf("screen was not frozen: %+v", screen)
	}
	var archivedScreen app.ScreenerSnapshot
	if _, err := workflow.PinnedStage(cfg.StatePath, manifest.RunID, "SCREENER", &archivedScreen); err != nil || !reflect.DeepEqual(screen.Rows, archivedScreen.Rows) || screen.AnalysisInputSHA256 != archivedScreen.AnalysisInputSHA256 {
		t.Fatalf("ordinary screen differs from archived stage: %v", err)
	}
	if output := nativeCLI(t, "alerts", "-config", path, "-run-id", manifest.RunID); !strings.Contains(string(output), "CURRENT_RULE_PROJECTION_NOT_ARCHIVED") {
		t.Fatalf("alert projection was not labeled: %s", output)
	}
	if err := run([]string{"alerts", "-config", path, "-run-id", manifest.RunID, "-max-duration-years", "1"}, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), "default screener filters") {
		t.Fatalf("custom alert filters could masquerade as historical: %v", err)
	}
	var preview app.ProposalPreview
	if err := json.Unmarshal(nativeCLI(t, "proposals", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.CaptureRunID != manifest.CaptureRunID || preview.PortfolioInputSHA256 != manifest.PortfolioInputSHA256 || preview.ResultSHA256 != manifest.ProposalResultSHA256 || preview.RecommendationsAllowed || preview.State != "ABSTAIN" {
		t.Fatalf("unsafe preview: %+v", preview)
	}
	var archivedPreview app.ProposalPreview
	if _, err := workflow.PinnedStage(cfg.StatePath, manifest.RunID, "PROPOSALS", &archivedPreview); err != nil || !reflect.DeepEqual(preview, archivedPreview) {
		t.Fatalf("ordinary proposal differs from archived stage: %v", err)
	}
	var issuers app.DossierIndex
	if err := json.Unmarshal(nativeCLI(t, "issuers", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &issuers); err != nil {
		t.Fatal(err)
	}
	if len(issuers.Dossiers) == 0 {
		t.Fatal("issuer index empty")
	}
	var archivedIssuers app.DossierIndex
	if _, err := workflow.PinnedStage(cfg.StatePath, manifest.RunID, "ISSUER_DOSSIERS", &archivedIssuers); err != nil || !reflect.DeepEqual(issuers, archivedIssuers) {
		t.Fatalf("ordinary dossier index differs from archived stage: %v", err)
	}
	var memo app.MemoReport
	if err := json.Unmarshal(nativeCLI(t, "memo", "-config", path, "-run-id", manifest.CaptureRunID, "-issuer-ref", issuers.Dossiers[0].IssuerRef, "-json"), &memo); err != nil {
		t.Fatal(err)
	}
	if memo.CaptureRunID != manifest.CaptureRunID || memo.Pack.ProposalSHA256 != manifest.ProposalResultSHA256 || memo.Result.Action != "ABSTAIN" {
		t.Fatalf("unsafe memo: %+v", memo)
	}
	archivedMemo, err := workflow.PinnedMemo(cfg.StatePath, manifest.RunID, issuers.Dossiers[0].IssuerRef)
	if err != nil || !reflect.DeepEqual(memo, archivedMemo) {
		t.Fatalf("ordinary memo differs from archived stage: %v", err)
	}
	cfg.CommissionBPS++
	changed, err := json.Marshal(cfg)
	if err != nil || os.WriteFile(path, changed, 0600) != nil {
		t.Fatalf("config drift fixture: %v", err)
	}
	var pinned app.ProposalPreview
	if err := json.Unmarshal(nativeCLI(t, "proposals", "-config", path, "-run-id", manifest.CaptureRunID, "-json"), &pinned); err != nil || pinned.ResultSHA256 != preview.ResultSHA256 {
		t.Fatalf("current config replaced pinned proposal: %+v %v", pinned, err)
	}
	var later workflow.Manifest
	if err := json.Unmarshal(nativeCLI(t, "analyze", "-config", path, "-json"), &later); err != nil || later.RunID == manifest.RunID {
		t.Fatalf("second run failed: %+v %v", later, err)
	}
	var prior app.MemoReport
	if err := json.Unmarshal(nativeCLI(t, "memo", "-config", path, "-run-id", manifest.RunID, "-issuer-ref", issuers.Dossiers[0].IssuerRef, "-json"), &prior); err != nil || !reflect.DeepEqual(prior, archivedMemo) {
		t.Fatalf("later run/config replaced prior memo: %v", err)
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
