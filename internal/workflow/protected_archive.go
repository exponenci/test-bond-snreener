package workflow

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/sigaziev/bond-screener/internal/analytics/screener"
	"github.com/sigaziev/bond-screener/internal/app"
	"github.com/sigaziev/bond-screener/internal/config"
	"github.com/sigaziev/bond-screener/internal/connectors"
	"github.com/sigaziev/bond-screener/internal/ingest"
)

const (
	protectedArchiveVersion = 1
	protectedArchivePurpose = "synthetic-run-archive-v1"
	maxProtectedPlaintext   = 16 << 20
	maxProtectedFile        = 24 << 20
)

var ErrProtectedArchive = errors.New("PROTECTED_SYNTHETIC_ARCHIVE_INVALID")
var ErrProtectedKey = errors.New("PROTECTED_SYNTHETIC_ARCHIVE_KEY_UNAVAILABLE")
var ErrProtectedArchiveExists = errors.New("PROTECTED_SYNTHETIC_ARCHIVE_ALREADY_EXISTS")

// ProtectedKeyResolver is an out-of-band, purpose-scoped key boundary.
type ProtectedKeyResolver interface {
	ResolveKey(ctx context.Context, purpose, keyID string) ([]byte, error)
}

// MockProtectedKeyResolver never reads config, environment variables, or live secrets.
type MockProtectedKeyResolver struct{ keys map[string][]byte }

func NewMockProtectedKeyResolver(keys map[string][]byte) *MockProtectedKeyResolver {
	copyKeys := make(map[string][]byte, len(keys))
	for id, key := range keys {
		copyKeys[id] = append([]byte(nil), key...)
	}
	return &MockProtectedKeyResolver{keys: copyKeys}
}

func (r *MockProtectedKeyResolver) ResolveKey(ctx context.Context, purpose, keyID string) ([]byte, error) {
	if ctx.Err() != nil || r == nil || purpose != protectedArchivePurpose {
		return nil, ErrProtectedKey
	}
	key := r.keys[keyID]
	if len(key) != 32 {
		return nil, ErrProtectedKey
	}
	return append([]byte(nil), key...), nil
}

// ProtectedArchiveMetadata exposes no run, account, stage, or input hashes.
type ProtectedArchiveMetadata struct {
	Version      int       `json:"version"`
	ArtifactID   string    `json:"artifact_id"`
	KeyID        string    `json:"key_id"`
	CreatedAt    time.Time `json:"created_at"`
	Synthetic    bool      `json:"synthetic"`
	CipherSHA256 string    `json:"cipher_sha256"`
	CipherBytes  int       `json:"cipher_bytes"`
}

type protectedHeader struct {
	Version    int       `json:"version"`
	ArtifactID string    `json:"artifact_id"`
	KeyID      string    `json:"key_id"`
	CreatedAt  time.Time `json:"created_at"`
	Synthetic  bool      `json:"synthetic"`
}

type protectedEnvelope struct {
	Metadata   ProtectedArchiveMetadata `json:"metadata"`
	Ciphertext []byte                   `json:"ciphertext"`
}

type protectedPayload struct {
	Manifest Manifest            `json:"manifest"`
	Package  RunPackage          `json:"package"`
	Capture  ingest.MemoryBundle `json:"capture"`
}

func validProtectedKeyID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func newProtectedIdentity() (string, string, error) {
	var entropy [24]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", "", ErrProtectedArchive
	}
	runID := strconv.FormatUint(binary.BigEndian.Uint64(entropy[:8]), 10)
	return runID, hex.EncodeToString(entropy[8:]), nil
}

func protectedAEAD(ctx context.Context, resolver ProtectedKeyResolver, keyID string) (cipher.AEAD, error) {
	if resolver == nil || !validProtectedKeyID(keyID) {
		return nil, ErrProtectedKey
	}
	key, err := resolver.ResolveKey(ctx, protectedArchivePurpose, keyID)
	if err != nil || len(key) != 32 {
		return nil, ErrProtectedKey
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, ErrProtectedKey
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, ErrProtectedKey
	}
	return aead, nil
}

func protectedAD(h protectedHeader) []byte {
	b, _ := json.Marshal(h)
	return append([]byte(protectedArchivePurpose+"\n"), b...)
}

func (m ProtectedArchiveMetadata) header() protectedHeader {
	return protectedHeader{m.Version, m.ArtifactID, m.KeyID, m.CreatedAt, m.Synthetic}
}

func validProtectedMetadata(m ProtectedArchiveMetadata) bool {
	if m.Version != protectedArchiveVersion || len(m.ArtifactID) != 32 || !validProtectedKeyID(m.KeyID) || m.CreatedAt.IsZero() || !m.CreatedAt.Equal(m.CreatedAt.UTC()) || !m.Synthetic || len(m.CipherSHA256) != 64 || m.CipherBytes < 28 || m.CipherBytes > maxProtectedPlaintext+28 {
		return false
	}
	_, err := hex.DecodeString(m.ArtifactID)
	if err != nil || m.ArtifactID != lowerHex(m.ArtifactID) {
		return false
	}
	_, err = hex.DecodeString(m.CipherSHA256)
	return err == nil && m.CipherSHA256 == lowerHex(m.CipherSHA256)
}

func lowerHex(s string) string {
	return string(bytes.ToLower([]byte(s)))
}

func protectedStage(m *Manifest, p *RunPackage, index int, result any, count int) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	h := fileHash(data)
	p.Stages = append(p.Stages, StageResult{Name: stageOrder[index], ResultSHA256: h, Payload: data})
	m.Stages[index] = Stage{Name: stageOrder[index], State: "COMPLETE", ResultSHA256: h, Count: count}
	return nil
}

// computeProtectedSyntheticRun creates a complete mock analysis without file or DB staging.
func computeProtectedSyntheticRun(ctx context.Context, cfg config.Config, asOf time.Time) (Manifest, RunPackage, ingest.MemoryBundle, error) {
	if err := cfg.Validate(); err != nil || cfg.Mode != "mock" || (cfg.IngestionBackend != "" && cfg.IngestionBackend != "file") || asOf.IsZero() || asOf.Before(syntheticReportRetrievedAt) {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	runID, _, err := newProtectedIdentity()
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, err
	}
	started := time.Now().UTC()
	conf := cfg.AnalysisSnapshot()
	configHash, err := digest(conf)
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	m := Manifest{RunID: runID, CaptureRunID: runID, AsOf: asOf.UTC(), StartedAt: started, Mode: "SYNTHETIC", Version: Version, ConfigSHA256: configHash, Synthetic: true, Gaps: append([]string(nil), syntheticGaps...)}
	m.Stages = make([]Stage, len(stageOrder))
	p := RunPackage{Version: Version, RunID: runID, CaptureRunID: runID, AsOf: m.AsOf, Config: conf, Report: syntheticReportDescriptor()}
	repository := ingest.NewMemoryRepository()
	runner := ingest.Runner{Client: connectors.NewSyntheticClient(), Store: repository, SafeConfig: cfg}
	capture, err := runner.Run(ctx, runID, m.AsOf)
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: capture", ErrProtectedArchive)
	}
	capture.LastCompleteStale = false
	if err := runner.ValidateReplay(ctx, runID); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: capture replay", ErrProtectedArchive)
	}
	record, err := repository.Capture(ctx, runID)
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: capture pin", ErrProtectedArchive)
	}
	m.CaptureInputSHA256 = record.InputSHA256
	if err := protectedStage(&m, &p, 0, capture, capture.CompleteSourceCount); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	portfolio := app.PortfolioService{Reader: repository}
	statement, opening, _ := rehydrateSyntheticReport(p.Report)
	portfolioResult, err := portfolio.SummaryWithReports(ctx, runID, statement, opening, p.Report.RetrievedAt)
	if err != nil || !portfolioResult.Synthetic || portfolioResult.RecommendationsAllowed || portfolioResult.Report.Reconciled {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: portfolio", ErrProtectedArchive)
	}
	m.PortfolioInputSHA256 = portfolioResult.AnalysisInputSHA256
	if err := protectedStage(&m, &p, 1, portfolioResult, len(portfolioResult.Report.Accounts)); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	screen := app.ScreenerService{Reader: repository, Config: cfg}
	screenResult, err := screen.Screen(ctx, runID, screener.DefaultFilters())
	if err != nil || screenResult.RecommendationsAllowed {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: screen", ErrProtectedArchive)
	}
	screenResult.AssumptionState = "FROZEN_RUN_CONFIG_ARCHIVED_STAGE"
	m.ScreenInputSHA256 = screenResult.AnalysisInputSHA256
	if err := protectedStage(&m, &p, 2, screenResult, len(screenResult.Rows)); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	research := app.DossierService{Reader: repository, Evidence: app.NewSyntheticEvidence()}
	index, err := research.Index(ctx, runID)
	if err != nil || !index.Synthetic {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: dossier", ErrProtectedArchive)
	}
	if err := protectedStage(&m, &p, 3, index, len(index.Dossiers)); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	preview, err := app.BuildProposalPreview(portfolioResult, screenResult, index, cfg.DecisionHorizon, nil)
	if err != nil || preview.State != "ABSTAIN" || preview.RecommendationsAllowed || preview.OrdersAllowed {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: proposal", ErrProtectedArchive)
	}
	m.ProposalResultSHA256 = preview.ResultSHA256
	if err := protectedStage(&m, &p, 4, preview, len(preview.Alternatives)); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	proposal := app.ProposalService{Portfolio: portfolio, Screen: screen, Research: research, DecisionHorizon: cfg.DecisionHorizon}
	memoService := app.MemoService{Portfolio: portfolio, Screen: screen, Research: research, Proposal: proposal, PinnedPortfolio: &portfolioResult, PinnedScreen: &screenResult, PinnedProposal: &preview}
	refs := make([]string, 0, len(index.Dossiers))
	for _, dossier := range index.Dossiers {
		refs = append(refs, dossier.IssuerRef)
	}
	sort.Strings(refs)
	memos := make([]app.MemoReport, 0, len(refs))
	for _, ref := range refs {
		report, err := memoService.Generate(ctx, runID, ref)
		if err != nil || !report.Synthetic || report.Result.Action != "ABSTAIN" {
			return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: memo", ErrProtectedArchive)
		}
		memos = append(memos, report)
	}
	if err := protectedStage(&m, &p, 5, memos, len(memos)); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	bundle, err := repository.Export(ctx, runID)
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, fmt.Errorf("%w: bundle export", ErrProtectedArchive)
	}
	bundleBytes, _ := json.Marshal(bundle)
	packageBytes, _ := json.Marshal(p)
	m.CaptureBundleSHA256, m.RunPackageSHA256 = fileHash(bundleBytes), fileHash(packageBytes)
	m.State, m.CompletedAt = "COMPLETE_SYNTHETIC", time.Now().UTC()
	m.ResultSHA256, err = resultHash(m)
	if err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, ErrProtectedArchive
	}
	if err := validateProtectedPayload(ctx, protectedPayload{m, p, bundle}); err != nil {
		return Manifest{}, RunPackage{}, ingest.MemoryBundle{}, err
	}
	return m, p, bundle, nil
}

func validateProtectedPayload(ctx context.Context, payload protectedPayload) error {
	m, p, b := payload.Manifest, payload.Package, payload.Capture
	if m.State != "COMPLETE_SYNTHETIC" || m.Mode != "SYNTHETIC" || m.Version != Version || !m.Synthetic || m.RecommendationsAllowed || m.OrdersAllowed || m.CaptureRunID != m.RunID || !validRunID(m.RunID) || len(m.Stages) != len(stageOrder) || len(m.Gaps) != len(syntheticGaps) || m.AsOf.IsZero() || m.StartedAt.IsZero() || m.CompletedAt.Before(m.StartedAt) {
		return fmt.Errorf("%w: manifest", ErrProtectedArchive)
	}
	for i, gap := range syntheticGaps {
		if m.Gaps[i] != gap {
			return fmt.Errorf("%w: coverage gap", ErrProtectedArchive)
		}
	}
	for i, name := range stageOrder {
		if m.Stages[i].Name != name || m.Stages[i].State != "COMPLETE" || len(m.Stages[i].ResultSHA256) != 64 || m.Stages[i].FailureCode != "" {
			return fmt.Errorf("%w: stage", ErrProtectedArchive)
		}
	}
	result, _ := resultHash(m)
	bundleBytes, _ := json.Marshal(b)
	packageBytes, _ := json.Marshal(p)
	if m.ResultSHA256 != result || m.CaptureBundleSHA256 != fileHash(bundleBytes) || m.RunPackageSHA256 != fileHash(packageBytes) || b.Manifest.RunID != m.RunID || b.Summary.RunID != m.RunID || !b.Summary.AsOf.Equal(m.AsOf) || b.Manifest.ConfigSHA256 != m.ConfigSHA256 || b.Manifest.InputSHA256 != m.CaptureInputSHA256 || validatePackage(m, p) != nil {
		return fmt.Errorf("%w: lineage", ErrProtectedArchive)
	}
	repository := ingest.NewMemoryRepository()
	if err := repository.Import(ctx, b); err != nil {
		return fmt.Errorf("%w: capture import", ErrProtectedArchive)
	}
	if err := verifyRecomputed(ctx, RunArchive{Manifest: m, Package: p}, repository); err != nil {
		return fmt.Errorf("%w: recompute", ErrProtectedArchive)
	}
	return nil
}

func encodeProtectedArchive(ctx context.Context, payload protectedPayload, keyID string, resolver ProtectedKeyResolver) ([]byte, ProtectedArchiveMetadata, error) {
	if err := validateProtectedPayload(ctx, payload); err != nil {
		return nil, ProtectedArchiveMetadata{}, err
	}
	plaintext, err := json.Marshal(payload)
	if err != nil || len(plaintext) == 0 || len(plaintext) > maxProtectedPlaintext {
		return nil, ProtectedArchiveMetadata{}, ErrProtectedArchive
	}
	aead, err := protectedAEAD(ctx, resolver, keyID)
	if err != nil {
		return nil, ProtectedArchiveMetadata{}, err
	}
	_, artifactID, err := newProtectedIdentity()
	if err != nil {
		return nil, ProtectedArchiveMetadata{}, err
	}
	metadata := ProtectedArchiveMetadata{Version: protectedArchiveVersion, ArtifactID: artifactID, KeyID: keyID, CreatedAt: time.Now().UTC().Truncate(time.Microsecond), Synthetic: true}
	ciphertext := aead.Seal(nil, nil, plaintext, protectedAD(metadata.header()))
	metadata.CipherBytes, metadata.CipherSHA256 = len(ciphertext), fileHash(ciphertext)
	data, err := json.Marshal(protectedEnvelope{metadata, ciphertext})
	if err != nil || len(data) > maxProtectedFile {
		return nil, ProtectedArchiveMetadata{}, ErrProtectedArchive
	}
	return data, metadata, nil
}

func writeProtectedArchive(path string, data []byte) error {
	if len(data) == 0 || len(data) > maxProtectedFile {
		return ErrProtectedArchive
	}
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return ErrProtectedArchive
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if os.IsExist(err) {
			return ErrProtectedArchiveExists
		}
		return ErrProtectedArchive
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return ErrProtectedArchive // Retain an incomplete ciphertext file for operator inspection.
	}
	d, err := os.Open(parent)
	if err != nil {
		return ErrProtectedArchive
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return ErrProtectedArchive
	}
	return nil
}

// CreateProtectedSyntheticRun is a separate, library-only mock path; old archives are unchanged.
func CreateProtectedSyntheticRun(ctx context.Context, cfg config.Config, asOf time.Time, path, keyID string, resolver ProtectedKeyResolver) (ProtectedArchiveMetadata, error) {
	m, p, b, err := computeProtectedSyntheticRun(ctx, cfg, asOf)
	if err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	data, metadata, err := encodeProtectedArchive(ctx, protectedPayload{m, p, b}, keyID, resolver)
	if err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	if err := writeProtectedArchive(path, data); err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	return metadata, nil
}

func decodeProtectedArchive(ctx context.Context, data []byte, resolver ProtectedKeyResolver) (ProtectedArchiveMetadata, protectedPayload, error) {
	if len(data) == 0 || len(data) > maxProtectedFile {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	var envelope protectedEnvelope
	if strictVaultJSON(data, &envelope) != nil {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	canonical, err := json.Marshal(envelope)
	m := envelope.Metadata
	if err != nil || !bytes.Equal(data, canonical) || !validProtectedMetadata(m) || len(envelope.Ciphertext) != m.CipherBytes || fileHash(envelope.Ciphertext) != m.CipherSHA256 {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	aead, err := protectedAEAD(ctx, resolver, m.KeyID)
	if err != nil {
		return ProtectedArchiveMetadata{}, protectedPayload{}, err
	}
	plaintext, err := aead.Open(nil, nil, envelope.Ciphertext, protectedAD(m.header()))
	if err != nil || len(plaintext) == 0 || len(plaintext) > maxProtectedPlaintext {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	var payload protectedPayload
	if strictVaultJSON(plaintext, &payload) != nil {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	canonical, err = json.Marshal(payload)
	if err != nil || !bytes.Equal(plaintext, canonical) || validateProtectedPayload(ctx, payload) != nil {
		return ProtectedArchiveMetadata{}, protectedPayload{}, ErrProtectedArchive
	}
	return m, payload, nil
}

func readProtectedFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, ErrProtectedArchive
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() <= 0 || info.Size() > maxProtectedFile {
		return nil, ErrProtectedArchive
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrProtectedArchive
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Mode().Perm()&0077 != 0 || opened.Size() != info.Size() {
		return nil, ErrProtectedArchive
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProtectedFile+1))
	if err != nil || len(data) != int(info.Size()) {
		return nil, ErrProtectedArchive
	}
	return data, nil
}

// LoadProtectedSyntheticRun authenticates and recomputes every archived mock stage.
func LoadProtectedSyntheticRun(ctx context.Context, path string, resolver ProtectedKeyResolver) (ProtectedArchiveMetadata, RunArchive, error) {
	data, err := readProtectedFile(path)
	if err != nil {
		return ProtectedArchiveMetadata{}, RunArchive{}, err
	}
	m, payload, err := decodeProtectedArchive(ctx, data, resolver)
	if err != nil {
		return ProtectedArchiveMetadata{}, RunArchive{}, err
	}
	return m, RunArchive{Manifest: payload.Manifest, Package: payload.Package}, nil
}

// RestoreProtectedSyntheticRun copies only authenticated ciphertext to a fresh target.
func RestoreProtectedSyntheticRun(ctx context.Context, source, target string, resolver ProtectedKeyResolver) (ProtectedArchiveMetadata, error) {
	data, err := readProtectedFile(source)
	if err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	metadata, _, err := decodeProtectedArchive(ctx, data, resolver)
	if err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	if err := writeProtectedArchive(target, data); err != nil {
		return ProtectedArchiveMetadata{}, err
	}
	check, _, err := LoadProtectedSyntheticRun(ctx, target, resolver)
	if err != nil || check != metadata {
		return ProtectedArchiveMetadata{}, ErrProtectedArchive
	}
	return metadata, nil
}

type ProtectedRetentionPolicy struct {
	ExpireAfter time.Duration
}

type ProtectedRetentionDecision struct {
	ArtifactID string
	Path       string
	ExpiresAt  time.Time
	Expired    bool
}

// PlanProtectedRetention authenticates archives but never deletes them.
func PlanProtectedRetention(ctx context.Context, paths []string, now time.Time, policy ProtectedRetentionPolicy, resolver ProtectedKeyResolver) ([]ProtectedRetentionDecision, error) {
	if now.IsZero() || policy.ExpireAfter <= 0 || policy.ExpireAfter > 10*365*24*time.Hour {
		return nil, ErrProtectedArchive
	}
	seen := make(map[string]bool, len(paths))
	out := make([]ProtectedRetentionDecision, 0, len(paths))
	for _, path := range paths {
		if seen[path] {
			return nil, ErrProtectedArchive
		}
		seen[path] = true
		metadata, _, err := LoadProtectedSyntheticRun(ctx, path, resolver)
		if err != nil {
			return nil, err
		}
		expires := metadata.CreatedAt.Add(policy.ExpireAfter)
		out = append(out, ProtectedRetentionDecision{metadata.ArtifactID, path, expires, !now.UTC().Before(expires)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
