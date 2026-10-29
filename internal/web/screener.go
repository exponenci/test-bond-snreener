package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
)

var screenPage = template.Must(template.New("screener").Funcs(template.FuncMap{
	"reasonList": func(reasons []screener.Reason) string {
		parts := make([]string, len(reasons))
		for i, r := range reasons {
			parts[i] = string(r)
		}
		return strings.Join(parts, ", ")
	},
	"metric": func(m bond.Metric) string {
		if m.State != "OK" {
			return m.State
		}
		return fmt.Sprintf("%.6g", m.Value)
	},
	"number": func(v *float64) string {
		if v == nil {
			return "Undefined"
		}
		return fmt.Sprintf("%.3f", *v)
	},
}).Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Bond screener</title><style>body{font:16px system-ui,sans-serif;max-width:1200px;margin:2rem auto;padding:0 1rem;line-height:1.45;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #d8e1e7;text-align:left;vertical-align:top}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}input{max-width:12rem}label{display:inline-block;margin:.35rem .6rem .35rem 0}small{color:#526578}</style></head><body>
<p><a href="/">Status</a> · <a href="/portfolio">Portfolio</a> · <a href="/alerts">Alerts</a></p><h1>Bond screener</h1>
<p class="notice">Read-only synthetic research as of the pinned capture, not current executable prices. Order-book quotes are observations, not fill guarantees. No trading recommendation or order submission.</p>
{{if not .Error}}<p class="notice">Derivation: <strong>{{.Snapshot.AssumptionState}}</strong>. Custom filters recalculate with the current configuration and engine; only the default archived stage is a frozen run result.</p>{{end}}
<form method="get" action="/screener">
<label>Run ID <input name="run_id" value="{{.Request.RunID}}"></label>
<label>Currency <input name="currency" value="{{.Request.Filters.Currency}}"></label>
<label>Coupon <input name="coupon_type" value="{{.Request.Filters.CouponType}}"></label>
<label>Ratings (unsourced in M3; setting excludes all) <input name="ratings" value="{{.Ratings}}"></label>
<label>Max duration (years) <input name="max_duration_years" type="number" step="0.01" min="0" value="{{.Request.Filters.MaxDurationYears}}"></label>
<label>Max maturity (days) <input name="max_maturity_days" type="number" min="0" value="{{.Request.Filters.MaxMaturityDays}}"></label>
<label>Min turnover (lots) <input name="min_turnover_lots" type="number" min="0" value="{{.Request.Filters.MinTurnoverLots}}"></label>
<label>Max zero-trade days <input name="max_zero_trade_days" type="number" min="0" value="{{.Request.Filters.MaxZeroTradeDays}}"></label>
<label>Max lot (kopecks) <input name="max_lot_kopecks" type="number" min="0" value="{{.Request.Filters.MaxLotKopecks}}"></label>
<label>Max group weight (bp) <input name="max_group_weight_bps" type="number" min="0" max="10000" value="{{.Request.Filters.MaxGroupWeightBPS}}"></label>
<label>Max quote age (seconds) <input name="max_quote_age_seconds" type="number" min="0" value="{{.Request.Filters.MaxQuoteAgeSeconds}}"></label>
<label>Max curve age (days) <input name="max_curve_age_days" type="number" min="1" value="{{.Request.Filters.MaxCurveAgeDays}}"></label>
<label>Max liquidity age (days) <input name="max_liquidity_age_days" type="number" min="1" value="{{.Request.Filters.MaxLiquidityAgeDays}}"></label>
<label>Max participation (bp) <input name="max_participation_bps" type="number" min="1" max="10000" value="{{.Request.Filters.MaxParticipationBPS}}"></label>
<label>Max liquidation (business days) <input name="max_liquidation_days" type="number" min="1" value="{{.Request.Filters.MaxLiquidationDays}}"></label>
<label>Sort <select name="sort"><option value="score" {{if eq .Request.Sort "score"}}selected{{end}}>Score</option><option value="isin" {{if eq .Request.Sort "isin"}}selected{{end}}>ISIN</option><option value="duration" {{if eq .Request.Sort "duration"}}selected{{end}}>Duration</option><option value="maturity" {{if eq .Request.Sort "maturity"}}selected{{end}}>Maturity</option></select></label>
<label>Compare ISINs <input name="compare" value="{{.Compare}}"></label>
<label>Include excluded <select name="include_excluded"><option value="true" {{if .Request.IncludeExcluded}}selected{{end}}>Yes</option><option value="false" {{if not .Request.IncludeExcluded}}selected{{end}}>No</option></select></label>
<button type="submit">Screen</button></form>
<p>Saved/bookmarkable presets: <a href="/screener?currency=RUB&coupon_type=FIXED&sort=score">Fixed RUB</a> · <a href="/screener?currency=RUB&coupon_type=FIXED&max_duration_years=1&sort=duration">Short duration</a>.</p>
{{if .Error}}<p class="notice">Screener unavailable: {{.Error}}</p>{{else}}
<p>Capture <code>{{.Snapshot.CaptureRunID}}</code> at {{.Snapshot.CaptureAsOf.Format "2006-01-02 15:04:05 UTC"}}; inventory {{.Snapshot.InventoryCount}}, screen-eligible {{.Snapshot.EligibleCount}}, displayed {{len .Snapshot.Rows}}. Coverage: <strong>{{.Snapshot.CoverageState}}</strong>.</p>
{{if .Snapshot.CoverageLimitations}}<ul>{{range .Snapshot.CoverageLimitations}}<li>{{.}}</li>{{end}}</ul>{{end}}
<p><a href="{{.CSVURL}}">CSV of these displayed rows</a> · <a href="{{.APIURL}}">JSON of these displayed rows</a></p>
{{if .Snapshot.Rows}}<table><thead><tr><th>ISIN / group</th><th>Screen</th><th>Ask / bid</th><th>Yield / duration</th><th>Gap / score</th><th>Freshness and reasons</th></tr></thead><tbody>
{{range .Snapshot.Rows}}<tr>
<td><code>{{.ISIN}}</code><br><small>{{.GroupRef}}</small></td>
<td>{{if .Eligible}}Eligible for research{{else}}Excluded{{end}}<br><small>Rank {{.Rank}}; {{.CouponType}} {{.Currency}}; lot {{.LotSize}}</small></td>
<td>{{if .Ask}}{{.Ask.PriceKopecks}} / {{if .Bid}}{{.Bid.PriceKopecks}}{{else}}bid absent{{end}} kopecks per bond ({{.Ask.Convention}} quote; payable includes accrued){{else}}No ask{{end}}</td>
<td>{{if .Analysis}}YTW {{metric .Analysis.YTW}}<br>modified {{metric .Analysis.ModifiedDurationYears}} years<br>DV01 {{if .DV01Kopecks}}{{.DV01Kopecks}}{{else}}unknown{{end}} kopecks per lot{{else}}Unsupported: {{.AnalyticsReason}}{{end}}</td>
<td>{{if eq .Curve.State "OK"}}Duration-matched gap {{.Curve.GapBPS}} bp<br>{{else}}Curve {{.Curve.State}}<br>{{end}}{{if .ScoreBPS}}Illustrative hold yield after buy fee and coupon-only tax {{number .ScoreBPS}} bp{{else}}No rankable hold yield{{end}}{{if .Cost}}<br>Immediate one-lot round-trip friction: {{.Cost.RoundTripKopecks}} kopecks{{end}}</td>
<td>{{if .Ask}}Ask observed {{.Ask.ObservedAt.Format "2006-01-02 15:04 UTC"}}<br><small>Source {{.Ask.SourceFactID}}</small><br>{{end}}{{if .Liquidity}}Turnover {{.Liquidity.TurnoverLots}} lots / {{.Liquidity.WindowDays}} days; zero-trade {{.Liquidity.ZeroTradeDays}}<br>{{end}}{{if .Reasons}}<code>{{reasonList .Reasons}}</code>{{end}}{{if .Warnings}}<br><small>{{reasonList .Warnings}}</small>{{end}}</td>
</tr>{{end}}</tbody></table>{{else}}<p>No rows match this displayed view. Remove compare/filter settings or include exclusions to inspect the inventory.</p>{{end}}
<h2>Provenance</h2><p>Engine <code>{{.Snapshot.EngineVersion}}</code>; capture input <code>{{.Snapshot.CaptureInputSHA256}}</code>; selected facts <code>{{.Snapshot.FactSetSHA256}}</code>; analysis inputs <code>{{.Snapshot.AnalysisInputSHA256}}</code>; displayed view <code>{{.Snapshot.ViewInputSHA256}}</code>. Horizon {{.Snapshot.DecisionHorizon}}; commission {{.Snapshot.CommissionBPS}} bp per operation; provisional coupon tax {{.Snapshot.EstimatedCouponTaxBPS}} bp. {{.Snapshot.AssumptionState}}. The curve is a dated synthetic OFZ zero-curve approximation; no fit residual or live spread validation is available.</p>{{end}}</body></html>`))

func screenURL(path string, values url.Values) string {
	q := url.Values{}
	for key, entries := range values {
		for _, v := range entries {
			q.Add(key, v)
		}
	}
	return path + "?" + q.Encode()
}

func (s Server) registerScreener(mux *http.ServeMux) {
	load := func(r *http.Request) (app.ScreenerSnapshot, app.ScreenRequest, error) {
		request, err := app.ParseScreenRequest(r.URL.Query())
		if err != nil {
			return app.ScreenerSnapshot{}, request, err
		}
		if s.Screen == nil {
			return app.ScreenerSnapshot{}, request, errors.New("no PostgreSQL capture configured")
		}
		snapshot, err := s.Screen(r.Context(), request.RunID, request.Filters)
		if err != nil {
			return app.ScreenerSnapshot{}, request, err
		}
		return app.DisplayScreen(snapshot, request), request, nil
	}
	mux.HandleFunc("GET /api/screener", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		snapshot, _, err := load(r)
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(snapshot)
	})
	mux.HandleFunc("GET /screener.csv", func(w http.ResponseWriter, r *http.Request) {
		snapshot, _, err := load(r)
		if err != nil {
			http.Error(w, "screener unavailable", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=bond-screener.csv")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Capture-Run-ID", snapshot.CaptureRunID)
		_ = app.WriteScreenCSV(w, snapshot)
	})
	mux.HandleFunc("GET /screener", func(w http.ResponseWriter, r *http.Request) {
		snapshot, request, err := load(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = screenPage.Execute(w, struct {
			Snapshot                         app.ScreenerSnapshot
			Request                          app.ScreenRequest
			Ratings, Compare, CSVURL, APIURL string
			Error                            error
		}{snapshot, request, strings.Join(request.Filters.Ratings, ","), strings.Join(request.Compare, ","), screenURL("/screener.csv", r.URL.Query()), screenURL("/api/screener", r.URL.Query()), err})
	})
	mux.HandleFunc("GET /api/alerts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.Screen == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		snapshot, err := s.Screen(r.Context(), r.URL.Query().Get("run_id"), screener.DefaultFilters())
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(app.Alerts(snapshot))
	})
	mux.HandleFunc("GET /alerts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if s.Screen == nil {
			_, _ = w.Write([]byte("Alerts unavailable; configure PostgreSQL capture."))
			return
		}
		snapshot, err := s.Screen(r.Context(), r.URL.Query().Get("run_id"), screener.DefaultFilters())
		if err != nil {
			_, _ = w.Write([]byte("Alerts unavailable for this capture."))
			return
		}
		_ = template.Must(template.New("alerts").Parse(`<html><body><p><a href="/screener">Screener</a></p><h1>Observations</h1><p>Derivation: <strong>CURRENT_RULE_PROJECTION_NOT_ARCHIVED</strong>. Read-only current alert rules applied to a synthetic screen, not an archived alert stage; never trade commands.</p>{{range .}}<p><strong>{{.Severity}} {{.Code}}</strong>: {{.Evidence}}. Policy effect: {{.PolicyEffect}}. {{.DerivationState}}.</p>{{else}}<p>No configured observation triggered in this capture.</p>{{end}}</body></html>`)).Execute(w, app.Alerts(snapshot))
	})
}
