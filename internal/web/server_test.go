package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/ledger"
	"github.com/sigaziev/bond-screener/internal/store"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

func TestVaultBrowserAndAPIExposeMetadataOnly(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		VaultStatus: func(_ context.Context, artifactID string) (workflow.VaultMetadata, error) {
			if artifactID != "m7d-run-1" {
				return workflow.VaultMetadata{}, errors.New("corrupt or absent")
			}
			return workflow.VaultMetadata{Header: workflow.VaultHeader{ArtifactID: artifactID, ParentRunID: "run-1", KeyID: "mock-env-v1"}, State: "SEALED_METADATA_VERIFIED_CONTENT_UNOPENED"}, nil
		}}
	for _, path := range []string{"/report-vault?artifact_id=m7d-run-1", "/api/report-vault?artifact_id=m7d-run-1"} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, "SEALED_METADATA_VERIFIED_CONTENT_UNOPENED") || strings.Contains(body, "synthetic-account-a") || strings.Contains(body, "report-deposit-a") {
			t.Fatalf("unsafe vault metadata route %s: %d %s", path, response.Code, body)
		}
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/report-vault?artifact_id=m7d-corrupt", nil))
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "INTEGRITY_FAILED") {
		t.Fatalf("corrupt API state: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/report-vault?artifact_id=m7d-corrupt", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "metadata unavailable or integrity check failed") {
		t.Fatalf("corrupt browser state: %d %s", response.Code, response.Body.String())
	}
}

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

func TestUnverifiedThirty360GateVisibleInBrowserAndAPI(t *testing.T) {
	blocked := app.BondResult{CaptureRunID: "synthetic-capture", ISIN: "SYNTHETIC0001", State: "UNSUPPORTED", ReasonCode: "DAY_COUNT_30_360_UNVERIFIED", Reason: "30/360 market variant is unverified; price and yield analysis blocked"}
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), BondAnalyze: func(context.Context, string, string) (app.BondResult, error) { return blocked, nil }}
	for _, path := range []string{"/bond?isin=SYNTHETIC0001", "/api/bond?isin=SYNTHETIC0001"} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, "DAY_COUNT_30_360_UNVERIFIED") || strings.Contains(body, "YTM OK") || strings.Contains(body, `"analysis":`) {
			t.Fatalf("unverified convention route %s: %d %s", path, response.Code, body)
		}
	}
}

func TestScreenBrowserJSONAndCSVShareDisplayedRows(t *testing.T) {
	snapshot := app.ScreenerSnapshot{CaptureRunID: "capture-1", CaptureAsOf: time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC), CoverageState: "SYNTHETIC_PARTIAL", InventoryCount: 2, EligibleCount: 1, Rows: []screener.Row{{Candidate: screener.Candidate{ISIN: "AAAA", InstrumentRef: "a"}, Eligible: true}, {Candidate: screener.Candidate{ISIN: "BBBB", InstrumentRef: "b"}, Reasons: []screener.Reason{screener.QuoteMissing}}}}
	server := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Screen: func(context.Context, string, screener.Filters) (app.ScreenerSnapshot, error) { return snapshot, nil }}
	query := "?run_id=capture-1&include_excluded=false&sort=isin"
	for _, tc := range []struct{ path, needle, absent string }{
		{"/screener" + query, "AAAA", "BBBB"},
		{"/api/screener" + query, `"isin":"AAAA"`, `"isin":"BBBB"`},
		{"/screener.csv" + query, "AAAA", "BBBB"},
	} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), tc.needle) || strings.Contains(response.Body.String(), tc.absent) {
			t.Fatalf("%s: %d %s", tc.path, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/alerts", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "UNIVERSE_COVERAGE_INCOMPLETE") {
		t.Fatalf("alerts %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/alerts", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "CURRENT_RULE_PROJECTION_NOT_ARCHIVED") {
		t.Fatalf("alert page did not label current rules: %d %s", response.Code, response.Body.String())
	}
}
