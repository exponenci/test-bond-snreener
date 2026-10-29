package workflow

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func randomVaultKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func vaultRun(t *testing.T, s *PGService) Manifest {
	t.Helper()
	m, err := s.Run(context.Background(), time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSyntheticVaultEncryptPreviewAndFailClosed(t *testing.T) {
	ctx := context.Background()
	db := workflowTestDB(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(db, cfg, nil)
	m := vaultRun(t, s)
	key := randomVaultKey(t)
	meta, err := s.CreateSyntheticVault(ctx, m.RunID, key)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Header.HistoricalRunInput || meta.DecisionReady || meta.Header.ParentResultSHA256 != m.ResultSHA256 || meta.Header.ArchivedAt.Before(m.CompletedAt) {
		t.Fatalf("unsafe vault metadata: %+v", meta)
	}
	if meta.Header.ArchivedAt.Nanosecond()%1000 != 0 {
		t.Fatal("archive timestamp exceeds PostgreSQL microsecond precision")
	}
	var header, sealed []byte
	if err := db.QueryRowContext(ctx, `SELECT header_bytes,sealed_bytes FROM synthetic_report_vault WHERE artifact_id=$1`, meta.Header.ArtifactID).Scan(&header, &sealed); err != nil {
		t.Fatal(err)
	}
	for _, blob := range [][]byte{header, sealed} {
		if bytes.Contains(blob, []byte("synthetic-account-a")) || bytes.Contains(blob, []byte("report-deposit-a")) {
			t.Fatal("plaintext report persisted")
		}
	}
	status, err := s.VaultStatus(ctx, meta.Header.ArtifactID)
	if err != nil || status.State != "SEALED_METADATA_VERIFIED_CONTENT_UNOPENED" {
		t.Fatalf("status: %+v, %v", status, err)
	}
	preview, err := s.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, key)
	if err != nil || preview.DecisionReady || preview.Reconciled || preview.IncidentCount == 0 || preview.Metadata.Header.HistoricalRunInput || preview.HistoricalReplay {
		t.Fatalf("unsafe preview: %+v, %v", preview, err)
	}
	wrong := randomVaultKey(t)
	if _, err := s.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, wrong); err == nil {
		t.Fatal("wrong key decrypted")
	}
	if _, err := s.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, []byte("short")); err == nil {
		t.Fatal("short key decrypted")
	}
	if _, err := s.CreateSyntheticVault(ctx, m.RunID, key); err == nil {
		t.Fatal("duplicate vault overwritten")
	}
	if _, err := db.ExecContext(ctx, `UPDATE synthetic_report_vault SET sealed_bytes='bad' WHERE artifact_id=$1`, meta.Header.ArtifactID); err == nil {
		t.Fatal("vault row mutated")
	}
	archived, err := s.LoadRun(ctx, m.RunID)
	if err != nil || archived.Manifest.ResultSHA256 != m.ResultSHA256 || archived.Package.Report != syntheticReportDescriptor() {
		t.Fatalf("parent run changed: %v", err)
	}
}

func TestSyntheticVaultEncryptedExportAndRestore(t *testing.T) {
	ctx := context.Background()
	sourceDB := workflowTestDB(t)
	targetDB := workflowTestDB(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	source := NewPG(sourceDB, cfg, nil)
	target := NewPG(targetDB, cfg, nil)
	m := vaultRun(t, source)
	key := randomVaultKey(t)
	meta, err := source.CreateSyntheticVault(ctx, m.RunID, key)
	if err != nil {
		t.Fatal(err)
	}
	exported, err := source.ExportEncryptedVault(ctx, meta.Header.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(exported, []byte("synthetic-account-a")) || bytes.Contains(exported, []byte("report-deposit-a")) {
		t.Fatal("plaintext in encrypted export")
	}
	if _, err := source.RestoreSyntheticVault(ctx, exported, key); err == nil {
		t.Fatal("same-schema restore overwrote create-only row")
	}
	copyVaultParent(t, source, target, m.RunID)
	if _, err := target.RestoreSyntheticVault(ctx, exported, randomVaultKey(t)); err == nil {
		t.Fatal("wrong-key restore accepted")
	}
	var rows int
	if err := targetDB.QueryRowContext(ctx, `SELECT count(*) FROM synthetic_report_vault`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("failed restore partially wrote: %d, %v", rows, err)
	}
	restored, err := target.RestoreSyntheticVault(ctx, exported, key)
	if err != nil || restored.HeaderSHA256 != meta.HeaderSHA256 || restored.SealedSHA256 != meta.SealedSHA256 {
		t.Fatalf("restore: %+v, %v", restored, err)
	}
	if _, err := target.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, key); err != nil {
		t.Fatalf("restored preview: %v", err)
	}
	var envelope vaultExport
	if err := json.Unmarshal(exported, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope.Version = 0
	stale, _ := json.Marshal(envelope)
	if _, err := target.RestoreSyntheticVault(ctx, stale, key); err == nil {
		t.Fatal("rolled-back export version accepted")
	}
	envelope.Version = vaultVersion
	envelope.SealedVault.Sealed[14] ^= 1
	envelope.SealedVault.SealedSHA256 = fileHash(envelope.SealedVault.Sealed)
	tampered, _ := json.Marshal(envelope)
	if _, err := target.RestoreSyntheticVault(ctx, tampered, key); err == nil {
		t.Fatal("GCM tag tamper accepted")
	}
	if _, err := target.RestoreSyntheticVault(ctx, make([]byte, 100001), key); err == nil {
		t.Fatal("oversize export accepted")
	}
}

func TestLegacyV2ParentVaultStillPreviewsAndRestores(t *testing.T) {
	ctx := context.Background()
	sourceDB := workflowTestDB(t)
	targetDB := workflowTestDB(t)
	statePath, m := frozenRun(t)
	a, err := LoadRun(statePath, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	m = installLegacyArchive(t, statePath, m, exactLegacyPackage(t, a.Package))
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
	requestedBytes, err := json.Marshal(cfg.AnalysisSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) VALUES ($1,$2,$3,$4,'COMPLETE_SYNTHETIC',$5,$6,$7,$8)`, m.RunID, m.AsOf, m.StartedAt, m.CompletedAt, fileHash(requestedBytes), requestedBytes, m.ConfigSHA256, manifestBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.ExecContext(ctx, `INSERT INTO synthetic_workflow_archives (run_id,manifest_bytes,package_bytes,capture_bytes,manifest_sha256,package_sha256,capture_sha256,is_synthetic) VALUES ($1,$2,$3,$4,$5,$6,$7,true)`, m.RunID, manifestBytes, packageBytes, captureBytes, fileHash(manifestBytes), fileHash(packageBytes), fileHash(captureBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1,last_complete_run_id=$1 WHERE singleton=true`, m.RunID); err != nil {
		t.Fatal(err)
	}
	source := NewPG(sourceDB, cfg, nil)
	parent, err := source.LoadRun(ctx, m.RunID)
	if err != nil || parent.Manifest.ResultSHA256 != m.ResultSHA256 || parent.Package.Report != syntheticReportDescriptor() {
		t.Fatalf("legacy parent readback: %v", err)
	}
	readback, err := json.Marshal(parent)
	if err != nil || bytes.Contains(readback, []byte("statement_csv")) || bytes.Contains(readback, []byte(syntheticStatementCSV)) {
		t.Fatalf("legacy PostgreSQL readback leaked report input: %v", err)
	}
	if _, err := source.ReplayRun(ctx, m.RunID, cfg); err != nil {
		t.Fatalf("legacy PostgreSQL replay: %v", err)
	}
	key := randomVaultKey(t)
	meta, err := source.CreateSyntheticVault(ctx, m.RunID, key)
	if err != nil || meta.Header.ParentPackageSHA256 != m.RunPackageSHA256 || meta.Header.ParentResultSHA256 != m.ResultSHA256 {
		t.Fatalf("legacy vault parent linkage: %+v %v", meta, err)
	}
	if _, err := source.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, key); err != nil {
		t.Fatal(err)
	}
	if status, err := source.VaultStatus(ctx, meta.Header.ArtifactID); err != nil || status.State != "SEALED_METADATA_VERIFIED_CONTENT_UNOPENED" {
		t.Fatalf("legacy vault status: %+v %v", status, err)
	}
	exported, err := source.ExportEncryptedVault(ctx, meta.Header.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	target := NewPG(targetDB, cfg, nil)
	copyVaultParent(t, source, target, m.RunID)
	if _, err := target.RestoreSyntheticVault(ctx, exported, key); err != nil {
		t.Fatal(err)
	}
	if _, err := target.PreviewSyntheticVault(ctx, meta.Header.ArtifactID, key); err != nil {
		t.Fatal(err)
	}
}

func TestSyntheticVaultSwapFailsAuthentication(t *testing.T) {
	ctx := context.Background()
	db := workflowTestDB(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(db, cfg, nil)
	key := randomVaultKey(t)
	a := vaultRun(t, s)
	b := vaultRun(t, s)
	first, err := s.CreateSyntheticVault(ctx, a.RunID, key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateSyntheticVault(ctx, b.RunID, key)
	if err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	var hash string
	if err := db.QueryRowContext(ctx, `SELECT sealed_bytes,sealed_sha256 FROM synthetic_report_vault WHERE artifact_id=$1`, second.Header.ArtifactID).Scan(&sealed, &hash); err != nil {
		t.Fatal(err)
	}
	var firstSealed []byte
	if err := db.QueryRowContext(ctx, `SELECT sealed_bytes FROM synthetic_report_vault WHERE artifact_id=$1`, first.Header.ArtifactID).Scan(&firstSealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(firstSealed[:12], sealed[:12]) || bytes.Equal(firstSealed, sealed) {
		t.Fatal("separate artifacts reused a GCM nonce or ciphertext")
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE synthetic_report_vault DISABLE TRIGGER synthetic_report_vault_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE synthetic_report_vault SET sealed_bytes=$2,sealed_sha256=$3 WHERE artifact_id=$1`, first.Header.ArtifactID, sealed, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE synthetic_report_vault ENABLE TRIGGER synthetic_report_vault_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewSyntheticVault(ctx, first.Header.ArtifactID, key); err == nil || !strings.Contains(err.Error(), "AUTHENTICATION") {
		t.Fatalf("record swap accepted: %v", err)
	}
}

func copyVaultParent(t *testing.T, source, target *PGService, runID string) {
	t.Helper()
	ctx := context.Background()
	var asOf, started, completed time.Time
	var requested, manifest []byte
	var requestedHash, computeHash string
	if err := source.DB.QueryRowContext(ctx, `SELECT as_of,started_at,completed_at,requested_config_bytes,manifest_json,requested_config_sha256,compute_config_sha256 FROM synthetic_workflow_attempts WHERE run_id=$1`, runID).Scan(&asOf, &started, &completed, &requested, &manifest, &requestedHash, &computeHash); err != nil {
		t.Fatal(err)
	}
	if _, err := target.DB.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) VALUES ($1,$2,$3,$4,'COMPLETE_SYNTHETIC',$5,$6,$7,$8)`, runID, asOf, started, completed, requestedHash, requested, computeHash, manifest); err != nil {
		t.Fatal(err)
	}
	blobs, err := source.archiveBytes(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.DB.ExecContext(ctx, `INSERT INTO synthetic_workflow_archives (run_id,manifest_bytes,package_bytes,capture_bytes,manifest_sha256,package_sha256,capture_sha256,is_synthetic) VALUES ($1,$2,$3,$4,$5,$6,$7,true)`, runID, blobs.manifest, blobs.pkg, blobs.capture, blobs.manifestHash, blobs.pkgHash, blobs.captureHash); err != nil {
		t.Fatal(err)
	}
	if _, err := target.DB.ExecContext(ctx, `UPDATE synthetic_workflow_head SET latest_run_id=$1,last_complete_run_id=$1 WHERE singleton=true`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := target.LoadRun(ctx, runID); err != nil {
		t.Fatalf("parent restore invalid: %v", err)
	}
}
