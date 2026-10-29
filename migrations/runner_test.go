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
