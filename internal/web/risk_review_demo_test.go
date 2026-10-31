package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/policy/riskreview"
)

func TestRiskReviewBrowserReadOnlyAndGuarded(t *testing.T) {
	s := Server{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h := s.Handler()
	for _, path := range []string{"/risk-review-demo", "/api/risk-review-demo", "/api/risk-review-demo?synthetic_fixture=1&unknown=1", "/api/risk-review-demo?synthetic_fixture=1&as_of=no"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusBadRequest || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unguarded path %s: %d", path, r.Code)
		}
	}
	for _, path := range []string{"/risk-review-demo?synthetic_fixture=1", "/api/risk-review-demo?synthetic_fixture=1"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodPost, path, strings.NewReader("ignored")))
		if r.Code != http.StatusMethodNotAllowed {
			t.Fatalf("write path %s: %d", path, r.Code)
		}
	}
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/risk-review-demo?synthetic_fixture=1", nil))
	var report riskreview.Report
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &report) != nil || len(report.Entries) != 4 || len(report.Events) != 5 || !report.Entries[0].BuyBlocked {
		t.Fatalf("missing guarded report: %d %s", r.Code, r.Body.String())
	}
	r = httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/risk-review-demo?synthetic_fixture=1", nil))
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "No unconditional sale") || !strings.Contains(r.Body.String(), "CONFLICT_BLOCK") || !strings.Contains(r.Body.String(), "Visible synthetic audit events") || !strings.Contains(r.Body.String(), "Invented fixture: a payment was missed") {
		t.Fatalf("missing risk explanation: %d %s", r.Code, r.Body.String())
	}
}
