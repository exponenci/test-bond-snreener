package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/ledger"
	"github.com/sigaziev/bond-screener/internal/store"
)

func TestStatusUnavailableAndMock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	server := Server{StatePath: path, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	request := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing status code = %d", response.Code)
	}
	if err := app.SaveStatus(path, app.Status{State: "MOCK_ONLY", RecommendationsAllowed: false}); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"state":"MOCK_ONLY"`) {
		t.Fatalf("mock status response: %d %s", response.Code, response.Body.String())
	}
}

func TestCaptureStatusIsVisibleAndNeverDecisionReady(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		CaptureStatus: func(context.Context) (store.CycleStatus, error) {
			return store.CycleStatus{Latest: store.CycleSummary{RunID: "safe-run", State: "MOCK_ONLY"}, SourceCount: 17, CompleteSourceCount: 17}, nil
		}}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/capture", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"MOCK_ONLY"`) || !strings.Contains(response.Body.String(), `"decision_ready":false`) {
		t.Fatalf("capture response: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Durable capture") {
		t.Fatalf("capture browser view: %d %s", response.Code, response.Body.String())
	}
}

func TestPortfolioUnknownBasisVisibleInBrowserAndAPI(t *testing.T) {
	brokerUnits := int64(3)
	snapshot := app.PortfolioSnapshot{CaptureRunID: "capture-1", Synthetic: true, Report: ledger.Report{Accounts: []ledger.AccountReport{{Ref: "synthetic-a", Positions: []ledger.Position{{InstrumentRef: "bond", BrokerUnits: &brokerUnits}}}}}}
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), PortfolioSummary: func(context.Context, string) (app.PortfolioSnapshot, error) { return snapshot, nil }}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/portfolio", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "calculated units Unknown, broker units 3") || !strings.Contains(response.Body.String(), "cost basis Unknown") {
		t.Fatalf("browser: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/portfolio", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"cost_basis_kopecks":null`) {
		t.Fatalf("API: %d %s", response.Code, response.Body.String())
	}
}
