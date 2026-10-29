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

	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func TestLinkedHypotheticalDecisionBrowserIsGuardedReadOnly(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "status.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	m, err := workflow.New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := Server{SyntheticDecision: func(ctx context.Context, id string) (workflow.SyntheticDecision, error) {
		return workflow.PinnedSyntheticDecision(ctx, cfg.StatePath, id)
	}}
	h := s.Handler()
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path, nil))
		return w
	}
	for _, path := range []string{"/api/hypothetical-decision", "/api/hypothetical-decision?run_id=" + m.RunID, "/api/hypothetical-decision?synthetic_fixture=1", "/api/hypothetical-decision?synthetic_fixture=1&run_id=../escape", "/api/hypothetical-decision?synthetic_fixture=1&synthetic_fixture=1&run_id=" + m.RunID} {
		if w := request(path); w.Code == http.StatusOK {
			t.Fatalf("unguarded route accepted %s", path)
		}
	}
	url := "/api/hypothetical-decision?synthetic_fixture=1&run_id=" + m.RunID
	if w := request(url); w.Code == http.StatusOK {
		t.Fatal("read route created artifact implicitly")
	}
	d, err := workflow.BuildSyntheticDecision(context.Background(), cfg.StatePath, m.RunID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	w := request(url)
	var read workflow.SyntheticDecision
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &read) != nil || read.SHA256 != d.SHA256 || read.RecommendationAllowed || read.OrdersAllowed {
		t.Fatalf("guarded readback unsafe: %d %s", w.Code, w.Body.String())
	}
	page := request("/hypothetical-decision?synthetic_fixture=1&run_id=" + m.RunID)
	for _, marker := range []string{"not sourced from the owner", "HYPOTHETICAL_ABSTAIN_EVIDENCE_GAP", "COUNTERFACTUAL_BUY", "COUNTERFACTUAL_SELL", "UNPRICED", "credit research"} {
		if page.Code != http.StatusOK || !strings.Contains(strings.ToLower(page.Body.String()), strings.ToLower(marker)) {
			t.Fatalf("page lacks safety marker %q: %d %s", marker, page.Code, page.Body.String())
		}
	}
	if w := request("/api/proposals?run_id=" + m.RunID); strings.Contains(w.Body.String(), "HYPOTHETICAL_ABSTAIN_EVIDENCE_GAP") {
		t.Fatal("hypothetical classification leaked to owner proposal route")
	}
}
