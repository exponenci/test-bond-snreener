package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/coverage"
	"github.com/sigaziev/bond-screener/internal/web"
)

func TestCoverageCLIRequiresExplicitMockFixture(t *testing.T) {
	cfg := config.Config{Mode: "mock", IngestionBackend: "file", ListenAddress: "127.0.0.1:8080", StatePath: filepath.Join(t.TempDir(), "state.json"), DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, args := range [][]string{{"coverage-probe", "-config", path}, {"coverage-probe", "-config", path, "-synthetic-fixture", "-run-id", "other"}} {
		if err := run(args, logger); err == nil {
			t.Fatalf("unguarded %v", args)
		}
	}
	var summary coverage.Summary
	output := nativeCLI(t, "coverage-probe", "-config", path, "-synthetic-fixture", "-json")
	if err := json.Unmarshal(output, &summary); err != nil {
		t.Fatal(err)
	}
	if summary.State != "COVERAGE_UNKNOWN" || summary.DecisionReady || summary.AllOwnerAccountsKnown || summary.OwnerEligibilityKnown || strings.Contains(string(output), "synthetic-account-") {
		t.Fatal("unsafe CLI output")
	}
	server := web.Server{CoverageProbe: coverage.RunSynthetic}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/coverage-probe?synthetic_fixture=1", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("browser status %d", response.Code)
	}
	var browser coverage.Summary
	if err := json.Unmarshal(response.Body.Bytes(), &browser); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(browser, summary) {
		t.Fatal("CLI/browser coverage mismatch")
	}
}
