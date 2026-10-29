package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/internal/store"
)

type ReportFixture struct {
	Version         string    `json:"version"`
	Source          string    `json:"source"`
	RetrievedAt     time.Time `json:"retrieved_at"`
	StatementCSV    string    `json:"statement_csv,omitempty"`
	StatementSHA256 string    `json:"statement_sha256"`
	StatementBytes  int       `json:"statement_bytes,omitempty"`
	OpeningCSV      string    `json:"opening_csv,omitempty"`
	OpeningSHA256   string    `json:"opening_sha256"`
	OpeningBytes    int       `json:"opening_bytes,omitempty"`
}

type StageResult struct {
	Name         string          `json:"name"`
	ResultSHA256 string          `json:"result_sha256"`
	Payload      json.RawMessage `json:"payload"`
}

type RunPackage struct {
	Version      string                  `json:"version"`
	RunID        string                  `json:"run_id"`
	CaptureRunID string                  `json:"capture_run_id"`
	AsOf         time.Time               `json:"as_of"`
	Config       config.AnalysisSnapshot `json:"config"`
	Report       ReportFixture           `json:"report_fixture"`
	Stages       []StageResult           `json:"stages"`
}

type RunArchive struct {
	Manifest Manifest `json:"manifest"`
	// Package is a verified sanitized view; legacy v2 stored bytes retain their original hash.
	Package               RunPackage `json:"package"`
	StorageBackend        string     `json:"storage_backend,omitempty"`
	ComputeBackend        string     `json:"compute_backend,omitempty"`
	RequestedConfigSHA256 string     `json:"requested_config_sha256,omitempty"`
}

type StageComparison struct {
	Name        string `json:"name"`
	LeftSHA256  string `json:"left_sha256"`
	RightSHA256 string `json:"right_sha256"`
	Changed     bool   `json:"changed"`
}

type RunComparison struct {
	LeftRunID     string            `json:"left_run_id"`
	RightRunID    string            `json:"right_run_id"`
	ConfigChanged bool              `json:"config_changed"`
	Stages        []StageComparison `json:"stages"`
	Synthetic     bool              `json:"synthetic"`
}

var ErrLegacyArchive = errors.New("LEGACY_ARCHIVE_UNSUPPORTED")
var ErrConfigDrift = errors.New("ANALYSIS_CONFIG_DRIFT")

func fileHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func syntheticReportFixture() ReportFixture {
	return ReportFixture{Version: ReportFixtureVersion, Source: "COMPILE_TIME_SYNTHETIC",
		RetrievedAt: syntheticReportRetrievedAt, StatementCSV: syntheticStatementCSV,
		StatementSHA256: fileHash([]byte(syntheticStatementCSV)), OpeningCSV: syntheticOpeningCSV,
		OpeningSHA256: fileHash([]byte(syntheticOpeningCSV))}
}

func syntheticReportDescriptor() ReportFixture {
	full := syntheticReportFixture()
	return ReportFixture{Version: full.Version, Source: full.Source, RetrievedAt: full.RetrievedAt, StatementSHA256: full.StatementSHA256, StatementBytes: len(full.StatementCSV), OpeningSHA256: full.OpeningSHA256, OpeningBytes: len(full.OpeningCSV)}
}

// Only exact compiled synthetic bytes can be rehydrated for deterministic replay.
func rehydrateSyntheticReport(descriptor ReportFixture) ([]byte, []byte, error) {
	if descriptor != syntheticReportDescriptor() {
		return nil, nil, errors.New("synthetic report descriptor mismatch")
	}
	return []byte(syntheticStatementCSV), []byte(syntheticOpeningCSV), nil
}

func packagePath(statePath, runID string) string {
	return filepath.Join(bundleDir(statePath), runID+".package.json")
}

func PackageFile(statePath, runID string) string { return packagePath(statePath, runID) }

func publicationPath(statePath, runID string) string {
	return filepath.Join(bundleDir(statePath), runID+".published.json")
}

type publication struct {
	RunID        string `json:"run_id"`
	ResultSHA256 string `json:"result_sha256"`
}

func writePublication(statePath string, m Manifest) error {
	data, err := json.Marshal(publication{m.RunID, m.ResultSHA256})
	if err != nil {
		return err
	}
	path := publicationPath(statePath, m.RunID)
	f, err := os.CreateTemp(bundleDir(statePath), ".published-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func published(statePath string, m Manifest) (bool, error) {
	if !validRunID(m.RunID) {
		return false, errors.New("invalid publication run ID")
	}
	path := publicationPath(statePath, m.RunID)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1024 {
		return false, errors.New("invalid synthetic publication marker")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var marker publication
	if json.Unmarshal(data, &marker) != nil || marker.RunID != m.RunID || marker.ResultSHA256 != m.ResultSHA256 {
		return false, errors.New("synthetic publication marker mismatch")
	}
	canonical, _ := json.Marshal(marker)
	if !bytes.Equal(data, canonical) {
		return false, errors.New("noncanonical synthetic publication marker")
	}
	return true, nil
}

func validRunID(runID string) bool {
	if runID == "" || len(runID) > 32 {
		return false
	}
	for _, ch := range runID {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func writePackage(path string, p RunPackage) (string, error) {
	if p.Version != Version || p.Report != syntheticReportDescriptor() {
		return "", errors.New("invalid report-free synthetic run package")
	}
	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > 64<<20 {
		return "", errors.New("synthetic run package too large")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".package-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// A run ID is immutable once published, even on an accidental retry.
	if err := os.Link(f.Name(), path); err != nil {
		return "", err
	}
	return fileHash(data), nil
}

func readPackage(statePath string, m Manifest) (RunPackage, error) {
	if !validRunID(m.RunID) || len(m.RunPackageSHA256) != 64 {
		return RunPackage{}, errors.New("invalid synthetic run package reference")
	}
	info, err := os.Lstat(packagePath(statePath, m.RunID))
	if err != nil {
		return RunPackage{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 64<<20 {
		return RunPackage{}, errors.New("synthetic run package unavailable or too large")
	}
	data, err := os.ReadFile(packagePath(statePath, m.RunID))
	if err != nil {
		return RunPackage{}, err
	}
	if len(data) == 0 || len(data) > 64<<20 || fileHash(data) != m.RunPackageSHA256 {
		return RunPackage{}, errors.New("synthetic run package checksum mismatch")
	}
	var p RunPackage
	if err := json.Unmarshal(data, &p); err != nil {
		return RunPackage{}, err
	}
	canonical, err := json.Marshal(p)
	if err != nil || !bytes.Equal(data, canonical) {
		return RunPackage{}, errors.New("noncanonical synthetic run package")
	}
	if err := validatePackage(m, p); err != nil {
		return RunPackage{}, err
	}
	// Legacy bytes remain on disk for exact-v2 verification, never in readback.
	p.Report = syntheticReportDescriptor()
	return p, nil
}

func validatePackage(m Manifest, p RunPackage) error {
	if !supportedVersion(p.Version) || p.Version != m.Version || p.RunID != m.RunID || p.CaptureRunID != m.CaptureRunID || !p.AsOf.Equal(m.AsOf) || len(p.Stages) != len(stageOrder) {
		return errors.New("synthetic run package provenance mismatch")
	}
	if h, err := digest(p.Config); err != nil || h != m.ConfigSHA256 || p.Config.Mode != "mock" || p.Config.IngestionBackend != "file" {
		return errors.New("frozen analysis configuration mismatch")
	}
	expectedReport := syntheticReportDescriptor()
	if p.Version == LegacyVersion {
		expectedReport = syntheticReportFixture()
	}
	if p.Report != expectedReport || p.Report.RetrievedAt.After(m.AsOf) {
		return errors.New("synthetic report fixture mismatch or future retrieval")
	}
	for i, stage := range p.Stages {
		if stage.Name != stageOrder[i] || stage.Name != m.Stages[i].Name || !json.Valid(stage.Payload) || fileHash(stage.Payload) != stage.ResultSHA256 || stage.ResultSHA256 != m.Stages[i].ResultSHA256 {
			return fmt.Errorf("pinned %s stage missing or corrupt", stageOrder[i])
		}
	}
	var capture store.CycleStatus
	var portfolio app.PortfolioSnapshot
	var screen app.ScreenerSnapshot
	var dossier app.DossierIndex
	var proposal app.ProposalPreview
	var memos []app.MemoReport
	for i, dest := range []any{&capture, &portfolio, &screen, &dossier, &proposal, &memos} {
		if err := json.Unmarshal(p.Stages[i].Payload, dest); err != nil {
			return fmt.Errorf("decode pinned %s stage: %w", stageOrder[i], err)
		}
	}
	if capture.LastComplete == nil || capture.LastComplete.RunID != m.RunID || !capture.LastComplete.AsOf.Equal(m.AsOf) ||
		portfolio.CaptureRunID != m.RunID || !portfolio.CaptureAsOf.Equal(m.AsOf) || !portfolio.Synthetic || portfolio.RecommendationsAllowed ||
		portfolio.StatementSHA256 != p.Report.StatementSHA256 || portfolio.OpeningSHA256 != p.Report.OpeningSHA256 || portfolio.ReportRetrievedAt == nil || !portfolio.ReportRetrievedAt.Equal(p.Report.RetrievedAt) || !portfolio.HistoricalReplay || !portfolio.ImportPreview || portfolio.Report.Reconciled ||
		screen.CaptureRunID != m.RunID || !screen.CaptureAsOf.Equal(m.AsOf) || screen.CaptureConfigSHA256 != m.ConfigSHA256 || screen.AnalysisInputSHA256 != m.ScreenInputSHA256 || screen.RecommendationsAllowed ||
		dossier.CaptureRunID != m.RunID || !dossier.AsOf.Equal(m.AsOf) || !dossier.Synthetic ||
		proposal.CaptureRunID != m.RunID || !proposal.AsOf.Equal(m.AsOf) || !proposal.PortfolioAnalysisAsOf.Equal(portfolio.AnalysisAsOf) || proposal.PortfolioInputSHA256 != portfolio.AnalysisInputSHA256 || proposal.ScreenInputSHA256 != screen.AnalysisInputSHA256 || proposal.State != "ABSTAIN" || proposal.RecommendationsAllowed || proposal.OrdersAllowed || proposal.ResultSHA256 != m.ProposalResultSHA256 ||
		len(memos) != m.Stages[5].Count || len(memos) != len(dossier.Dossiers) {
		return errors.New("pinned stage lineage or safety mismatch")
	}
	for _, memo := range memos {
		if memo.CaptureRunID != m.RunID || !memo.AsOf.Equal(m.AsOf) || !memo.Synthetic || memo.Result.Action != "ABSTAIN" || memo.Pack.ProposalSHA256 != proposal.ResultSHA256 || memo.Pack.CaptureSHA256 != portfolio.CaptureInputSHA256 {
			return errors.New("pinned memo lineage or safety mismatch")
		}
	}
	return nil
}

func readArchivedManifest(statePath, runID string) (Manifest, error) {
	if !validRunID(runID) {
		return Manifest{}, errors.New("invalid analysis run ID")
	}
	data, err := os.ReadFile(archivePath(statePath, runID))
	if err != nil {
		return Manifest{}, err
	}
	if len(data) == 0 || len(data) > 1<<20 {
		return Manifest{}, errors.New("analysis manifest unavailable or too large")
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, err
	}
	if !supportedVersion(m.Version) {
		return Manifest{}, fmt.Errorf("%w: rerun synthetic analysis with this version", ErrLegacyArchive)
	}
	if m.RunID != runID {
		return Manifest{}, errors.New("archive run ID mismatch")
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(bytes.TrimSpace(data), canonical) {
		return Manifest{}, errors.New("noncanonical analysis manifest")
	}
	return m, nil
}

// LoadRun returns only the frozen, checksum-verified synthetic result. It never rescreens.
func LoadRun(statePath, runID string) (RunArchive, error) {
	m, err := readArchivedManifest(statePath, runID)
	if err != nil {
		return RunArchive{}, err
	}
	committed, err := published(statePath, m)
	if err != nil || !committed {
		return RunArchive{}, errors.New("synthetic run publication incomplete or corrupt")
	}
	if latest, err := os.ReadFile(Path(statePath)); err == nil {
		var pointer Manifest
		if json.Unmarshal(latest, &pointer) != nil {
			return RunArchive{}, errors.New("invalid latest analysis pointer")
		}
		if pointer.RunID == runID && pointer.State != "COMPLETE_SYNTHETIC" {
			return RunArchive{}, errors.New("analysis run publication incomplete")
		}
	}
	if err := validateComplete(statePath, m, false); err != nil {
		return RunArchive{}, err
	}
	p, err := readPackage(statePath, m)
	if err != nil {
		return RunArchive{}, err
	}
	return RunArchive{Manifest: m, Package: p}, nil
}

// PinnedStage decodes a verified archived stage; an empty ID resolves only to last completion.
func PinnedStage(statePath, runID, stageName string, dest any) (Manifest, error) {
	if runID == "" {
		status, err := Load(statePath)
		if err != nil || status.LastComplete == nil {
			return Manifest{}, errors.New("no verified synthetic completion")
		}
		runID = status.LastComplete.RunID
	}
	archive, err := LoadRun(statePath, runID)
	if err != nil {
		return Manifest{}, err
	}
	for _, stage := range archive.Package.Stages {
		if stage.Name == stageName {
			if err := json.Unmarshal(stage.Payload, dest); err != nil {
				return Manifest{}, err
			}
			return archive.Manifest, nil
		}
	}
	return Manifest{}, errors.New("unknown pinned analysis stage")
}

func PinnedMemo(statePath, runID, issuerRef string) (app.MemoReport, error) {
	if issuerRef == "" {
		return app.MemoReport{}, errors.New("issuer reference required")
	}
	var reports []app.MemoReport
	if _, err := PinnedStage(statePath, runID, "MEMOS", &reports); err != nil {
		return app.MemoReport{}, err
	}
	for _, report := range reports {
		if report.IssuerRef == issuerRef {
			return report, nil
		}
	}
	return app.MemoReport{}, errors.New("issuer not in pinned memo stage")
}

func PinnedDossier(statePath, runID, issuerRef string) (app.IssuerDossier, error) {
	if issuerRef == "" {
		return app.IssuerDossier{}, errors.New("issuer reference required")
	}
	var index app.DossierIndex
	if _, err := PinnedStage(statePath, runID, "ISSUER_DOSSIERS", &index); err != nil {
		return app.IssuerDossier{}, err
	}
	for _, dossier := range index.Dossiers {
		if dossier.IssuerRef == issuerRef {
			return dossier, nil
		}
	}
	return app.IssuerDossier{}, errors.New("issuer not in pinned dossier stage")
}

// PinnedSource serves only synthetic fixture bytes matching an archived artifact hash.
func PinnedSource(statePath, runID, issuerRef, artifactID string) ([]byte, string, error) {
	dossier, err := PinnedDossier(statePath, runID, issuerRef)
	if err != nil {
		return nil, "", err
	}
	for _, artifact := range dossier.Evidence.Artifacts {
		if artifact.ID != artifactID {
			continue
		}
		if !artifact.Synthetic || artifact.MediaType != "text/plain" {
			return nil, "", errors.New("synthetic source unavailable")
		}
		body, ok := app.NewSyntheticEvidence().Bytes(artifactID)
		if !ok || acquire.ContentSHA256(body) != artifact.SHA256 {
			return nil, "", errors.New("pinned synthetic source checksum mismatch")
		}
		return body, artifact.MediaType, nil
	}
	return nil, "", errors.New("source not in pinned dossier")
}

func ListRuns(statePath string) ([]Manifest, error) {
	entries, err := os.ReadDir(bundleDir(statePath))
	if err != nil {
		return nil, err
	}
	if len(entries) > 2000 {
		return nil, errors.New("too many synthetic run artifacts")
	}
	var runs []Manifest
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".manifest.json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".manifest.json")
		m, err := readArchivedManifest(statePath, id)
		if err != nil {
			return nil, fmt.Errorf("verify run %s: %w", id, err)
		}
		committed, err := published(statePath, m)
		if err != nil {
			return nil, fmt.Errorf("verify run %s publication: %w", id, err)
		}
		if !committed {
			continue // Interrupted archive write never becomes a historical completion.
		}
		archive, err := LoadRun(statePath, id)
		if err != nil {
			return nil, fmt.Errorf("verify run %s: %w", id, err)
		}
		runs = append(runs, archive.Manifest)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].RunID < runs[j].RunID })
	return runs, nil
}

func CompareRuns(statePath, leftID, rightID string) (RunComparison, error) {
	left, err := LoadRun(statePath, leftID)
	if err != nil {
		return RunComparison{}, err
	}
	right, err := LoadRun(statePath, rightID)
	if err != nil {
		return RunComparison{}, err
	}
	out := RunComparison{LeftRunID: leftID, RightRunID: rightID, ConfigChanged: left.Manifest.ConfigSHA256 != right.Manifest.ConfigSHA256, Synthetic: true}
	for i, stage := range left.Manifest.Stages {
		other := right.Manifest.Stages[i]
		out.Stages = append(out.Stages, StageComparison{stage.Name, stage.ResultSHA256, other.ResultSHA256, stage.ResultSHA256 != other.ResultSHA256})
	}
	return out, nil
}

// ReplayRun independently recomputes deterministic stages from frozen capture and config.
func ReplayRun(ctx context.Context, statePath, runID string, current config.Config) (RunArchive, error) {
	archive, err := LoadRun(statePath, runID)
	if err != nil {
		return RunArchive{}, err
	}
	if current.AnalysisSnapshot() != archive.Package.Config {
		return RunArchive{}, fmt.Errorf("%w: frozen run can only be read, not recomputed under current assumptions", ErrConfigDrift)
	}
	bundle, err := readBundle(statePath, archive.Manifest)
	if err != nil {
		return RunArchive{}, err
	}
	repository := ingest.NewMemoryRepository()
	if err := repository.Import(ctx, bundle); err != nil {
		return RunArchive{}, err
	}
	if err := verifyRecomputed(ctx, archive, repository); err != nil {
		return RunArchive{}, err
	}
	return archive, nil
}
