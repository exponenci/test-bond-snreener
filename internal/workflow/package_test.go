package workflow

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/ledger"
)

func frozenRun(t *testing.T) (string, Manifest) {
	t.Helper()
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.StatePath, m
}

func TestFrozenRunReadbackReplayAndReportGap(t *testing.T) {
	statePath, m := frozenRun(t)
	archive, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if archive.Manifest.ResultSHA256 != m.ResultSHA256 || len(archive.Package.Stages) != len(stageOrder) || archive.Package.Config.DecisionHorizon != "2027-12-31" {
		t.Fatalf("incomplete frozen run: %+v", archive.Manifest)
	}
	var portfolio app.PortfolioSnapshot
	if err := json.Unmarshal(archive.Package.Stages[1].Payload, &portfolio); err != nil {
		t.Fatal(err)
	}
	if !portfolio.ImportPreview || portfolio.ReportRetrievedAt == nil || !portfolio.ReportRetrievedAt.Equal(syntheticReportRetrievedAt) || portfolio.Report.Reconciled || portfolio.RecommendationsAllowed || portfolio.Report.OperationCount != 5 {
		t.Fatalf("report fixture or safety state missing: %+v", portfolio)
	}
	if portfolio.Report.Accounts[0].Reconciled == portfolio.Report.Accounts[1].Reconciled {
		t.Fatalf("fixture should expose one reconciled and one unreconciled account: %+v", portfolio.Report.Accounts)
	}
	var mismatch bool
	for _, incident := range portfolio.Report.Incidents {
		mismatch = mismatch || incident.Code == ledger.CashMismatch
	}
	if !mismatch {
		t.Fatal("report retrieval gap did not produce visible reconciliation incident")
	}
	cfg := testConfig(t)
	cfg.StatePath = statePath
	if _, err := ReplayRun(context.Background(), statePath, m.RunID, cfg); err != nil {
		t.Fatalf("same-run deterministic replay: %v", err)
	}
	cfg.CommissionBPS++
	if _, err := ReplayRun(context.Background(), statePath, m.RunID, cfg); err == nil || !strings.Contains(err.Error(), "ANALYSIS_CONFIG_DRIFT") {
		t.Fatalf("changed assumption accepted: %v", err)
	}
	if loaded, err := LoadRun(statePath, m.RunID); err != nil || loaded.Manifest.ResultSHA256 != m.ResultSHA256 {
		t.Fatalf("config drift must not alter pinned historical readback: %v", err)
	}
}

func rewritePackageAndManifest(t *testing.T, statePath string, m Manifest, p RunPackage) {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packagePath(statePath, m.RunID), data, 0600); err != nil {
		t.Fatal(err)
	}
	for i := range m.Stages {
		if i < len(p.Stages) {
			m.Stages[i].ResultSHA256 = p.Stages[i].ResultSHA256
		}
	}
	m.RunPackageSHA256 = fileHash(data)
	m.ResultSHA256, err = resultHash(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{archivePath(statePath, m.RunID), Path(statePath), statePath + ".analysis-complete.json"} {
		if err := write(path, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(publicationPath(statePath, m.RunID)); err != nil {
		t.Fatal(err)
	}
	if err := writePublication(statePath, m); err != nil {
		t.Fatal(err)
	}
}

func TestFrozenRunRejectsMissingAndTamperedStages(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*RunPackage)
	}{
		{"missing", func(p *RunPackage) { p.Stages = p.Stages[:5] }},
		{"payload", func(p *RunPackage) { p.Stages[1].Payload = json.RawMessage(`{"fabricated":true}`) }},
		{"lineage", func(p *RunPackage) {
			var portfolio app.PortfolioSnapshot
			_ = json.Unmarshal(p.Stages[1].Payload, &portfolio)
			portfolio.CaptureRunID = "other-run"
			p.Stages[1].Payload, _ = json.Marshal(portfolio)
			p.Stages[1].ResultSHA256 = fileHash(p.Stages[1].Payload)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			statePath, m := frozenRun(t)
			p, err := readPackage(statePath, m)
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(&p)
			rewritePackageAndManifest(t, statePath, m, p)
			if _, err := LoadRun(statePath, m.RunID); err == nil {
				t.Fatal("corrupt stage appeared as pinned completion")
			}
		})
	}
}

func TestFrozenRunRejectsInterruptedPublicationAndLaterReport(t *testing.T) {
	statePath, m := frozenRun(t)
	building := m
	building.State, building.ResultSHA256 = "RUNNING", ""
	if err := write(Path(statePath), building); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRun(statePath, m.RunID); err == nil {
		t.Fatal("interrupted run read as completed")
	}
	cfg := testConfig(t)
	early := time.Date(2026, 10, 28, 10, 1, 0, 0, time.UTC)
	failed, err := New(cfg, nil).Run(context.Background(), early)
	if err == nil || failed.FailureCode != "REPORT_NOT_YET_AVAILABLE" || failed.State != "FAILED" {
		t.Fatalf("later report leaked into earlier decision: %+v %v", failed, err)
	}
	if _, err := LoadRun(cfg.StatePath, failed.RunID); err == nil {
		t.Fatal("incomplete run had historical stage output")
	}
	if _, err := os.Stat(packagePath(cfg.StatePath, failed.RunID)); !os.IsNotExist(err) {
		t.Fatalf("failed run staged a package: %v", err)
	}
}

func TestDocumentedDefaultConfigProducesReadableArchive(t *testing.T) {
	cfg, err := config.Load("../../configs/local.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IngestionBackend != "" {
		t.Fatal("fixture no longer exercises default backend")
	}
	cfg.StatePath = t.TempDir() + "/status.json"
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := LoadRun(cfg.StatePath, m.RunID)
	if err != nil || archive.Package.Config.IngestionBackend != "file" {
		t.Fatalf("documented default archive unreadable: %v %+v", err, archive.Package.Config)
	}
	if _, err := ReplayRun(context.Background(), cfg.StatePath, m.RunID, cfg); err != nil {
		t.Fatalf("default backend replay: %v", err)
	}
}

func TestOrphanArchiveRemainsUnpublishedAfterLaterRun(t *testing.T) {
	cfg := testConfig(t)
	s := New(cfg, nil)
	a, err := s.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(publicationPath(cfg.StatePath, a.RunID)); err != nil {
		t.Fatal(err)
	}
	b, err := s.Run(context.Background(), time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRun(cfg.StatePath, a.RunID); err == nil {
		t.Fatal("unpublished A became readable after B")
	}
	runs, err := ListRuns(cfg.StatePath)
	if err != nil || len(runs) != 1 || runs[0].RunID != b.RunID {
		t.Fatalf("orphan obscured valid history: %+v %v", runs, err)
	}
	restored := New(cfg, nil)
	if err := restored.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Reader.Capture(context.Background(), a.RunID); err == nil {
		t.Fatal("unpublished A restored")
	}
}

func TestCrashBeforeFinalMarkerRecoversPreviousCompletion(t *testing.T) {
	cfg := testConfig(t)
	s := New(cfg, nil)
	prior, err := s.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.Run(context.Background(), time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	// Model a process kill after both pointers were written but before the marker.
	if err := os.Remove(publicationPath(cfg.StatePath, orphan.RunID)); err != nil {
		t.Fatal(err)
	}
	status, err := Load(cfg.StatePath)
	if err != nil || status.LastComplete == nil || status.LastComplete.RunID != prior.RunID || status.IntegrityFailure == "" || status.Latest.State != "CORRUPT_BUNDLE" {
		t.Fatalf("prior completion hidden by unpublished pointer: %+v %v", status, err)
	}
	if _, err := LoadRun(cfg.StatePath, orphan.RunID); err == nil {
		t.Fatal("uncommitted run was readable")
	}
	if _, err := LoadRun(cfg.StatePath, prior.RunID); err != nil {
		t.Fatalf("prior archive lost: %v", err)
	}
	restarted := New(cfg, nil)
	if err := restarted.Restore(context.Background()); err != nil {
		t.Fatalf("prior committed capture could not be restored: %v", err)
	}
	if _, err := restarted.Reader.Capture(context.Background(), prior.RunID); err != nil {
		t.Fatalf("prior committed capture not restored: %v", err)
	}
	if _, err := restarted.Reader.Capture(context.Background(), orphan.RunID); err == nil {
		t.Fatal("unpublished capture restored")
	}
}
