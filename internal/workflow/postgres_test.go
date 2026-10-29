package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/sigaziev/bond-screener/migrations"
)

func workflowTestDB(t *testing.T) *sql.DB {
	t.Helper()
	base := os.Getenv("BOND_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set BOND_TEST_DATABASE_URL for native PostgreSQL integration")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("m7c_workflow_%d", time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE SCHEMA ` + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + name + ` CASCADE`); _ = admin.Close() })
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrations.Ensure(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPGSyntheticRunReadbackFailureAndReplay(t *testing.T) {
	ctx := context.Background()
	db := workflowTestDB(t)
	db.SetMaxOpenConns(1) // A held advisory-lock session cannot borrow another connection.
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(db, cfg, nil)
	asOf := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	m, err := s.Run(ctx, asOf)
	if err != nil {
		t.Fatalf("run: %v, %+v", err, m)
	}
	if m.State != "COMPLETE_SYNTHETIC" || len(m.Stages) != 6 || m.RecommendationsAllowed || m.OrdersAllowed {
		t.Fatalf("unsafe manifest: %+v", m)
	}
	var storedManifest, storedPackage, storedCapture, requestedConfig []byte
	if err := db.QueryRowContext(ctx, `SELECT r.manifest_bytes,r.package_bytes,r.capture_bytes,a.requested_config_bytes FROM synthetic_workflow_archives r JOIN synthetic_workflow_attempts a USING(run_id) WHERE r.run_id=$1`, m.RunID).Scan(&storedManifest, &storedPackage, &storedCapture, &requestedConfig); err != nil {
		t.Fatal(err)
	}
	for _, blob := range [][]byte{storedManifest, storedPackage, storedCapture, requestedConfig} {
		for _, marker := range reportInputMarkers() {
			if bytes.Contains(blob, marker) {
				t.Fatal("raw report input in PostgreSQL v3 run archive")
			}
		}
	}
	archived, err := s.LoadRun(ctx, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if archived.StorageBackend != "postgres" || archived.ComputeBackend != "file-synthetic-staging" || archived.RequestedConfigSHA256 == "" || archived.Manifest.ResultSHA256 != m.ResultSHA256 {
		t.Fatalf("backend/readback mismatch: %+v", archived)
	}
	if _, err := s.ReplayRun(ctx, m.RunID, cfg); err != nil {
		t.Fatalf("replay: %v", err)
	}
	failed, err := s.Run(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err == nil || failed.State != "FAILED" {
		t.Fatalf("expected failure: %+v, %v", failed, err)
	}
	status, err := s.Status(ctx)
	if err != nil || status.Latest == nil || status.Latest.State != "FAILED" || status.LastComplete == nil || status.LastComplete.RunID != m.RunID {
		t.Fatalf("last completion displaced: %+v, %v", status, err)
	}
	var portfolio any
	if _, err := s.PinnedStage(ctx, m.RunID, "PORTFOLIO", &portfolio); err != nil {
		t.Fatalf("pinned portfolio: %v", err)
	}
}

func TestPGSyntheticCrossSessionLockAndTamper(t *testing.T) {
	ctx := context.Background()
	db := workflowTestDB(t)
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	s := NewPG(db, cfg, nil)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	lockKey, err := workflowLockKey(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("overlapping run accepted")
	}
	_, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, lockKey)
	_ = conn.Close()
	m, err := s.Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE synthetic_workflow_archives SET capture_bytes='tampered' WHERE run_id=$1`, m.RunID); err == nil {
		t.Fatal("archive mutation accepted")
	}
	if _, err := db.ExecContext(ctx, `UPDATE synthetic_workflow_attempts SET state='FAILED' WHERE run_id=$1`, m.RunID); err == nil {
		t.Fatal("terminal attempt mutation accepted")
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE synthetic_workflow_archives DISABLE TRIGGER synthetic_workflow_archives_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE synthetic_workflow_archives SET capture_bytes='tampered' WHERE run_id=$1`, m.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE synthetic_workflow_archives ENABLE TRIGGER synthetic_workflow_archives_append_only`); err != nil {
		t.Fatal(err)
	}
	status, err := s.Status(ctx)
	if err != nil || status.Latest == nil || status.Latest.RunID != m.RunID || status.Latest.State != "CORRUPT_BUNDLE" || status.LastComplete != nil || status.IntegrityFailure == "" {
		t.Fatalf("tampered run presented as complete: %+v, %v", status, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE bond_migration_integrity SET sha256=repeat('0',64) WHERE version=7`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadRun(ctx, m.RunID); err == nil {
		t.Fatal("migration drift accepted on readback")
	}
}

func TestPGIndependentSchemaDoesNotContend(t *testing.T) {
	ctx := context.Background()
	first := workflowTestDB(t)
	second := workflowTestDB(t)
	conn, err := first.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key, err := workflowLockKey(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
		_ = conn.Close()
	}()
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	if m, err := NewPG(second, cfg, nil).Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)); err != nil || m.State != "COMPLETE_SYNTHETIC" {
		t.Fatalf("independent schema contended: %+v, %v", m, err)
	}
}

func TestPGSyntheticMissingHeadFailsBeforeComputation(t *testing.T) {
	ctx := context.Background()
	db := workflowTestDB(t)
	if _, err := db.ExecContext(ctx, `DELETE FROM synthetic_workflow_head WHERE singleton=true`); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.IngestionBackend = "postgres"
	if _, err := NewPG(db, cfg, nil).Run(ctx, time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("missing publication head accepted")
	}
	var attempts int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM synthetic_workflow_attempts`).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 {
		t.Fatalf("orphan attempt published: %d", attempts)
	}
}
