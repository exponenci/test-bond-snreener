package web

import (
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
)

var home = template.Must(template.New("home").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Bond Screener status</title>
<style>body{font:16px system-ui,sans-serif;max-width:760px;margin:4rem auto;padding:0 1rem;line-height:1.5;color:#162637}h1{margin-bottom:.2rem}.notice{padding:1rem;background:#fff4d8;border-left:4px solid #b66b00}dt{font-weight:600;margin-top:.8rem}dd{margin-left:0}code{overflow-wrap:anywhere}</style></head><body>
<h1>Bond Screener</h1><p>Local, read-only system status</p>
{{if .Available}}<p class="notice">Mock data only. Recommendations and orders are disabled.</p>
<dl><dt>Run</dt><dd><code>{{.Status.RunID}}</code></dd><dt>State</dt><dd>{{.Status.State}}</dd><dt>As of (UTC)</dt><dd>{{.Status.AsOf.Format "2006-01-02 15:04:05"}}</dd><dt>Decision horizon</dt><dd>{{.Status.DecisionHorizon}}</dd><dt>Input SHA-256</dt><dd><code>{{.Status.InputSHA256}}</code></dd></dl>
<h2>Sources</h2><ul>{{range .Status.Sources}}<li>{{.Name}}: {{.State}} — {{.Reason}}</li>{{end}}</ul>
<h2>Data gaps</h2><ul>{{range .Status.DataGaps}}<li>{{.}}</li>{{end}}</ul>
{{else}}<p class="notice">No completed run is available. Use <code>bondctl run</code> or inspect server logs.</p>{{end}}
<p><a href="/api/status">Machine-readable status</a></p></body></html>`))

type Server struct {
	StatePath string
	Logger    *slog.Logger
}

func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"alive":true}`))
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		status, err := app.LoadStatus(s.StatePath)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			if !os.IsNotExist(err) {
				s.Logger.Error("status_read_failed", "error", err)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": "UNAVAILABLE"})
			return
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		status, err := app.LoadStatus(s.StatePath)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = home.Execute(w, struct {
			Available bool
			Status    app.Status
		}{err == nil, status})
	})
	return http.TimeoutHandler(mux, 5*time.Second, "request timed out")
}
