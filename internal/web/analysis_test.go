package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func TestAnalysisTriggerRequiresConfiguredHostAndOrigin(t *testing.T) {
	started := 0
	s := Server{AllowedHost: "127.0.0.1:8080", StartAnalysis: func() error { started++; return nil }}
	h := s.Handler()
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{"evil.example:8080", "http://evil.example:8080", http.StatusForbidden},
		{"127.0.0.1:8080", "http://evil.example:8080", http.StatusForbidden},
		{"127.0.0.1:8080", "", http.StatusForbidden},
		{"127.0.0.1:8080", "http://127.0.0.1:8080", http.StatusSeeOther},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/analysis/run", strings.NewReader(""))
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("host %q origin %q: got %d want %d", tc.host, tc.origin, w.Code, tc.want)
		}
	}
	if started != 1 {
		t.Fatalf("trigger invoked %d times", started)
	}
}

func TestAnalysisStatusAndPinnedPortfolioAPI(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", StatePath: filepath.Join(t.TempDir(), "status.json"), ListenAddress: "127.0.0.1:8080", DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	full := workflow.New(cfg, nil)
	m, err := full.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := Server{StatePath: cfg.StatePath, AllowedHost: cfg.ListenAddress, AnalysisStatus: func() (workflow.Status, error) { return workflow.Load(cfg.StatePath) }, PortfolioSummary: func(ctx context.Context, runID string) (app.PortfolioSnapshot, error) {
		var snapshot app.PortfolioSnapshot
		_, err := workflow.PinnedStage(cfg.StatePath, runID, "PORTFOLIO", &snapshot)
		return snapshot, err
	}}
	h := s.Handler()
	request := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	status := request("/api/analysis")
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), m.ResultSHA256) {
		t.Fatalf("analysis status mismatch: %d %s", status.Code, status.Body.String())
	}
	page := request("/analysis")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "COMPLETE_SYNTHETIC") {
		t.Fatalf("analysis page mismatch: %d %s", page.Code, page.Body.String())
	}
	portfolio := request("/api/portfolio?run_id=" + m.CaptureRunID)
	if portfolio.Code != http.StatusOK {
		t.Fatalf("pinned portfolio unavailable: %d %s", portfolio.Code, portfolio.Body.String())
	}
	var result app.PortfolioSnapshot
	if err := json.Unmarshal(portfolio.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.CaptureRunID != m.CaptureRunID || result.AnalysisInputSHA256 != m.PortfolioInputSHA256 {
		t.Fatalf("different pinned snapshot: %+v", result)
	}
}
