package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"

	"github.com/sigaziev/bond-screener/internal/app"
)

var memoPage = template.Must(template.New("memo").Funcs(template.FuncMap{
	"sourceLink": func(runID, issuerRef, sourceID string) string {
		q := url.Values{"run_id": {runID}, "ref": {issuerRef}, "id": {sourceID}}
		return "/issuer/source?" + q.Encode()
	},
}).Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Evidence memo</title><style>body{font:16px system-ui,sans-serif;max-width:1050px;margin:2rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left;vertical-align:top}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body>
<p><a href="/">Status</a> · <a href="/issuers">Issuer dossiers</a> · <a href="/proposals">Proposal gates</a></p><h1>Evidence-grounded research memo</h1>
<p class="notice">Hypothetical synthetic research only. WATCH and ABSTAIN are not validated trade recommendations. No order is authorized.</p>
<form method="get" action="/memo"><label>Capture run ID <input name="run_id" value="{{.RunID}}"></label> <label>Issuer reference <input name="ref" value="{{.IssuerRef}}" required></label> <button type="submit">Inspect</button></form>
{{if .ErrorCode}}<p class="notice">Memo unavailable: {{.ErrorCode}}. Inspect capture status and local logs.</p>{{else if .HasReport}}
<p>Capture <code>{{.Report.CaptureRunID}}</code>, issuer <code>{{.Report.IssuerRef}}</code>, as of {{.Report.AsOf.Format "2006-01-02 15:04 UTC"}}. Research coverage: <strong>{{.Report.Pack.CoverageState}}</strong>; screen coverage: {{.Report.Pack.ScreenCoverageState}}; proposal: {{.Report.Pack.ProposalState}}.</p>
<p><strong>{{.Report.Result.State}} / {{.Report.Result.Action}}</strong>. Validator {{.Report.Result.ValidatorVersion}}; model {{.Report.Result.ModelVersion}}. {{if .Report.Result.ValidationCodes}}Validation: {{range .Report.Result.ValidationCodes}}<code>{{.}}</code> {{end}}{{end}}</p>
<h2>Bull / base / bear arguments</h2><p>Arguments below are fixed codes tied to cited atomic facts, not free-form model prose or return forecasts. A reported cash amount in Base is not a judgment that liquidity is adequate.</p>
<h3>Bull</h3>{{range .Report.Result.Draft.Bull}}<p><strong>{{.Code}}</strong> — claims {{range .ClaimIDs}}<code>{{.}}</code> {{end}}. {{range .Assertions}}{{.Value}} {{.Unit}} (<code>{{.ClaimID}}</code>); {{end}}</p>{{else}}<p>No supported bullish argument in this evidence pack.</p>{{end}}
<h3>Base</h3>{{range .Report.Result.Draft.Base}}<p><strong>{{.Code}}</strong> — claims {{range .ClaimIDs}}<code>{{.}}</code> {{end}}. {{range .Assertions}}{{.Value}} {{.Unit}} (<code>{{.ClaimID}}</code>); {{end}}</p>{{else}}<p>No supported base-case fact; abstention remains.</p>{{end}}
<h3>Bear</h3>{{range .Report.Result.Draft.Bear}}<p><strong>{{.Code}}</strong> — claims {{range .ClaimIDs}}<code>{{.}}</code> {{end}}. {{range .Assertions}}{{.Value}} {{.Unit}} (<code>{{.ClaimID}}</code>); {{end}}</p>{{else}}<p>No supported bearish argument in this evidence pack; this is not evidence of safety.</p>{{end}}
<h2>Contradictions and unknowns</h2>{{range .Report.Result.Draft.Contradictions}}<p>Conflicting claims <code>{{.LeftClaimID}}</code> / <code>{{.RightClaimID}}</code>; no silent resolution.</p>{{else}}<p>No cited contradiction in the bounded pack; dossier conflicts may still block use.</p>{{end}}
{{range .Report.Result.Draft.Unknowns}}<p>Unknown: <code>{{.Code}}</code></p>{{else}}<p>No structured unknown; inspect the gaps below.</p>{{end}}
<h2>Invalidation and review triggers</h2>{{range .Report.Result.Draft.Invalidation}}<p><code>{{.Code}}</code> {{if .ClaimID}}for claim <code>{{.ClaimID}}</code>{{end}}</p>{{else}}<p>No trigger modeled; further research required.</p>{{end}}
<h2>Citations</h2>{{range .Report.Result.Draft.Citations}}<p>Claim <code>{{.ClaimID}}</code>, location {{.Location}}, source <a href="{{sourceLink $.Report.CaptureRunID $.Report.IssuerRef .SourceID}}"><code>{{.SourceID}}</code></a>. The link opens checksum-verified synthetic bytes for this capture.</p>{{else}}<p>No supported citations.</p>{{end}}
<h2>Evidence gaps and market exclusions</h2><p>Dossier gaps: {{range .Report.Pack.DossierGaps}}<code>{{.}}</code> {{else}}none listed{{end}}. Screen gaps: {{range .Report.Pack.ScreenGaps}}<code>{{.}}</code> {{else}}none listed{{end}}. Proposal gaps: {{range .Report.Pack.ProposalGaps}}<code>{{.}}</code> {{else}}none listed{{end}}.</p>
<p>Conflicts: {{range .Report.Pack.Conflicts}}<code>{{.}}</code> {{else}}none listed{{end}}.</p>
{{range .Report.Pack.MarketItems}}<p>Issue <code>{{.InstrumentRef}}</code>: {{.EligibilityState}}; reasons {{range .ReasonCodes}}<code>{{.}}</code> {{else}}none listed{{end}}.</p>{{end}}
<h2>Reproducibility</h2><p>Pack {{.Report.Pack.Version}} <code>{{.Report.InputSHA256}}</code>; result <code>{{.Report.ResultSHA256}}</code>; schema {{.Report.Result.Draft.SchemaVersion}}; service {{.Report.Version}}. Capture <code>{{.Report.Pack.CaptureSHA256}}</code>; screen <code>{{.Report.Pack.ScreenSHA256}}</code>; dossier <code>{{.Report.Pack.EvidenceSHA256}}</code>; proposal <code>{{.Report.Pack.ProposalSHA256}}</code>.</p>
<p><a href="{{.APILink}}">Machine-readable memo for this pinned capture and issuer</a></p>
{{else}}<p>Select an issuer reference from a dated dossier to inspect a mock memo. No issuer is selected by default.</p>{{end}}</body></html>`))

func (s Server) registerMemo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/memo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.Memo == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		if r.URL.Query().Get("ref") == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "ISSUER_REQUIRED"})
			return
		}
		report, err := s.Memo(r.Context(), r.URL.Query().Get("run_id"), r.URL.Query().Get("ref"))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(report)
	})
	mux.HandleFunc("GET /memo", func(w http.ResponseWriter, r *http.Request) {
		runID, issuerRef := r.URL.Query().Get("run_id"), r.URL.Query().Get("ref")
		var report app.MemoReport
		errorCode := ""
		hasReport := false
		if issuerRef != "" {
			if s.Memo == nil {
				errorCode = "SERVICE_NOT_CONFIGURED"
			} else {
				var err error
				report, err = s.Memo(r.Context(), runID, issuerRef)
				if err != nil {
					errorCode = "CAPTURE_OR_ISSUER_UNAVAILABLE"
				} else {
					hasReport = true
				}
			}
		}
		link := "/api/memo"
		if hasReport {
			link += "?" + (url.Values{"run_id": {report.CaptureRunID}, "ref": {report.IssuerRef}}).Encode()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = memoPage.Execute(w, struct {
			Report    app.MemoReport
			RunID     string
			IssuerRef string
			ErrorCode string
			HasReport bool
			APILink   string
		}{report, runID, issuerRef, errorCode, hasReport, link})
	})
}
