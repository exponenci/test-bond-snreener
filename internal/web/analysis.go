package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/sigaziev/bond-screener/internal/workflow"
)

var analysisPage = template.Must(template.New("analysis").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Full synthetic analysis</title><style>body{font:16px system-ui,sans-serif;max-width:850px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #ddd;text-align:left}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a></p><h1>Full synthetic analysis</h1><p class="notice">Hypothetical fixture only. Owner accounts and live market sources are not validated. No recommendation or order is authorized.</p>
{{if .Available}}{{with .Status.Latest}}<p>Latest run <code>{{.RunID}}</code>: {{.State}}, capture <code>{{.CaptureRunID}}</code>, as of {{.AsOf.Format "2006-01-02 15:04 UTC"}}.</p>{{if .FailureCode}}<p class="notice">Failed stage or integrity code: {{.FailureCode}}. Last complete result remains separate.</p>{{end}}<table><thead><tr><th>Stage</th><th>State</th><th>Count</th><th>Diagnostic</th></tr></thead><tbody>{{range .Stages}}<tr><td>{{.Name}}</td><td>{{.State}}</td><td>{{.Count}}</td><td>{{.FailureCode}}</td></tr>{{end}}</tbody></table><p>Version <code>{{.Version}}</code>; result hash <code>{{.ResultSHA256}}</code>; capture bundle hash <code>{{.CaptureBundleSHA256}}</code>.</p>{{if .Gaps}}<h2>Why this is not a live recommendation</h2><ul>{{range .Gaps}}<li>{{.}}</li>{{end}}</ul>{{end}}{{end}}{{if .Status.LastComplete}}<p>Last full completion: <code>{{.Status.LastComplete.RunID}}</code> at {{.Status.LastComplete.CompletedAt.Format "2006-01-02 15:04 UTC"}}.</p>{{end}}{{if .Status.IntegrityFailure}}<p class="notice">Archive integrity: {{.Status.IntegrityFailure}}. Do not rely on archived results.</p>{{end}}{{else}}<p>No full analysis has run yet.</p>{{end}}
{{if .Status.Paused}}<p class="notice">Operator pause is active. New analyses are disabled; read-only results remain available.</p>{{else if .CanRun}}<form method="post" action="/analysis/run"><button type="submit">Run full synthetic analysis now</button></form>{{else}}<p>On-demand run is unavailable in this mode.</p>{{end}}<p><a href="/api/analysis">Machine-readable manifest and progress</a></p></body></html>`))

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "http" && strings.EqualFold(u.Host, r.Host) && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (s Server) registerAnalysis(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/analysis", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.AnalysisStatus == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		status, err := s.AnalysisStatus()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /analysis", func(w http.ResponseWriter, _ *http.Request) {
		var status workflow.Status
		var err error
		if s.AnalysisStatus != nil {
			status, err = s.AnalysisStatus()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = analysisPage.Execute(w, struct {
			Available, CanRun bool
			Status            workflow.Status
		}{err == nil && s.AnalysisStatus != nil, s.StartAnalysis != nil, status})
	})
	start := func(w http.ResponseWriter, r *http.Request, browser bool) {
		w.Header().Set("Cache-Control", "no-store")
		if !sameOrigin(r) {
			http.Error(w, "same-origin request required", http.StatusForbidden)
			return
		}
		if s.StartAnalysis == nil {
			http.Error(w, "synthetic analysis unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := s.StartAnalysis(); err != nil {
			http.Error(w, "analysis already running or unavailable", http.StatusConflict)
			return
		}
		if browser {
			http.Redirect(w, r, "/analysis", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{"state": "STARTED_SYNTHETIC", "status": "/api/analysis"})
	}
	mux.HandleFunc("POST /analysis/run", func(w http.ResponseWriter, r *http.Request) { start(w, r, true) })
	mux.HandleFunc("POST /api/analysis/run", func(w http.ResponseWriter, r *http.Request) { start(w, r, false) })
}
