package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/migrations"
)

// PGService stores the native synthetic computation as one PostgreSQL publication.
// It does not ingest live accounts or promote a file capture to owner evidence.
type PGService struct {
	DB     *sql.DB
	Config config.Config
	Logger *slog.Logger
}

func NewPG(db *sql.DB, cfg config.Config, logger *slog.Logger) *PGService {
	return &PGService{DB: db, Config: cfg, Logger: logger}
}

func (s *PGService) checked(ctx context.Context) error {
	if s.DB == nil || s.Config.Mode != "mock" || s.Config.AnalysisSnapshot().IngestionBackend != "postgres" {
		return errors.New("PostgreSQL synthetic workflow requires mock postgres configuration")
	}
	return migrations.Verify(ctx, s.DB)
}

func stageDirectory() (string, string, error) {
	dir, err := os.MkdirTemp("", "bond-m7c-synthetic-")
	if err != nil {
		return "", "", err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, filepath.Join(dir, "state.json"), nil
}

func (s *PGService) Run(ctx context.Context, asOf time.Time) (Manifest, error) {
	if err := s.checked(ctx); err != nil {
		return Manifest{}, err
	}
	if asOf.IsZero() {
		return Manifest{}, errors.New("analysis as-of required")
	}
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return Manifest{}, err
	}
	defer conn.Close()
	lockKey, err := workflowLockKey(ctx, conn)
	if err != nil {
		return Manifest{}, err
	}
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil {
		return Manifest{}, err
	}
	if !locked {
		return Manifest{}, errors.New("full analysis already running")
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
	started := time.Now().UTC()
	runID := fmt.Sprintf("%d", started.UnixNano())
	requested := s.Config.AnalysisSnapshot()
	requestedBytes, err := json.Marshal(requested)
	if err != nil {
		return Manifest{}, err
	}
	requestedHash := fileHash(requestedBytes)
	computeConfig := s.Config
	computeConfig.IngestionBackend = "file"
	compute := computeConfig.AnalysisSnapshot()
	computeHash, err := digest(compute)
	if err != nil {
		return Manifest{}, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return Manifest{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,state,requested_config_sha256,requested_config_bytes,compute_config_sha256) VALUES ($1,$2,$3,'RUNNING',$4,$5,$6)`, runID, asOf.UTC(), started, requestedHash, requestedBytes, computeHash); err == nil {
		err = execExactlyOne(ctx, tx, `UPDATE synthetic_workflow_head SET latest_run_id=$1 WHERE singleton=true`, runID)
	}
	if err != nil {
		_ = tx.Rollback()
		return Manifest{}, err
	}
	if err := tx.Commit(); err != nil {
		return Manifest{}, err
	}
	dir, statePath, err := stageDirectory()
	if err != nil {
		m := failedPGManifest(runID, asOf, started, computeHash, "STAGING_UNAVAILABLE")
		return m, errors.Join(err, s.recordFailure(conn, m))
	}
	defer os.RemoveAll(dir) // dir was freshly created with a task-specific prefix.
	computeConfig.StatePath = statePath
	m, runErr := New(computeConfig, s.Logger).run(ctx, asOf, runID)
	if runErr != nil {
		if m.RunID == "" {
			m = failedPGManifest(runID, asOf, started, computeHash, "STAGING_FAILED")
		}
		return m, errors.Join(runErr, s.recordFailure(conn, m))
	}
	archive, err := LoadRun(statePath, runID)
	if err != nil {
		m = failedPGManifest(runID, asOf, started, computeHash, "STAGING_INTEGRITY_FAILED")
		return m, errors.Join(err, s.recordFailure(conn, m))
	}
	if archive.Package.Config != compute || archive.Manifest.ConfigSHA256 != computeHash || archive.Manifest.RecommendationsAllowed || archive.Manifest.OrdersAllowed {
		m = failedPGManifest(runID, asOf, started, computeHash, "STAGING_SAFETY_FAILED")
		return m, errors.Join(errors.New("synthetic staging provenance mismatch"), s.recordFailure(conn, m))
	}
	manifestBytes, err := os.ReadFile(archivePath(statePath, runID))
	if err != nil {
		failed := failedPGManifest(runID, asOf, started, computeHash, "STAGING_READ_FAILED")
		return failed, errors.Join(err, s.recordFailure(conn, failed))
	}
	packageBytes, err := os.ReadFile(packagePath(statePath, runID))
	if err != nil {
		failed := failedPGManifest(runID, asOf, started, computeHash, "STAGING_READ_FAILED")
		return failed, errors.Join(err, s.recordFailure(conn, failed))
	}
	captureBytes, err := os.ReadFile(bundlePath(statePath, runID))
	if err != nil {
		failed := failedPGManifest(runID, asOf, started, computeHash, "STAGING_READ_FAILED")
		return failed, errors.Join(err, s.recordFailure(conn, failed))
	}
	if len(manifestBytes) > 1<<20 || len(packageBytes) > 64<<20 || len(captureBytes) > 64<<20 || fileHash(packageBytes) != m.RunPackageSHA256 || fileHash(captureBytes) != m.CaptureBundleSHA256 {
		m = failedPGManifest(runID, asOf, started, computeHash, "STAGING_HASH_FAILED")
		return m, errors.Join(errors.New("synthetic staging hash mismatch"), s.recordFailure(conn, m))
	}
	if err := migrations.VerifyConn(ctx, conn); err != nil {
		m = failedPGManifest(runID, asOf, started, computeHash, "SCHEMA_DRIFT")
		return m, errors.Join(err, s.recordFailure(conn, m))
	}
	tx, err = conn.BeginTx(ctx, nil)
	if err != nil {
		failed := failedPGManifest(runID, asOf, started, computeHash, "PG_PUBLICATION_FAILED")
		return failed, errors.Join(err, s.recordFailure(conn, failed))
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO synthetic_workflow_archives (run_id,manifest_bytes,package_bytes,capture_bytes,manifest_sha256,package_sha256,capture_sha256,is_synthetic) VALUES ($1,$2,$3,$4,$5,$6,$7,true)`, runID, manifestBytes, packageBytes, captureBytes, fileHash(manifestBytes), fileHash(packageBytes), fileHash(captureBytes)); err == nil {
		err = execExactlyOne(ctx, tx, `UPDATE synthetic_workflow_attempts SET state='COMPLETE_SYNTHETIC',completed_at=$2,manifest_json=$3 WHERE run_id=$1 AND state='RUNNING'`, runID, m.CompletedAt, manifestBytes)
	}
	if err == nil {
		err = execExactlyOne(ctx, tx, `UPDATE synthetic_workflow_head SET last_complete_run_id=$1 WHERE singleton=true`, runID)
	}
	if err != nil {
		_ = tx.Rollback()
		failed := failedPGManifest(runID, asOf, started, computeHash, "PG_PUBLICATION_FAILED")
		return failed, errors.Join(err, s.recordFailure(conn, failed))
	}
	if err := tx.Commit(); err != nil {
		// A lost commit acknowledgement is not proof that the transaction rolled back.
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
		_ = conn.Close()
		checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if committed, readErr := s.LoadRun(checkCtx, runID); readErr == nil && committed.Manifest.ResultSHA256 == m.ResultSHA256 {
			return committed.Manifest, nil
		}
		var state string
		if stateErr := s.DB.QueryRowContext(checkCtx, `SELECT state FROM synthetic_workflow_attempts WHERE run_id=$1`, runID).Scan(&state); stateErr == nil && state == "RUNNING" {
			failed := failedPGManifest(runID, asOf, started, computeHash, "PG_PUBLICATION_FAILED")
			_, updateErr := s.DB.ExecContext(checkCtx, `UPDATE synthetic_workflow_attempts SET state='FAILED',completed_at=$2,failure_code=$3,manifest_json=$4 WHERE run_id=$1 AND state='RUNNING'`, runID, failed.CompletedAt, failed.FailureCode, mustJSON(failed))
			return failed, errors.Join(err, updateErr)
		}
		return failedPGManifest(runID, asOf, started, computeHash, "PG_PUBLICATION_UNCERTAIN"), fmt.Errorf("PG_PUBLICATION_UNCERTAIN: %w", err)
	}
	if s.Logger != nil {
		s.Logger.Info("pg_synthetic_full_analysis_completed", "run_id", runID, "result_sha256", m.ResultSHA256, "recommendations_allowed", false)
	}
	return m, nil
}

func workflowLockKey(ctx context.Context, conn *sql.Conn) (int64, error) {
	var key int64
	// Namespace OID keeps independent schemas from contending in one database.
	err := conn.QueryRowContext(ctx, `SELECT (7167::bigint << 32) | oid::bigint FROM pg_namespace WHERE nspname=current_schema()`).Scan(&key)
	return key, err
}

func execExactlyOne(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errors.New("PG_PUBLICATION_ROW_COUNT_MISMATCH")
	}
	return nil
}

func mustJSON(m Manifest) []byte {
	data, _ := json.Marshal(m)
	return data
}

func failedPGManifest(runID string, asOf, started time.Time, computeHash, code string) Manifest {
	return Manifest{RunID: runID, AsOf: asOf.UTC(), StartedAt: started, CompletedAt: time.Now().UTC(), State: "FAILED", Mode: "SYNTHETIC", Version: Version, ConfigSHA256: computeHash, FailureCode: code, Synthetic: true, Gaps: append([]string(nil), syntheticGaps...)}
}

func (s *PGService) recordFailure(conn *sql.Conn, m Manifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = conn.ExecContext(writeCtx, `UPDATE synthetic_workflow_attempts SET state='FAILED',completed_at=$2,failure_code=$3,manifest_json=$4 WHERE run_id=$1 AND state='RUNNING'`, m.RunID, m.CompletedAt, m.FailureCode, data)
	if s.Logger != nil {
		s.Logger.Error("pg_synthetic_full_analysis_failed", "run_id", m.RunID, "code", m.FailureCode)
	}
	return err
}

type pgBytes struct {
	manifest, pkg, capture                                         []byte
	requested                                                      []byte
	manifestHash, pkgHash, captureHash, requestedHash, computeHash string
}

func (s *PGService) archiveBytes(ctx context.Context, runID string) (pgBytes, error) {
	if !validRunID(runID) {
		return pgBytes{}, errors.New("invalid analysis run ID")
	}
	var b pgBytes
	var state string
	err := s.DB.QueryRowContext(ctx, `SELECT a.state,r.manifest_bytes,r.package_bytes,r.capture_bytes,r.manifest_sha256,r.package_sha256,r.capture_sha256,a.requested_config_bytes,a.requested_config_sha256,a.compute_config_sha256 FROM synthetic_workflow_attempts a JOIN synthetic_workflow_archives r ON r.run_id=a.run_id WHERE a.run_id=$1`, runID).Scan(&state, &b.manifest, &b.pkg, &b.capture, &b.manifestHash, &b.pkgHash, &b.captureHash, &b.requested, &b.requestedHash, &b.computeHash)
	if err != nil {
		return pgBytes{}, err
	}
	if state != "COMPLETE_SYNTHETIC" || len(b.manifest) == 0 || len(b.manifest) > 1<<20 || len(b.pkg) == 0 || len(b.pkg) > 64<<20 || len(b.capture) == 0 || len(b.capture) > 64<<20 || fileHash(b.manifest) != strings.TrimSpace(b.manifestHash) || fileHash(b.pkg) != strings.TrimSpace(b.pkgHash) || fileHash(b.capture) != strings.TrimSpace(b.captureHash) || fileHash(b.requested) != strings.TrimSpace(b.requestedHash) {
		return pgBytes{}, errors.New("PG_SYNTHETIC_ARCHIVE_INTEGRITY_FAILED")
	}
	return b, nil
}

func stagedReadback(b pgBytes, runID string) (RunArchive, error) {
	dir, statePath, err := stageDirectory()
	if err != nil {
		return RunArchive{}, err
	}
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(bundleDir(statePath), 0700); err != nil {
		return RunArchive{}, err
	}
	for path, data := range map[string][]byte{archivePath(statePath, runID): b.manifest, packagePath(statePath, runID): b.pkg, bundlePath(statePath, runID): b.capture} {
		if err := writeBytes(path, data); err != nil {
			return RunArchive{}, err
		}
	}
	var m Manifest
	if err := json.Unmarshal(b.manifest, &m); err != nil {
		return RunArchive{}, err
	}
	if err := write(Path(statePath), m); err != nil {
		return RunArchive{}, err
	}
	if err := write(statePath+".analysis-complete.json", m); err != nil {
		return RunArchive{}, err
	}
	if err := writePublication(statePath, m); err != nil {
		return RunArchive{}, err
	}
	archive, err := LoadRun(statePath, runID)
	if err != nil {
		return RunArchive{}, err
	}
	var requested config.AnalysisSnapshot
	if err := json.Unmarshal(b.requested, &requested); err != nil {
		return RunArchive{}, err
	}
	canonical, _ := json.Marshal(requested)
	compute := requested
	compute.IngestionBackend = "file"
	if !bytes.Equal(canonical, b.requested) || requested.Mode != "mock" || requested.IngestionBackend != "postgres" || compute != archive.Package.Config || strings.TrimSpace(b.computeHash) != archive.Manifest.ConfigSHA256 {
		return RunArchive{}, errors.New("PG_REQUESTED_COMPUTE_CONFIG_MISMATCH")
	}
	archive.StorageBackend, archive.ComputeBackend, archive.RequestedConfigSHA256 = "postgres", "file-synthetic-staging", strings.TrimSpace(b.requestedHash)
	return archive, nil
}

func (s *PGService) LoadRun(ctx context.Context, runID string) (RunArchive, error) {
	if err := s.checked(ctx); err != nil {
		return RunArchive{}, err
	}
	b, err := s.archiveBytes(ctx, runID)
	if err != nil {
		return RunArchive{}, err
	}
	return stagedReadback(b, runID)
}

func (s *PGService) Status(ctx context.Context) (Status, error) {
	if err := s.checked(ctx); err != nil {
		return Status{}, err
	}
	var latestID, lastID sql.NullString
	if err := s.DB.QueryRowContext(ctx, `SELECT latest_run_id,last_complete_run_id FROM synthetic_workflow_head WHERE singleton=true`).Scan(&latestID, &lastID); err != nil {
		return Status{}, err
	}
	status := Status{StorageBackend: "postgres", ComputeBackend: "file-synthetic-staging"}
	if latestID.Valid {
		var raw []byte
		var state string
		if err := s.DB.QueryRowContext(ctx, `SELECT state,manifest_json FROM synthetic_workflow_attempts WHERE run_id=$1`, latestID.String).Scan(&state, &raw); err != nil {
			return Status{}, err
		}
		if state == "COMPLETE_SYNTHETIC" {
			archive, err := s.LoadRun(ctx, latestID.String)
			if err != nil {
				status.IntegrityFailure = "LATEST_ARCHIVE_INTEGRITY_FAILED"
				status.Latest = &Manifest{RunID: latestID.String, State: "CORRUPT_BUNDLE", FailureCode: "PG_SYNTHETIC_ARCHIVE_INTEGRITY_FAILED", Mode: "SYNTHETIC", Version: Version, Synthetic: true}
			} else {
				status.Latest = &archive.Manifest
			}
		} else if len(raw) > 0 {
			var m Manifest
			if err := json.Unmarshal(raw, &m); err != nil || m.RunID != latestID.String || m.State != state || !m.Synthetic {
				status.IntegrityFailure = "LATEST_STATUS_INTEGRITY_FAILED"
			} else {
				status.Latest = &m
			}
		} else {
			status.Latest = &Manifest{RunID: latestID.String, State: "RUNNING", Mode: "SYNTHETIC", Version: Version, Synthetic: true}
		}
	}
	if lastID.Valid {
		archive, err := s.LoadRun(ctx, lastID.String)
		if err != nil {
			status.IntegrityFailure = "LAST_COMPLETE_ARCHIVE_INTEGRITY_FAILED"
		} else {
			status.LastComplete = &archive.Manifest
		}
	}
	return status, nil
}

func (s *PGService) ListRuns(ctx context.Context) ([]Manifest, error) {
	if err := s.checked(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT run_id FROM synthetic_workflow_archives ORDER BY run_id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		if len(ids) > 2000 {
			rows.Close()
			return nil, errors.New("too many synthetic PG archives")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]Manifest, 0, len(ids))
	for _, id := range ids {
		archive, err := s.LoadRun(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, archive.Manifest)
	}
	return out, nil
}

func (s *PGService) CompareRuns(ctx context.Context, leftID, rightID string) (RunComparison, error) {
	left, err := s.LoadRun(ctx, leftID)
	if err != nil {
		return RunComparison{}, err
	}
	right, err := s.LoadRun(ctx, rightID)
	if err != nil {
		return RunComparison{}, err
	}
	out := RunComparison{LeftRunID: leftID, RightRunID: rightID, ConfigChanged: left.RequestedConfigSHA256 != right.RequestedConfigSHA256, Synthetic: true}
	for i, stage := range left.Manifest.Stages {
		other := right.Manifest.Stages[i]
		out.Stages = append(out.Stages, StageComparison{stage.Name, stage.ResultSHA256, other.ResultSHA256, stage.ResultSHA256 != other.ResultSHA256})
	}
	return out, nil
}

func (s *PGService) ReplayRun(ctx context.Context, runID string, current config.Config) (RunArchive, error) {
	archive, err := s.LoadRun(ctx, runID)
	if err != nil {
		return RunArchive{}, err
	}
	currentHash, err := digest(current.AnalysisSnapshot())
	if err != nil || currentHash != archive.RequestedConfigSHA256 {
		return RunArchive{}, ErrConfigDrift
	}
	b, err := s.archiveBytes(ctx, runID)
	if err != nil {
		return RunArchive{}, err
	}
	var bundle ingest.MemoryBundle
	if err := json.Unmarshal(b.capture, &bundle); err != nil {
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

func (s *PGService) PinnedStage(ctx context.Context, runID, name string, dest any) (Manifest, error) {
	if runID == "" {
		status, err := s.Status(ctx)
		if err != nil || status.LastComplete == nil {
			return Manifest{}, errors.New("no verified PG synthetic completion")
		}
		runID = status.LastComplete.RunID
	}
	archive, err := s.LoadRun(ctx, runID)
	if err != nil {
		return Manifest{}, err
	}
	for _, stage := range archive.Package.Stages {
		if stage.Name == name {
			return archive.Manifest, json.Unmarshal(stage.Payload, dest)
		}
	}
	return Manifest{}, errors.New("unknown pinned analysis stage")
}

func (s *PGService) PinnedMemo(ctx context.Context, runID, issuerRef string) (app.MemoReport, error) {
	var reports []app.MemoReport
	if _, err := s.PinnedStage(ctx, runID, "MEMOS", &reports); err != nil {
		return app.MemoReport{}, err
	}
	for _, report := range reports {
		if report.IssuerRef == issuerRef {
			return report, nil
		}
	}
	return app.MemoReport{}, errors.New("issuer not in pinned memo stage")
}

func (s *PGService) PinnedDossier(ctx context.Context, runID, issuerRef string) (app.IssuerDossier, error) {
	var index app.DossierIndex
	if _, err := s.PinnedStage(ctx, runID, "ISSUER_DOSSIERS", &index); err != nil {
		return app.IssuerDossier{}, err
	}
	for _, dossier := range index.Dossiers {
		if dossier.IssuerRef == issuerRef {
			return dossier, nil
		}
	}
	return app.IssuerDossier{}, errors.New("issuer not in pinned dossier stage")
}

func (s *PGService) PinnedSource(ctx context.Context, runID, issuerRef, artifactID string) ([]byte, string, error) {
	dossier, err := s.PinnedDossier(ctx, runID, issuerRef)
	if err != nil {
		return nil, "", err
	}
	for _, artifact := range dossier.Evidence.Artifacts {
		if artifact.ID == artifactID && artifact.Synthetic && artifact.MediaType == "text/plain" {
			body, ok := app.NewSyntheticEvidence().Bytes(artifactID)
			if ok && acquire.ContentSHA256(body) == artifact.SHA256 {
				return body, artifact.MediaType, nil
			}
		}
	}
	return nil, "", errors.New("source not in pinned synthetic dossier")
}

func (s *PGService) CaptureReader(ctx context.Context, runID string) (*ingest.MemoryRepository, error) {
	if runID == "" {
		status, err := s.Status(ctx)
		if err != nil || status.LastComplete == nil {
			return nil, errors.New("no verified PG synthetic completion")
		}
		runID = status.LastComplete.RunID
	}
	if _, err := s.LoadRun(ctx, runID); err != nil {
		return nil, err
	}
	b, err := s.archiveBytes(ctx, runID)
	if err != nil {
		return nil, err
	}
	var bundle ingest.MemoryBundle
	if err := json.Unmarshal(b.capture, &bundle); err != nil {
		return nil, err
	}
	repository := ingest.NewMemoryRepository()
	if err := repository.Import(ctx, bundle); err != nil {
		return nil, err
	}
	return repository, nil
}

// PinnedBond recalculates a bond from the verified capture, using its capture ID.
func (s *PGService) PinnedBond(ctx context.Context, runID, isin string) (app.BondResult, error) {
	var capture any
	manifest, err := s.PinnedStage(ctx, runID, "CAPTURE", &capture)
	if err != nil {
		return app.BondResult{}, err
	}
	reader, err := s.CaptureReader(ctx, manifest.RunID)
	if err != nil {
		return app.BondResult{}, err
	}
	return (app.PortfolioService{Reader: reader}).AnalyzeBond(ctx, manifest.CaptureRunID, isin)
}

// PinnedScreen returns the archived default screen; custom filters remain research-only.
func (s *PGService) PinnedScreen(ctx context.Context, runID string, filters screener.Filters) (app.ScreenerSnapshot, error) {
	if !reflect.DeepEqual(filters, screener.DefaultFilters()) {
		return app.ScreenerSnapshot{}, errors.New("PG archived screen supports only frozen default filters")
	}
	var screen app.ScreenerSnapshot
	_, err := s.PinnedStage(ctx, runID, "SCREENER", &screen)
	return screen, err
}
