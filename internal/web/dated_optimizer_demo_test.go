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

	"github.com/sigaziev/bond-screener/internal/app"
)

func TestDatedOptimizerDemoGuardAndBrowserParity(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, path := range []string{"/api/dated-optimizer-demo", "/dated-optimizer-demo", "/api/dated-optimizer-demo?synthetic_fixture=1&run_id=owner"} {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED") {
			t.Fatalf("unguarded %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/dated-optimizer-demo?synthetic_fixture=1", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("write route exists: %d", w.Code)
	}
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/dated-optimizer-demo?synthetic_fixture=1", nil))
	var demo app.DatedOptimizerDemo
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &demo) != nil || !demo.Synthetic || demo.RecommendationAllowed || demo.OrdersAllowed || demo.Result.ResultSHA256 == "" {
		t.Fatalf("unsafe JSON demo: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dated-optimizer-demo?synthetic_fixture=1", nil))
	page := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(page, demo.Result.ResultSHA256) || !strings.Contains(page, "Buyer-entitled receipts") || !strings.Contains(page, "hypothetical exit") || !strings.Contains(page, "Recommendations and orders are disabled") || strings.Contains(page, "0001-01-01") {
		t.Fatalf("browser/JSON diverged: %d %s", w.Code, page)
	}
}
