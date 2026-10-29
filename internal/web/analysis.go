package web

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/workflow"
)

type pinnedRunDetail struct {
	Portfolio app.PortfolioSnapshot
	Screen    app.ScreenerSnapshot
	Proposal  app.ProposalPreview
	MemoCount int
}

func decodePinnedRunDetail(archive workflow.RunArchive) (pinnedRunDetail, error) {
	stages := archive.Package.Stages
	if len(stages) != 6 || stages[1].Name != "PORTFOLIO" || stages[2].Name != "SCREENER" || stages[4].Name != "PROPOSALS" || stages[5].Name != "MEMOS" {
		return pinnedRunDetail{}, errors.New("pinned stage set unavailable")
	}
	var detail pinnedRunDetail
	var memos []app.MemoReport
	for _, stage := range []struct {
		payload []byte
		value   any
	}{{stages[1].Payload, &detail.Portfolio}, {stages[2].Payload, &detail.Screen}, {stages[4].Payload, &detail.Proposal}, {stages[5].Payload, &memos}} {
		if err := json.Unmarshal(stage.payload, stage.value); err != nil {
			return pinnedRunDetail{}, err
		}
	}
	detail.MemoCount = len(memos)
	return detail, nil
}

var analysisPage = template.Must(template.New("analysis").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Full synthetic analysis</title><style>body{font:16px system-ui,sans-serif;max-width:850px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid #ddd;text-align:left}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}code{overflow-wrap:anywhere}</style></head><body><p><a href="/">Status</a></p><h1>Full synthetic analysis</h1><p class="notice">Hypothetical fixture only. Owner accounts and live market sources are not validated. No recommendation or order is authorized.</p><p>Storage: {{if .Status.StorageBackend}}{{.Status.StorageBackend}}{{else}}native file{{end}}; compute: {{if .Status.ComputeBackend}}{{.Status.ComputeBackend}}{{else}}native synthetic{{end}}. Owner decision: ABSTAIN.</p>
{{if .Available}}{{with .Status.Latest}}<p>Latest run <code>{{.RunID}}</code>: {{.State}}, capture <code>{{.CaptureRunID}}</code>, as of {{.AsOf.Format "2006-01-02 15:04 UTC"}}.</p>{{if .FailureCode}}<p class="notice">Failed stage or integrity code: {{.FailureCode}}. Last complete result remains separate.</p>{{end}}<table><thead><tr><th>Stage</th><th>State</th><th>Count</th><th>Diagnostic</th></tr></thead><tbody>{{range .Stages}}<tr><td>{{.Name}}</td><td>{{.State}}</td><td>{{.Count}}</td><td>{{.FailureCode}}</td></tr>{{end}}</tbody></table><p>Version <code>{{.Version}}</code>; result hash <code>{{.ResultSHA256}}</code>; capture bundle hash <code>{{.CaptureBundleSHA256}}</code>.</p>{{if .Gaps}}<h2>Why this is not a live recommendation</h2><ul>{{range .Gaps}}<li>{{.}}</li>{{end}}</ul>{{end}}{{end}}{{if .Status.LastComplete}}<p>Last full completion: <code>{{.Status.LastComplete.RunID}}</code> at {{.Status.LastComplete.CompletedAt.Format "2006-01-02 15:04 UTC"}}.</p>{{end}}{{if .Status.IntegrityFailure}}<p class="notice">Archive integrity: {{.Status.IntegrityFailure}}. Do not rely on archived results.</p>{{end}}{{else}}<p>No full analysis has run yet.</p>{{end}}
{{if .Status.Paused}}<p class="notice">Operator pause is active. New analyses are disabled; read-only results remain available.</p>{{else if .CanRun}}<form method="post" action="/analysis/run"><button type="submit">Run full synthetic analysis now</button></form>{{else}}<p>On-demand run is unavailable in this mode.</p>{{end}}<p><a href="/analysis/runs">Verified pinned run history and comparison</a> · <a href="/api/analysis">Machine-readable manifest and progress</a></p></body></html>`))

var analysisRunsPage = template.Must(template.New("analysis-runs").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Synthetic run history</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #ddd;text-align:left}code{overflow-wrap:anywhere}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}</style></head><body><p><a href="/analysis">Analysis status</a></p><h1>Verified synthetic run history</h1><p class="notice">Frozen hypothetical fixtures only. These are not historical market-performance observations, recommendations, or orders. A corrupt archive is not shown as a valid run.</p>{{if .Error}}<p class="notice">History unavailable or archive integrity failed.</p>{{else}}<table><thead><tr><th>Run</th><th>As of (UTC)</th><th>State</th><th>Result SHA-256</th></tr></thead><tbody>{{range .Runs}}<tr><td><a href="/analysis/run?run_id={{.RunID}}"><code>{{.RunID}}</code></a></td><td>{{.AsOf.Format "2006-01-02 15:04:05"}}</td><td>{{.State}}</td><td><code>{{.ResultSHA256}}</code></td></tr>{{else}}<tr><td colspan="4">No verified synthetic archive yet.</td></tr>{{end}}</tbody></table>{{end}}<h2>Compare two pinned runs</h2><form method="get" action="/analysis/compare"><label>First run ID <input name="left_run_id" required></label> <label>Second run ID <input name="right_run_id" required></label> <button type="submit">Compare archived evidence</button></form><p><a href="/api/analysis/runs">Machine-readable run list</a></p></body></html>`))

var analysisRunPage = template.Must(template.New("analysis-run").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Pinned synthetic run</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #ddd;text-align:left}code{overflow-wrap:anywhere}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}</style></head><body><p><a href="/analysis/runs">Run history</a></p><h1>Pinned synthetic analysis run</h1><p class="notice">Checksum-verified frozen hypothetical fixture. Not a live or historical market-performance result. No recommendation or order is authorized.</p>{{if .Error}}<p class="notice">Run unavailable or archive integrity failed.</p>{{else}}<p>Run <code>{{.Archive.Manifest.RunID}}</code>; capture <code>{{.Archive.Manifest.CaptureRunID}}</code>; as of {{.Archive.Manifest.AsOf.Format "2006-01-02 15:04:05 UTC"}}; state {{.Archive.Manifest.State}}.</p><p>Engine <code>{{.Archive.Manifest.Version}}</code>; result SHA-256 <code>{{.Archive.Manifest.ResultSHA256}}</code>; capture bundle SHA-256 <code>{{.Archive.Manifest.CaptureBundleSHA256}}</code>.</p><h2>Frozen stage summary</h2><p>Report fixture source {{.Archive.Package.Report.Source}}, retrieved {{.Archive.Package.Report.RetrievedAt.Format "2006-01-02 15:04 UTC"}}. Portfolio report retrieved {{if .Detail.Portfolio.ReportRetrievedAt}}{{.Detail.Portfolio.ReportRetrievedAt.Format "2006-01-02 15:04 UTC"}}{{else}}unknown{{end}}; reconciled {{.Detail.Portfolio.Report.Reconciled}}; incidents {{len .Detail.Portfolio.Report.Incidents}}.</p>{{if .Detail.Portfolio.Report.Incidents}}<ul>{{range .Detail.Portfolio.Report.Incidents}}<li>{{.Code}}{{if .Detail}}: {{.Detail}}{{end}}{{if .Expected}}; expected {{.Expected}}{{end}}{{if .Observed}}; observed {{.Observed}}{{end}}</li>{{end}}</ul>{{end}}<p>Screen coverage {{.Detail.Screen.CoverageState}}; inventory {{.Detail.Screen.InventoryCount}}; eligible {{.Detail.Screen.EligibleCount}}. Proposal {{.Detail.Proposal.State}}; memo count {{.Detail.MemoCount}}. Recommendations and orders remain disabled.</p>{{if .Detail.Proposal.Gaps}}<p>Proposal gaps:</p><ul>{{range .Detail.Proposal.Gaps}}<li>{{.}}</li>{{end}}</ul>{{end}}<h2>Stage hashes</h2><table><thead><tr><th>Stage</th><th>State</th><th>Count</th><th>Result SHA-256</th></tr></thead><tbody>{{range .Archive.Manifest.Stages}}<tr><td>{{.Name}}</td><td>{{.State}}</td><td>{{.Count}}</td><td><code>{{.ResultSHA256}}</code></td></tr>{{end}}</tbody></table><p><a href="/api/analysis/run?run_id={{.Archive.Manifest.RunID}}">Read full frozen stage payloads as JSON</a>. The payload is archived evidence, not a fresh calculation.</p>{{end}}</body></html>`))

var analysisComparePage = template.Must(template.New("analysis-compare").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Synthetic run comparison</title><style>body{font:16px system-ui,sans-serif;max-width:1000px;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#162637}table{border-collapse:collapse;width:100%}th,td{padding:.4rem;border-bottom:1px solid #ddd;text-align:left}code{overflow-wrap:anywhere}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}</style></head><body><p><a href="/analysis/runs">Run history</a></p><h1>Pinned synthetic run comparison</h1><p class="notice">The comparison reflects changes between two frozen hypothetical analysis archives. It is not realized investment performance, a recommendation, or an order.</p>{{if .Error}}<p class="notice">Comparison unavailable or one archive failed integrity checks.</p>{{else}}<p>First run <a href="/analysis/run?run_id={{.Comparison.LeftRunID}}"><code>{{.Comparison.LeftRunID}}</code></a>; second run <a href="/analysis/run?run_id={{.Comparison.RightRunID}}"><code>{{.Comparison.RightRunID}}</code></a>. Frozen configuration changed: {{.Comparison.ConfigChanged}}.</p><table><thead><tr><th>Stage</th><th>Changed</th><th>First result SHA-256</th><th>Second result SHA-256</th></tr></thead><tbody>{{range .Comparison.Stages}}<tr><td>{{.Name}}</td><td>{{.Changed}}</td><td><code>{{.LeftSHA256}}</code></td><td><code>{{.RightSHA256}}</code></td></tr>{{end}}</tbody></table><p>Hash differences identify changed synthetic evidence or outputs; they do not measure return or quality. <a href="{{.APIURL}}">Machine-readable comparison</a></p>{{end}}</body></html>`))

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "http" && strings.EqualFold(u.Host, r.Host) && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func analysisReadbackError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"state": code})
}

func (s Server) registerAnalysis(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/analysis/runs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.AnalysisRuns == nil {
			analysisReadbackError(w, http.StatusServiceUnavailable, "SYNTHETIC_ARCHIVE_READBACK_UNAVAILABLE")
			return
		}
		runs, err := s.AnalysisRuns()
		if err != nil {
			analysisReadbackError(w, http.StatusUnprocessableEntity, "SYNTHETIC_ARCHIVE_LIST_INVALID")
			return
		}
		_ = json.NewEncoder(w).Encode(runs)
	})
	mux.HandleFunc("GET /analysis/runs", func(w http.ResponseWriter, _ *http.Request) {
		var runs []workflow.Manifest
		var err error
		if s.AnalysisRuns != nil {
			runs, err = s.AnalysisRuns()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = analysisRunsPage.Execute(w, struct {
			Runs  []workflow.Manifest
			Error bool
		}{runs, err != nil || s.AnalysisRuns == nil})
	})
	mux.HandleFunc("GET /api/analysis/run", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		id := r.URL.Query().Get("run_id")
		if id == "" {
			analysisReadbackError(w, http.StatusBadRequest, "RUN_ID_REQUIRED")
			return
		}
		if s.AnalysisRun == nil {
			analysisReadbackError(w, http.StatusServiceUnavailable, "SYNTHETIC_ARCHIVE_READBACK_UNAVAILABLE")
			return
		}
		archived, err := s.AnalysisRun(id)
		if err != nil {
			analysisReadbackError(w, http.StatusUnprocessableEntity, "PINNED_SYNTHETIC_RUN_INVALID")
			return
		}
		_ = json.NewEncoder(w).Encode(archived)
	})
	mux.HandleFunc("GET /analysis/run", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("run_id")
		var archived workflow.RunArchive
		var detail pinnedRunDetail
		var err error
		if id != "" && s.AnalysisRun != nil {
			archived, err = s.AnalysisRun(id)
			if err == nil {
				detail, err = decodePinnedRunDetail(archived)
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = analysisRunPage.Execute(w, struct {
			Archive workflow.RunArchive
			Detail  pinnedRunDetail
			Error   bool
		}{archived, detail, id == "" || err != nil || s.AnalysisRun == nil})
	})
	mux.HandleFunc("GET /api/analysis/compare", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		left, right := r.URL.Query().Get("left_run_id"), r.URL.Query().Get("right_run_id")
		if left == "" || right == "" {
			analysisReadbackError(w, http.StatusBadRequest, "BOTH_RUN_IDS_REQUIRED")
			return
		}
		if s.AnalysisCompare == nil {
			analysisReadbackError(w, http.StatusServiceUnavailable, "SYNTHETIC_ARCHIVE_COMPARISON_UNAVAILABLE")
			return
		}
		comparison, err := s.AnalysisCompare(left, right)
		if err != nil {
			analysisReadbackError(w, http.StatusUnprocessableEntity, "PINNED_SYNTHETIC_COMPARISON_INVALID")
			return
		}
		_ = json.NewEncoder(w).Encode(comparison)
	})
	mux.HandleFunc("GET /analysis/compare", func(w http.ResponseWriter, r *http.Request) {
		left, right := r.URL.Query().Get("left_run_id"), r.URL.Query().Get("right_run_id")
		var comparison workflow.RunComparison
		var err error
		if left != "" && right != "" && s.AnalysisCompare != nil {
			comparison, err = s.AnalysisCompare(left, right)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = analysisComparePage.Execute(w, struct {
			Comparison workflow.RunComparison
			APIURL     string
			Error      bool
		}{comparison, "/api/analysis/compare?" + (url.Values{"left_run_id": {left}, "right_run_id": {right}}).Encode(), left == "" || right == "" || err != nil || s.AnalysisCompare == nil})
	})
	mux.HandleFunc("GET /api/analysis", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if s.AnalysisStatus == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		status, err := s.AnalysisStatus()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /analysis", func(w http.ResponseWriter, _ *http.Request) {
		var status workflow.Status
		var err error
		if s.AnalysisStatus != nil {
			status, err = s.AnalysisStatus()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = analysisPage.Execute(w, struct {
			Available, CanRun bool
			Status            workflow.Status
		}{err == nil && s.AnalysisStatus != nil, s.StartAnalysis != nil, status})
	})
	start := func(w http.ResponseWriter, r *http.Request, browser bool) {
		w.Header().Set("Cache-Control", "no-store")
		if !sameOrigin(r) {
			http.Error(w, "same-origin request required", http.StatusForbidden)
			return
		}
		if s.StartAnalysis == nil {
			http.Error(w, "synthetic analysis unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := s.StartAnalysis(); err != nil {
			http.Error(w, "analysis already running or unavailable", http.StatusConflict)
			return
		}
		if browser {
			http.Redirect(w, r, "/analysis", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{"state": "STARTED_SYNTHETIC", "status": "/api/analysis"})
	}
	mux.HandleFunc("POST /analysis/run", func(w http.ResponseWriter, r *http.Request) { start(w, r, true) })
	mux.HandleFunc("POST /api/analysis/run", func(w http.ResponseWriter, r *http.Request) { start(w, r, false) })
}
