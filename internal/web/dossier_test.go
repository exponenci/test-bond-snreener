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

	"github.com/sigaziev/bond-screener/internal/app"
)

func TestIssuerBrowserJSONAndChecksumVerifiedSourceBoundary(t *testing.T) {
	at := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	d := app.IssuerDossier{IssuerRef: "issuer-1", DisplayName: "Synthetic <script>alert(1)</script>", CaptureRunID: "capture-1", AsOf: at, CoverageState: "NO_RETRIEVABLE_EVIDENCE", Gaps: []string{"NO_VERIFIED_FINANCIAL_PERIOD"}, RecommendationsAllowed: false, Synthetic: true}
	s := Server{StatePath: filepath.Join(t.TempDir(), "status.json"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		DossierIndex: func(context.Context, string) (app.DossierIndex, error) {
			return app.DossierIndex{CaptureRunID: "capture-1", AsOf: at, Synthetic: true, Dossiers: []app.IssuerDossier{d}}, nil
		},
		Dossier: func(_ context.Context, _, ref string) (app.IssuerDossier, error) {
			if ref != "issuer-1" {
				return app.IssuerDossier{}, errors.New("missing")
			}
			return d, nil
		},
		DossierSource: func(_ context.Context, _, _, id string) ([]byte, string, error) {
			if id != "a1" {
				return nil, "", errors.New("missing")
			}
			return []byte("HYPOTHETICAL <script>"), "text/plain", nil
		},
	}
	for _, tc := range []struct{ path, needle string }{{"/issuers", "NO_RETRIEVABLE_EVIDENCE"}, {"/issuer?ref=issuer-1", "NO_VERIFIED_FINANCIAL_PERIOD"}, {"/api/issuers", `"capture_run_id":"capture-1"`}, {"/api/issuer?ref=issuer-1", `"recommendations_allowed":false`}} {
		r := httptest.NewRecorder()
		s.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), tc.needle) {
			t.Fatalf("%s: %d %s", tc.path, r.Code, r.Body.String())
		}
		if strings.HasPrefix(tc.path, "/issuer") || tc.path == "/issuers" {
			if strings.Contains(r.Body.String(), "<script>alert(1)</script>") {
				t.Fatal("issuer name injected HTML")
			}
		}
	}
	r := httptest.NewRecorder()
	s.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/issuer/source?ref=issuer-1&id=a1", nil))
	if r.Code != http.StatusOK || r.Header().Get("X-Content-Type-Options") != "nosniff" || r.Header().Get("Content-Security-Policy") != "sandbox" || !strings.Contains(r.Body.String(), "HYPOTHETICAL") {
		t.Fatalf("source %d %v %s", r.Code, r.Header(), r.Body.String())
	}
	r = httptest.NewRecorder()
	s.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/issuer/source?ref=issuer-1&id=unknown", nil))
	if r.Code != http.StatusNotFound {
		t.Fatal("unknown source exposed")
	}
}
