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
	"github.com/sigaziev/bond-screener/internal/research/memo"
)

func TestMemoRoutesPinCaptureAndEscapeSource(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "state.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Memo: func(_ context.Context, runID, issuerRef string) (app.MemoReport, error) {
		if runID == "error" {
			return app.MemoReport{}, errors.New("private-token-should-not-leak")
		}
		return app.MemoReport{CaptureRunID: "older-capture", IssuerRef: issuerRef, Synthetic: true, Pack: memo.Pack{PackInput: memo.PackInput{CoverageState: "<script>bad</script>", ProposalState: "ABSTAIN"}}, Result: memo.Result{State: "ABSTAIN", Action: "ABSTAIN", Draft: memo.Draft{Citations: []memo.Citation{{ClaimID: "claim", SourceID: "source", Location: "line 1"}}}}}, nil
	}}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/memo?run_id=old%20run&ref=issuer%20one", nil))
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "Hypothetical synthetic research") || !strings.Contains(body, "&lt;script&gt;bad&lt;/script&gt;") || strings.Contains(body, "<script>bad</script>") || !strings.Contains(html.UnescapeString(body), "/api/memo?ref=issuer+one&run_id=older-capture") {
		t.Fatalf("memo page unsafe or not pinned: %d %s", response.Code, body)
	}
	if !strings.Contains(html.UnescapeString(body), "/issuer/source?id=source&ref=issuer+one&run_id=older-capture") {
		t.Fatalf("citation link not pinned: %s", body)
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/memo?run_id=old%20run&ref=issuer%20one", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"capture_run_id":"older-capture"`) || !strings.Contains(response.Body.String(), `"issuer_ref":"issuer one"`) {
		t.Fatalf("JSON memo mismatch: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/memo?run_id=error&ref=issuer", nil))
	if strings.Contains(response.Body.String(), "private-token") || !strings.Contains(response.Body.String(), "CAPTURE_OR_ISSUER_UNAVAILABLE") {
		t.Fatalf("internal error leaked: %d %s", response.Code, response.Body.String())
	}
}

func TestMemoRequiresIssuerAndHasNoMutatingRoute(t *testing.T) {
	server := Server{StatePath: filepath.Join(t.TempDir(), "state.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/memo", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "No issuer is selected by default") {
		t.Fatalf("empty memo selection: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/memo?ref=issuer", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("mutating memo endpoint accepted: %d", response.Code)
	}
}
