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

func TestOptimizerDemoRoutesRequireExplicitFixtureAndAreReadOnly(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, path := range []string{"/optimizer-demo", "/api/optimizer-demo", "/api/optimizer-demo?run_id=owner&synthetic_fixture=1"} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED") {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/optimizer-demo?synthetic_fixture=1", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("mutating optimizer route exists: %d", response.Code)
	}
}

func TestOptimizerDemoBrowserAndJSONShowSameSafeFixture(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/optimizer-demo?synthetic_fixture=1", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("API: %d %s", response.Code, response.Body.String())
	}
	var demo app.OptimizerDemo
	if err := json.Unmarshal(response.Body.Bytes(), &demo); err != nil {
		t.Fatal(err)
	}
	if !demo.Synthetic || demo.RecommendationAllowed || demo.OrdersAllowed || demo.Result.ResultSHA256 == "" {
		t.Fatalf("unsafe API result: %+v", demo)
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/optimizer-demo?synthetic_fixture=1", nil))
	page := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(page, demo.Result.ResultSHA256) || !strings.Contains(page, "Recommendations and orders are disabled") || !strings.Contains(page, "Hypothetical allocation") || !strings.Contains(page, "<td>days</td>") || strings.Contains(page, "Hypothetical optimum") {
		t.Fatalf("browser diverged: %d %s", response.Code, page)
	}
}
