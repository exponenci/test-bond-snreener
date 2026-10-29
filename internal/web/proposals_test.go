package web

import (
	"context"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/app"
)

func TestProposalRoutesAreReadOnlyAndEscaped(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "state.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Proposals: func(context.Context, string) (app.ProposalPreview, error) {
		return app.ProposalPreview{State: "ABSTAIN", CaptureRunID: "<script>alert(1)</script>", RecommendationsAllowed: false, OrdersAllowed: false, Gaps: []string{"UNRECONCILED_CONSOLIDATED_ACCOUNT_NAV"}}, nil
	}}
	for _, tc := range []struct {
		path, want string
	}{
		{"/proposals", "&lt;script&gt;alert(1)&lt;/script&gt;"},
		{"/api/proposals", `"recommendations_allowed":false`},
	} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), tc.want) {
			t.Fatalf("%s: %d %s", tc.path, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/proposals", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unexpected mutating route: %d", response.Code)
	}
}

func TestPinnedProposalBrowserAndJSONUseSameCapture(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "state.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Proposals: func(_ context.Context, runID string) (app.ProposalPreview, error) {
		if runID == "error" {
			return app.ProposalPreview{}, errors.New("secret-token-in-internal-error")
		}
		return app.ProposalPreview{State: "ABSTAIN", CaptureRunID: runID}, nil
	}}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/proposals?run_id=older%20capture", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "older capture") || !strings.Contains(html.UnescapeString(response.Body.String()), "/api/proposals?run_id=older+capture") {
		t.Fatalf("historical browser link lost capture: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/proposals?run_id=older%20capture", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"capture_run_id":"older capture"`) {
		t.Fatalf("historical JSON mismatch: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/proposals?run_id=error", nil))
	if strings.Contains(response.Body.String(), "secret-token") || !strings.Contains(response.Body.String(), "CAPTURE_UNAVAILABLE") {
		t.Fatalf("internal error leaked: %d %s", response.Code, response.Body.String())
	}
}
