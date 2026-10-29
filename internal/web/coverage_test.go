package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/coverage"
)

func TestCoverageProbeRoutesAreGuardedAndRedacted(t *testing.T) {
	s := Server{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), CoverageProbe: coverage.RunSynthetic}
	h := s.Handler()
	for _, path := range []string{"/api/coverage-probe", "/coverage-probe"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("unguarded %s: %d", path, response.Code)
		}
		response = httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path+"?synthetic_fixture=1", nil))
		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("mutation route %s: %d", path, response.Code)
		}
		response = httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?synthetic_fixture=1", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("probe %s: %d %s", path, response.Code, response.Body.String())
		}
		body := response.Body.String()
		if !strings.Contains(body, "COVERAGE_UNKNOWN") || strings.Contains(body, "synthetic-account-") || strings.Contains(body, "SYNFIGI") || strings.Contains(body, "mutable-") {
			t.Fatalf("unsafe response %s", path)
		}
	}
	if (Server{Logger: s.Logger}).CoverageProbe != nil {
		t.Fatal("default route enabled")
	}
}
