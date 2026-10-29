package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"

	"github.com/sigaziev/bond-screener/internal/app"
)

var proposalPage = template.Must(template.New("proposals").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Proposal gates</title><style>body{font:16px system-ui,sans-serif;max-width:950px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a> · <a href="/portfolio">Portfolio</a> · <a href="/screener">Screener</a> · <a href="/issuers">Issuer dossiers</a></p><h1>Proposal gates</h1><p class="notice">Read-only. No order is authorized or submitted. Synthetic and unreconciled source data block recommendations.</p>
<form method="get" action="/proposals"><label>Capture run ID (optional) <input name="run_id" value="{{.RunID}}"></label><button type="submit">Inspect</button></form>
{{if .ErrorCode}}<p class="notice">Proposal preview unavailable: {{.ErrorCode}}. Inspect capture status and local logs.</p>{{else}}
<p>Capture <code>{{.Preview.CaptureRunID}}</code>; market as of {{.Preview.AsOf.Format "2006-01-02 15:04 UTC"}}; portfolio analysis as of {{.Preview.PortfolioAnalysisAsOf.Format "2006-01-02 15:04 UTC"}}; horizon {{.Preview.Horizon}}.</p>
<p><strong>{{.Preview.State}}</strong>; confidence {{.Preview.Confidence}}; scenario {{.Preview.ScenarioState}}. {{.Preview.Rationale}}</p>
<h2>Decision gaps</h2><ul>{{range .Preview.Gaps}}<li><code>{{.}}</code></li>{{end}}</ul>
{{if .Preview.DiagnosticCodes}}<h2>Load diagnostics</h2><ul>{{range .Preview.DiagnosticCodes}}<li><code>{{.}}</code></li>{{end}}</ul>{{end}}
<h2>Policy limits</h2><ul>{{range .Preview.BindingLimits}}<li>{{.}}</li>{{end}}</ul>
<h2>Alternatives</h2><table><thead><tr><th>Alternative</th><th>State</th><th>Rationale</th></tr></thead><tbody>{{range .Preview.Alternatives}}<tr><td>{{.Code}}</td><td>{{.State}}</td><td>{{.Rationale}}</td></tr>{{end}}</tbody></table>
<h2>Reproducibility</h2><p>Engine <code>{{.Preview.EngineVersion}}</code>; input <code>{{.Preview.InputSHA256}}</code>; result <code>{{.Preview.ResultSHA256}}</code>; portfolio input <code>{{.Preview.PortfolioInputSHA256}}</code>; screen input <code>{{.Preview.ScreenInputSHA256}}</code>.</p><p><a href="{{.APILink}}">Machine-readable proposal gates for this capture</a></p>{{end}}</body></html>`))

func (s Server) registerProposals(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.Proposals == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		preview, err := s.Proposals(r.Context(), r.URL.Query().Get("run_id"))
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(preview)
	})
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		var preview app.ProposalPreview
		runID := r.URL.Query().Get("run_id")
		errorCode := ""
		if s.Proposals == nil {
			errorCode = "SERVICE_NOT_CONFIGURED"
		} else {
			var err error
			preview, err = s.Proposals(r.Context(), runID)
			if err != nil {
				errorCode = "CAPTURE_UNAVAILABLE"
			}
		}
		link := "/api/proposals"
		if runID != "" {
			link += "?run_id=" + url.QueryEscape(runID)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = proposalPage.Execute(w, struct {
			Preview   app.ProposalPreview
			ErrorCode string
			RunID     string
			APILink   string
		}{preview, errorCode, runID, link})
	})
}
