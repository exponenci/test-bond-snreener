package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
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
