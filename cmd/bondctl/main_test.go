package main

import (
	"bytes"
	"encoding/json"
	"github.com/sigaziev/bond-screener/internal/analytics/bond"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/research/memo"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestNextDaily(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 28, 7, 0, 0, 0, zone)
	next := nextDaily(now, "07:00", zone)
	if got := next.Format(time.RFC3339); got != "2026-10-29T07:00:00+03:00" {
		t.Fatalf("next run = %s", got)
	}
}

func TestUndefinedMetricNeverPrintsZero(t *testing.T) {
	if got := formatMetric(bond.Metric{State: "UNDEFINED"}); got != "UNDEFINED" {
		t.Fatalf("undefined printed %q", got)
	}
	if got := formatMetric(bond.Metric{State: "OK", Value: .125}); got != "0.12500000" {
		t.Fatalf("value printed %q", got)
	}
}

func TestMemoCLIUsesSameStructuredReportAsAPI(t *testing.T) {
	report := app.MemoReport{CaptureRunID: "pinned-capture", IssuerRef: "issuer-1", Synthetic: true, InputSHA256: "pack-hash", ResultSHA256: "result-hash", Pack: memo.Pack{PackInput: memo.PackInput{CoverageState: "SYNTHETIC_PARTIAL_EVIDENCE", ProposalState: "ABSTAIN"}}, Result: memo.Result{State: "ABSTAIN", Action: "ABSTAIN", Draft: memo.Draft{Bull: []memo.Argument{{Code: "EVIDENCE_INSUFFICIENT"}}, Base: []memo.Argument{{Code: "EVIDENCE_INSUFFICIENT"}}, Bear: []memo.Argument{{Code: "EVIDENCE_INSUFFICIENT"}}}}}
	var out bytes.Buffer
	if err := writeMemo(&out, report, true); err != nil {
		t.Fatal(err)
	}
	var decoded app.MemoReport
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.CaptureRunID != report.CaptureRunID || decoded.ResultSHA256 != report.ResultSHA256 || decoded.InputSHA256 != report.InputSHA256 {
		t.Fatalf("CLI JSON changed report identity: %+v %v", decoded, err)
	}
	out.Reset()
	if err := writeMemo(&out, report, false); err != nil || !strings.Contains(out.String(), "No trade or order is authorized") || !strings.Contains(out.String(), report.ResultSHA256) {
		t.Fatalf("CLI text lost safety/provenance: %s %v", out.String(), err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := run([]string{"memo", "-config", "../../configs/local.example.json"}, logger); err == nil || !strings.Contains(err.Error(), "-issuer-ref") {
		t.Fatalf("missing issuer did not fail: %v", err)
	}
}
