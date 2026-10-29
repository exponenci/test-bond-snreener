package web

import (
	"encoding/json"
	"html/template"
	"net/http"

	"github.com/sigaziev/bond-screener/internal/app"
)

var datedOptimizerPage = template.Must(template.New("dated-optimizer").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Hypothetical dated bond comparison</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a> · <a href="/proposals">Owner gates</a></p><h1>Hypothetical dated bond comparison</h1><p class="notice">Invented source fixtures and future exit assumptions only. Not owner data or an executable 2027 quote. Recommendations and orders are disabled.</p>{{if .Error}}<p class="notice">{{.Error}}</p>{{else}}<p>As of {{.Demo.AsOf.Format "2006-01-02 15:04 UTC"}}; Moscow market-date horizon {{.Demo.Horizon.Format "2006-01-02"}}. State <code>{{.Demo.Result.State}}</code>.</p>{{if .Demo.Result.ReasonCodes}}<ul>{{range .Demo.Result.ReasonCodes}}<li><code>{{.}}</code></li>{{end}}</ul>{{end}}<h2>Buyer-entitled receipts through horizon</h2>{{range .Demo.Result.Projections}}<h3><code>{{.InstrumentRef}}</code> — {{.State}}</h3><p>Terms <code>{{.TermsSourceRef}}</code> / <code>{{.TermsSHA256}}</code>; settlement {{.SettlementDate.Format "2006-01-02"}}; residual principal {{.ResidualPrincipalKopecks}} kopecks; hypothetical exit {{.ExitGrossKopecks}} kopecks; provisional tax {{.ProvisionalTaxKopecks}} kopecks; future exit fee/slippage {{.ExitFeeKopecks}}/{{.ExitSlippageKopecks}} kopecks.</p><table><thead><tr><th>Payment date</th><th>Component</th><th>Amount (kopecks)</th></tr></thead><tbody>{{range .Receivable}}<tr><td>{{.PaymentDate.Format "2006-01-02"}}</td><td>{{.Component}}</td><td>{{.AmountKopecks}}</td></tr>{{end}}</tbody></table>{{if .ExcludedCouponIDs}}<p>Buyer-excluded coupons: {{range .ExcludedCouponIDs}}<code>{{.}}</code> {{end}}</p>{{end}}{{end}}{{with .Demo.Result.Comparison}}<h2>Bounded optimizer</h2><p>State <code>{{.State}}</code>; objective improvement {{.ImprovementKopecks}} kopecks; interim/terminal stress losses {{.Proposed.CombinedInterimLossKopecks}}/{{.Proposed.CombinedTerminalLossKopecks}} kopecks. These are modeled sensitivities, not a 5% realized-loss guarantee.</p>{{end}}<h2>Reproducibility</h2><p>Input <code>{{.Demo.Result.InputSHA256}}</code>; result <code>{{.Demo.Result.ResultSHA256}}</code>. <a href="/api/dated-optimizer-demo?synthetic_fixture=1">JSON readback</a></p>{{end}}</body></html>`))

func datedFixtureQuery(r *http.Request) bool {
	q := r.URL.Query()
	return len(q) == 1 && len(q["synthetic_fixture"]) == 1 && q.Get("synthetic_fixture") == "1"
}

func (s Server) registerDatedOptimizerDemo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/dated-optimizer-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !datedFixtureQuery(r) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"})
			return
		}
		demo, err := app.BuildDatedOptimizerDemo()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "SYNTHETIC_DATED_FIXTURE_UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(demo)
	})
	mux.HandleFunc("GET /dated-optimizer-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		data := struct {
			Demo  app.DatedOptimizerDemo
			Error string
		}{}
		if !datedFixtureQuery(r) {
			w.WriteHeader(http.StatusBadRequest)
			data.Error = "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
		} else {
			var err error
			data.Demo, err = app.BuildDatedOptimizerDemo()
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				data.Error = "SYNTHETIC_DATED_FIXTURE_UNAVAILABLE"
			}
		}
		_ = datedOptimizerPage.Execute(w, data)
	})
}
