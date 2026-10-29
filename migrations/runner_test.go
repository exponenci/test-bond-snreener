package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func isolatedDB(t *testing.T) *sql.DB {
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
	name := fmt.Sprintf("m7c_migration_%d", time.Now().UnixNano())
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
	return db
}

func TestNativeMigrationIntegrity(t *testing.T) {
	ctx := context.Background()
	db := isolatedDB(t)
	if err := Ensure(ctx, db); err != nil {
		t.Fatalf("fresh apply: %v", err)
	}
	if err := Ensure(ctx, db); err != nil {
		t.Fatalf("idempotent apply: %v", err)
	}
	if err := Verify(ctx, db); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if _, err := db.Exec(`UPDATE bond_migration_integrity SET sha256=$1 WHERE version=7`, strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if err := Verify(ctx, db); err == nil {
		t.Fatal("changed migration hash accepted")
	}
}

func TestNativeMigrationRejectsShapeDriftAndLegacy(t *testing.T) {
	ctx := context.Background()
	db := isolatedDB(t)
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version bigint PRIMARY KEY); INSERT INTO schema_migrations VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(ctx, db); err == nil {
		t.Fatal("untracked legacy schema accepted")
	}
	if _, err := db.Exec(`DROP TABLE schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TRIGGER synthetic_workflow_archives_append_only ON synthetic_workflow_archives`); err != nil {
		t.Fatal(err)
	}
	if err := Verify(ctx, db); err == nil {
		t.Fatal("schema trigger drift accepted")
	}
}

func attestedV7(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	files, err := ordered()
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, file := range files[:7] {
		body, err := unwrapped(file.body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, body); err != nil {
			t.Fatalf("v7 %s: %v", file.name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE bond_migration_integrity (version bigint PRIMARY KEY REFERENCES schema_migrations(version), sha256 char(64) NOT NULL); CREATE TABLE bond_schema_integrity (singleton boolean PRIMARY KEY CHECK (singleton), sha256 char(64) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, file := range files[:7] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO bond_migration_integrity VALUES ($1,$2)`, file.version, file.hash); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := catalogHash(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO bond_schema_integrity VALUES (true,$1)`, hash); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifiedV7UpgradePreservesArchive(t *testing.T) {
	ctx := context.Background()
	db := isolatedDB(t)
	attestedV7(t, db)
	if _, err := db.ExecContext(ctx, `INSERT INTO synthetic_workflow_attempts (run_id,as_of,started_at,completed_at,state,requested_config_sha256,requested_config_bytes,compute_config_sha256,manifest_json) VALUES ('777',now(),now(),now(),'COMPLETE_SYNTHETIC',$1,'synthetic',$1,'synthetic')`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO synthetic_workflow_archives (run_id,manifest_bytes,package_bytes,capture_bytes,manifest_sha256,package_sha256,capture_sha256,is_synthetic) VALUES ('777','manifest','package','capture',$1,$1,$1,true)`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(ctx, db); err != nil {
		t.Fatalf("verified upgrade: %v", err)
	}
	if err := Verify(ctx, db); err != nil {
		t.Fatalf("v8 verify: %v", err)
	}
	var kept string
	if err := db.QueryRowContext(ctx, `SELECT convert_from(manifest_bytes,'UTF8') FROM synthetic_workflow_archives WHERE run_id='777'`).Scan(&kept); err != nil || kept != "manifest" {
		t.Fatalf("old archive changed: %q, %v", kept, err)
	}
	if err := Ensure(ctx, db); err != nil {
		t.Fatalf("idempotent v8: %v", err)
	}
}

func TestV7DriftCannotUpgrade(t *testing.T) {
	ctx := context.Background()
	db := isolatedDB(t)
	attestedV7(t, db)
	if _, err := db.ExecContext(ctx, `DROP TRIGGER synthetic_workflow_archives_append_only ON synthetic_workflow_archives`); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(ctx, db); err == nil {
		t.Fatal("drifted v7 upgraded")
	}
	var v8 int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version=8`).Scan(&v8); err != nil || v8 != 0 {
		t.Fatalf("partial upgrade: %d, %v", v8, err)
	}
}
