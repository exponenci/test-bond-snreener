package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/fundcash"
)

func TestFundCashDemoGuardAndBrowserParity(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, path := range []string{"/api/fund-cash-demo", "/fund-cash-demo", "/api/fund-cash-demo?synthetic_fixture=1&run_id=owner"} {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED") {
			t.Fatalf("unguarded %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/fund-cash-demo?synthetic_fixture=1", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("write route exists: %d", w.Code)
	}
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/fund-cash-demo?synthetic_fixture=1", nil))
	var report fundcash.ResearchReport
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &report) != nil || !report.Synthetic || report.RecommendationAllowed || report.OrdersAllowed || len(report.Scenarios) != 4 {
		t.Fatalf("unsafe JSON report: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/fund-cash-demo?synthetic_fixture=1", nil))
	page := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(page, "30000000") || !strings.Contains(page, "150000000") || !strings.Contains(page, "A fund is not risk-free cash") || !strings.Contains(page, "No recommendation or order") {
		t.Fatalf("browser/JSON diverged: %d %s", w.Code, page)
	}
}
