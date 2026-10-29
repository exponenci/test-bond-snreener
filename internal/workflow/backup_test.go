package workflow

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/migrations"
)

func testBackupKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestBackupEnvelopeAndConnectionGuards(t *testing.T) {
	key := testBackupKey(t)
	dump := []byte("invented custom archive bytes")
	m := BackupManifest{Version: backupVersion, Algorithm: "AES-256-GCM-RANDOM-NONCE", CreatedAt: time.Now().UTC(), ServerVersionNum: 180000, SchemaSHA256: strings.Repeat("a", 64), SourceIdentitySHA256: strings.Repeat("b", 64), DumpSHA256: fileHash(dump), DumpBytes: len(dump), Runs: []BackupRunProof{{RunID: "123", ResultSHA256: "result"}}}
	sealed, err := sealBackup(m, dump, key)
	if err != nil {
		t.Fatal(err)
	}
	got, plain, err := openBackup(sealed, key)
	if err != nil || !bytes.Equal(plain, dump) || got.DumpSHA256 != m.DumpSHA256 {
		t.Fatal("valid encrypted envelope did not open")
	}
	if _, _, err := openBackup(sealed, testBackupKey(t)); !errors.Is(err, ErrBackupInvalid) {
		t.Fatal("wrong key accepted")
	}
	altered := append([]byte(nil), sealed...)
	altered[len(altered)-1] ^= 1
	if _, _, err := openBackup(altered, key); !errors.Is(err, ErrBackupInvalid) {
		t.Fatal("tamper accepted")
	}
	oldHeader := append([]byte(nil), sealed...)
	headerLength := int(binary.BigEndian.Uint32(oldHeader[len(backupMagic) : len(backupMagic)+4]))
	oldHeader[len(backupMagic)+4+headerLength-1] ^= 1
	if _, _, err := openBackup(oldHeader, key); !errors.Is(err, ErrBackupInvalid) {
		t.Fatal("replayed/altered manifest accepted")
	}
	for _, dsn := range []string{"postgres://user:secret@evil.example/db?sslmode=disable", "postgres://user@127.0.0.1:5432/db?search_path=public", "postgres://user@127.0.0.1:5432/db?sslmode=verify-full", "postgres://user@127.0.0.1:5432/db/name?sslmode=disable"} {
		if _, err := parseBackupConn(dsn); !errors.Is(err, ErrBackupScope) {
			t.Fatalf("unsafe DSN accepted: %s", dsn)
		}
	}
	c, err := parseBackupConn("postgres://user:secret@127.0.0.1:5432/mockdb?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range c.env() {
		if strings.Contains(item, "evil.example") || strings.Contains(item, "search_path") {
			t.Fatal("unexpected inherited libpq setting")
		}
	}
	var bounded cappedBackupBuffer
	bounded.limit = 4
	if _, err := bounded.Write([]byte("12345")); !errors.Is(err, ErrBackupProcess) || bounded.Len() != 0 {
		t.Fatal("dump overflow accepted")
	}
}

func TestBackupHistoricalReplayConfigRoundTrip(t *testing.T) {
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	for _, bps := range []int64{0, 4, 7} {
		cfg.CommissionBPS = bps
		frozen := cfg.AnalysisSnapshot()
		if got := frozen.ReplayConfig().AnalysisSnapshot(); got != frozen {
			t.Fatalf("historical replay config drift: %+v %+v", frozen, got)
		}
	}
}

func backupTestDBs(t *testing.T) (string, string, *sql.DB, *sql.DB) {
	t.Helper()
	base := os.Getenv("BOND_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set BOND_TEST_DATABASE_URL for isolated native PostgreSQL integration")
	}
	validated, err := parseBackupConn(base)
	if err != nil || validated.database != "postgres" {
		t.Fatal("integration DSN must be a dedicated loopback postgres maintenance database")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	stamp := time.Now().UnixNano()
	sourceName := "m7f_source_" + strconv.FormatInt(stamp, 10)
	targetName := "m7f_target_" + strconv.FormatInt(stamp, 10)
	for _, name := range []string{sourceName, targetName} {
		if _, err := admin.Exec(`CREATE DATABASE "` + name + `" TEMPLATE template0`); err != nil {
			t.Fatal(err)
		}
		createdName := name
		t.Cleanup(func() {
			if _, dropErr := admin.Exec(`DROP DATABASE "` + createdName + `"`); dropErr != nil {
				t.Errorf("drop disposable database %s: %v", createdName, dropErr)
			}
		})
	}
	makeURL := func(name string) string { copyURL := *u; copyURL.Path = "/" + name; return copyURL.String() }
	sourceDSN, targetDSN := makeURL(sourceName), makeURL(targetName)
	source, err := sql.Open("pgx", sourceDSN)
	if err != nil {
		t.Fatal(err)
	}
	target, err := sql.Open("pgx", targetDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close(); _ = target.Close() })
	if err := migrations.Ensure(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	return sourceDSN, targetDSN, source, target
}

func TestPGEncryptedFullBackupRestoreDrill(t *testing.T) {
	ctx := context.Background()
	sourceDSN, targetDSN, source, target := backupTestDBs(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(source, cfg, nil)
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	run, err := s.Run(ctx, asOf)
	if err != nil {
		t.Fatal(err)
	}
	if err := boundedBackupPayload(ctx, source, 1); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("aggregate archive-byte cap did not reject: %v", err)
	}
	vaultKey := testBackupKey(t)
	vault, err := s.CreateSyntheticVault(ctx, run.RunID, vaultKey)
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := s.archiveBytes(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	blobs.capture = append(blobs.capture, ' ')
	blobs.captureHash = fileHash(blobs.capture)
	if _, err := verifyPGBytesInMemory(ctx, blobs, run.RunID); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("rehashed capture disagreed with manifest but passed: %v", err)
	}
	backupKey := testBackupKey(t)
	path := filepath.Join(t.TempDir(), "synthetic.backup.enc")
	verificationTemp := t.TempDir()
	t.Setenv("TMPDIR", verificationTemp)
	m, err := ExportSyntheticDatabase(ctx, sourceDSN, cfg, backupKey, vaultKey, path)
	if err != nil {
		t.Fatal(err)
	}
	assertNoBackupTempFiles(t, verificationTemp)
	if m.LastCompleteRunID != run.RunID || len(m.Runs) != 1 || len(m.Vaults) != 1 {
		t.Fatalf("incomplete manifest: %+v", m)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range reportInputMarkers() {
		if bytes.Contains(data, marker) {
			t.Fatal("plaintext fixture in encrypted backup")
		}
	}
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, cfg, backupKey, vaultKey, path); !errors.Is(err, ErrBackupProcess) {
		t.Fatalf("create-only overwrite accepted: %v", err)
	}
	wrongPath := filepath.Join(t.TempDir(), "wrong.backup.enc")
	if err := os.WriteFile(wrongPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, testBackupKey(t), vaultKey, wrongPath); !errors.Is(err, ErrBackupInvalid) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := freshTarget(ctx, target); err != nil {
		t.Fatal("wrong key mutated target")
	}
	tampered := append([]byte(nil), data...)
	tampered[len(tampered)-1] ^= 1
	if err := os.WriteFile(wrongPath, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, backupKey, vaultKey, wrongPath); !errors.Is(err, ErrBackupInvalid) {
		t.Fatalf("tamper: %v", err)
	}
	if _, err := freshTarget(ctx, target); err != nil {
		t.Fatal("tamper mutated target")
	}
	if _, err := target.ExecContext(ctx, `CREATE TYPE public.occupied_m7f AS (x integer)`); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, backupKey, vaultKey, path); !errors.Is(err, ErrBackupTarget) {
		t.Fatalf("standalone composite target accepted: %v", err)
	}
	if _, err := target.ExecContext(ctx, `DROP TYPE public.occupied_m7f`); err != nil {
		t.Fatal(err)
	}
	result, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, backupKey, vaultKey, path)
	if err != nil {
		t.Fatal(err)
	}
	assertNoBackupTempFiles(t, verificationTemp)
	if result.DecisionReady || result.RunCount != 1 || result.VaultCount != 1 || result.LastCompleteRunID != run.RunID {
		t.Fatalf("bad restore result: %+v", result)
	}
	restored := NewPG(target, cfg, nil)
	if _, err := restored.ReplayRun(ctx, run.RunID, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.PreviewSyntheticVault(ctx, vault.Header.ArtifactID, vaultKey); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, backupKey, vaultKey, path); !errors.Is(err, ErrBackupTarget) {
		t.Fatalf("occupied target accepted: %v", err)
	}
}

func assertNoBackupTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatal("backup verification wrote temporary files")
	}
}

func TestPGBackupRejectsNonSyntheticSourceRows(t *testing.T) {
	ctx := context.Background()
	sourceDSN, _, source, _ := backupTestDBs(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(source, cfg, nil)
	if _, err := s.Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := source.ExecContext(ctx, `INSERT INTO analysis_runs (run_id,as_of,started_at,state,mode,input_snapshot,engine_version) VALUES ('unsafe',now(),now(),'MOCK_ONLY','mock','{}','synthetic')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, cfg, testBackupKey(t), nil, filepath.Join(t.TempDir(), "must-not-exist")); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("unrelated row accepted: %v", err)
	}
}

func TestPGBackupRejectsMaliciousFailedManifestField(t *testing.T) {
	ctx := context.Background()
	sourceDSN, _, source, _ := backupTestDBs(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(source, cfg, nil)
	run, err := s.Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	compute := cfg.AnalysisSnapshot()
	compute.IngestionBackend = "file"
	computeHash, err := digest(compute)
	if err != nil {
		t.Fatal(err)
	}
	failed := failedPGManifest("999999999999", run.AsOf, time.Now().UTC().Add(-time.Second), computeHash, "STAGING_FAILED")
	failed.CaptureInputSHA256 = "owner-private-account-id"
	raw, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,failure_code,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) SELECT $1,$2,$3,$4,'FAILED',$5,requested_config_sha256,requested_config_bytes,compute_config_sha256,$6 FROM synthetic_workflow_attempts WHERE run_id=$7`, failed.RunID, failed.AsOf, failed.StartedAt, failed.CompletedAt, failed.FailureCode, raw, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, cfg, testBackupKey(t), nil, filepath.Join(t.TempDir(), "must-not-exist")); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("owner text in FAILED manifest accepted: %v", err)
	}
}

func TestPGBackupRestoresConfigHistoryAndFailedLatest(t *testing.T) {
	ctx := context.Background()
	sourceDSN, targetDSN, source, target := backupTestDBs(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	first, err := NewPG(source, cfg, nil).Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	changed := cfg
	changed.CommissionBPS++
	second, err := NewPG(source, changed, nil).Run(ctx, time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	compute := changed.AnalysisSnapshot()
	compute.IngestionBackend = "file"
	computeHash, err := digest(compute)
	if err != nil {
		t.Fatal(err)
	}
	failed := failedPGManifest("999999999999", second.AsOf, time.Now().UTC(), computeHash, "STAGING_FAILED")
	raw, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,failure_code,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) SELECT $1,$2,$3,$4,'FAILED',$5,requested_config_sha256,requested_config_bytes,compute_config_sha256,$6 FROM synthetic_workflow_attempts WHERE run_id=$7`, failed.RunID, failed.AsOf, failed.StartedAt, failed.CompletedAt, failed.FailureCode, raw, second.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1 WHERE singleton=true`, failed.RunID); err != nil {
		t.Fatal(err)
	}
	key := testBackupKey(t)
	path := filepath.Join(t.TempDir(), "history.backup.enc")
	m, err := ExportSyntheticDatabase(ctx, sourceDSN, changed, key, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Runs) != 2 || m.LatestRunID != failed.RunID || m.LastCompleteRunID != second.RunID {
		t.Fatalf("history proof mismatch: %+v", m)
	}
	if _, err := source.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1 WHERE singleton=true`, first.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, changed, key, nil, filepath.Join(t.TempDir(), "stale-latest.enc")); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("stale latest pointer accepted: %v", err)
	}
	if _, err := source.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1,last_complete_run_id=$2 WHERE singleton=true`, failed.RunID, first.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, changed, key, nil, filepath.Join(t.TempDir(), "stale-complete.enc")); !errors.Is(err, ErrBackupScope) {
		t.Fatalf("stale last-complete pointer accepted: %v", err)
	}
	if _, err := source.ExecContext(ctx, `UPDATE synthetic_workflow_head SET last_complete_run_id=$1 WHERE singleton=true`, second.RunID); err != nil {
		t.Fatal(err)
	}
	r, err := RestoreSyntheticDatabase(ctx, targetDSN, changed, key, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if r.RunCount != 2 || r.LastCompleteRunID != second.RunID {
		t.Fatalf("history restore mismatch: %+v", r)
	}
	restored := NewPG(target, changed, nil)
	status, err := restored.Status(ctx)
	if err != nil || status.Latest == nil || status.Latest.RunID != failed.RunID || status.LastComplete == nil || status.LastComplete.RunID != second.RunID {
		t.Fatalf("last-complete semantics lost: %+v %v", status, err)
	}
	if _, err := restored.ReplayRun(ctx, first.RunID, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.ReplayRun(ctx, second.RunID, changed); err != nil {
		t.Fatal(err)
	}
}

func TestPGLegacyV2BackupAndVaultLink(t *testing.T) {
	ctx := context.Background()
	sourceDSN, targetDSN, sourceDB, targetDB := backupTestDBs(t)
	statePath, m := frozenRun(t)
	archived, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	m = installLegacyArchive(t, statePath, m, exactLegacyPackage(t, archived.Package))
	manifestBytes, err := os.ReadFile(archivePath(statePath, m.RunID))
	if err != nil {
		t.Fatal(err)
	}
	packageBytes, err := os.ReadFile(packagePath(statePath, m.RunID))
	if err != nil {
		t.Fatal(err)
	}
	captureBytes, err := os.ReadFile(bundlePath(statePath, m.RunID))
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	requested, err := json.Marshal(cfg.AnalysisSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) VALUES ($1,$2,$3,$4,'COMPLETE_SYNTHETIC',$5,$6,$7,$8)`, m.RunID, m.AsOf, m.StartedAt, m.CompletedAt, fileHash(requested), requested, m.ConfigSHA256, manifestBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.ExecContext(ctx, `INSERT INTO synthetic_workflow_archives (run_id,manifest_bytes,package_bytes,capture_bytes,manifest_sha256,package_sha256,capture_sha256,is_synthetic) VALUES ($1,$2,$3,$4,$5,$6,$7,true)`, m.RunID, manifestBytes, packageBytes, captureBytes, fileHash(manifestBytes), fileHash(packageBytes), fileHash(captureBytes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1,last_complete_run_id=$1 WHERE singleton=true`, m.RunID); err != nil {
		t.Fatal(err)
	}
	legacyFailed := failedPGManifest("888888888888", m.AsOf, time.Now().UTC(), m.ConfigSHA256, "STAGING_FAILED")
	legacyFailed.Version = LegacyVersion
	failedRaw, err := json.Marshal(legacyFailed)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,failure_code,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) SELECT $1,$2,$3,$4,'FAILED',$5,requested_config_sha256,requested_config_bytes,compute_config_sha256,$6 FROM synthetic_workflow_attempts WHERE run_id=$7`, legacyFailed.RunID, legacyFailed.AsOf, legacyFailed.StartedAt, legacyFailed.CompletedAt, legacyFailed.FailureCode, failedRaw, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1 WHERE singleton=true`, legacyFailed.RunID); err != nil {
		t.Fatal(err)
	}
	source := NewPG(sourceDB, cfg, nil)
	vaultKey := testBackupKey(t)
	vault, err := source.CreateSyntheticVault(ctx, m.RunID, vaultKey)
	if err != nil {
		t.Fatal(err)
	}
	backupKey := testBackupKey(t)
	path := filepath.Join(t.TempDir(), "legacy-v2.backup.enc")
	if _, err := ExportSyntheticDatabase(ctx, sourceDSN, cfg, backupKey, vaultKey, path); err != nil {
		t.Fatal(err)
	}
	result, err := RestoreSyntheticDatabase(ctx, targetDSN, cfg, backupKey, vaultKey, path)
	if err != nil {
		t.Fatal(err)
	}
	if result.RunCount != 1 || result.VaultCount != 1 {
		t.Fatalf("legacy restore summary: %+v", result)
	}
	target := NewPG(targetDB, cfg, nil)
	if _, err := target.ReplayRun(ctx, m.RunID, cfg); err != nil {
		t.Fatal(err)
	}
	meta, err := target.VaultStatus(ctx, vault.Header.ArtifactID)
	if err != nil || meta.Header.ParentPackageSHA256 != m.RunPackageSHA256 || meta.Header.ParentResultSHA256 != m.ResultSHA256 {
		t.Fatalf("legacy vault linkage: %+v %v", meta, err)
	}
	if _, err := target.PreviewSyntheticVault(ctx, vault.Header.ArtifactID, vaultKey); err != nil {
		t.Fatal(err)
	}
}
