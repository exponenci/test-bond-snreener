// Package migrations applies and verifies the ordered PostgreSQL schema.
package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

//go:embed *.up.sql
var scripts embed.FS

const currentVersion = 8

type migration struct {
	version int
	name    string
	body    string
	hash    string
}

func ordered() ([]migration, error) {
	names, err := fs.Glob(scripts, "*.up.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	if len(names) != currentVersion {
		return nil, errors.New("migration source count changed")
	}
	out := make([]migration, 0, len(names))
	for i, name := range names {
		if !strings.HasPrefix(name, fmt.Sprintf("%04d_", i+1)) {
			return nil, errors.New("migration source order changed")
		}
		body, err := scripts.ReadFile(name)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(body)
		out = append(out, migration{i + 1, name, string(body), hex.EncodeToString(sum[:])})
	}
	return out, nil
}

func unwrapped(body string) (string, error) {
	s := strings.TrimSpace(body)
	if !strings.HasPrefix(s, "BEGIN;") || !strings.HasSuffix(s, "COMMIT;") {
		return "", errors.New("migration transaction envelope changed")
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "BEGIN;"), "COMMIT;")), nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var catalogQueries = []string{
	`SELECT c.relkind::text || '|' || c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND c.relkind IN ('r','p','v','m','S') ORDER BY 1`,
	`SELECT c.relname || '|' || a.attnum || '|' || a.attname || '|' || format_type(a.atttypid,a.atttypmod) || '|' || a.attnotnull || '|' || COALESCE(pg_get_expr(d.adbin,d.adrelid),'') FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace LEFT JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum WHERE n.nspname=current_schema() AND a.attnum>0 AND NOT a.attisdropped ORDER BY 1`,
	`SELECT c.conname || '|' || pg_get_constraintdef(c.oid) FROM pg_constraint c JOIN pg_namespace n ON n.oid=c.connamespace WHERE n.nspname=current_schema() ORDER BY 1`,
	`SELECT pg_get_indexdef(i.indexrelid) FROM pg_index i JOIN pg_class c ON c.oid=i.indrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() ORDER BY 1`,
	`SELECT t.tgenabled::text || '|' || pg_get_triggerdef(t.oid) FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND NOT t.tgisinternal ORDER BY 1`,
	`SELECT pg_get_functiondef(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname=current_schema() ORDER BY 1`,
}

func catalogHash(ctx context.Context, q queryer) (string, error) {
	h := sha256.New()
	for _, query := range catalogQueries {
		rows, err := q.QueryContext(ctx, query)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				rows.Close()
				return "", err
			}
			_, _ = h.Write([]byte(value))
			_, _ = h.Write([]byte{0})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return "", err
		}
		_, _ = h.Write([]byte{255})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Ensure initializes only a wholly empty schema. Existing untracked schemas fail closed.
func Ensure(ctx context.Context, db *sql.DB) error {
	files, err := ordered()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7167, 20271029)`); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema()) +
		(SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname=current_schema()) +
		(SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname=current_schema() AND t.typtype IN ('e','d'))`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		if err := verify(ctx, tx, files); err == nil {
			return tx.Commit()
		}
		// Only a fully attested v7 schema may move to v8; no retroactive stamping.
		if err := verify(ctx, tx, files[:7]); err != nil {
			return err
		}
		body, err := unwrapped(files[7].body)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, body); err != nil {
			return fmt.Errorf("apply %s: %w", files[7].name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO bond_migration_integrity (version,sha256) VALUES ($1,$2)`, files[7].version, files[7].hash); err != nil {
			return err
		}
		fingerprint, err := catalogHash(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE bond_schema_integrity SET sha256=$1 WHERE singleton=true`, fingerprint); err != nil {
			return err
		}
		return tx.Commit()
	}
	for _, file := range files {
		body, err := unwrapped(file.body)
		if err != nil {
			return fmt.Errorf("%s: %w", file.name, err)
		}
		if _, err := tx.ExecContext(ctx, body); err != nil {
			return fmt.Errorf("apply %s: %w", file.name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE bond_migration_integrity (version bigint PRIMARY KEY REFERENCES schema_migrations(version), sha256 char(64) NOT NULL); CREATE TABLE bond_schema_integrity (singleton boolean PRIMARY KEY CHECK (singleton), sha256 char(64) NOT NULL)`); err != nil {
		return err
	}
	for _, file := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO bond_migration_integrity (version, sha256) VALUES ($1,$2)`, file.version, file.hash); err != nil {
			return err
		}
	}
	fingerprint, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO bond_schema_integrity (singleton, sha256) VALUES (true,$1)`, fingerprint); err != nil {
		return err
	}
	return tx.Commit()
}

// Verify checks the exact migration bytes and the applied schema shape before access.
func Verify(ctx context.Context, db *sql.DB) error {
	files, err := ordered()
	if err != nil {
		return err
	}
	return verify(ctx, db, files)
}

// VerifyConn keeps verification on an already reserved session connection.
func VerifyConn(ctx context.Context, conn *sql.Conn) error {
	files, err := ordered()
	if err != nil {
		return err
	}
	return verify(ctx, conn, files)
}

func verify(ctx context.Context, q queryer, files []migration) error {
	rows, err := q.QueryContext(ctx, `SELECT m.version, i.sha256 FROM schema_migrations m LEFT JOIN bond_migration_integrity i ON i.version=m.version ORDER BY m.version`)
	if err != nil {
		return fmt.Errorf("UNVERIFIED_LEGACY_SCHEMA: %w", err)
	}
	defer rows.Close()
	index := 0
	for rows.Next() {
		var version int
		var hash sql.NullString
		if err := rows.Scan(&version, &hash); err != nil {
			return err
		}
		if index >= len(files) || version != files[index].version || !hash.Valid || strings.TrimSpace(hash.String) != files[index].hash {
			return errors.New("MIGRATION_VERSION_OR_CHECKSUM_DRIFT")
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if index != len(files) {
		return errors.New("MIGRATION_VERSION_OR_CHECKSUM_DRIFT")
	}
	var expected string
	if err := q.QueryRowContext(ctx, `SELECT sha256 FROM bond_schema_integrity WHERE singleton=true`).Scan(&expected); err != nil {
		return fmt.Errorf("SCHEMA_ATTESTATION_UNAVAILABLE: %w", err)
	}
	actual, err := catalogHash(ctx, q)
	if err != nil {
		return err
	}
	if strings.TrimSpace(expected) != actual {
		return errors.New("SCHEMA_SHAPE_DRIFT")
	}
	return nil
}
