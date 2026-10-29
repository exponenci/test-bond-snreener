package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/sigaziev/bond-screener/internal/app"
)

var issuerIndexPage = template.Must(template.New("issuers").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Issuer dossiers</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:2rem auto;padding:0 1rem;line-height:1.45;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.5rem;border-bottom:1px solid #d8e1e7;text-align:left}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a> · <a href="/screener">Screener</a></p><h1>Issuer dossiers</h1><p class="notice">Synthetic, partial research only. These dossiers do not authorize trades or prove live source coverage.</p><form action="/issuers" method="get"><label>Capture run ID <input name="run_id" value="{{.RunID}}"></label><button type="submit">Load</button></form>{{if .Error}}<p class="notice">Dossiers unavailable: {{.Error}}</p>{{else}}<p>Capture <code>{{.Index.CaptureRunID}}</code> at {{.Index.AsOf.Format "2006-01-02 15:04 UTC"}}; {{len .Index.Dossiers}} issuer records. <a href="/api/issuers?run_id={{.RunID}}">JSON</a></p><table><thead><tr><th>Issuer</th><th>Issues</th><th>Coverage</th><th>Gaps / conflicts</th></tr></thead><tbody>{{range .Index.Dossiers}}<tr><td><a href="/issuer?run_id={{$.RunID}}&ref={{.IssuerRef}}">{{.DisplayName}} <code>{{.IssuerRef}}</code></a></td><td>{{len .InstrumentRefs}}</td><td>{{.CoverageState}}</td><td>{{len .Gaps}} / {{len .Conflicts}}</td></tr>{{end}}</tbody></table>{{end}}</body></html>`))

var issuerPage = template.Must(template.New("issuer").Funcs(template.FuncMap{
	"sourcePath": func(runID, issuer, id string) string {
		return "/issuer/source?run_id=" + url.QueryEscape(runID) + "&ref=" + url.QueryEscape(issuer) + "&id=" + url.QueryEscape(id)
	},
}).Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Issuer dossier</title><style>body{font:16px system-ui,sans-serif;max-width:1100px;margin:2rem auto;padding:0 1rem;line-height:1.45;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.45rem;border-bottom:1px solid #d8e1e7;text-align:left;vertical-align:top}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}small{color:#526578}</style></head><body><p><a href="/issuers?run_id={{.RunID}}">All issuers</a> · <a href="/screener">Screener</a></p><h1>{{.Dossier.DisplayName}} <code>{{.Dossier.IssuerRef}}</code></h1><p class="notice">Hypothetical synthetic dossier as of capture; not verified live credit research or a trade recommendation. Coverage: <strong>{{.Dossier.CoverageState}}</strong>.</p>{{if .Error}}<p class="notice">Unavailable: {{.Error}}</p>{{else}}<p>Legal identity {{.Dossier.LegalIdentityState}}; group <code>{{.Dossier.GroupRef}}</code> ({{.Dossier.GroupState}}); issues {{range .Dossier.InstrumentRefs}}<code>{{.}}</code> {{end}}; guarantor references {{range .Dossier.GuarantorRefs}}<code>{{.}}</code> ({{index $.Dossier.GuarantorStates .}}) {{else}}none verified{{end}}. An unreviewed reference is not verified credit support.</p><p>Capture <code>{{.Dossier.CaptureRunID}}</code> at {{.Dossier.AsOf.Format "2006-01-02 15:04 UTC"}}; facts <code>{{.Dossier.CaptureFactSHA256}}</code>; evidence input <code>{{.Dossier.EvidenceInputSHA256}}</code>; engine {{.Dossier.EngineVersion}}. <a href="/api/issuer?run_id={{.RunID}}&ref={{.Dossier.IssuerRef}}">JSON</a></p><h2>Coverage gaps and conflicts</h2>{{if .Dossier.Gaps}}<ul>{{range .Dossier.Gaps}}<li>{{.}}</li>{{end}}</ul>{{else}}<p>No detected gaps in this synthetic fixture; live validation remains open.</p>{{end}}{{if .Dossier.Conflicts}}<p>Conflicts:</p><ul>{{range .Dossier.Conflicts}}<li>{{.}}</li>{{end}}</ul>{{end}}
<h2>Financial periods and features</h2><p>Values are basis points of the stated ratio (10,000 bp = 1.0x). Stock/flow ratios require a full annual flow. No missing value is set to zero.</p>{{if .Dossier.Scorecard.Features}}<table><thead><tr><th>Period</th><th>Feature</th><th>Value</th><th>State / basis</th><th>Claim references</th></tr></thead><tbody>{{range .Dossier.Scorecard.Features}}<tr><td>{{.PeriodEnd.Format "2006-01-02"}}</td><td>{{.Code}}</td><td>{{if .ValueBPS}}{{.ValueBPS}} bp{{else}}—{{end}}</td><td>{{.State}}; {{.Standard}} {{.Currency}} {{if not .PeriodStart.IsZero}}from {{.PeriodStart.Format "2006-01-02"}}{{end}}</td><td>{{range .ClaimRefs}}<a href="#claim-{{.}}"><code>{{.}}</code></a> {{end}}</td></tr>{{end}}</tbody></table>{{else}}<p>No validated financial period available.</p>{{end}}
<h2>Rating and event claims</h2><p>Each item below is a source claim, not an independently confirmed real-world event. Verification state is explicit; unverified claims are not adopted as facts. A withdrawn rating is not a current rating.</p>{{range .Dossier.Ratings}}<p><strong>{{.Status}}</strong> rating claim: {{.Value}} ({{.PublishedAt.Format "2006-01-02"}}), <a href="#claim-{{.ID}}">claim {{.ID}}</a>.</p>{{else}}<p>No dated rating evidence.</p>{{end}}{{range .Dossier.Events}}<p><strong>{{.Status}}</strong> {{.Kind}} claim: {{.Value}} ({{.PublishedAt.Format "2006-01-02"}}), <a href="#claim-{{.ID}}">claim {{.ID}}</a>. Review only; not a trade command.</p>{{end}}<p>Market signal coverage: {{.Dossier.MarketSignalState}}. {{range .Dossier.MarketObservations.Observations}}{{.Code}} {{.PolicyEffect}}; {{end}}</p>
<h2>Evidence and claim navigation</h2>{{range .Dossier.Evidence.Artifacts}}<details id="artifact-{{.ID}}"><summary><code>{{.ID}}</code> · {{.Method}} · {{.Status}}</summary><p>Source {{.Source}}; published {{.PublishedAt.Format "2006-01-02 15:04 UTC"}}; effective {{.EffectiveFrom.Format "2006-01-02"}}; retrieved {{.RetrievedAt.Format "2006-01-02 15:04 UTC"}}; SHA-256 <code>{{.SHA256}}</code>.</p><p>Locator <code>{{.URL}}</code>. {{if .Synthetic}}<a href="{{sourcePath $.RunID $.Dossier.IssuerRef .ID}}">Open checksum-verified synthetic source text</a>{{else}}Live artifact viewer unavailable pending rights review{{end}}</p></details>{{else}}<p>No retrievable source artifact.</p>{{end}}{{range .Dossier.Evidence.Claims}}<p id="claim-{{.ID}}"><code>{{.ID}}</code> {{.Kind}} = {{.Value}} {{.Unit}} ({{.Status}}), location {{.Location}}; <a href="#artifact-{{.ArtifactID}}">source {{.ArtifactID}}</a>.</p>{{end}}
<h2>Mapping review and retrieval failures</h2>{{range .Dossier.Evidence.Reviews}}<p>{{.ReviewedAt.Format "2006-01-02 15:04 UTC"}}: {{.Relation}} {{.TargetRef}} — {{.Decision}} (synthetic review {{.ID}}).</p>{{else}}<p>No human-reviewed mapping history.</p>{{end}}{{range .Dossier.Evidence.Failures}}<p>{{.Code}}: {{.Detail}} ({{.AttemptedAt.Format "2006-01-02 15:04 UTC"}}). No automatic bypass.</p>{{end}}<h2>Manual review / retry</h2><p>Inspect the source and claim, record a correction with evidence and effective/review times, then rerun research. Durable corrections and live retries are not enabled without source rights and the secure research collector; no browser action silently changes the dossier.</p>{{end}}</body></html>`))

func (s Server) registerDossiers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/issuers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.DossierIndex == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		index, err := s.DossierIndex(r.Context(), r.URL.Query().Get("run_id"))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(index)
	})
	mux.HandleFunc("GET /api/issuer", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.Dossier == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		d, err := s.Dossier(r.Context(), r.URL.Query().Get("run_id"), r.URL.Query().Get("ref"))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(d)
	})
	mux.HandleFunc("GET /issuers", func(w http.ResponseWriter, r *http.Request) {
		var index app.DossierIndex
		var err error
		if s.DossierIndex == nil {
			err = http.ErrNotSupported
		} else {
			index, err = s.DossierIndex(r.Context(), r.URL.Query().Get("run_id"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = issuerIndexPage.Execute(w, struct {
			Index app.DossierIndex
			RunID string
			Error error
		}{index, r.URL.Query().Get("run_id"), err})
	})
	mux.HandleFunc("GET /issuer", func(w http.ResponseWriter, r *http.Request) {
		var d app.IssuerDossier
		var err error
		if s.Dossier == nil {
			err = http.ErrNotSupported
		} else {
			d, err = s.Dossier(r.Context(), r.URL.Query().Get("run_id"), r.URL.Query().Get("ref"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = issuerPage.Execute(w, struct {
			Dossier app.IssuerDossier
			RunID   string
			Error   error
		}{d, r.URL.Query().Get("run_id"), err})
	})
	mux.HandleFunc("GET /issuer/source", func(w http.ResponseWriter, r *http.Request) {
		if s.DossierSource == nil {
			http.Error(w, "source unavailable", http.StatusServiceUnavailable)
			return
		}
		body, mediaType, err := s.DossierSource(r.Context(), r.URL.Query().Get("run_id"), r.URL.Query().Get("ref"), r.URL.Query().Get("id"))
		if err != nil || mediaType != "text/plain" {
			http.Error(w, "source unavailable", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("GET /issuer/retry-plan", func(w http.ResponseWriter, r *http.Request) {
		plan, err := app.RetryPlan(strings.TrimSpace(r.URL.Query().Get("ref")), strings.TrimSpace(r.URL.Query().Get("source")))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "INVALID"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": "PREVIEW_ONLY", "plan": plan})
	})
}
