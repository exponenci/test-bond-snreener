package web

import (
	"encoding/json"
	"html/template"
	"net/http"

	"github.com/sigaziev/bond-screener/internal/workflow"
)

var syntheticDecisionPage = template.Must(template.New("synthetic-decision").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Linked hypothetical decision research</title><style>body{font:16px system-ui,sans-serif;max-width:1100px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left}code{overflow-wrap:anywhere}</style></head><body><p><a href="/analysis/runs">Run history</a> · <a href="/proposals">Owner proposal gates</a></p><h1>Linked hypothetical decision research</h1><p class="notice">Separate invented fixture, linked only to a verified run context. It is not sourced from the owner's captured accounts or real market quotes. Owner proposals and memos still abstain. No recommendation, approval, deposit placement, or broker order is enabled.</p>
{{if .Error}}<p class="notice">Artifact unavailable or integrity/configuration check failed. Build it explicitly with the guarded CLI command.</p>{{else}}
<p>Parent run <code>{{.Decision.ParentRunID}}</code>; as of {{.Decision.AsOf.Format "2006-01-02 15:04 UTC"}}; horizon {{.Decision.Horizon}}; artifact <code>{{.Decision.SHA256}}</code>.</p><h2>Assumptions and gaps</h2><ul>{{range .Decision.Assumptions}}<li><code>{{.}}</code></li>{{end}}</ul>
<table><thead><tr><th>Scenario</th><th>Classification</th><th>Counterfactual pattern</th><th>Net improvement (kopecks)</th><th>Policy/memo</th><th>Priced alternatives</th></tr></thead><tbody>{{range .Decision.Cases}}<tr><td>{{.Name}}</td><td><code>{{.Classification}}</code></td><td>{{.TradePattern}}</td><td>{{.Comparison.ImprovementKopecks}}</td><td>{{.Comparison.State}} / {{.Memo.Action}}</td><td>{{range .Comparison.Alternatives}}{{.Kind}}: {{if .Priced}}{{.TerminalNetKopecks}}{{else}}UNPRICED ({{.Reason}}){{end}}<br>{{end}}</td></tr>{{end}}</tbody></table>
{{range .Decision.Cases}}<details><summary>{{.Name}} — input <code>{{.Comparison.InputSHA256}}</code>, result <code>{{.Comparison.ResultSHA256}}</code></summary><p>Current net terminal {{.Comparison.Current.BaseTerminalNetKopecks}}; hypothetical bounded portfolio {{.Comparison.Proposed.BaseTerminalNetKopecks}}; interim modeled stress loss {{.Comparison.Proposed.CombinedInterimLossKopecks}}; terminal modeled stress loss {{.Comparison.Proposed.CombinedTerminalLossKopecks}} (kopecks). Modeled 5% is not a realized-loss guarantee.</p><p>Trade legs are counterfactual, never executable orders:</p><ul>{{range .Comparison.Proposed.Trades}}<li>{{.Side}} {{.Lots}} lot(s) of <code>{{.InstrumentRef}}</code>; dirty price {{.DirtyPriceKopecksPerLot}}, fee {{.FeeKopecks}}, tax {{.TaxKopecks}}, slippage {{.SlippageKopecks}} kopecks; hypothetical quote <code>{{.QuoteSourceRef}}</code></li>{{else}}<li>No trade leg.</li>{{end}}</ul><p>Rationale: {{range .RationaleCodes}}<code>{{.}}</code> {{end}}</p><p>Fixture citations: {{range .Citations}}<code>{{.}}</code> {{end}}. This single invented cash fact is not credit research.</p></details>{{end}}
<p><a href="/api/hypothetical-decision?synthetic_fixture=1&amp;run_id={{.Decision.ParentRunID}}">Machine-readable linked artifact</a></p>{{end}}</body></html>`))

func (s Server) registerSyntheticDecision(mux *http.ServeMux) {
	valid := func(r *http.Request) bool {
		q := r.URL.Query()
		return len(q["synthetic_fixture"]) == 1 && q.Get("synthetic_fixture") == "1" && len(q["run_id"]) == 1 && q.Get("run_id") != "" && len(q) == 2
	}
	mux.HandleFunc("GET /api/hypothetical-decision", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !valid(r) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "EXPLICIT_SYNTHETIC_RUN_REQUIRED"})
			return
		}
		if s.SyntheticDecision == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "SYNTHETIC_DECISION_DISABLED"})
			return
		}
		d, err := s.SyntheticDecision(r.Context(), r.URL.Query().Get("run_id"))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "SYNTHETIC_DECISION_UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(d)
	})
	mux.HandleFunc("GET /hypothetical-decision", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		var d workflow.SyntheticDecision
		var err error
		if valid(r) && s.SyntheticDecision != nil {
			d, err = s.SyntheticDecision(r.Context(), r.URL.Query().Get("run_id"))
		}
		bad := !valid(r)
		if bad {
			w.WriteHeader(http.StatusBadRequest)
		} else if s.SyntheticDecision == nil || err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		_ = syntheticDecisionPage.Execute(w, struct {
			Decision workflow.SyntheticDecision
			Error    bool
		}{d, bad || s.SyntheticDecision == nil || err != nil})
	})
}
