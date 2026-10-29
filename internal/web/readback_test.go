package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func TestPinnedSyntheticRunBrowserAndAPI(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	service := workflow.New(cfg, nil)
	first, err := service.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	changed := cfg
	changed.CommissionBPS++
	second, err := workflow.New(changed, nil).Run(context.Background(), time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := Server{AllowedHost: cfg.ListenAddress,
		AnalysisRuns: func() ([]workflow.Manifest, error) { return workflow.ListRuns(cfg.StatePath) },
		AnalysisRun:  func(id string) (workflow.RunArchive, error) { return workflow.LoadRun(cfg.StatePath, id) },
		AnalysisCompare: func(left, right string) (workflow.RunComparison, error) {
			return workflow.CompareRuns(cfg.StatePath, left, right)
		},
	}
	s.PortfolioSummary = func(_ context.Context, id string) (app.PortfolioSnapshot, error) {
		var out app.PortfolioSnapshot
		_, err := workflow.PinnedStage(cfg.StatePath, id, "PORTFOLIO", &out)
		return out, err
	}
	s.Screen = func(_ context.Context, id string, _ screener.Filters) (app.ScreenerSnapshot, error) {
		var out app.ScreenerSnapshot
		_, err := workflow.PinnedStage(cfg.StatePath, id, "SCREENER", &out)
		return out, err
	}
	s.DossierIndex = func(_ context.Context, id string) (app.DossierIndex, error) {
		var out app.DossierIndex
		_, err := workflow.PinnedStage(cfg.StatePath, id, "ISSUER_DOSSIERS", &out)
		return out, err
	}
	s.Proposals = func(_ context.Context, id string) (app.ProposalPreview, error) {
		var out app.ProposalPreview
		_, err := workflow.PinnedStage(cfg.StatePath, id, "PROPOSALS", &out)
		return out, err
	}
	s.Memo = func(_ context.Context, id, issuer string) (app.MemoReport, error) {
		return workflow.PinnedMemo(cfg.StatePath, id, issuer)
	}
	h := s.Handler()
	request := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://"+cfg.ListenAddress+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	list := request("/api/analysis/runs")
	if list.Code != http.StatusOK {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	var runs []workflow.Manifest
	if err := json.Unmarshal(list.Body.Bytes(), &runs); err != nil || len(runs) != 2 {
		t.Fatalf("list did not contain both runs: %v %+v", err, runs)
	}
	page := request("/analysis/runs")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), first.RunID) || !strings.Contains(page.Body.String(), "hypothetical") {
		t.Fatalf("run history page unsafe: %d %s", page.Code, page.Body.String())
	}
	archive := request("/api/analysis/run?run_id=" + first.RunID)
	if archive.Code != http.StatusOK {
		t.Fatalf("archive status %d: %s", archive.Code, archive.Body.String())
	}
	for _, marker := range []string{"statement_csv", "opening_csv", "account_ref,event_ref,version,supersedes"} {
		if strings.Contains(archive.Body.String(), marker) {
			t.Fatalf("raw report input in pinned API response: %s", marker)
		}
	}
	var pinned workflow.RunArchive
	if err := json.Unmarshal(archive.Body.Bytes(), &pinned); err != nil || pinned.Manifest.ResultSHA256 != first.ResultSHA256 {
		t.Fatalf("wrong archive: %v %+v", err, pinned.Manifest)
	}
	var issuerIndex app.DossierIndex
	if _, err := workflow.PinnedStage(cfg.StatePath, first.RunID, "ISSUER_DOSSIERS", &issuerIndex); err != nil || len(issuerIndex.Dossiers) == 0 {
		t.Fatalf("missing archived issuer index: %v", err)
	}
	for _, tc := range []struct{ path, marker string }{
		{"/api/portfolio?run_id=" + first.RunID, first.PortfolioInputSHA256},
		{"/api/screener?run_id=" + first.RunID, first.ScreenInputSHA256},
		{"/api/issuers?run_id=" + first.RunID, issuerIndex.Dossiers[0].IssuerRef},
		{"/api/proposals?run_id=" + first.RunID, first.ProposalResultSHA256},
		{"/api/memo?run_id=" + first.RunID + "&ref=" + issuerIndex.Dossiers[0].IssuerRef, first.ProposalResultSHA256},
	} {
		view := request(tc.path)
		if view.Code != http.StatusOK || !strings.Contains(view.Body.String(), tc.marker) || strings.Contains(view.Body.String(), second.RunID) {
			t.Fatalf("ordinary browser view not pinned %s: %d %s", tc.path, view.Code, view.Body.String())
		}
	}
	runPage := request("/analysis/run?run_id=" + first.RunID)
	for _, marker := range []string{"Frozen stage summary", "Report fixture source", "Portfolio report retrieved", "CASH_MISMATCH", "Screen coverage", "Proposal ABSTAIN", "memo count"} {
		if runPage.Code != http.StatusOK || !strings.Contains(runPage.Body.String(), marker) {
			t.Fatalf("pinned stage detail missing %q: %d %s", marker, runPage.Code, runPage.Body.String())
		}
	}
	comparison := request("/api/analysis/compare?left_run_id=" + first.RunID + "&right_run_id=" + second.RunID)
	if comparison.Code != http.StatusOK || !strings.Contains(comparison.Body.String(), first.RunID) || !strings.Contains(comparison.Body.String(), second.RunID) {
		t.Fatalf("comparison unavailable: %d %s", comparison.Code, comparison.Body.String())
	}
	comparisonPage := request("/analysis/compare?left_run_id=" + first.RunID + "&right_run_id=" + second.RunID)
	if comparisonPage.Code != http.StatusOK || !strings.Contains(comparisonPage.Body.String(), "not realized investment performance") {
		t.Fatalf("comparison page unsafe: %d %s", comparisonPage.Code, comparisonPage.Body.String())
	}
	if bad := request("/api/analysis/run"); bad.Code != http.StatusBadRequest {
		t.Fatalf("missing run ID status %d", bad.Code)
	}
	if bad := request("/api/analysis/compare?left_run_id=" + first.RunID); bad.Code != http.StatusBadRequest {
		t.Fatalf("missing comparison run ID status %d", bad.Code)
	}
	if err := os.WriteFile(workflow.BundleFile(cfg.StatePath, first.RunID), []byte(`{"tampered":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if bad := request("/api/analysis/run?run_id=" + first.RunID); bad.Code != http.StatusUnprocessableEntity || strings.Contains(bad.Body.String(), first.ResultSHA256) {
		t.Fatalf("tampered run disclosed as valid: %d %s", bad.Code, bad.Body.String())
	}
}

func TestPinnedRunRoutesUnavailableWithoutNativeArchive(t *testing.T) {
	h := (Server{AllowedHost: "127.0.0.1:8080"}).Handler()
	for _, path := range []string{"/api/analysis/runs", "/api/analysis/run?run_id=123", "/api/analysis/compare?left_run_id=123&right_run_id=456"} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status %d", path, w.Code)
		}
	}
}
