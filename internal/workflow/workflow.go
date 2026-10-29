package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/internal/store"
)

const LegacyVersion = "m7b-native-run-package-v2"
const Version = "m7e-native-run-package-v3"

func supportedVersion(version string) bool { return version == Version || version == LegacyVersion }

var stageOrder = []string{"CAPTURE", "PORTFOLIO", "SCREENER", "ISSUER_DOSSIERS", "PROPOSALS", "MEMOS"}
var syntheticGaps = []string{"OWNER_ACCOUNTS_UNRECONCILED", "LIVE_SOURCES_NOT_VALIDATED", "NO_ORDER_AUTHORIZATION"}

type Stage struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	ResultSHA256 string `json:"result_sha256,omitempty"`
	Count        int    `json:"count,omitempty"`
	FailureCode  string `json:"failure_code,omitempty"`
}

type Manifest struct {
	RunID                  string    `json:"run_id"`
	CaptureRunID           string    `json:"capture_run_id,omitempty"`
	AsOf                   time.Time `json:"as_of"`
	StartedAt              time.Time `json:"started_at"`
	CompletedAt            time.Time `json:"completed_at,omitempty"`
	State                  string    `json:"state"`
	Mode                   string    `json:"mode"`
	Version                string    `json:"version"`
	ConfigSHA256           string    `json:"config_sha256"`
	CaptureInputSHA256     string    `json:"capture_input_sha256,omitempty"`
	PortfolioInputSHA256   string    `json:"portfolio_input_sha256,omitempty"`
	ScreenInputSHA256      string    `json:"screen_input_sha256,omitempty"`
	ProposalResultSHA256   string    `json:"proposal_result_sha256,omitempty"`
	CaptureBundleSHA256    string    `json:"capture_bundle_sha256,omitempty"`
	RunPackageSHA256       string    `json:"run_package_sha256,omitempty"`
	ResultSHA256           string    `json:"result_sha256,omitempty"`
	FailureCode            string    `json:"failure_code,omitempty"`
	Stages                 []Stage   `json:"stages"`
	RecommendationsAllowed bool      `json:"recommendations_allowed"`
	OrdersAllowed          bool      `json:"orders_allowed"`
	Synthetic              bool      `json:"synthetic"`
	Gaps                   []string  `json:"gaps"`
}

type Status struct {
	Latest           *Manifest `json:"latest,omitempty"`
	LastComplete     *Manifest `json:"last_complete,omitempty"`
	IntegrityFailure string    `json:"integrity_failure,omitempty"`
	Paused           bool      `json:"paused"`
	StorageBackend   string    `json:"storage_backend,omitempty"`
	ComputeBackend   string    `json:"compute_backend,omitempty"`
}

type Service struct {
	Config config.Config
	Reader *ingest.MemoryRepository
	Logger *slog.Logger
	mu     sync.Mutex
}

func New(cfg config.Config, logger *slog.Logger) *Service {
	return &Service{Config: cfg, Reader: ingest.NewMemoryRepository(), Logger: logger}
}

func Path(statePath string) string      { return statePath + ".analysis.json" }
func PausePath(statePath string) string { return statePath + ".analysis.pause" }

func Paused(statePath string) bool {
	_, err := os.Lstat(PausePath(statePath))
	return err == nil || !os.IsNotExist(err)
}

func Pause(statePath string) error {
	path := PausePath(statePath)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func Resume(statePath string) error {
	err := os.Remove(PausePath(statePath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func bundleDir(statePath string) string { return statePath + ".analysis-runs" }
func bundlePath(statePath, runID string) string {
	return filepath.Join(bundleDir(statePath), runID+".capture.json")
}
func BundleFile(statePath, runID string) string { return bundlePath(statePath, runID) }
func archivePath(statePath, runID string) string {
	return filepath.Join(bundleDir(statePath), runID+".manifest.json")
}

func readBundle(statePath string, m Manifest) (ingest.MemoryBundle, error) {
	if m.State != "COMPLETE_SYNTHETIC" || m.CaptureBundleSHA256 == "" || m.RunID == "" {
		return ingest.MemoryBundle{}, errors.New("completed bundle reference required")
	}
	for _, ch := range m.RunID {
		if ch < '0' || ch > '9' {
			return ingest.MemoryBundle{}, errors.New("invalid bundle run ID")
		}
	}
	info, err := os.Lstat(bundlePath(statePath, m.RunID))
	if err != nil {
		return ingest.MemoryBundle{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 64<<20 {
		return ingest.MemoryBundle{}, errors.New("synthetic bundle unavailable or too large")
	}
	data, err := os.ReadFile(bundlePath(statePath, m.RunID))
	if err != nil {
		return ingest.MemoryBundle{}, err
	}
	if len(data) == 0 || len(data) > 64<<20 {
		return ingest.MemoryBundle{}, errors.New("synthetic bundle unavailable or too large")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != m.CaptureBundleSHA256 {
		return ingest.MemoryBundle{}, errors.New("synthetic bundle checksum mismatch")
	}
	var b ingest.MemoryBundle
	if err := json.Unmarshal(data, &b); err != nil {
		return ingest.MemoryBundle{}, err
	}
	if b.Summary.RunID != m.CaptureRunID || b.Manifest.RunID != m.CaptureRunID || !b.Summary.AsOf.Equal(m.AsOf) || !b.Manifest.AsOf.Equal(m.AsOf) || b.Manifest.ConfigSHA256 != m.ConfigSHA256 || b.Manifest.InputSHA256 != m.CaptureInputSHA256 {
		return ingest.MemoryBundle{}, errors.New("synthetic bundle provenance mismatch")
	}
	return b, nil
}

func resultHash(m Manifest) (string, error) {
	m.ResultSHA256 = ""
	return digest(m)
}

func validateComplete(statePath string, m Manifest, compareArchive bool) error {
	if m.State != "COMPLETE_SYNTHETIC" || m.Mode != "SYNTHETIC" || !supportedVersion(m.Version) || !m.Synthetic || m.RecommendationsAllowed || m.OrdersAllowed || m.CaptureRunID != m.RunID || len(m.Stages) != len(stageOrder) || m.AsOf.IsZero() || m.StartedAt.IsZero() || m.CompletedAt.IsZero() || m.CompletedAt.Before(m.StartedAt) || len(m.Gaps) != len(syntheticGaps) || m.RunPackageSHA256 == "" {
		return errors.New("invalid completed synthetic manifest")
	}
	for i, gap := range syntheticGaps {
		if m.Gaps[i] != gap {
			return errors.New("synthetic coverage gaps changed")
		}
	}
	for i, stage := range m.Stages {
		if stage.Name != stageOrder[i] || stage.State != "COMPLETE" || len(stage.ResultSHA256) != 64 || stage.FailureCode != "" {
			return errors.New("invalid completed analysis stage")
		}
	}
	committed, err := published(statePath, m)
	if err != nil || !committed {
		return errors.New("synthetic run publication incomplete or corrupt")
	}
	computed, err := resultHash(m)
	if err != nil || m.ResultSHA256 != computed {
		return errors.New("analysis result hash mismatch")
	}
	if _, err := readBundle(statePath, m); err != nil {
		return err
	}
	if _, err := readPackage(statePath, m); err != nil {
		return err
	}
	if compareArchive {
		info, err := os.Lstat(archivePath(statePath, m.RunID))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1<<20 {
			return errors.New("analysis archive unavailable or too large")
		}
		data, err := os.ReadFile(archivePath(statePath, m.RunID))
		if err != nil {
			return err
		}
		var archived Manifest
		if err := json.Unmarshal(data, &archived); err != nil {
			return err
		}
		pointer, _ := json.Marshal(m)
		archive, _ := json.Marshal(archived)
		if !bytes.Equal(pointer, archive) {
			return errors.New("analysis archive/pointer mismatch")
		}
	}
	return nil
}

func Load(statePath string) (Status, error) {
	read := func(path string) (*Manifest, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, err
		}
		if !supportedVersion(m.Version) {
			return nil, fmt.Errorf("%w: rerun synthetic analysis with this version", ErrLegacyArchive)
		}
		if !m.Synthetic {
			return nil, errors.New("invalid analysis manifest")
		}
		return &m, nil
	}
	latest, err := read(Path(statePath))
	if err != nil && !os.IsNotExist(err) {
		return Status{}, err
	}
	last, err := read(statePath + ".analysis-complete.json")
	if err != nil && !os.IsNotExist(err) {
		return Status{}, err
	}
	status := Status{Latest: latest, LastComplete: last, Paused: Paused(statePath)}
	if last != nil {
		if err := validateComplete(statePath, *last, true); err != nil {
			status.LastComplete = nil
			status.IntegrityFailure = "LAST_COMPLETE_BUNDLE_UNAVAILABLE"
		}
	}
	if latest != nil && latest.State == "COMPLETE_SYNTHETIC" {
		if err := validateComplete(statePath, *latest, true); err != nil {
			status.Latest.State = "CORRUPT_BUNDLE"
			status.Latest.FailureCode = "LATEST_ARCHIVE_INTEGRITY_FAILED"
			status.IntegrityFailure = "LATEST_ARCHIVE_INTEGRITY_FAILED"
		} else if status.LastComplete == nil || latest.CompletedAt.After(status.LastComplete.CompletedAt) {
			copy := *latest
			status.LastComplete = &copy
		}
	}
	if status.LastComplete == nil {
		// Recover an older committed run if a newer pointer was written before its final marker.
		if runs, listErr := ListRuns(statePath); listErr == nil {
			for i := range runs {
				if status.LastComplete == nil || runs[i].CompletedAt.After(status.LastComplete.CompletedAt) {
					copy := runs[i]
					status.LastComplete = &copy
				}
			}
		}
	}
	if latest == nil && last == nil && !status.Paused {
		return Status{}, os.ErrNotExist
	}
	return status, nil
}

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

func write(path string, m Manifest) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".analysis-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(m); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func writeBytes(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".analysis-restore-*")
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
	return os.Rename(f.Name(), path)
}

func writeBundle(path string, bundle ingest.MemoryBundle) (string, error) {
	data, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	if len(data) > 64<<20 {
		return "", errors.New("synthetic bundle too large")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".capture-*")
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
	if err := os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// Restore imports only archived, checksum-verified synthetic captures.
func (s *Service) Restore(ctx context.Context) error {
	status, statusErr := Load(s.Config.StatePath)
	if statusErr != nil && !os.IsNotExist(statusErr) {
		return statusErr
	}
	entries, err := os.ReadDir(bundleDir(s.Config.StatePath))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 2000 {
		return errors.New("too many synthetic bundles to restore")
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".manifest.json") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() <= 0 || info.Size() > 1<<20 {
			return errors.New("synthetic run archive unavailable or too large")
		}
		data, err := os.ReadFile(filepath.Join(bundleDir(s.Config.StatePath), entry.Name()))
		if err != nil {
			return err
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.State != "COMPLETE_SYNTHETIC" || !supportedVersion(m.Version) || entry.Name() != m.RunID+".manifest.json" {
			return errors.New("invalid synthetic run archive")
		}
		committed, err := published(s.Config.StatePath, m)
		if err != nil {
			return err
		}
		if !committed {
			continue
		}
		if status.Latest != nil && status.Latest.RunID == m.RunID && status.Latest.State != "COMPLETE_SYNTHETIC" {
			if status.Latest.State == "CORRUPT_BUNDLE" {
				continue // Preserve earlier committed captures; the status still exposes this incident.
			}
			continue // An interrupted publication is not a completed run.
		}
		if err := validateComplete(s.Config.StatePath, m, false); err != nil {
			return err
		}
		bundle, err := readBundle(s.Config.StatePath, m)
		if err != nil {
			return err
		}
		if err := s.Reader.Import(ctx, bundle); err != nil {
			return err
		}
	}
	if status.IntegrityFailure != "" {
		if status.LastComplete == nil {
			return errors.New("synthetic archive integrity failed")
		}
		if s.Logger != nil {
			s.Logger.Warn("synthetic_archive_integrity_incident", "code", status.IntegrityFailure, "last_complete_run_id", status.LastComplete.RunID)
		}
	}
	return nil
}

func (s *Service) persist(m Manifest) error { return write(Path(s.Config.StatePath), m) }

func (s *Service) Run(ctx context.Context, asOf time.Time) (Manifest, error) {
	return s.run(ctx, asOf, "")
}

func (s *Service) run(ctx context.Context, asOf time.Time, assignedRunID string) (Manifest, error) {
	if Paused(s.Config.StatePath) {
		return Manifest{}, errors.New("full analysis paused by operator")
	}
	if s.Config.Mode != "mock" || (s.Config.IngestionBackend != "" && s.Config.IngestionBackend != "file") {
		return Manifest{}, errors.New("native full analysis requires explicit mock file backend")
	}
	if asOf.IsZero() {
		return Manifest{}, errors.New("analysis as-of required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lockPath := Path(s.Config.StatePath) + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0700); err != nil {
		return Manifest{}, err
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Manifest{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return Manifest{}, errors.New("full analysis already running")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	started := time.Now().UTC()
	runID := assignedRunID
	if runID == "" {
		runID = fmt.Sprintf("%d", started.UnixNano())
	} else if !validRunID(runID) {
		return Manifest{}, errors.New("invalid assigned synthetic run ID")
	}
	frozenConfig := s.Config.AnalysisSnapshot()
	configHash, err := digest(frozenConfig)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{RunID: runID, AsOf: asOf.UTC(), StartedAt: started, State: "RUNNING", Mode: "SYNTHETIC", Version: Version, ConfigSHA256: configHash, Synthetic: true, Gaps: append([]string(nil), syntheticGaps...)}
	for _, name := range stageOrder {
		m.Stages = append(m.Stages, Stage{Name: name, State: "PENDING"})
	}
	if err := s.persist(m); err != nil {
		return m, err
	}
	packageResult := RunPackage{Version: Version, RunID: runID, CaptureRunID: runID, AsOf: m.AsOf,
		Config: frozenConfig, Report: syntheticReportDescriptor()}
	if s.Logger != nil {
		s.Logger.Info("full_analysis_started", "run_id", runID, "synthetic", true)
	}
	fail := func(stage int, code string, cause error) (Manifest, error) {
		m.State, m.FailureCode, m.Stages[stage].State, m.Stages[stage].FailureCode = "FAILED", code, "FAILED", code
		m.CompletedAt = time.Now().UTC()
		if saveErr := s.persist(m); saveErr != nil {
			cause = errors.Join(cause, saveErr)
		}
		if s.Logger != nil {
			s.Logger.Error("full_analysis_failed", "run_id", runID, "stage", m.Stages[stage].Name, "code", code)
		}
		return m, fmt.Errorf("%s: %w", code, cause)
	}
	finish := func(stage int, value any, count int) error {
		payload, err := json.Marshal(value)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(payload)
		h := hex.EncodeToString(sum[:])
		packageResult.Stages = append(packageResult.Stages, StageResult{Name: stageOrder[stage], ResultSHA256: h, Payload: payload})
		m.Stages[stage].State, m.Stages[stage].ResultSHA256, m.Stages[stage].Count = "COMPLETE", h, count
		return s.persist(m)
	}
	runner := ingest.Runner{Client: connectors.NewSyntheticClient(), Store: s.Reader, Logger: s.Logger, SafeConfig: s.Config}
	capture, err := runner.Run(ctx, runID, m.AsOf)
	if err != nil {
		return fail(0, "CAPTURE_FAILED", err)
	}
	// Freshness is evaluated by readers; the archived capture fact set has no wall-clock-relative field.
	capture.LastCompleteStale = false
	if err := runner.ValidateReplay(ctx, runID); err != nil {
		return fail(0, "CAPTURE_REPLAY_FAILED", err)
	}
	m.CaptureRunID = capture.Latest.RunID
	record, err := s.Reader.Capture(ctx, runID)
	if err != nil {
		return fail(0, "CAPTURE_PIN_FAILED", err)
	}
	m.CaptureInputSHA256 = record.InputSHA256
	if err := finish(0, capture, capture.CompleteSourceCount); err != nil {
		return fail(0, "MANIFEST_WRITE_FAILED", err)
	}
	portfolio := app.PortfolioService{Reader: s.Reader}
	if packageResult.Report.RetrievedAt.After(m.AsOf) {
		return fail(1, "REPORT_NOT_YET_AVAILABLE", errors.New("synthetic report was retrieved after analysis as-of"))
	}
	statement, opening, err := rehydrateSyntheticReport(packageResult.Report)
	if err != nil {
		return fail(1, "REPORT_FIXTURE_INVALID", err)
	}
	portfolioResult, err := portfolio.SummaryWithReports(ctx, runID, statement, opening, packageResult.Report.RetrievedAt)
	if err != nil {
		return fail(1, "PORTFOLIO_FAILED", err)
	}
	if portfolioResult.CaptureRunID != runID || !portfolioResult.Synthetic {
		return fail(1, "PORTFOLIO_PIN_MISMATCH", errors.New("capture mismatch"))
	}
	m.PortfolioInputSHA256 = portfolioResult.AnalysisInputSHA256
	if err := finish(1, portfolioResult, len(portfolioResult.Report.Accounts)); err != nil {
		return fail(1, "MANIFEST_WRITE_FAILED", err)
	}
	screen := app.ScreenerService{Reader: s.Reader, Config: s.Config}
	screenResult, err := screen.Screen(ctx, runID, screener.DefaultFilters())
	if err != nil {
		return fail(2, "SCREEN_FAILED", err)
	}
	if screenResult.CaptureRunID != runID {
		return fail(2, "SCREEN_PIN_MISMATCH", errors.New("capture mismatch"))
	}
	screenResult.AssumptionState = "FROZEN_RUN_CONFIG_ARCHIVED_STAGE"
	m.ScreenInputSHA256 = screenResult.AnalysisInputSHA256
	if err := finish(2, screenResult, len(screenResult.Rows)); err != nil {
		return fail(2, "MANIFEST_WRITE_FAILED", err)
	}
	research := app.DossierService{Reader: s.Reader, Evidence: app.NewSyntheticEvidence()}
	index, err := research.Index(ctx, runID)
	if err != nil {
		return fail(3, "DOSSIERS_FAILED", err)
	}
	if index.CaptureRunID != runID {
		return fail(3, "DOSSIER_PIN_MISMATCH", errors.New("capture mismatch"))
	}
	if err := finish(3, index, len(index.Dossiers)); err != nil {
		return fail(3, "MANIFEST_WRITE_FAILED", err)
	}
	proposal := app.ProposalService{Portfolio: portfolio, Screen: screen, Research: research, DecisionHorizon: s.Config.DecisionHorizon, Logger: s.Logger}
	preview, err := app.BuildProposalPreview(portfolioResult, screenResult, index, s.Config.DecisionHorizon, nil)
	if err != nil {
		return fail(4, "PROPOSALS_FAILED", err)
	}
	if preview.CaptureRunID != runID || !preview.Synthetic || preview.RecommendationsAllowed {
		return fail(4, "PROPOSAL_SAFETY_FAILED", errors.New("unsafe proposal state"))
	}
	m.ProposalResultSHA256 = preview.ResultSHA256
	if err := finish(4, preview, len(preview.Alternatives)); err != nil {
		return fail(4, "MANIFEST_WRITE_FAILED", err)
	}
	memoService := app.MemoService{Portfolio: portfolio, Screen: screen, Research: research, Proposal: proposal,
		PinnedPortfolio: &portfolioResult, PinnedScreen: &screenResult, PinnedProposal: &preview, Logger: s.Logger}
	refs := make([]string, 0, len(index.Dossiers))
	for _, dossier := range index.Dossiers {
		refs = append(refs, dossier.IssuerRef)
	}
	sort.Strings(refs)
	memoReports := make([]app.MemoReport, 0, len(refs))
	for _, ref := range refs {
		report, err := memoService.Generate(ctx, runID, ref)
		if err != nil {
			return fail(5, "MEMO_FAILED", err)
		}
		if report.CaptureRunID != runID || !report.Synthetic || report.Result.Action != "ABSTAIN" {
			return fail(5, "MEMO_SAFETY_FAILED", errors.New("unsafe memo state"))
		}
		memoReports = append(memoReports, report)
	}
	if err := finish(5, memoReports, len(memoReports)); err != nil {
		return fail(5, "MANIFEST_WRITE_FAILED", err)
	}
	bundle, err := s.Reader.Export(ctx, runID)
	if err != nil {
		return fail(5, "CAPTURE_EXPORT_FAILED", err)
	}
	m.CaptureBundleSHA256, err = writeBundle(bundlePath(s.Config.StatePath, runID), bundle)
	if err != nil {
		return fail(5, "CAPTURE_BUNDLE_WRITE_FAILED", err)
	}
	m.RunPackageSHA256, err = writePackage(packagePath(s.Config.StatePath, runID), packageResult)
	if err != nil {
		return fail(5, "RUN_PACKAGE_WRITE_FAILED", err)
	}
	m.State, m.CompletedAt = "COMPLETE_SYNTHETIC", time.Now().UTC()
	m.ResultSHA256, err = resultHash(m)
	if err != nil {
		return fail(5, "RESULT_HASH_FAILED", err)
	}
	if err := write(archivePath(s.Config.StatePath, runID), m); err != nil {
		return fail(5, "RUN_ARCHIVE_WRITE_FAILED", err)
	}
	if err := s.persist(m); err != nil {
		return fail(5, "MANIFEST_WRITE_FAILED", err)
	}
	lastPath := s.Config.StatePath + ".analysis-complete.json"
	previousLast, previousErr := os.ReadFile(lastPath)
	if previousErr != nil && !os.IsNotExist(previousErr) {
		return fail(5, "LAST_COMPLETE_READ_FAILED", previousErr)
	}
	if err := write(lastPath, m); err != nil {
		return fail(5, "LAST_COMPLETE_WRITE_FAILED", err)
	}
	if err := writePublication(s.Config.StatePath, m); err != nil {
		if previousErr == nil {
			if restoreErr := writeBytes(lastPath, previousLast); restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		} else if removeErr := os.Remove(lastPath); removeErr != nil && !os.IsNotExist(removeErr) {
			err = errors.Join(err, removeErr)
		}
		return fail(5, "RUN_PUBLICATION_FAILED", err)
	}
	if s.Logger != nil {
		s.Logger.Info("full_analysis_completed", "run_id", runID, "result_sha256", m.ResultSHA256, "recommendations_allowed", false)
	}
	return m, nil
}

var _ ingest.Repository = (*ingest.MemoryRepository)(nil)
var _ app.PortfolioReader = (*ingest.MemoryRepository)(nil)
var _ = store.CycleStatus{}
