package web

import (
	"encoding/json"
	"html/template"
	"net/http"

	"github.com/sigaziev/bond-screener/internal/analytics/policyvariants"
)

var policyVariantsPage = template.Must(template.New("policy-variants").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Invented policy tradeoffs</title><style>body{font:16px system-ui,sans-serif;max-width:1200px;margin:2rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left;vertical-align:top}code{overflow-wrap:anywhere}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}</style></head><body><p><a href="/">Status</a> · <a href="/proposals">Owner gates</a></p><h1>Invented policy tradeoffs</h1><p class="notice">Synthetic 300k and 1.5m RUB portfolios only. The 5% modeled interim/terminal stress cap never changes and cannot guarantee realized loss. All thresholds are owner-review hypotheses, not accepted policy. No live recommendation or order. 15% tax is a planning assumption; 17% is hypothetical.</p>{{if .Error}}<p class="notice">{{.Error}}</p>{{else}}<p>The invented candidate matures before end-2027. Its principal and coupon are maturity cash flows, not a market sale; only entry turnover and the 0.04% purchase fee count in base economics. A forced interim exit adds a separate fee/slippage stress. The invented OFZ comparator is an illustrative incremental net outcome, not a live quote. Deposits remain unpriced without dated terms and tax/insurance review; money funds are securities, not cash. The near-tie tax variant alone changes that invented OFZ comparator; it is not an approved policy winner. A 30-minute quote may pass a one-hour research screen but never the 300-second hypothetical proposal gate.</p><table><thead><tr><th>Budget / variant and times</th><th>Provisional thresholds</th><th>Cash / duration</th><th>Interim / terminal modeled loss, 5% cap</th><th>Opportunity and reasons</th></tr></thead><tbody>{{range .Report.Results}}<tr><td>{{.NAVKopecks}} kopecks<br><code>{{.Variant.Name}}</code><br>As of {{.AsOf.Format "2006-01-02 15:04 UTC"}}; horizon {{.Horizon.Format "2006-01-02"}}<br>Invented quote <code>{{.QuoteRef}}</code>: published {{.QuotePublishedAt.Format "15:04"}}, observed {{.QuoteAt.Format "15:04"}}, retrieved {{.QuoteRetrievedAt.Format "15:04"}} UTC</td><td>Cash {{.Variant.CashFloorBPS}} bp; issue/group {{.Variant.IssueLimitBPS}}/{{.Variant.GroupLimitBPS}} bp; duration {{.Variant.DurationLimitBPSYears}} bp-years; exit {{.Variant.MaxExitDays}} days at {{.Variant.MaxParticipationBPS}} bp turnover; research quote {{.Variant.ResearchMaxQuoteAgeSeconds}} s; min net benefit {{.Variant.MinNetImprovementKopecks}} kopecks</td><td>{{.PostBuyCashKopecks}} kopecks cash; marked NAV {{.PostBuyMarkedNAVKopecks}} kopecks<br>{{.WeightedDurationBPSYears}} bp-years<br>Entry turnover {{.EntryTurnoverKopecks}} kopecks</td><td>{{if .InterimStressLossKopecks}}{{.InterimStressLossKopecks}}{{else}}UNPRICED{{end}} / {{if .TerminalStressLossKopecks}}{{.TerminalStressLossKopecks}}{{else}}UNPRICED{{end}} kopecks<br>cap {{.StressCapKopecks}} kopecks</td><td>Invented candidate cost {{.CandidateCostKopecks}}; principal/coupon maturity receipt {{.CandidatePrincipalKopecks}}/{{.CandidateCouponKopecks}} kopecks at {{.CandidateMaturity.Format "2006-01-02"}}; invented OFZ increment {{.OFZAlternativeIncrementKopecks}} kopecks.<br>{{range .TaxCases}}{{.RateBPS}} bp tax: coupon/capital {{if .EstimatedCouponTaxKopecks}}{{.EstimatedCouponTaxKopecks}}/{{.EstimatedCapitalTaxKopecks}}{{else}}UNPRICED{{end}}; {{if .ImprovementVsOFZKopecks}}improvement vs invented OFZ {{.ImprovementVsOFZKopecks}} kopecks{{else}}unpriced{{end}}; research {{.ResearchState}}; {{range .ReasonCodes}}<code>{{.}}</code> {{end}}; proposal gate {{.ProposalGateState}} {{range .ProposalReasonCodes}}<code>{{.}}</code> {{end}}<br>{{end}}{{if .TaxRankingReversal}}Tax ranking reverses; abstain.{{end}}</td></tr>{{end}}</tbody></table><p>Report SHA-256 <code>{{.Report.ReportSHA256}}</code>. Input/result hashes and complete assumptions: <a href="/api/policy-variants-demo?synthetic_fixture=1">JSON readback</a>.</p>{{end}}</body></html>`))

func policyVariantsFixtureQuery(r *http.Request) bool {
	q := r.URL.Query()
	return len(q) == 1 && len(q["synthetic_fixture"]) == 1 && q.Get("synthetic_fixture") == "1"
}

func (s Server) registerPolicyVariantsDemo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/policy-variants-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !policyVariantsFixtureQuery(r) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"})
			return
		}
		report, err := policyvariants.BuildSyntheticReport()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "SYNTHETIC_POLICY_VARIANTS_UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(report)
	})
	mux.HandleFunc("GET /policy-variants-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		data := struct {
			Report policyvariants.Report
			Error  string
		}{}
		if !policyVariantsFixtureQuery(r) {
			w.WriteHeader(http.StatusBadRequest)
			data.Error = "EXPLICIT_SYNTHETIC_FIXTURE_REQUIRED"
		} else {
			var err error
			data.Report, err = policyvariants.BuildSyntheticReport()
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				data.Error = "SYNTHETIC_POLICY_VARIANTS_UNAVAILABLE"
			}
		}
		_ = policyVariantsPage.Execute(w, data)
	})
}
