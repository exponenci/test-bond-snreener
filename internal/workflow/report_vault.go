package workflow

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/app"
)

const (
	vaultVersion   = 1
	vaultAlgorithm = "AES-256-GCM-RANDOM-NONCE"
	vaultKeyID     = "mock-env-v1"
	maxVaultHeader = 4096
	maxVaultSealed = 65536
)

// VaultHeader is authenticated metadata for a later synthetic copy, not run input.
type VaultHeader struct {
	SchemaVersion       int       `json:"schema_version"`
	ArtifactID          string    `json:"artifact_id"`
	ParentRunID         string    `json:"parent_run_id"`
	ParentResultSHA256  string    `json:"parent_result_sha256"`
	ParentPackageSHA256 string    `json:"parent_package_sha256"`
	ParentCaptureSHA256 string    `json:"parent_capture_sha256"`
	ParentAsOf          time.Time `json:"parent_as_of"`
	FixtureVersion      string    `json:"fixture_version"`
	Source              string    `json:"source"`
	FixtureRetrievedAt  time.Time `json:"fixture_retrieved_at"`
	ArchivedAt          time.Time `json:"archived_at"`
	StatementSHA256     string    `json:"statement_sha256"`
	OpeningSHA256       string    `json:"opening_sha256"`
	StatementBytes      int       `json:"statement_bytes"`
	OpeningBytes        int       `json:"opening_bytes"`
	Algorithm           string    `json:"algorithm"`
	KeyID               string    `json:"key_id"`
	Synthetic           bool      `json:"synthetic"`
	HistoricalRunInput  bool      `json:"historical_run_input"`
}

type VaultMetadata struct {
	Header        VaultHeader `json:"header"`
	HeaderSHA256  string      `json:"header_sha256"`
	SealedSHA256  string      `json:"sealed_sha256"`
	State         string      `json:"state"`
	DecisionReady bool        `json:"decision_ready"`
}

type VaultPreview struct {
	Metadata         VaultMetadata `json:"metadata"`
	State            string        `json:"state"`
	Reconciled       bool          `json:"reconciled"`
	IncidentCount    int           `json:"incident_count"`
	HistoricalReplay bool          `json:"historical_replay"`
	DecisionReady    bool          `json:"decision_ready"`
}

type vaultPayload struct {
	Version   int    `json:"version"`
	Statement []byte `json:"statement"`
	Opening   []byte `json:"opening"`
}

type sealedVault struct {
	Header       []byte `json:"header"`
	HeaderSHA256 string `json:"header_sha256"`
	Sealed       []byte `json:"sealed"`
	SealedSHA256 string `json:"sealed_sha256"`
}

type vaultExport struct {
	Version     int         `json:"version"`
	ArtifactID  string      `json:"artifact_id"`
	SealedVault sealedVault `json:"sealed_vault"`
}

func strictVaultJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return errors.New("SYNTHETIC_VAULT_INVALID_JSON")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("SYNTHETIC_VAULT_TRAILING_DATA")
	}
	return nil
}

func vaultAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("SYNTHETIC_VAULT_KEY_UNAVAILABLE")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("SYNTHETIC_VAULT_KEY_UNAVAILABLE")
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, errors.New("SYNTHETIC_VAULT_ENCRYPTION_UNAVAILABLE")
	}
	return aead, nil
}

func syntheticVaultHeader(archive RunArchive, archivedAt time.Time) VaultHeader {
	fixture := syntheticReportFixture()
	return VaultHeader{SchemaVersion: vaultVersion, ArtifactID: "m7d-" + archive.Manifest.RunID, ParentRunID: archive.Manifest.RunID,
		ParentResultSHA256: archive.Manifest.ResultSHA256, ParentPackageSHA256: archive.Manifest.RunPackageSHA256,
		ParentCaptureSHA256: archive.Manifest.CaptureBundleSHA256, ParentAsOf: archive.Manifest.AsOf,
		FixtureVersion: fixture.Version, Source: fixture.Source, FixtureRetrievedAt: fixture.RetrievedAt,
		ArchivedAt: archivedAt.UTC(), StatementSHA256: fixture.StatementSHA256, OpeningSHA256: fixture.OpeningSHA256,
		StatementBytes: len(fixture.StatementCSV), OpeningBytes: len(fixture.OpeningCSV), Algorithm: vaultAlgorithm,
		KeyID: vaultKeyID, Synthetic: true, HistoricalRunInput: false}
}

func (s *PGService) CreateSyntheticVault(ctx context.Context, parentRunID string, key []byte) (VaultMetadata, error) {
	if err := s.checked(ctx); err != nil {
		return VaultMetadata{}, err
	}
	if !validRunID(parentRunID) {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_PARENT_INVALID")
	}
	aead, err := vaultAEAD(key)
	if err != nil {
		return VaultMetadata{}, err
	}
	archive, err := s.LoadRun(ctx, parentRunID)
	if err != nil {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_PARENT_UNVERIFIED")
	}
	fixture := syntheticReportFixture()
	if archive.Package.Report != syntheticReportDescriptor() || archive.Manifest.AsOf.Before(fixture.RetrievedAt) || archive.Manifest.State != "COMPLETE_SYNTHETIC" {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_FIXTURE_MISMATCH")
	}
	header := syntheticVaultHeader(archive, time.Now().UTC().Truncate(time.Microsecond))
	if header.ArchivedAt.Before(archive.Manifest.CompletedAt) {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_TIME_INVALID")
	}
	headerBytes, err := json.Marshal(header)
	if err != nil {
		return VaultMetadata{}, err
	}
	payloadBytes, err := json.Marshal(vaultPayload{vaultVersion, []byte(fixture.StatementCSV), []byte(fixture.OpeningCSV)})
	if err != nil {
		return VaultMetadata{}, err
	}
	if len(headerBytes) == 0 || len(headerBytes) > maxVaultHeader || len(payloadBytes)+28 > maxVaultSealed {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_SIZE_LIMIT")
	}
	sealed := aead.Seal(nil, nil, payloadBytes, headerBytes)
	if len(sealed) < 29 || len(sealed) > maxVaultSealed {
		return VaultMetadata{}, errors.New("SYNTHETIC_VAULT_SIZE_LIMIT")
	}
	value := sealedVault{Header: headerBytes, HeaderSHA256: fileHash(headerBytes), Sealed: sealed, SealedSHA256: fileHash(sealed)}
	if err := s.insertVault(ctx, header, value); err != nil {
		return VaultMetadata{}, err
	}
	return VaultMetadata{header, value.HeaderSHA256, value.SealedSHA256, "SEALED_SYNTHETIC_LATER_COPY", false}, nil
}

func (s *PGService) insertVault(ctx context.Context, header VaultHeader, value sealedVault) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO synthetic_report_vault (artifact_id,parent_run_id,schema_version,key_id,header_bytes,header_sha256,sealed_bytes,sealed_sha256,archived_at,synthetic) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,true)`, header.ArtifactID, header.ParentRunID, header.SchemaVersion, header.KeyID, value.Header, value.HeaderSHA256, value.Sealed, value.SealedSHA256, header.ArchivedAt)
	if err != nil {
		return errors.New("SYNTHETIC_VAULT_CREATE_ONLY_FAILED")
	}
	return nil
}

func vaultArtifactID(id string) bool {
	return strings.HasPrefix(id, "m7d-") && validRunID(strings.TrimPrefix(id, "m7d-"))
}

func (s *PGService) readVault(ctx context.Context, artifactID string) (sealedVault, VaultHeader, error) {
	if err := s.checked(ctx); err != nil {
		return sealedVault{}, VaultHeader{}, err
	}
	if !vaultArtifactID(artifactID) {
		return sealedVault{}, VaultHeader{}, errors.New("SYNTHETIC_VAULT_ID_INVALID")
	}
	var value sealedVault
	var parentID, keyID string
	var version int
	var archivedAt time.Time
	var synthetic bool
	err := s.DB.QueryRowContext(ctx, `SELECT parent_run_id,schema_version,key_id,header_bytes,header_sha256,sealed_bytes,sealed_sha256,archived_at,synthetic FROM synthetic_report_vault WHERE artifact_id=$1`, artifactID).Scan(&parentID, &version, &keyID, &value.Header, &value.HeaderSHA256, &value.Sealed, &value.SealedSHA256, &archivedAt, &synthetic)
	if err != nil {
		return sealedVault{}, VaultHeader{}, errors.New("SYNTHETIC_VAULT_NOT_FOUND")
	}
	header, err := s.verifySealed(ctx, artifactID, value)
	if err != nil {
		return sealedVault{}, VaultHeader{}, err
	}
	if header.ParentRunID != parentID || header.SchemaVersion != version || header.KeyID != keyID || !header.ArchivedAt.Equal(archivedAt) || !synthetic {
		return sealedVault{}, VaultHeader{}, errors.New("SYNTHETIC_VAULT_ROW_MISMATCH")
	}
	return value, header, nil
}

func (s *PGService) verifySealed(ctx context.Context, artifactID string, value sealedVault) (VaultHeader, error) {
	if len(value.Header) == 0 || len(value.Header) > maxVaultHeader || len(value.Sealed) < 29 || len(value.Sealed) > maxVaultSealed || fileHash(value.Header) != strings.TrimSpace(value.HeaderSHA256) || fileHash(value.Sealed) != strings.TrimSpace(value.SealedSHA256) {
		return VaultHeader{}, errors.New("SYNTHETIC_VAULT_HASH_MISMATCH")
	}
	var header VaultHeader
	if err := strictVaultJSON(value.Header, &header); err != nil {
		return VaultHeader{}, err
	}
	canonical, _ := json.Marshal(header)
	if !bytes.Equal(canonical, value.Header) || header.SchemaVersion != vaultVersion || header.ArtifactID != artifactID || header.ArtifactID != "m7d-"+header.ParentRunID || !validRunID(header.ParentRunID) || header.Algorithm != vaultAlgorithm || header.KeyID != vaultKeyID || !header.Synthetic || header.HistoricalRunInput {
		return VaultHeader{}, errors.New("SYNTHETIC_VAULT_HEADER_INVALID")
	}
	archive, err := s.LoadRun(ctx, header.ParentRunID)
	if err != nil {
		return VaultHeader{}, errors.New("SYNTHETIC_VAULT_PARENT_UNVERIFIED")
	}
	expected := syntheticVaultHeader(archive, header.ArchivedAt)
	if header != expected || header.ArchivedAt.Before(archive.Manifest.CompletedAt) || archive.Package.Report != syntheticReportDescriptor() {
		return VaultHeader{}, errors.New("SYNTHETIC_VAULT_LINEAGE_MISMATCH")
	}
	return header, nil
}

func (s *PGService) VaultStatus(ctx context.Context, artifactID string) (VaultMetadata, error) {
	value, header, err := s.readVault(ctx, artifactID)
	if err != nil {
		return VaultMetadata{}, err
	}
	return VaultMetadata{header, strings.TrimSpace(value.HeaderSHA256), strings.TrimSpace(value.SealedSHA256), "SEALED_METADATA_VERIFIED_CONTENT_UNOPENED", false}, nil
}

func (s *PGService) openVault(ctx context.Context, artifactID string, key []byte) (vaultPayload, VaultMetadata, error) {
	value, header, err := s.readVault(ctx, artifactID)
	if err != nil {
		return vaultPayload{}, VaultMetadata{}, err
	}
	aead, err := vaultAEAD(key)
	if err != nil {
		return vaultPayload{}, VaultMetadata{}, err
	}
	plain, err := aead.Open(nil, nil, value.Sealed, value.Header)
	if err != nil {
		return vaultPayload{}, VaultMetadata{}, errors.New("SYNTHETIC_VAULT_AUTHENTICATION_FAILED")
	}
	var payload vaultPayload
	if err := strictVaultJSON(plain, &payload); err != nil {
		return vaultPayload{}, VaultMetadata{}, err
	}
	fixture := syntheticReportFixture()
	if payload.Version != vaultVersion || fileHash(payload.Statement) != header.StatementSHA256 || fileHash(payload.Opening) != header.OpeningSHA256 || !bytes.Equal(payload.Statement, []byte(fixture.StatementCSV)) || !bytes.Equal(payload.Opening, []byte(fixture.OpeningCSV)) {
		return vaultPayload{}, VaultMetadata{}, errors.New("SYNTHETIC_VAULT_FIXTURE_MISMATCH")
	}
	return payload, VaultMetadata{header, strings.TrimSpace(value.HeaderSHA256), strings.TrimSpace(value.SealedSHA256), "AUTHENTICATED_SYNTHETIC_LATER_COPY", false}, nil
}

func (s *PGService) PreviewSyntheticVault(ctx context.Context, artifactID string, key []byte) (VaultPreview, error) {
	payload, metadata, err := s.openVault(ctx, artifactID, key)
	if err != nil {
		return VaultPreview{}, err
	}
	reader, err := s.CaptureReader(ctx, metadata.Header.ParentRunID)
	if err != nil {
		return VaultPreview{}, err
	}
	snapshot, err := (app.PortfolioService{Reader: reader}).SummaryWithReports(ctx, metadata.Header.ParentRunID, payload.Statement, payload.Opening, metadata.Header.FixtureRetrievedAt)
	if err != nil {
		return VaultPreview{}, errors.New("SYNTHETIC_VAULT_PREVIEW_FAILED")
	}
	return VaultPreview{Metadata: metadata, State: "SYNTHETIC_POST_RUN_PREVIEW_ABSTAIN", Reconciled: snapshot.Report.Reconciled, IncidentCount: len(snapshot.Report.Incidents), HistoricalReplay: false, DecisionReady: false}, nil
}

func (s *PGService) ExportEncryptedVault(ctx context.Context, artifactID string) ([]byte, error) {
	value, _, err := s.readVault(ctx, artifactID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(vaultExport{vaultVersion, artifactID, value})
}

func (s *PGService) verifyExport(ctx context.Context, exported, key []byte) (VaultHeader, vaultExport, error) {
	if len(exported) == 0 || len(exported) > 100000 {
		return VaultHeader{}, vaultExport{}, errors.New("SYNTHETIC_VAULT_EXPORT_SIZE_INVALID")
	}
	if err := s.checked(ctx); err != nil {
		return VaultHeader{}, vaultExport{}, err
	}
	var envelope vaultExport
	if err := strictVaultJSON(exported, &envelope); err != nil {
		return VaultHeader{}, vaultExport{}, err
	}
	canonical, _ := json.Marshal(envelope)
	if !bytes.Equal(canonical, exported) {
		return VaultHeader{}, vaultExport{}, errors.New("SYNTHETIC_VAULT_EXPORT_NONCANONICAL")
	}
	if envelope.Version != vaultVersion || !vaultArtifactID(envelope.ArtifactID) {
		return VaultHeader{}, vaultExport{}, errors.New("SYNTHETIC_VAULT_EXPORT_VERSION_INVALID")
	}
	header, err := s.verifySealed(ctx, envelope.ArtifactID, envelope.SealedVault)
	if err != nil {
		return VaultHeader{}, vaultExport{}, err
	}
	aead, err := vaultAEAD(key)
	if err != nil {
		return VaultHeader{}, vaultExport{}, err
	}
	plain, err := aead.Open(nil, nil, envelope.SealedVault.Sealed, envelope.SealedVault.Header)
	if err != nil {
		return VaultHeader{}, vaultExport{}, errors.New("SYNTHETIC_VAULT_AUTHENTICATION_FAILED")
	}
	var payload vaultPayload
	if err := strictVaultJSON(plain, &payload); err != nil {
		return VaultHeader{}, vaultExport{}, err
	}
	fixture := syntheticReportFixture()
	if payload.Version != vaultVersion || fileHash(payload.Statement) != header.StatementSHA256 || fileHash(payload.Opening) != header.OpeningSHA256 || !bytes.Equal(payload.Statement, []byte(fixture.StatementCSV)) || !bytes.Equal(payload.Opening, []byte(fixture.OpeningCSV)) {
		return VaultHeader{}, vaultExport{}, errors.New("SYNTHETIC_VAULT_FIXTURE_MISMATCH")
	}
	return header, envelope, nil
}

func (s *PGService) VerifyEncryptedExport(ctx context.Context, exported, key []byte) (VaultMetadata, error) {
	header, envelope, err := s.verifyExport(ctx, exported, key)
	if err != nil {
		return VaultMetadata{}, err
	}
	return VaultMetadata{header, strings.TrimSpace(envelope.SealedVault.HeaderSHA256), strings.TrimSpace(envelope.SealedVault.SealedSHA256), "RESTORE_CHECK_AUTHENTICATED_SYNTHETIC", false}, nil
}

// RestoreSyntheticVault accepts only the exact compile-time fixture and a verified parent.
func (s *PGService) RestoreSyntheticVault(ctx context.Context, exported, key []byte) (VaultMetadata, error) {
	header, envelope, err := s.verifyExport(ctx, exported, key)
	if err != nil {
		return VaultMetadata{}, err
	}
	if err := s.insertVault(ctx, header, envelope.SealedVault); err != nil {
		return VaultMetadata{}, err
	}
	return VaultMetadata{header, strings.TrimSpace(envelope.SealedVault.HeaderSHA256), strings.TrimSpace(envelope.SealedVault.SealedSHA256), "RESTORED_ENCRYPTED_SYNTHETIC_LATER_COPY", false}, nil
}
