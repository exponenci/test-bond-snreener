package web

import (
	"encoding/json"
	"html/template"
	"net/http"

	"github.com/sigaziev/bond-screener/internal/app"
)

var optimizerDemoPage = template.Must(template.New("optimizer-demo").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Synthetic optimizer research preview</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a> · <a href="/proposals">Owner proposal gates</a></p><h1>Hypothetical synthetic optimizer research preview</h1><p class="notice">Frozen synthetic fixture. These holdings and calculations are illustrative, not based on the owner's capture. Recommendations and orders are disabled. No account, broker, or trading action is available here.</p>
{{if .ErrorCode}}<p class="notice">Optimizer demo unavailable: {{.ErrorCode}}.</p>{{else}}
<p>Fixture <code>{{.Demo.CaptureRef}}</code>; portfolio <code>{{.Demo.PortfolioRef}}</code>; as of {{.Demo.AsOf.Format "2006-01-02 15:04 UTC"}}; horizon {{.Demo.Horizon.Format "2006-01-02"}}.</p>
<p>State <strong>{{.Demo.Result.State}}</strong>; confidence {{.Demo.Result.Confidence}}{{if .Demo.Result.Proposed.Lots}}; evaluated states {{.Demo.Result.StatesEvaluated}}; one-basis-point cost check passed {{.Demo.Result.OneBPSCostCheckPass}}{{end}}.</p>
{{if .Demo.Result.ReasonCodes}}<h2>Decision reasons</h2><ul>{{range .Demo.Result.ReasonCodes}}<li><code>{{.}}</code></li>{{end}}</ul>{{end}}
{{if .Demo.Result.PerturbationReason}}<p>Cost sensitivity: <code>{{.Demo.Result.PerturbationReason}}</code>.</p>{{end}}
<h2>Portfolio comparison</h2><table><thead><tr><th>Case</th><th>Cash (kopecks)</th><th>NAV (kopecks)</th><th>Net terminal (kopecks)</th><th>Interim stress loss</th><th>Terminal stress loss</th><th>Turnover</th></tr></thead><tbody>
{{with .Demo.Result.Current}}<tr><td>Current</td><td>{{.CashKopecks}}</td><td>{{.NAVKopecks}}</td><td>{{.BaseTerminalNetKopecks}}</td><td>{{.CombinedInterimLossKopecks}}</td><td>{{.CombinedTerminalLossKopecks}}</td><td>{{.TurnoverKopecks}}</td></tr>{{end}}
{{with .Demo.Result.Greedy}}{{if .Lots}}<tr><td>Greedy baseline</td><td>{{.CashKopecks}}</td><td>{{.NAVKopecks}}</td><td>{{.BaseTerminalNetKopecks}}</td><td>{{.CombinedInterimLossKopecks}}</td><td>{{.CombinedTerminalLossKopecks}}</td><td>{{.TurnoverKopecks}}</td></tr>{{end}}{{end}}
{{with .Demo.Result.Proposed}}{{if .Lots}}<tr><td>Best bounded fixture portfolio</td><td>{{.CashKopecks}}</td><td>{{.NAVKopecks}}</td><td>{{.BaseTerminalNetKopecks}}</td><td>{{.CombinedInterimLossKopecks}}</td><td>{{.CombinedTerminalLossKopecks}}</td><td>{{.TurnoverKopecks}}</td></tr>{{end}}{{end}}
</tbody></table>
{{if .Demo.Result.Proposed.Lots}}<h2>Hypothetical allocation</h2><table><thead><tr><th>Instrument</th><th>Current lots</th><th>Greedy lots</th><th>Optimized lots</th></tr></thead><tbody>{{range $id, $lots := .Demo.Result.Current.Lots}}<tr><td><code>{{$id}}</code></td><td>{{$lots}}</td><td>{{index $.Demo.Result.Greedy.Lots $id}}</td><td>{{index $.Demo.Result.Proposed.Lots $id}}</td></tr>{{end}}</tbody></table>
<h2>Signed constraint slack</h2><table><thead><tr><th>Constraint</th><th>Unit</th><th>Current</th><th>Best bounded fixture portfolio</th></tr></thead><tbody>{{range $code, $slack := .Demo.Result.Current.ConstraintSlackBPS}}<tr><td><code>{{$code}}</code></td><td>{{index $.Demo.Result.Current.ConstraintSlackUnits $code}}</td><td>{{$slack}}</td><td>{{index $.Demo.Result.Proposed.ConstraintSlackBPS $code}}</td></tr>{{end}}</tbody></table>{{else}}<p>Optimization was blocked before a hypothetical allocation was computed.</p>{{end}}
<h2>Alternatives</h2><p>Best priced alternative: {{.Demo.Result.BestAlternativeKind}}{{if .Demo.Result.Proposed.Lots}}. Improvement versus it: {{.Demo.Result.ImprovementKopecks}} kopecks{{end}}.</p><table><thead><tr><th>Alternative</th><th>Net terminal value</th><th>Reason / source</th></tr></thead><tbody>{{range .Demo.Result.Alternatives}}<tr><td>{{.Kind}}</td><td>{{if .Priced}}{{.TerminalNetKopecks}} kopecks{{else}}Unpriced{{end}}</td><td>{{.Reason}} <code>{{.SourceRef}}</code></td></tr>{{end}}</tbody></table>
<h2>Reproducibility</h2><p>Engine <code>{{.Demo.Result.Version}}</code>; input <code>{{.Demo.Result.InputSHA256}}</code>; result <code>{{.Demo.Result.ResultSHA256}}</code>.</p><p><a href="/api/optimizer-demo?synthetic_fixture=1">Machine-readable synthetic result</a></p>{{end}}</body></html>`))

func (s Server) registerOptimizerDemo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/optimizer-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Query().Get("synthetic_fixture") != "1" || r.URL.Query().Has("run_id") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"})
			return
		}
		demo, err := app.BuildOptimizerDemo()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "SYNTHETIC_FIXTURE_UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(demo)
	})
	mux.HandleFunc("GET /optimizer-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		data := struct {
			Demo      app.OptimizerDemo
			ErrorCode string
		}{}
		if r.URL.Query().Get("synthetic_fixture") != "1" || r.URL.Query().Has("run_id") {
			w.WriteHeader(http.StatusBadRequest)
			data.ErrorCode = "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
		} else {
			var err error
			data.Demo, err = app.BuildOptimizerDemo()
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				data.ErrorCode = "SYNTHETIC_FIXTURE_UNAVAILABLE"
			}
		}
		_ = optimizerDemoPage.Execute(w, data)
	})
}
