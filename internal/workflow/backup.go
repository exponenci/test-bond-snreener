package workflow

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/ingest"
	"github.com/sigaziev/bond-screener/migrations"
)

const (
	backupVersion        = 1
	backupMagic          = "BOND-M7F-ENCRYPTED-1\n"
	maxDumpBytes         = 64 << 20
	maxPersistedBytes    = 48 << 20
	maxBackupHeaderBytes = 1 << 20
)

var (
	ErrBackupScope   = errors.New("SYNTHETIC_BACKUP_SCOPE_UNSAFE")
	ErrBackupInvalid = errors.New("SYNTHETIC_BACKUP_INVALID")
	ErrBackupProcess = errors.New("SYNTHETIC_BACKUP_PROCESS_FAILED")
	ErrBackupTarget  = errors.New("SYNTHETIC_BACKUP_TARGET_NOT_FRESH")
)

// BackupManifest contains only synthetic run references and hashes. It is
// authenticated with the encrypted dump, not a production rollback anchor.
type BackupManifest struct {
	Version              int                `json:"version"`
	Algorithm            string             `json:"algorithm"`
	CreatedAt            time.Time          `json:"created_at"`
	ServerVersionNum     int                `json:"server_version_num"`
	SchemaSHA256         string             `json:"schema_sha256"`
	SourceIdentitySHA256 string             `json:"source_identity_sha256"`
	DumpSHA256           string             `json:"dump_sha256"`
	DumpBytes            int                `json:"dump_bytes"`
	LatestRunID          string             `json:"latest_run_id"`
	LastCompleteRunID    string             `json:"last_complete_run_id"`
	Runs                 []BackupRunProof   `json:"runs"`
	Vaults               []BackupVaultProof `json:"vaults"`
}

type BackupRunProof struct {
	RunID         string `json:"run_id"`
	ResultSHA256  string `json:"result_sha256"`
	PackageSHA256 string `json:"package_sha256"`
	CaptureSHA256 string `json:"capture_sha256"`
}

type BackupVaultProof struct {
	ArtifactID   string `json:"artifact_id"`
	ParentRunID  string `json:"parent_run_id"`
	HeaderSHA256 string `json:"header_sha256"`
	SealedSHA256 string `json:"sealed_sha256"`
}

type BackupDrillResult struct {
	State             string `json:"state"`
	RunCount          int    `json:"run_count"`
	VaultCount        int    `json:"vault_count"`
	LastCompleteRunID string `json:"last_complete_run_id"`
	DecisionReady     bool   `json:"decision_ready"`
}

type backupConn struct{ host, port, database, user, password string }

func parseBackupConn(dsn string) (backupConn, error) {
	u, err := url.Parse(dsn)
	if err != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.RawQuery != "sslmode=disable" || u.Fragment != "" {
		return backupConn{}, ErrBackupScope
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	port, portErr := strconv.Atoi(u.Port())
	if ip == nil || !ip.IsLoopback() || portErr != nil || port < 1 || port > 65535 {
		return backupConn{}, ErrBackupScope
	}
	db := strings.TrimPrefix(u.EscapedPath(), "/")
	username, password := "", ""
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
	} else {
		current, userErr := user.Current()
		if userErr != nil {
			return backupConn{}, ErrBackupScope
		}
		username = current.Username
	}
	if db == "" || strings.Contains(db, "/") || !safeBackupName(db) || !safeBackupName(username) {
		return backupConn{}, ErrBackupScope
	}
	return backupConn{host: host, port: u.Port(), database: db, user: username, password: password}, nil
}

func safeBackupName(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_') {
			return false
		}
	}
	return true
}

func (c backupConn) env() []string {
	return []string{
		"PGHOST=" + c.host, "PGPORT=" + c.port, "PGDATABASE=" + c.database,
		"PGUSER=" + c.user, "PGPASSWORD=" + c.password, "PGSSLMODE=disable",
		"PGCONNECT_TIMEOUT=5", "PGPASSFILE=/dev/null", "PGSERVICEFILE=/dev/null",
		"PGAPPNAME=bond-m7f-synthetic-drill", "LANG=C", "LC_ALL=C",
	}
}

func (c backupConn) identity() string {
	return fileHash([]byte(c.host + "|" + c.port + "|" + c.database))
}

func openBackupDB(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, ErrBackupProcess
	}
	db.SetMaxOpenConns(2)
	return db, nil
}

func backupVersionAndSchema(ctx context.Context, db *sql.DB) (int, string, error) {
	var version int
	var schema string
	if err := db.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int, current_schema()`).Scan(&version, &schema); err != nil || schema != "public" {
		return 0, "", ErrBackupScope
	}
	return version, schema, nil
}

func databaseExtras(ctx context.Context, db *sql.DB) (int, error) {
	var extras int
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pg_namespace WHERE nspname NOT IN ('public','pg_catalog','information_schema') AND nspname NOT LIKE 'pg_toast%' AND nspname NOT LIKE 'pg_temp%')+
		(SELECT count(*) FROM pg_extension WHERE extname <> 'plpgsql')+
		(SELECT count(*) FROM pg_largeobject_metadata)+
		(SELECT count(*) FROM pg_foreign_server)+
		(SELECT count(*) FROM pg_user_mapping)+
		(SELECT count(*) FROM pg_publication)+
		(SELECT count(*) FROM pg_subscription)+
		(SELECT count(*) FROM pg_event_trigger)+
		(SELECT count(*) FROM pg_policy)+
		(SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname='public' AND (t.typtype IN ('e','d','r') OR (t.typtype='b' AND t.typcategory<>'A' AND t.typrelid=0)))+
		(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='c')+
		(SELECT count(*) FROM pg_collation c JOIN pg_namespace n ON n.oid=c.collnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_operator o JOIN pg_namespace n ON n.oid=o.oprnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_conversion c JOIN pg_namespace n ON n.oid=c.connamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_ts_config c JOIN pg_namespace n ON n.oid=c.cfgnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_ts_dict d JOIN pg_namespace n ON n.oid=d.dictnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_ts_parser p JOIN pg_namespace n ON n.oid=p.prsnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_ts_template t JOIN pg_namespace n ON n.oid=t.tmplnamespace WHERE n.nspname='public')`).Scan(&extras)
	return extras, err
}

// sourceScope checks attested migrations and enumerated database objects.
// It assumes a trusted, dedicated synthetic source rather than arbitrary data.
func sourceScope(ctx context.Context, db *sql.DB) (int, string, error) {
	version, _, err := backupVersionAndSchema(ctx, db)
	if err != nil || migrations.Verify(ctx, db) != nil {
		return 0, "", ErrBackupScope
	}
	extras, err := databaseExtras(ctx, db)
	if err != nil || extras != 0 {
		return 0, "", ErrBackupScope
	}
	rows, err := db.QueryContext(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','p') AND c.relname NOT IN ('schema_migrations','bond_migration_integrity','bond_schema_integrity','synthetic_workflow_attempts','synthetic_workflow_archives','synthetic_workflow_head','synthetic_report_vault') ORDER BY c.relname`)
	if err != nil {
		return 0, "", ErrBackupScope
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil || !safeBackupName(name) {
			return 0, "", ErrBackupScope
		}
		var occupied bool
		if db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM public."`+name+`" LIMIT 1)`).Scan(&occupied) != nil || occupied {
			return 0, "", ErrBackupScope
		}
	}
	if rows.Err() != nil {
		return 0, "", ErrBackupScope
	}
	var schemaHash string
	if db.QueryRowContext(ctx, `SELECT sha256 FROM bond_schema_integrity WHERE singleton=true`).Scan(&schemaHash) != nil {
		return 0, "", ErrBackupScope
	}
	return version, strings.TrimSpace(schemaHash), nil
}

func freshTarget(ctx context.Context, db *sql.DB) (int, error) {
	version, _, err := backupVersionAndSchema(ctx, db)
	if err != nil {
		return 0, ErrBackupTarget
	}
	occupied, err := databaseExtras(ctx, db)
	if err != nil {
		return 0, ErrBackupTarget
	}
	var publicObjects int
	err = db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname='public')+
		(SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public')`).Scan(&publicObjects)
	occupied += publicObjects
	if err != nil || occupied != 0 {
		return 0, ErrBackupTarget
	}
	return version, nil
}

func backupProofs(ctx context.Context, db *sql.DB, cfg config.Config, vaultKey []byte) (BackupManifest, error) {
	if cfg.Mode != "mock" || cfg.AnalysisSnapshot().IngestionBackend != "postgres" {
		return BackupManifest{}, ErrBackupScope
	}
	if err := boundedBackupPayload(ctx, db, maxPersistedBytes); err != nil {
		return BackupManifest{}, err
	}
	if err := validateBackupAttempts(ctx, db); err != nil {
		return BackupManifest{}, err
	}
	var latest, last sql.NullString
	if db.QueryRowContext(ctx, `SELECT latest_run_id,last_complete_run_id FROM synthetic_workflow_head WHERE singleton=true`).Scan(&latest, &last) != nil || !latest.Valid || !last.Valid {
		return BackupManifest{}, ErrBackupScope
	}
	var newestAttempt, newestComplete string
	if db.QueryRowContext(ctx, `SELECT run_id FROM synthetic_workflow_attempts ORDER BY started_at DESC, run_id DESC LIMIT 1`).Scan(&newestAttempt) != nil ||
		db.QueryRowContext(ctx, `SELECT a.run_id FROM synthetic_workflow_archives a JOIN synthetic_workflow_attempts t USING (run_id) WHERE t.state='COMPLETE_SYNTHETIC' ORDER BY t.completed_at DESC, a.run_id DESC LIMIT 1`).Scan(&newestComplete) != nil ||
		latest.String != newestAttempt || last.String != newestComplete {
		return BackupManifest{}, ErrBackupScope
	}
	manifest := BackupManifest{LatestRunID: latest.String, LastCompleteRunID: last.String}
	rows, err := db.QueryContext(ctx, `SELECT run_id FROM synthetic_workflow_archives ORDER BY run_id`)
	if err != nil {
		return BackupManifest{}, ErrBackupScope
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			rows.Close()
			return BackupManifest{}, ErrBackupScope
		}
		ids = append(ids, id)
		if len(ids) > 2000 {
			rows.Close()
			return BackupManifest{}, ErrBackupScope
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(ids) == 0 {
		return BackupManifest{}, ErrBackupScope
	}
	verified := make(map[string]Manifest, len(ids))
	for _, id := range ids {
		b, err := (&PGService{DB: db}).archiveBytes(ctx, id)
		if err != nil {
			return BackupManifest{}, ErrBackupScope
		}
		archive, err := verifyPGBytesInMemory(ctx, b, id)
		if err != nil {
			return BackupManifest{}, err
		}
		m := archive.Manifest
		verified[id] = m
		manifest.Runs = append(manifest.Runs, BackupRunProof{m.RunID, m.ResultSHA256, m.RunPackageSHA256, m.CaptureBundleSHA256})
	}
	if _, ok := verified[last.String]; !ok {
		return BackupManifest{}, ErrBackupScope
	}
	var latestState string
	if db.QueryRowContext(ctx, `SELECT state FROM synthetic_workflow_attempts WHERE run_id=$1`, latest.String).Scan(&latestState) != nil || latestState != "FAILED" && latestState != "COMPLETE_SYNTHETIC" {
		return BackupManifest{}, ErrBackupScope
	}
	if latestState == "COMPLETE_SYNTHETIC" {
		if _, ok := verified[latest.String]; !ok {
			return BackupManifest{}, ErrBackupScope
		}
	}
	vaultRows, err := db.QueryContext(ctx, `SELECT artifact_id,parent_run_id,schema_version,key_id,header_bytes,header_sha256,sealed_bytes,sealed_sha256,archived_at,synthetic FROM synthetic_report_vault ORDER BY artifact_id`)
	if err != nil {
		return BackupManifest{}, ErrBackupScope
	}
	defer vaultRows.Close()
	for vaultRows.Next() {
		var id, parent, keyID string
		var version int
		var archivedAt time.Time
		var synthetic bool
		var value sealedVault
		if vaultRows.Scan(&id, &parent, &version, &keyID, &value.Header, &value.HeaderSHA256, &value.Sealed, &value.SealedSHA256, &archivedAt, &synthetic) != nil || len(manifest.Vaults) >= 2000 || len(vaultKey) != 32 {
			return BackupManifest{}, ErrBackupScope
		}
		parentManifest, ok := verified[parent]
		if !ok {
			return BackupManifest{}, ErrBackupScope
		}
		header, err := verifyVaultInMemory(id, parent, keyID, version, archivedAt, synthetic, value, RunArchive{Manifest: parentManifest}, vaultKey)
		if err != nil {
			return BackupManifest{}, ErrBackupScope
		}
		manifest.Vaults = append(manifest.Vaults, BackupVaultProof{id, header.ParentRunID, strings.TrimSpace(value.HeaderSHA256), strings.TrimSpace(value.SealedSHA256)})
	}
	if vaultRows.Err() != nil {
		return BackupManifest{}, ErrBackupScope
	}
	return manifest, nil
}

func boundedBackupPayload(ctx context.Context, db *sql.DB, limit int64) error {
	var total int64
	err := db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT sum(octet_length(requested_config_bytes)+COALESCE(octet_length(manifest_json),0)) FROM synthetic_workflow_attempts),0)+
		COALESCE((SELECT sum(octet_length(manifest_bytes)+octet_length(package_bytes)+octet_length(capture_bytes)) FROM synthetic_workflow_archives),0)+
		COALESCE((SELECT sum(octet_length(header_bytes)+octet_length(sealed_bytes)) FROM synthetic_report_vault),0)`).Scan(&total)
	if err != nil || total < 0 || total > limit {
		return ErrBackupScope
	}
	return nil
}

func verifyPGBytesInMemory(ctx context.Context, b pgBytes, runID string) (RunArchive, error) {
	var m Manifest
	if strictVaultJSON(b.manifest, &m) != nil || !validRunID(runID) || m.RunID != runID || m.State != "COMPLETE_SYNTHETIC" || m.Mode != "SYNTHETIC" || !supportedVersion(m.Version) || !m.Synthetic || m.RecommendationsAllowed || m.OrdersAllowed || m.CaptureRunID != runID || len(m.Stages) != len(stageOrder) || len(m.Gaps) != len(syntheticGaps) || m.AsOf.IsZero() || m.StartedAt.IsZero() || m.CompletedAt.IsZero() || m.CompletedAt.Before(m.StartedAt) {
		return RunArchive{}, fmt.Errorf("%w: MANIFEST_SHAPE", ErrBackupScope)
	}
	canonical, _ := json.Marshal(m)
	if !bytes.Equal(canonical, bytes.TrimSpace(b.manifest)) || m.ResultSHA256 == "" {
		return RunArchive{}, fmt.Errorf("%w: MANIFEST_CANONICAL", ErrBackupScope)
	}
	for i, gap := range m.Gaps {
		if gap != syntheticGaps[i] {
			return RunArchive{}, fmt.Errorf("%w: MANIFEST_GAP", ErrBackupScope)
		}
	}
	for i, stage := range m.Stages {
		if stage.Name != stageOrder[i] || stage.State != "COMPLETE" || !validOptionalBackupHash(stage.ResultSHA256) || stage.ResultSHA256 == "" || stage.FailureCode != "" {
			return RunArchive{}, fmt.Errorf("%w: MANIFEST_STAGE", ErrBackupScope)
		}
	}
	result, err := resultHash(m)
	if err != nil || result != m.ResultSHA256 {
		return RunArchive{}, fmt.Errorf("%w: MANIFEST_RESULT", ErrBackupScope)
	}
	var p RunPackage
	if strictVaultJSON(b.pkg, &p) != nil || fileHash(b.pkg) != m.RunPackageSHA256 {
		return RunArchive{}, fmt.Errorf("%w: PACKAGE_DECODE", ErrBackupScope)
	}
	canonical, _ = json.Marshal(p)
	if !bytes.Equal(canonical, b.pkg) || validatePackage(m, p) != nil {
		return RunArchive{}, fmt.Errorf("%w: PACKAGE_VALIDATION", ErrBackupScope)
	}
	p.Report = syntheticReportDescriptor()
	var requested config.AnalysisSnapshot
	if strictVaultJSON(b.requested, &requested) != nil {
		return RunArchive{}, fmt.Errorf("%w: REQUEST_DECODE", ErrBackupScope)
	}
	canonical, _ = json.Marshal(requested)
	compute := requested
	compute.IngestionBackend = "file"
	if !bytes.Equal(canonical, b.requested) || requested.Mode != "mock" || requested.IngestionBackend != "postgres" || compute != p.Config || strings.TrimSpace(b.computeHash) != m.ConfigSHA256 {
		return RunArchive{}, fmt.Errorf("%w: REQUEST_PROVENANCE", ErrBackupScope)
	}
	var bundle ingest.MemoryBundle
	if fileHash(b.capture) != m.CaptureBundleSHA256 || strictVaultJSON(b.capture, &bundle) != nil || bundle.Summary.RunID != runID || bundle.Manifest.RunID != runID || !bundle.Summary.AsOf.Equal(m.AsOf) || !bundle.Manifest.AsOf.Equal(m.AsOf) || bundle.Manifest.ConfigSHA256 != m.ConfigSHA256 || bundle.Manifest.InputSHA256 != m.CaptureInputSHA256 {
		return RunArchive{}, fmt.Errorf("%w: CAPTURE_DECODE", ErrBackupScope)
	}
	repository := ingest.NewMemoryRepository()
	if repository.Import(ctx, bundle) != nil {
		return RunArchive{}, fmt.Errorf("%w: CAPTURE_IMPORT", ErrBackupScope)
	}
	archive := RunArchive{Manifest: m, Package: p, StorageBackend: "postgres", ComputeBackend: "file-synthetic-staging", RequestedConfigSHA256: strings.TrimSpace(b.requestedHash)}
	if verifyRecomputed(ctx, archive, repository) != nil {
		return RunArchive{}, fmt.Errorf("%w: RECOMPUTE", ErrBackupScope)
	}
	return archive, nil
}

func verifyVaultInMemory(id, parent, keyID string, version int, archivedAt time.Time, synthetic bool, value sealedVault, archive RunArchive, key []byte) (VaultHeader, error) {
	if !vaultArtifactID(id) || !synthetic || len(value.Header) == 0 || len(value.Header) > maxVaultHeader || len(value.Sealed) < 29 || len(value.Sealed) > maxVaultSealed || fileHash(value.Header) != strings.TrimSpace(value.HeaderSHA256) || fileHash(value.Sealed) != strings.TrimSpace(value.SealedSHA256) {
		return VaultHeader{}, ErrBackupScope
	}
	var header VaultHeader
	if strictVaultJSON(value.Header, &header) != nil {
		return VaultHeader{}, ErrBackupScope
	}
	canonical, _ := json.Marshal(header)
	if !bytes.Equal(canonical, value.Header) || header.ParentRunID != parent || header.ArtifactID != id || header.SchemaVersion != version || header.KeyID != keyID || !header.ArchivedAt.Equal(archivedAt) || header.Algorithm != vaultAlgorithm || header.KeyID != vaultKeyID || header.HistoricalRunInput || !header.Synthetic || header != syntheticVaultHeader(archive, archivedAt) || archivedAt.Before(archive.Manifest.CompletedAt) {
		return VaultHeader{}, ErrBackupScope
	}
	aead, err := vaultAEAD(key)
	if err != nil {
		return VaultHeader{}, ErrBackupScope
	}
	plain, err := aead.Open(nil, nil, value.Sealed, value.Header)
	if err != nil {
		return VaultHeader{}, ErrBackupScope
	}
	var payload vaultPayload
	if strictVaultJSON(plain, &payload) != nil {
		return VaultHeader{}, ErrBackupScope
	}
	fixture := syntheticReportFixture()
	if payload.Version != vaultVersion || !bytes.Equal(payload.Statement, []byte(fixture.StatementCSV)) || !bytes.Equal(payload.Opening, []byte(fixture.OpeningCSV)) || fileHash(payload.Statement) != header.StatementSHA256 || fileHash(payload.Opening) != header.OpeningSHA256 {
		return VaultHeader{}, ErrBackupScope
	}
	return header, nil
}

func validateBackupAttempts(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT run_id,state,as_of,started_at,completed_at,failure_code,requested_config_bytes,requested_config_sha256,compute_config_sha256,manifest_json FROM synthetic_workflow_attempts ORDER BY run_id`)
	if err != nil {
		return ErrBackupScope
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > 2000 {
			return ErrBackupScope
		}
		var id, state, requestedHash, computeHash string
		var asOf, started time.Time
		var completed sql.NullTime
		var failureCode sql.NullString
		var requested, raw []byte
		if rows.Scan(&id, &state, &asOf, &started, &completed, &failureCode, &requested, &requestedHash, &computeHash, &raw) != nil || !validRunID(id) || len(requested) > 4096 || len(raw) > 1<<20 || !completed.Valid {
			return ErrBackupScope
		}
		var snap config.AnalysisSnapshot
		if strictVaultJSON(requested, &snap) != nil || snap.Mode != "mock" || snap.IngestionBackend != "postgres" || fileHash(requested) != strings.TrimSpace(requestedHash) {
			return ErrBackupScope
		}
		canonicalRequested, _ := json.Marshal(snap)
		if !bytes.Equal(requested, canonicalRequested) {
			return ErrBackupScope
		}
		compute := snap
		compute.IngestionBackend = "file"
		calculated, err := digest(compute)
		if err != nil || calculated != strings.TrimSpace(computeHash) {
			return ErrBackupScope
		}
		switch state {
		case "COMPLETE_SYNTHETIC":
			var archived []byte
			var m Manifest
			if db.QueryRowContext(ctx, `SELECT manifest_bytes FROM synthetic_workflow_archives WHERE run_id=$1`, id).Scan(&archived) != nil || !bytes.Equal(raw, archived) || failureCode.Valid || strictVaultJSON(raw, &m) != nil || m.RunID != id || m.State != "COMPLETE_SYNTHETIC" || !m.AsOf.Equal(asOf) || m.StartedAt.Before(started) || !m.CompletedAt.Equal(completed.Time) {
				return ErrBackupScope
			}
		case "FAILED":
			var m Manifest
			if strictVaultJSON(raw, &m) != nil || !validFailedBackupManifest(m, id, computeHash, raw) || !failureCode.Valid || failureCode.String != m.FailureCode || !m.AsOf.Equal(asOf) || m.StartedAt.Before(started) || !m.CompletedAt.Equal(completed.Time) {
				return ErrBackupScope
			}
		default:
			return ErrBackupScope
		}
	}
	if rows.Err() != nil || count == 0 {
		return ErrBackupScope
	}
	return nil
}

func validOptionalBackupHash(value string) bool {
	if value == "" {
		return true
	}
	if len(value) != 64 {
		return false
	}
	for _, ch := range value {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func validFailedBackupManifest(m Manifest, id, computeHash string, raw []byte) bool {
	allowed := map[string]bool{"STAGING_UNAVAILABLE": true, "STAGING_FAILED": true, "STAGING_INTEGRITY_FAILED": true, "STAGING_SAFETY_FAILED": true, "STAGING_READ_FAILED": true, "STAGING_HASH_FAILED": true, "SCHEMA_DRIFT": true, "PG_PUBLICATION_FAILED": true}
	if m.RunID != id || m.State != "FAILED" || m.Mode != "SYNTHETIC" || !supportedVersion(m.Version) || !m.Synthetic || m.RecommendationsAllowed || m.OrdersAllowed || m.ConfigSHA256 != computeHash || !allowed[m.FailureCode] || m.AsOf.IsZero() || m.StartedAt.IsZero() || m.CompletedAt.IsZero() || m.CompletedAt.Before(m.StartedAt) {
		return false
	}
	expected := Manifest{RunID: id, AsOf: m.AsOf, StartedAt: m.StartedAt, CompletedAt: m.CompletedAt, State: "FAILED", Mode: "SYNTHETIC", Version: m.Version, ConfigSHA256: computeHash, FailureCode: m.FailureCode, Synthetic: true, Gaps: append([]string(nil), syntheticGaps...)}
	canonical, _ := json.Marshal(expected)
	return bytes.Equal(canonical, raw)
}

type cappedBackupBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBackupBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, ErrBackupProcess
	}
	return b.Buffer.Write(p)
}

func runPGTool(ctx context.Context, name string, args []string, conn backupConn, stdin io.Reader, stdout io.Writer) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return ErrBackupProcess
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, path, args...)
	cmd.Env = conn.env() // No inherited PG*, secret file, proxy, or HOME overrides.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, io.Discard
	cmd.WaitDelay = 2 * time.Second
	if cmd.Run() != nil {
		return ErrBackupProcess
	}
	return nil
}

func backupAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, ErrBackupInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrBackupInvalid
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, ErrBackupInvalid
	}
	return aead, nil
}

func sealBackup(manifest BackupManifest, dump, key []byte) ([]byte, error) {
	aead, err := backupAEAD(key)
	if err != nil {
		return nil, err
	}
	header, err := json.Marshal(manifest)
	if err != nil || len(header) > maxBackupHeaderBytes {
		return nil, ErrBackupInvalid
	}
	sealed := aead.Seal(nil, nil, dump, header)
	var out bytes.Buffer
	out.WriteString(backupMagic)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(header)))
	out.Write(size[:])
	out.Write(header)
	out.Write(sealed)
	return out.Bytes(), nil
}

func openBackup(exported, key []byte) (BackupManifest, []byte, error) {
	if len(exported) < len(backupMagic)+4+28 || len(exported) > maxDumpBytes+maxBackupHeaderBytes+len(backupMagic)+32 || !bytes.HasPrefix(exported, []byte(backupMagic)) {
		return BackupManifest{}, nil, ErrBackupInvalid
	}
	n := int(binary.BigEndian.Uint32(exported[len(backupMagic) : len(backupMagic)+4]))
	if n <= 0 || n > maxBackupHeaderBytes || len(exported) < len(backupMagic)+4+n+28 {
		return BackupManifest{}, nil, ErrBackupInvalid
	}
	header := exported[len(backupMagic)+4 : len(backupMagic)+4+n]
	aead, err := backupAEAD(key)
	if err != nil {
		return BackupManifest{}, nil, err
	}
	dump, err := aead.Open(nil, nil, exported[len(backupMagic)+4+n:], header)
	if err != nil {
		return BackupManifest{}, nil, ErrBackupInvalid
	}
	var m BackupManifest
	if strictVaultJSON(header, &m) != nil || m.Version != backupVersion || m.Algorithm != "AES-256-GCM-RANDOM-NONCE" || len(dump) == 0 || len(dump) > maxDumpBytes || m.DumpBytes != len(dump) || m.DumpSHA256 != fileHash(dump) || m.ServerVersionNum <= 0 || m.SchemaSHA256 == "" || !validOptionalBackupHash(m.SourceIdentitySHA256) || m.SourceIdentitySHA256 == "" || len(m.Runs) == 0 {
		return BackupManifest{}, nil, ErrBackupInvalid
	}
	return m, dump, nil
}

// ExportSyntheticDatabase creates one encrypted, create-only local file. Both
// source and target interfaces are limited to dedicated loopback test databases.
func ExportSyntheticDatabase(ctx context.Context, sourceDSN string, cfg config.Config, backupKey, vaultKey []byte, path string) (BackupManifest, error) {
	conn, err := parseBackupConn(sourceDSN)
	if err != nil || cfg.Mode != "mock" || cfg.AnalysisSnapshot().IngestionBackend != "postgres" || path == "" {
		return BackupManifest{}, ErrBackupScope
	}
	if _, err := backupAEAD(backupKey); err != nil {
		return BackupManifest{}, err
	}
	db, err := openBackupDB(sourceDSN)
	if err != nil {
		return BackupManifest{}, err
	}
	defer db.Close()
	version, schemaHash, err := sourceScope(ctx, db)
	if err != nil {
		return BackupManifest{}, err
	}
	m, err := backupProofs(ctx, db, cfg, vaultKey)
	if err != nil {
		return BackupManifest{}, err
	}
	var dump cappedBackupBuffer
	dump.limit = maxDumpBytes
	if err := runPGTool(ctx, "pg_dump", []string{"--format=custom", "--no-owner", "--no-acl", "--no-comments"}, conn, nil, &dump); err != nil {
		return BackupManifest{}, err
	}
	if dump.Len() == 0 {
		return BackupManifest{}, ErrBackupProcess
	}
	postVersion, postSchemaHash, err := sourceScope(ctx, db)
	if err != nil || postVersion != version || postSchemaHash != schemaHash {
		return BackupManifest{}, ErrBackupScope
	}
	postProof, err := backupProofs(ctx, db, cfg, vaultKey)
	if err != nil || postProof.LatestRunID != m.LatestRunID || postProof.LastCompleteRunID != m.LastCompleteRunID || !sameBackupProofs(postProof, m) {
		return BackupManifest{}, ErrBackupScope
	}
	m.Version, m.Algorithm, m.CreatedAt, m.ServerVersionNum, m.SchemaSHA256, m.SourceIdentitySHA256, m.DumpSHA256, m.DumpBytes = backupVersion, "AES-256-GCM-RANDOM-NONCE", time.Now().UTC(), version, schemaHash, conn.identity(), fileHash(dump.Bytes()), dump.Len()
	exported, err := sealBackup(m, dump.Bytes(), backupKey)
	if err != nil {
		return BackupManifest{}, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return BackupManifest{}, ErrBackupProcess
	}
	complete := false
	defer func() {
		f.Close()
		if !complete {
			_ = os.Remove(path)
		}
	}()
	if _, err := f.Write(exported); err != nil {
		return BackupManifest{}, ErrBackupProcess
	}
	if err := f.Sync(); err != nil {
		return BackupManifest{}, ErrBackupProcess
	}
	complete = true
	return m, nil
}

// RestoreSyntheticDatabase authenticates before touching a fresh target. The
// restored SQL must come from a trusted synthetic source, not merely a valid key.
func RestoreSyntheticDatabase(ctx context.Context, targetDSN string, cfg config.Config, backupKey, vaultKey []byte, path string) (BackupDrillResult, error) {
	conn, err := parseBackupConn(targetDSN)
	if err != nil || cfg.Mode != "mock" || cfg.AnalysisSnapshot().IngestionBackend != "postgres" || path == "" {
		return BackupDrillResult{}, ErrBackupScope
	}
	f, err := os.Open(path)
	if err != nil {
		return BackupDrillResult{}, ErrBackupInvalid
	}
	defer f.Close()
	exported, err := io.ReadAll(io.LimitReader(f, int64(maxDumpBytes+maxBackupHeaderBytes+len(backupMagic)+33)))
	if err != nil {
		return BackupDrillResult{}, ErrBackupInvalid
	}
	m, dump, err := openBackup(exported, backupKey)
	if err != nil {
		return BackupDrillResult{}, err
	}
	if conn.identity() == m.SourceIdentitySHA256 {
		return BackupDrillResult{}, ErrBackupTarget
	}
	db, err := openBackupDB(targetDSN)
	if err != nil {
		return BackupDrillResult{}, err
	}
	defer db.Close()
	version, err := freshTarget(ctx, db)
	if err != nil || version/10000 != m.ServerVersionNum/10000 {
		return BackupDrillResult{}, ErrBackupTarget
	}
	if err := runPGTool(ctx, "pg_restore", []string{"--dbname=" + conn.database, "--single-transaction", "--exit-on-error", "--no-owner", "--no-acl"}, conn, bytes.NewReader(dump), io.Discard); err != nil {
		return BackupDrillResult{}, err
	}
	verifiedVersion, schemaHash, err := sourceScope(ctx, db)
	if err != nil || verifiedVersion/10000 != version/10000 || schemaHash != m.SchemaSHA256 {
		return BackupDrillResult{}, ErrBackupInvalid
	}
	proof, err := backupProofs(ctx, db, cfg, vaultKey)
	if err != nil || proof.LatestRunID != m.LatestRunID || proof.LastCompleteRunID != m.LastCompleteRunID || !sameBackupProofs(proof, m) {
		return BackupDrillResult{}, ErrBackupInvalid
	}
	return BackupDrillResult{State: "RESTORED_SYNTHETIC_VERIFIED", RunCount: len(m.Runs), VaultCount: len(m.Vaults), LastCompleteRunID: m.LastCompleteRunID, DecisionReady: false}, nil
}

func sameBackupProofs(a, b BackupManifest) bool {
	left, _ := json.Marshal(struct {
		Runs   []BackupRunProof
		Vaults []BackupVaultProof
	}{a.Runs, a.Vaults})
	right, _ := json.Marshal(struct {
		Runs   []BackupRunProof
		Vaults []BackupVaultProof
	}{b.Runs, b.Vaults})
	return bytes.Equal(left, right)
}
