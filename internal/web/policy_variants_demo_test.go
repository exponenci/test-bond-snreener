package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/analytics/policyvariants"
)

func TestPolicyVariantsBrowserIsOptInAndReadOnly(t *testing.T) {
	h := (Server{}).Handler()
	for _, path := range []string{"/policy-variants-demo", "/api/policy-variants-demo", "/api/policy-variants-demo?synthetic_fixture=1&run_id=owner"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED") {
			t.Fatalf("route %s: %d %s", path, r.Code, r.Body.String())
		}
	}
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/policy-variants-demo?synthetic_fixture=1", nil))
	if r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("api status %d", r.Code)
	}
	var report policyvariants.Report
	if err := json.Unmarshal(r.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 26 || !report.Synthetic || report.RecommendationAllowed || report.OrdersAllowed {
		t.Fatal("unsafe API result")
	}
	r = httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/policy-variants-demo?synthetic_fixture=1", nil))
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Tax ranking reverses; abstain") || !strings.Contains(r.Body.String(), "No live recommendation or order") || !strings.Contains(r.Body.String(), "POST_HORIZON_EXIT_UNPRICED") {
		t.Fatalf("page %d %s", r.Code, r.Body.String())
	}
}
