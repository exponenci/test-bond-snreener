package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{Mode: "mock", IngestionBackend: "file", StatePath: filepath.Join(t.TempDir(), "status.json"), ListenAddress: "127.0.0.1:8080", DailyTime: "07:00", MarketTimezone: "Europe/Moscow", DecisionHorizon: "2027-12-31", CommissionBPS: 4, EstimatedIncomeTaxBPS: 1500, StressLossBudgetBPS: 500, InitialBudgetKopecks: 30000000, PlannedBudgetKopecks: 150000000}
}

func TestNativeSyntheticFullRun(t *testing.T) {
	cfg := testConfig(t)
	s := New(cfg, nil)
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	m, err := s.Run(context.Background(), asOf)
	if err != nil {
		t.Fatalf("full synthetic run: %v; manifest: %+v", err, m)
	}
	if m.State != "COMPLETE_SYNTHETIC" || m.CaptureRunID == "" || m.ResultSHA256 == "" || m.RecommendationsAllowed || m.OrdersAllowed || len(m.Stages) != len(stageOrder) {
		t.Fatalf("unsafe or incomplete manifest: %+v", m)
	}
	for _, stage := range m.Stages {
		if stage.State != "COMPLETE" || stage.ResultSHA256 == "" {
			t.Errorf("incomplete stage: %+v", stage)
		}
	}
	status, err := Load(cfg.StatePath)
	if err != nil || status.LastComplete == nil || status.LastComplete.RunID != m.RunID {
		t.Fatalf("last complete unavailable: %+v, %v", status, err)
	}
	if _, err := os.Stat(Path(cfg.StatePath)); err != nil {
		t.Fatal(err)
	}
	restored := New(cfg, nil)
	if err := restored.Restore(context.Background()); err != nil {
		t.Fatalf("restore synthetic capture: %v", err)
	}
	if _, err := (app.PortfolioService{Reader: restored.Reader}).Summary(context.Background(), m.CaptureRunID); err != nil {
		t.Fatalf("restored pinned portfolio unavailable: %v", err)
	}
	failed, err := s.Run(context.Background(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err == nil || failed.State != "FAILED" || failed.FailureCode != "CAPTURE_FAILED" {
		t.Fatalf("expected captured failure: %+v, %v", failed, err)
	}
	status, err = Load(cfg.StatePath)
	if err != nil || status.Latest.State != "FAILED" || status.LastComplete == nil || status.LastComplete.RunID != m.RunID {
		t.Fatalf("failed run displaced last complete: %+v, %v", status, err)
	}
}

func TestBundleTamperNeverLooksComplete(t *testing.T) {
	cfg := testConfig(t)
	s := New(cfg, nil)
	m, err := s.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(BundleFile(cfg.StatePath, m.RunID), []byte(`{"tampered":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	status, err := Load(cfg.StatePath)
	if err != nil || status.Latest.State != "CORRUPT_BUNDLE" || status.LastComplete != nil || status.IntegrityFailure == "" {
		t.Fatalf("tampered bundle appeared complete: %+v, %v", status, err)
	}
	if err := New(cfg, nil).Restore(context.Background()); err == nil {
		t.Fatal("tampered archive restored")
	}
}

func TestOperatorPausePreservesLastComplete(t *testing.T) {
	cfg := testConfig(t)
	s := New(cfg, nil)
	m, err := s.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := Pause(cfg.StatePath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(context.Background(), time.Now()); err == nil {
		t.Fatal("paused analysis ran")
	}
	status, err := Load(cfg.StatePath)
	if err != nil || !status.Paused || status.LastComplete == nil || status.LastComplete.RunID != m.RunID {
		t.Fatalf("pause lost prior run: %+v, %v", status, err)
	}
	if err := Resume(cfg.StatePath); err != nil {
		t.Fatal(err)
	}
	if Paused(cfg.StatePath) {
		t.Fatal("pause marker remained")
	}
}

func TestMissingArchiveAndManifestTamperFailClosed(t *testing.T) {
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	archive := archivePath(cfg.StatePath, m.RunID)
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	status, err := Load(cfg.StatePath)
	if err != nil || status.Latest.State != "CORRUPT_BUNDLE" || status.LastComplete != nil {
		t.Fatalf("missing archive appeared complete: %+v %v", status, err)
	}
	if err := New(cfg, nil).Restore(context.Background()); err == nil {
		t.Fatal("missing archive restored")
	}
	if err := write(archive, m); err != nil {
		t.Fatal(err)
	}
	m.Stages[0].ResultSHA256 = strings.Repeat("a", 64)
	if err := write(archive, m); err != nil {
		t.Fatal(err)
	}
	status, err = Load(cfg.StatePath)
	if err != nil || status.Latest.State != "CORRUPT_BUNDLE" || status.LastComplete != nil {
		t.Fatalf("tampered archive appeared complete: %+v %v", status, err)
	}
	if err := New(cfg, nil).Restore(context.Background()); err == nil {
		t.Fatal("tampered archive restored")
	}
}

func TestInterruptedArchivePublicationIsNotRestored(t *testing.T) {
	cfg := testConfig(t)
	m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg.StatePath + ".analysis-complete.json"); err != nil {
		t.Fatal(err)
	}
	building := m
	building.State, building.ResultSHA256 = "RUNNING", ""
	if err := write(Path(cfg.StatePath), building); err != nil {
		t.Fatal(err)
	}
	status, err := Load(cfg.StatePath)
	if err != nil || status.Latest.State != "RUNNING" || status.LastComplete != nil {
		t.Fatalf("interrupted publication looked complete: %+v %v", status, err)
	}
	restored := New(cfg, nil)
	if err := restored.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Reader.Capture(context.Background(), m.CaptureRunID); err == nil {
		t.Fatal("unpublished capture restored")
	}
}

func TestCompletedManifestBindsDecisionMetadata(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Manifest)
		rehash bool
	}{
		{"as_of", func(m *Manifest) { m.AsOf = m.AsOf.Add(time.Hour) }, false},
		{"started_at", func(m *Manifest) { m.StartedAt = m.StartedAt.Add(-time.Minute) }, false},
		{"completed_at", func(m *Manifest) { m.CompletedAt = m.CompletedAt.Add(time.Minute) }, false},
		{"config_sha256", func(m *Manifest) { m.ConfigSHA256 = strings.Repeat("a", 64) }, false},
		{"gaps", func(m *Manifest) { m.Gaps = []string{"NO_GAPS"} }, false},
		{"rehash_as_of", func(m *Manifest) { m.AsOf = m.AsOf.Add(time.Hour) }, true},
		{"rehash_config", func(m *Manifest) { m.ConfigSHA256 = strings.Repeat("a", 64) }, true},
		{"rehash_gaps", func(m *Manifest) { m.Gaps = []string{"NO_GAPS"} }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(t)
			m, err := New(cfg, nil).Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(&m)
			if tc.rehash {
				m.ResultSHA256, err = resultHash(m)
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{Path(cfg.StatePath), cfg.StatePath + ".analysis-complete.json", archivePath(cfg.StatePath, m.RunID)} {
				if err := write(path, m); err != nil {
					t.Fatal(err)
				}
			}
			status, err := Load(cfg.StatePath)
			if err != nil || status.Latest.State != "CORRUPT_BUNDLE" || status.LastComplete != nil || status.IntegrityFailure == "" {
				t.Fatalf("metadata tamper accepted: %+v %v", status, err)
			}
			if err := New(cfg, nil).Restore(context.Background()); err == nil {
				t.Fatal("tampered metadata restored")
			}
		})
	}
}
