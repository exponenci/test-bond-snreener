package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	"github.com/sigaziev/bond-screener/internal/policy/riskreview"
)

var riskReviewPage = template.Must(template.New("risk-review").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Invented risk-review journal</title><body><p><a href="/">Status</a> · <a href="/proposals">Owner proposal gates</a></p><h1>Invented severe-risk review</h1><p>This is an in-memory synthetic journal. Its reviewer is a fixture label, not an authenticated human. Unknown, pending, conflicting, corrected, revoked, and expired states remain blocked for research. An active synthetic deny is not connected to live eligibility. No unconditional sale, recommendation, or order is created.</p><form method="get"><input type="hidden" name="synthetic_fixture" value="1"><label>As-of UTC date <input name="as_of" value="{{.AsOf}}"></label><button type="submit">Inspect</button></form>{{if .Error}}<p>{{.Error}}</p>{{else}}<p>As of {{.Report.AsOf.Format "2006-01-02"}}; version {{.Report.Version}}; decision-ready: no.</p><table border="1"><thead><tr><th>Invented instrument</th><th>Issuer mapping(s)</th><th>State</th><th>Reason</th><th>Evidence event IDs</th></tr></thead><tbody>{{range .Report.Entries}}<tr><td>{{.InstrumentRef}}</td><td>{{range .IssuerRefs}}{{.}} {{end}}</td><td>{{.State}}</td><td>{{range .ReasonCodes}}{{.}} {{end}}</td><td>{{range .EvidenceIDs}}{{.}} {{end}}</td></tr>{{end}}</tbody></table><h2>Visible synthetic audit events</h2><table border="1"><thead><tr><th>ID / kind</th><th>Instrument / issuer</th><th>Recorded / effective / expires UTC</th><th>Review target / actor</th><th>Invented evidence and chronology</th></tr></thead><tbody>{{range .Report.Events}}<tr><td>{{.ID}} / {{.Kind}}</td><td>{{.InstrumentRef}} / {{.IssuerRef}}</td><td>{{.RecordedAt.Format "2006-01-02 15:04"}} / {{.EffectiveAt.Format "2006-01-02 15:04"}} / {{if .ExpiresAt.IsZero}}—{{else}}{{.ExpiresAt.Format "2006-01-02 15:04"}}{{end}}</td><td>{{.TargetID}} / {{.ReviewerKind}} {{.Reviewer}}</td><td>{{with .Evidence}}{{.Text}}; locator {{.Locator}}; SHA-256 {{.SHA256}}; published {{.PublishedAt.Format "2006-01-02 15:04"}}; effective {{.EffectiveAt.Format "2006-01-02 15:04"}}; retrieved {{.RetrievedAt.Format "2006-01-02 15:04"}}{{end}}</td></tr>{{end}}</tbody></table><p><a href="/api/risk-review-demo?synthetic_fixture=1&amp;as_of={{.AsOf}}">Versioned JSON snapshot</a></p>{{end}}</body></html>`))

func riskReviewRequest(r *http.Request) (riskreview.Report, string, string) {
	q := r.URL.Query()
	if q.Get("synthetic_fixture") != "1" || len(q["synthetic_fixture"]) != 1 || len(q) > 2 {
		return riskreview.Report{}, "", "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
	}
	for key := range q {
		if key != "synthetic_fixture" && key != "as_of" {
			return riskreview.Report{}, "", "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
		}
	}
	day := q.Get("as_of")
	if day == "" {
		day = "2026-10-31"
	} else if len(q["as_of"]) != 1 {
		return riskreview.Report{}, "", "INVALID_AS_OF"
	}
	asOf, err := time.Parse("2006-01-02", day)
	if err != nil {
		return riskreview.Report{}, "", "INVALID_AS_OF"
	}
	asOf = asOf.Add(24*time.Hour - time.Nanosecond)
	report, err := riskreview.SyntheticReport(asOf)
	if err != nil {
		return riskreview.Report{}, "", "SYNTHETIC_REVIEW_UNAVAILABLE"
	}
	return report, day, ""
}

func (s Server) registerRiskReviewDemo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/risk-review-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		report, _, code := riskReviewRequest(r)
		if code != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": code})
			return
		}
		_ = json.NewEncoder(w).Encode(report)
	})
	mux.HandleFunc("GET /risk-review-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		report, day, code := riskReviewRequest(r)
		if code != "" {
			w.WriteHeader(http.StatusBadRequest)
		}
		_ = riskReviewPage.Execute(w, struct {
			Report riskreview.Report
			AsOf   string
			Error  string
		}{report, day, code})
	})
}
