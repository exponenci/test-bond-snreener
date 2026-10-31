package web

import (
	"encoding/json"
	"html/template"
	"net/http"

	"github.com/sigaziev/bond-screener/internal/analytics/fundcash"
)

var fundCashPage = template.Must(template.New("fund-cash").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Invented cash and fund sensitivity</title><body><p><a href="/">Status</a> · <a href="/proposals">Owner proposal gates</a></p><h1>Invented cash versus money-market fund</h1><p>This is synthetic research, not a TMON quote or return. A fund is not risk-free cash or an insured deposit. No recommendation or order is enabled. The 15% case is a planning assumption and 17% is hypothetical. All table money is in kopecks; the invented future exit bid is net of assumed internal fund expenses.</p>{{if .Error}}<p>{{.Error}}</p>{{else}}<table><thead><tr><th>NAV</th><th>Fund share (bp)</th><th>Units</th><th>State</th><th>Cash after buy / floor</th><th>Purchase / hypothetical exit gross</th><th>Buy / sell brokerage fees</th><th>Buy / sell slippage</th><th>Interim / terminal stress loss</th><th>Tax rate: tax / fund net / increment vs cash</th><th>Reasons</th></tr></thead><tbody>{{range .Report.Scenarios}}<tr><td>{{.NAVKopecks}}</td><td>{{.AllocationBPS}}</td><td>{{.Units}}</td><td>{{.State}}</td><td>{{.PostBuyCashKopecks}} / {{.CashFloorKopecks}}</td><td>{{.CapitalKopecks}} / {{.FundGrossProceedsKopecks}}</td><td>{{.BuyFeeKopecks}} / {{.SellFeeKopecks}}</td><td>{{.BuySlippageKopecks}} / {{.SellSlippageKopecks}}</td><td>{{.InterimStressLossKopecks}} / {{.TerminalStressLossKopecks}}</td><td>{{range .TaxCases}}{{.RateBPS}} bp: {{.TaxKopecks}} / {{.FundNetKopecks}} / {{.IncrementVsCashKopecks}}; {{end}}</td><td>{{range .ReasonCodes}}{{.}}; {{end}}</td></tr>{{end}}</tbody></table><p>Input hashes and source times: <a href="/api/fund-cash-demo?synthetic_fixture=1">JSON</a>. Exit prices and liquidity are invented and cannot validate a real purchase.</p>{{end}}</body></html>`))

func (s Server) registerFundCashDemo(mux *http.ServeMux) {
	queryOK := func(r *http.Request) bool {
		q := r.URL.Query()
		return len(q) == 1 && len(q["synthetic_fixture"]) == 1 && q.Get("synthetic_fixture") == "1"
	}
	mux.HandleFunc("GET /api/fund-cash-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !queryOK(r) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"})
			return
		}
		_ = json.NewEncoder(w).Encode(fundcash.BuildSyntheticReport())
	})
	mux.HandleFunc("GET /fund-cash-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		data := struct {
			Report fundcash.ResearchReport
			Error  string
		}{}
		if !queryOK(r) {
			w.WriteHeader(http.StatusBadRequest)
			data.Error = "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
		} else {
			data.Report = fundcash.BuildSyntheticReport()
		}
		_ = fundCashPage.Execute(w, data)
	})
}
