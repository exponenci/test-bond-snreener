package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/sigaziev/bond-screener/internal/config"
)

type legacyReportFixture struct {
	Version         string      `json:"version"`
	Source          string      `json:"source"`
	RetrievedAt     interface{} `json:"retrieved_at"`
	StatementCSV    string      `json:"statement_csv"`
	StatementSHA256 string      `json:"statement_sha256"`
	OpeningCSV      string      `json:"opening_csv"`
	OpeningSHA256   string      `json:"opening_sha256"`
}

type legacyRunPackage struct {
	Version      string              `json:"version"`
	RunID        string              `json:"run_id"`
	CaptureRunID string              `json:"capture_run_id"`
	AsOf         interface{}         `json:"as_of"`
	Config       interface{}         `json:"config"`
	Report       legacyReportFixture `json:"report_fixture"`
	Stages       []StageResult       `json:"stages"`
}

func exactLegacyPackage(t *testing.T, p RunPackage) []byte {
	t.Helper()
	fixture := syntheticReportFixture()
	legacy := legacyRunPackage{Version: LegacyVersion, RunID: p.RunID, CaptureRunID: p.CaptureRunID, AsOf: p.AsOf, Config: p.Config,
		Report: legacyReportFixture{fixture.Version, fixture.Source, fixture.RetrievedAt, fixture.StatementCSV, fixture.StatementSHA256, fixture.OpeningCSV, fixture.OpeningSHA256}, Stages: p.Stages}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(RunPackage{Version: LegacyVersion, RunID: p.RunID, CaptureRunID: p.CaptureRunID, AsOf: p.AsOf, Config: p.Config, Report: fixture, Stages: p.Stages})
	if err != nil || !bytes.Equal(data, canonical) {
		t.Fatal("v2 wire encoding changed")
	}
	return data
}

func installLegacyArchive(t *testing.T, statePath string, m Manifest, packageBytes []byte) Manifest {
	t.Helper()
	m.Version = LegacyVersion
	m.RunPackageSHA256 = fileHash(packageBytes)
	var err error
	m.ResultSHA256, err = resultHash(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packagePath(statePath, m.RunID), packageBytes, 0600); err != nil {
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
	return m
}

func TestV3ReportInputFreeAndReplayed(t *testing.T) {
	statePath, m := frozenRun(t)
	for _, path := range []string{packagePath(statePath, m.RunID), bundlePath(statePath, m.RunID), archivePath(statePath, m.RunID), Path(statePath), statePath + ".analysis-complete.json"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range reportInputMarkers() {
			if bytes.Contains(raw, marker) {
				t.Fatalf("raw report input in v3 artifact %s", path)
			}
		}
	}
	a, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != Version || a.Package.Report != syntheticReportDescriptor() || a.Package.Report.StatementCSV != "" || a.Package.Report.OpeningCSV != "" {
		t.Fatal("v3 descriptor invalid")
	}
	if _, err := ReplayRun(context.Background(), statePath, m.RunID, testConfigForState(t, statePath)); err != nil {
		t.Fatal(err)
	}
}

func reportInputMarkers() [][]byte {
	return [][]byte{[]byte(syntheticStatementCSV), []byte(syntheticOpeningCSV), []byte("account_ref,event_ref,version,supersedes"), []byte("statement_csv"), []byte("opening_csv")}
}

func testConfigForState(t *testing.T, statePath string) config.Config {
	t.Helper()
	cfg := testConfig(t)
	cfg.StatePath = statePath
	return cfg
}

func TestExactLegacyV2ReadReplayAndUnknownCSVRefused(t *testing.T) {
	statePath, m := frozenRun(t)
	a, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	legacyBytes := exactLegacyPackage(t, a.Package)
	m = installLegacyArchive(t, statePath, m, legacyBytes)
	loaded, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Manifest.Version != LegacyVersion || loaded.Package.Report != syntheticReportDescriptor() {
		t.Fatal("legacy readback was not redacted")
	}
	encoded, _ := json.Marshal(loaded)
	if bytes.Contains(encoded, []byte("statement_csv")) || bytes.Contains(encoded, []byte(syntheticStatementCSV)) {
		t.Fatal("legacy API projection leaked raw CSV")
	}
	if _, err := ReplayRun(context.Background(), statePath, m.RunID, testConfigForState(t, statePath)); err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(legacyBytes, []byte("190076"), []byte("190077"), 1)
	m = installLegacyArchive(t, statePath, m, bad)
	if _, err := LoadRun(statePath, m.RunID); err == nil {
		t.Fatal("changed v2 CSV accepted after rehash")
	}
}

func TestV3DescriptorAndUnknownVersionFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Manifest, *RunPackage)
	}{
		{"length", func(_ *Manifest, p *RunPackage) { p.Report.StatementBytes++ }},
		{"hash", func(_ *Manifest, p *RunPackage) { p.Report.OpeningSHA256 = fileHash([]byte("invented")) }},
		{"version", func(m *Manifest, p *RunPackage) { m.Version, p.Version = "future-package-v4", "future-package-v4" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statePath, m := frozenRun(t)
			a, err := LoadRun(statePath, m.RunID)
			if err != nil {
				t.Fatal(err)
			}
			p := a.Package
			tc.mutate(&m, &p)
			rewritePackageAndManifest(t, statePath, m, p)
			if _, err := LoadRun(statePath, m.RunID); err == nil {
				t.Fatal("tampered metadata accepted after package and manifest rehash")
			}
		})
	}
}
