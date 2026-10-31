package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/coverage"
	"github.com/sigaziev/bond-screener/internal/store"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

var home = template.Must(template.New("home").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Bond Screener status</title>
<style>body{font:16px system-ui,sans-serif;max-width:760px;margin:4rem auto;padding:0 1rem;line-height:1.5;color:#162637}h1{margin-bottom:.2rem}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}dt{font-weight:600;margin-top:.8rem}dd{margin-left:0}code{overflow-wrap:anywhere}</style></head><body>
<h1>Bond Screener</h1><p>Local, read-only system status</p>
{{if .Available}}<p class="notice">This is the legacy M0 source-status check, not a full analysis result. See <a href="/analysis">full synthetic analysis and failure status</a>. Mock data only; recommendations and orders are disabled.</p>
<dl><dt>Run</dt><dd><code>{{.Status.RunID}}</code></dd><dt>State</dt><dd>{{.Status.State}}</dd><dt>As of (UTC)</dt><dd>{{.Status.AsOf.Format "2006-01-02 15:04:05"}}</dd><dt>Decision horizon</dt><dd>{{.Status.DecisionHorizon}}</dd><dt>Input SHA-256</dt><dd><code>{{.Status.InputSHA256}}</code></dd></dl>
<h2>Sources</h2><ul>{{range .Status.Sources}}<li>{{.Name}}: {{.State}} — {{.Reason}}</li>{{end}}</ul>
<h2>Data gaps</h2><ul>{{range .Status.DataGaps}}<li>{{.}}</li>{{end}}</ul>
{{else}}<p class="notice">Legacy M0 source-status cycle is not initialized. Full synthetic analysis status is shown below; an absent M0 cycle does not imply that full analysis is unavailable.</p>{{end}}
{{if .AnalysisAvailable}}{{with .Analysis.Latest}}<h2>Full synthetic analysis</h2><p class="notice">Latest full pipeline: {{.State}}{{if .FailureCode}} ({{.FailureCode}}){{end}}. No orders or recommendations are enabled. <a href="/analysis">Inspect stages</a>.</p>{{end}}{{if .Analysis.LastComplete}}<p>Last full completion: <code>{{.Analysis.LastComplete.RunID}}</code>.</p>{{end}}{{if .Analysis.IntegrityFailure}}<p class="notice">Archive integrity: {{.Analysis.IntegrityFailure}}.</p>{{end}}{{else}}<p class="notice">Full analysis status unavailable. The M0 state above is not a completed portfolio analysis.</p>{{end}}
{{if .CaptureAvailable}}<h2>Durable capture</h2><p>Latest: {{.Capture.Latest.State}} ({{.Capture.CompleteSourceCount}}/{{.Capture.SourceCount}} sources). Decision ready: no.</p>{{if .Capture.LastComplete}}<p>Last complete: <code>{{.Capture.LastComplete.RunID}}</code>; stale beyond 24 hours: {{.Capture.LastCompleteStale}}.</p>{{end}}{{end}}
	<p><a href="/analysis">Full synthetic analysis</a> · <a href="/portfolio">Portfolio</a> · <a href="/screener">Screener</a> · <a href="/issuers">Issuer dossiers</a> · <a href="/proposals">Proposal gates</a> · <a href="/optimizer-demo?synthetic_fixture=1">Separate synthetic optimizer demo</a> · <a href="/dated-optimizer-demo?synthetic_fixture=1">Dated hypothetical research</a> · <a href="/fund-cash-demo?synthetic_fixture=1">Invented cash/fund sensitivity</a> · <a href="/policy-variants-demo?synthetic_fixture=1">Invented policy tradeoffs</a> · <a href="/risk-review-demo?synthetic_fixture=1">Invented risk review</a> · <a href="/memo">Evidence memo</a> · <a href="/api/status">Machine-readable status</a> · <a href="/api/capture">Capture status</a></p></body></html>`))

func rub(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	v := *n
	sign := ""
	var magnitude uint64
	if v < 0 {
		sign = "-"
		magnitude = uint64(-(v + 1)) + 1
	} else {
		magnitude = uint64(v)
	}
	return fmt.Sprintf("%s%d.%02d RUB", sign, magnitude/100, magnitude%100)
}

func number(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	return fmt.Sprintf("%d", *n)
}

var portfolioPage = template.Must(template.New("portfolio").Funcs(template.FuncMap{"money": rub, "number": number}).Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Portfolio</title><style>body{font:16px system-ui,sans-serif;max-width:900px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}td,th{padding:.35rem;border-bottom:1px solid #d8e1e7;text-align:left}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body>
<p><a href="/">Status</a> · <a href="/bond">Bond analysis</a></p><h1>Portfolio</h1>
<p class="notice">Synthetic capture. Recommendations and orders are disabled.</p>
{{if .Error}}<p class="notice">Portfolio unavailable: {{.Error}}</p>{{else}}
<p>Capture <code>{{.Snapshot.CaptureRunID}}</code>, as of {{.Snapshot.CaptureAsOf.Format "2006-01-02 15:04 UTC"}}. Reconciled: {{.Snapshot.Report.Reconciled}}.</p>
{{if .Snapshot.FreshnessWarning}}<p class="notice">{{.Snapshot.FreshnessWarning}}</p>{{end}}
<p>Consolidated reconstructed cash: {{money .Snapshot.Report.Consolidated.CashKopecks}}. Broker cash: {{money .Snapshot.Report.Consolidated.BrokerCashKopecks}}.</p>
<h2>Accounts</h2>{{if .Snapshot.Report.Accounts}}<table><thead><tr><th>Account</th><th>Reconstructed cash</th><th>Broker cash</th><th>Positions</th><th>Reconciled</th></tr></thead><tbody>{{range .Snapshot.Report.Accounts}}<tr><td><code>{{.Ref}}</code></td><td>{{money .CashKopecks}}</td><td>{{money .BrokerCashKopecks}}</td><td>{{len .Positions}}</td><td>{{.Reconciled}}</td></tr>{{end}}</tbody></table>{{else}}<p>No accounts in this capture.</p>{{end}}
<h2>Positions</h2>{{range .Snapshot.Report.Accounts}}{{if .Positions}}<h3><code>{{.Ref}}</code></h3>{{range .Positions}}<details><summary><code>{{.InstrumentRef}}</code> — calculated units {{number .Units}}, broker units {{number .BrokerUnits}}</summary><p>Blocked {{number .BlockedUnits}}; available {{number .AvailableUnits}}; cost basis {{number .CostBasisKopecks}} kopecks.</p>{{if .Lots}}<table><thead><tr><th>Lot event</th><th>Acquired</th><th>Units</th><th>Basis (kopecks)</th></tr></thead><tbody>{{range .Lots}}<tr><td><code>{{.EventRef}}</code></td><td>{{.AcquiredAt.Format "2006-01-02"}}</td><td>{{.Units}}</td><td>{{.BasisKopecks}}</td></tr>{{end}}</tbody></table>{{else}}<p>No complete lot history available.</p>{{end}}</details>{{end}}{{end}}{{end}}
<h2>Reconciliation incidents</h2>{{if .Snapshot.Report.Incidents}}<ul>{{range .Snapshot.Report.Incidents}}<li>{{.Code}}: {{.Detail}}</li>{{end}}</ul>{{else}}<p>No incidents.</p>{{end}}
<h2>Provenance</h2><p>Engine <code>{{.Snapshot.EngineVersion}}</code>; capture input <code>{{.Snapshot.CaptureInputSHA256}}</code>; selected facts <code>{{.Snapshot.FactSetSHA256}}</code>; analysis input <code>{{.Snapshot.AnalysisInputSHA256}}</code>.</p>
<p><a href="/api/portfolio">Machine-readable portfolio</a></p>{{end}}</body></html>`))

var bondPage = template.Must(template.New("bond").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Bond analysis</title><style>body{font:16px system-ui,sans-serif;max-width:900px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}td,th{padding:.35rem;border-bottom:1px solid #d8e1e7;text-align:left}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body>
<p><a href="/portfolio">Portfolio</a></p><h1>Bond analysis</h1><p class="notice">Synthetic capture. This is a current-engine recalculation from archived facts, not a frozen run-stage result. No trading recommendation.</p>
<form method="get" action="/bond"><label>ISIN <input name="isin" value="{{.ISIN}}"></label><button type="submit">Analyze</button></form>
{{if .Error}}<p class="notice">Analysis unavailable: {{.Error}}</p>{{else if .Result}}
{{if ne .Result.State "OK"}}<p class="notice">{{.Result.State}}{{if .Result.ReasonCode}} ({{.Result.ReasonCode}}){{end}}: {{.Result.Reason}}</p>{{else}}
<p>Trade date {{.Result.TradeDate.Format "2006-01-02"}}; settlement date {{.Result.Analysis.SettlementDate.Format "2006-01-02"}}.</p>
<p>Clean {{.Result.Analysis.CleanKopecks}} kopecks; dirty {{.Result.Analysis.DirtyKopecks}} kopecks; accrued {{.Result.Analysis.AccruedKopecks}} kopecks.</p>
<p>YTM {{.Result.Analysis.YTM.State}} {{.Result.Analysis.YTM.Value}}; YTW {{.Result.Analysis.YTW.State}} {{.Result.Analysis.YTW.Value}}. Macaulay duration {{.Result.Analysis.MacaulayDurationYears.Value}} years.</p>
<p>Yield method: {{.Result.Analysis.YieldMethod}}.</p>
<h2>Buyer-entitled future cash-flow calendar</h2><table><thead><tr><th>Payment date</th><th>Component</th><th>Amount (kopecks)</th></tr></thead><tbody>{{range .Result.Analysis.BuyerCashFlows}}<tr><td>{{.PaymentDate.Format "2006-01-02"}}</td><td>{{.Component}}</td><td>{{.AmountKopecks}}</td></tr>{{end}}</tbody></table>
{{if .Result.Analysis.ExcludedFromBuyer}}<p>Contractual coupons excluded for this buyer: {{range .Result.Analysis.ExcludedFromBuyer}}<code>{{.}}</code> {{end}}</p>{{end}}
{{end}}<p>Capture <code>{{.Result.CaptureRunID}}</code>; engine <code>{{.Result.EngineVersion}}</code>; facts <code>{{.Result.FactSetSHA256}}</code>.</p>
{{else}}<p>Enter an ISIN to inspect fixed-rate cash flows.</p>{{end}}</body></html>`))

type Server struct {
	StatePath         string
	AllowedHost       string
	Logger            *slog.Logger
	CaptureStatus     func(context.Context) (store.CycleStatus, error)
	CoverageProbe     func(context.Context) (coverage.Summary, error)
	PortfolioSummary  func(context.Context, string) (app.PortfolioSnapshot, error)
	BondAnalyze       func(context.Context, string, string) (app.BondResult, error)
	Screen            func(context.Context, string, screener.Filters) (app.ScreenerSnapshot, error)
	DossierIndex      func(context.Context, string) (app.DossierIndex, error)
	Dossier           func(context.Context, string, string) (app.IssuerDossier, error)
	DossierSource     func(context.Context, string, string, string) ([]byte, string, error)
	Proposals         func(context.Context, string) (app.ProposalPreview, error)
	Memo              func(context.Context, string, string) (app.MemoReport, error)
	AnalysisStatus    func() (workflow.Status, error)
	AnalysisRuns      func() ([]workflow.Manifest, error)
	AnalysisRun       func(string) (workflow.RunArchive, error)
	AnalysisCompare   func(string, string) (workflow.RunComparison, error)
	SyntheticDecision func(context.Context, string) (workflow.SyntheticDecision, error)
	StartAnalysis     func() error
	VaultStatus       func(context.Context, string) (workflow.VaultMetadata, error)
}

var vaultPage = template.Must(template.New("report-vault").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Synthetic report vault</title></head><body>
<p><a href="/analysis">Full analysis</a></p><h1>Synthetic report vault</h1>
<p>This is metadata for a later encrypted copy of an invented fixture. It was not historical run input, is not decision-ready, and cannot authorize recommendations or orders. No report content or key is available in the browser.</p>
<form method="get"><label>Artifact ID <input name="artifact_id" value="{{.ArtifactID}}"></label><button type="submit">Inspect metadata</button></form>
{{if .Unavailable}}<p>Vault metadata unavailable or integrity check failed. No fallback is used.</p>{{else if .Metadata}}
<dl><dt>State</dt><dd>{{.Metadata.State}}</dd><dt>Parent synthetic run</dt><dd><code>{{.Metadata.Header.ParentRunID}}</code></dd><dt>Archived at (UTC)</dt><dd>{{.Metadata.Header.ArchivedAt.Format "2006-01-02 15:04:05"}}</dd><dt>Schema and key ID</dt><dd>{{.Metadata.Header.SchemaVersion}} / {{.Metadata.Header.KeyID}}</dd><dt>Header SHA-256</dt><dd><code>{{.Metadata.HeaderSHA256}}</code></dd><dt>Sealed SHA-256</dt><dd><code>{{.Metadata.SealedSHA256}}</code></dd></dl>
<p>Content authentication has not been checked by this metadata view. The original frozen parent package, not this later copy, determines run lineage.</p>{{end}}</body></html>`))

var coveragePage = template.Must(template.New("coverage-probe").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Synthetic coverage probe</title><h1>Synthetic coverage probe</h1><p>Research-only fixture; not owner or market completeness, recommendation, or order.</p><p>State: {{.State}}; bounded fixture collection: {{.BoundedCollectionComplete}}; owner accounts known: {{.AllOwnerAccountsKnown}}; decision ready: {{.DecisionReady}}.</p><p>Accounts: {{.AccountCount}}; operations: {{.OperationCount}}; BASE bonds: {{.BaseBondCount}}; ALL bonds: {{.AllBondCount}}; detailed bonds: {{.DetailedBondCount}}.</p><p>Manifest SHA-256: <code>{{.ManifestSHA256}}</code></p></html>`))

func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerScreener(mux)
	s.registerDossiers(mux)
	s.registerProposals(mux)
	s.registerOptimizerDemo(mux)
	s.registerDatedOptimizerDemo(mux)
	s.registerFundCashDemo(mux)
	s.registerPolicyVariantsDemo(mux)
	s.registerRiskReviewDemo(mux)
	s.registerSyntheticDecision(mux)
	s.registerMemo(mux)
	s.registerAnalysis(mux)
	mux.HandleFunc("GET /api/report-vault", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		artifactID := r.URL.Query().Get("artifact_id")
		if s.VaultStatus == nil || artifactID == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		metadata, err := s.VaultStatus(r.Context(), artifactID)
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE_OR_INTEGRITY_FAILED"})
			return
		}
		_ = json.NewEncoder(w).Encode(metadata)
	})
	mux.HandleFunc("GET /report-vault", func(w http.ResponseWriter, r *http.Request) {
		artifactID := r.URL.Query().Get("artifact_id")
		var metadata *workflow.VaultMetadata
		unavailable := false
		if artifactID != "" {
			if s.VaultStatus == nil {
				unavailable = true
			} else if value, err := s.VaultStatus(r.Context(), artifactID); err != nil {
				unavailable = true
			} else {
				metadata = &value
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = vaultPage.Execute(w, struct {
			ArtifactID  string
			Metadata    *workflow.VaultMetadata
			Unavailable bool
		}{artifactID, metadata, unavailable})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"alive":true}`))
	})
	mux.HandleFunc("GET /api/coverage-probe", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Query().Get("synthetic_fixture") != "1" || s.CoverageProbe == nil {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "DISABLED"})
			return
		}
		result, err := s.CoverageProbe(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "COVERAGE_INCOMPLETE"})
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /coverage-probe", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Query().Get("synthetic_fixture") != "1" || s.CoverageProbe == nil {
			http.Error(w, "synthetic coverage probe disabled", http.StatusForbidden)
			return
		}
		result, err := s.CoverageProbe(r.Context())
		if err != nil {
			http.Error(w, "synthetic coverage incomplete", http.StatusServiceUnavailable)
			return
		}
		_ = coveragePage.Execute(w, result)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		status, err := app.LoadStatus(s.StatePath)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var full *workflow.Status
		if s.AnalysisStatus != nil {
			if value, analysisErr := s.AnalysisStatus(); analysisErr == nil {
				full = &value
			}
		}
		if err != nil {
			if !os.IsNotExist(err) {
				s.Logger.Error("status_read_failed", "error", err)
			}
			if full != nil {
				_ = json.NewEncoder(w).Encode(struct {
					LegacyM0State string           `json:"legacy_m0_state"`
					FullAnalysis  *workflow.Status `json:"full_analysis"`
				}{"NOT_RUN", full})
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			app.Status
			FullAnalysis *workflow.Status `json:"full_analysis,omitempty"`
		}{status, full})
	})
	mux.HandleFunc("GET /api/capture", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.CaptureStatus == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		capture, err := s.CaptureStatus(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(capture)
	})
	mux.HandleFunc("GET /api/portfolio", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.PortfolioSummary == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		snapshot, err := s.PortfolioSummary(r.Context(), r.URL.Query().Get("run_id"))
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(snapshot)
	})
	mux.HandleFunc("GET /api/bond", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.BondAnalyze == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		result, err := s.BondAnalyze(r.Context(), r.URL.Query().Get("run_id"), r.URL.Query().Get("isin"))
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /portfolio", func(w http.ResponseWriter, r *http.Request) {
		var snapshot app.PortfolioSnapshot
		var err error
		if s.PortfolioSummary == nil {
			err = fmt.Errorf("no PostgreSQL capture configured")
		} else {
			snapshot, err = s.PortfolioSummary(r.Context(), r.URL.Query().Get("run_id"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = portfolioPage.Execute(w, struct {
			Snapshot app.PortfolioSnapshot
			Error    error
		}{snapshot, err})
	})
	mux.HandleFunc("GET /bond", func(w http.ResponseWriter, r *http.Request) {
		isin := r.URL.Query().Get("isin")
		var result *app.BondResult
		var err error
		if isin != "" {
			if s.BondAnalyze == nil {
				err = fmt.Errorf("no PostgreSQL capture configured")
			} else {
				var value app.BondResult
				value, err = s.BondAnalyze(r.Context(), r.URL.Query().Get("run_id"), isin)
				result = &value
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = bondPage.Execute(w, struct {
			ISIN   string
			Result *app.BondResult
			Error  error
		}{isin, result, err})
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		status, err := app.LoadStatus(s.StatePath)
		var capture store.CycleStatus
		var captureAvailable bool
		if s.CaptureStatus != nil {
			var captureErr error
			capture, captureErr = s.CaptureStatus(r.Context())
			captureAvailable = captureErr == nil
		}
		var analysis workflow.Status
		var analysisAvailable bool
		if s.AnalysisStatus != nil {
			var analysisErr error
			analysis, analysisErr = s.AnalysisStatus()
			analysisAvailable = analysisErr == nil
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = home.Execute(w, struct {
			Available         bool
			Status            app.Status
			CaptureAvailable  bool
			Capture           store.CycleStatus
			AnalysisAvailable bool
			Analysis          workflow.Status
		}{err == nil, status, captureAvailable, capture, analysisAvailable, analysis})
	})
	handler := http.TimeoutHandler(mux, 5*time.Second, "request timed out")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.AllowedHost != "" && !strings.EqualFold(r.Host, s.AllowedHost) {
			http.Error(w, "invalid host", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	})
}
