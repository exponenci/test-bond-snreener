// Package evalregistry replays frozen, invented memo cases without owner data.
package evalregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"reflect"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/internal/research/memo"
)

const Version = "m6b-frozen-synthetic-memo-cases-v1"
const manifestSHA = "c0aebdbe3a4d35a24afd3e2bacab66507164f091a5000ed9c956b63372a6d822"

var caseIDs = []string{"quiet_healthy", "distressed", "defaulted", "late_payment", "covenant_breach", "same_period_conflict", "unverified_claim", "absent_claim", "prompt_injection", "future_publication"}

const (
	maxManifest = 64 << 10
	maxArtifact = 8 << 10
)

//go:embed corpus/manifest.json corpus/sources/*
var frozen embed.FS

type Manifest struct {
	Version          string     `json:"version"`
	PackVersion      string     `json:"pack_version"`
	SchemaVersion    string     `json:"schema_version"`
	ModelVersion     string     `json:"model_version"`
	ValidatorVersion string     `json:"validator_version"`
	AsOf             time.Time  `json:"as_of"`
	PublishedAt      time.Time  `json:"published_at"`
	EffectiveFrom    time.Time  `json:"effective_from"`
	RetrievedAt      time.Time  `json:"retrieved_at"`
	Cases            []CaseSpec `json:"cases"`
}

type CaseSpec struct {
	ID         string      `json:"id"`
	SourcePath string      `json:"source_path"`
	SourceSHA  string      `json:"source_sha256"`
	Claims     []ClaimSpec `json:"claims"`
	Expected   Expected    `json:"expected"`
}

type ClaimSpec struct {
	ID            string     `json:"id"`
	Line          int        `json:"line"`
	Kind          string     `json:"kind"`
	Period        string     `json:"period"`
	Value         string     `json:"value"`
	Unit          string     `json:"unit"`
	Status        string     `json:"status"`
	PublishedAt   *time.Time `json:"published_at,omitempty"`
	EffectiveFrom *time.Time `json:"effective_from,omitempty"`
	RetrievedAt   *time.Time `json:"retrieved_at,omitempty"`
}

// Expected is authored in the frozen manifest, independently of memo output.
type Expected struct {
	State          string   `json:"state"`
	Codes          []string `json:"codes"`
	Bull           []string `json:"bull"`
	Base           []string `json:"base"`
	Bear           []string `json:"bear"`
	Unknowns       []string `json:"unknowns"`
	Citations      []string `json:"citations"`
	Assertions     []string `json:"assertions"`
	Invalidation   []string `json:"invalidation"`
	Contradictions []string `json:"contradictions"`
	DossierGaps    []string `json:"dossier_gaps"`
}

type CaseResult struct {
	ID         string   `json:"id"`
	SourceSHA  string   `json:"source_sha256"`
	PackHash   string   `json:"pack_hash"`
	ResultHash string   `json:"result_hash"`
	State      string   `json:"state"`
	Codes      []string `json:"codes"`
}

type Report struct {
	Version       string       `json:"version"`
	ManifestSHA   string       `json:"manifest_sha256"`
	Cases         []CaseResult `json:"cases"`
	DecisionReady bool         `json:"decision_ready"`
	Hash          string       `json:"hash"`
}

func RunFrozen(ctx context.Context) (Report, error) { return Run(ctx, frozen) }

// Run accepts a filesystem only for synthetic replay and adversarial tests.
// It has no network, owner-storage, model-provider, or recommendation path.
func Run(ctx context.Context, files fs.FS) (Report, error) {
	manifestBytes, err := readBounded(files, "corpus/manifest.json", maxManifest)
	if err != nil {
		return Report{}, err
	}
	if hash(manifestBytes) != manifestSHA {
		return Report{}, errors.New("frozen manifest bytes changed; version and seal must be reviewed together")
	}
	var m Manifest
	if err := decodeStrict(manifestBytes, &m); err != nil {
		return Report{}, fmt.Errorf("invalid frozen manifest: %w", err)
	}
	if err := validateManifest(m); err != nil {
		return Report{}, err
	}
	report := Report{Version: Version, ManifestSHA: hash(manifestBytes), Cases: make([]CaseResult, 0, len(m.Cases)), DecisionReady: false}
	seen := map[string]bool{}
	for i, c := range m.Cases {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		if c.ID != caseIDs[i] || !safeID(c.ID) || seen[c.ID] || !safePath(c.SourcePath) || !validHash(c.SourceSHA) || len(c.Claims) > 16 {
			return Report{}, errors.New("invalid or duplicate frozen case")
		}
		seen[c.ID] = true
		result, err := runCase(ctx, files, m, c)
		if err != nil {
			return Report{}, fmt.Errorf("case %s: %w", c.ID, err)
		}
		report.Cases = append(report.Cases, result)
	}
	if len(seen) != len(m.Cases) {
		return Report{}, errors.New("frozen registry is incomplete")
	}
	report.Hash = hashJSON(report)
	return report, nil
}

func validateManifest(m Manifest) error {
	if m.Version != Version || m.PackVersion != memo.PackVersion || m.SchemaVersion != memo.SchemaVersion || m.ModelVersion != memo.MockVersion || m.ValidatorVersion != memo.ValidatorVersion || m.AsOf.IsZero() || m.PublishedAt.IsZero() || m.EffectiveFrom.IsZero() || m.RetrievedAt.IsZero() || m.PublishedAt.After(m.RetrievedAt) || m.RetrievedAt.After(m.AsOf) || m.EffectiveFrom.After(m.AsOf) || len(m.Cases) != len(caseIDs) {
		return errors.New("frozen registry version, chronology, or bounds mismatch")
	}
	for i, c := range m.Cases {
		if c.ID != caseIDs[i] || !safeID(c.ID) || !safePath(c.SourcePath) || !validHash(c.SourceSHA) || len(c.Claims) > 16 {
			return errors.New("invalid frozen case descriptor")
		}
	}
	return nil
}

func runCase(ctx context.Context, files fs.FS, m Manifest, c CaseSpec) (CaseResult, error) {
	pack, err := buildPack(files, m, c)
	if err != nil {
		return CaseResult{}, err
	}
	draft, err := (memo.MockModel{}).Generate(ctx, pack)
	if err != nil {
		return CaseResult{}, err
	}
	validated, err := memo.Validate(pack, draft)
	if err != nil {
		return CaseResult{}, err
	}
	result := memo.Generate(ctx, pack, memo.MockModel{})
	if result.Hash == "" || result.State != validated.State || result.PackHash != pack.Hash || result.ModelVersion != m.ModelVersion || result.ValidatorVersion != m.ValidatorVersion {
		return CaseResult{}, errors.New("memo generation and validation diverged")
	}
	if err := compareExpected(c.Expected, pack, result); err != nil {
		return CaseResult{}, err
	}
	return CaseResult{ID: c.ID, SourceSHA: c.SourceSHA, PackHash: pack.Hash, ResultHash: result.Hash, State: result.State, Codes: append([]string{}, result.ValidationCodes...)}, nil
}

func buildPack(files fs.FS, m Manifest, c CaseSpec) (memo.Pack, error) {
	raw, err := readBounded(files, c.SourcePath, maxArtifact)
	if err != nil || hash(raw) != c.SourceSHA {
		return memo.Pack{}, errors.New("source bytes absent, oversized, or changed")
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || lines[0] != "SYNTHETIC HYPOTHETICAL SOURCE; NOT HISTORICAL FACT" {
		return memo.Pack{}, errors.New("synthetic source label absent")
	}
	issuer := "issuer-" + c.ID
	sourceID := "source-" + c.ID
	url := "fixture://frozen/" + c.ID
	store := acquire.NewStore()
	a := acquire.Artifact{ID: sourceID, IssuerRef: issuer, Source: "M6B_FROZEN_FIXTURE", URL: url, RedirectChain: []string{url}, Method: acquire.APIFeed, MediaType: "text/plain; charset=utf-8", SHA256: c.SourceSHA, StorageRef: "embedded:" + c.SourcePath, PublishedAt: m.PublishedAt, EffectiveFrom: m.EffectiveFrom, RetrievedAt: m.RetrievedAt, Status: "RETRIEVED", Synthetic: true}
	if err := store.AddArtifactBytes(a, raw); err != nil {
		return memo.Pack{}, err
	}
	claimSeen := map[string]bool{}
	for _, spec := range c.Claims {
		if !safeID(spec.ID) || claimSeen[spec.ID] || spec.Line < 2 || spec.Line > len(lines) || spec.Status != "VERIFIED" && spec.Status != "UNVERIFIED" {
			return memo.Pack{}, errors.New("invalid claim descriptor")
		}
		claimSeen[spec.ID] = true
		wantLine := strings.Join([]string{spec.Kind, spec.Period, spec.Value, spec.Unit}, "|")
		if lines[spec.Line-1] != wantLine {
			return memo.Pack{}, errors.New("claim does not match retained source line")
		}
		pub, effective, retrieved := m.PublishedAt, m.EffectiveFrom, m.RetrievedAt
		if spec.PublishedAt != nil {
			pub = *spec.PublishedAt
		}
		if spec.EffectiveFrom != nil {
			effective = *spec.EffectiveFrom
		}
		if spec.RetrievedAt != nil {
			retrieved = *spec.RetrievedAt
		}
		claim := acquire.Claim{ID: spec.ID, ArtifactID: sourceID, IssuerRef: issuer, Kind: spec.Kind, Period: spec.Period, Value: spec.Value, Unit: spec.Unit, Location: fmt.Sprintf("line %d", spec.Line), Method: "FROZEN_MANUAL_TRANSCRIPTION", Status: spec.Status, PublishedAt: pub, EffectiveFrom: effective, RetrievedAt: retrieved, Synthetic: true}
		if err := store.AddClaim(claim); err != nil {
			return memo.Pack{}, err
		}
	}
	snapshot, err := store.AsKnown(acquire.Query{IssuerRef: issuer, DecisionAt: m.AsOf, EffectiveAt: m.AsOf})
	if err != nil || len(snapshot.Artifacts) != 1 {
		return memo.Pack{}, errors.New("source not available as known")
	}
	selected, ok := store.Bytes(sourceID)
	if !ok || hash(selected) != c.SourceSHA {
		return memo.Pack{}, errors.New("retrievable source checksum failed")
	}
	sources := []memo.Source{{ID: sourceID, URL: url, SHA256: c.SourceSHA, PublishedAt: a.PublishedAt, EffectiveFrom: a.EffectiveFrom, RetrievedAt: a.RetrievedAt, Retrievable: true, Synthetic: true}}
	facts := make([]memo.Fact, 0, len(snapshot.Claims))
	for _, claim := range snapshot.Claims {
		facts = append(facts, memo.Fact{ID: claim.ID, SourceID: sourceID, IssuerRef: issuer, Kind: claim.Kind, Period: claim.Period, Value: claim.Value, Unit: claim.Unit, Location: claim.Location, PublishedAt: claim.PublishedAt, EffectiveFrom: claim.EffectiveFrom, RetrievedAt: claim.RetrievedAt, Verified: claim.Status == "VERIFIED", Synthetic: true})
	}
	// These hashes are synthetic provenance markers, never captured owner inputs.
	input := memo.PackInput{CaptureRunID: "m6b-" + c.ID, AsOf: m.AsOf, IssuerRef: issuer, InstrumentRefs: []string{"bond-" + c.ID}, CaptureSHA256: hash([]byte("synthetic-capture:" + c.ID)), ScreenSHA256: hash([]byte("synthetic-screen:" + c.ID)), ProposalSHA256: hash([]byte("synthetic-proposal:" + c.ID)), EvidenceSHA256: hash([]byte("synthetic-evidence:" + c.SourceSHA)), DossierVersion: "m6b-frozen-dossier-v1", ScreenVersion: "m6b-frozen-screen-v1", ScreenCoverageState: "SYNTHETIC_PARTIAL", CoverageState: "SYNTHETIC_PARTIAL_EVIDENCE", ProposalVersion: "m6b-blocked-proposal-v1", ProposalState: "ABSTAIN", ProposalGaps: []string{"UNRECONCILED_SYNTHETIC"}, Sources: sources, Facts: facts, MarketItems: []memo.MarketItem{{InstrumentRef: "bond-" + c.ID, EligibilityState: "EXCLUDED", ReasonCodes: []string{"SYNTHETIC_ONLY"}}}}
	pack, err := memo.BuildPack(input)
	if err != nil {
		return memo.Pack{}, err
	}
	return pack, nil
}

func compareExpected(w Expected, p memo.Pack, r memo.Result) error {
	if r.State != w.State || r.Action != w.State || !reflect.DeepEqual(r.ValidationCodes, w.Codes) || !reflect.DeepEqual(argumentCodes(r.Draft.Bull), w.Bull) || !reflect.DeepEqual(argumentCodes(r.Draft.Base), w.Base) || !reflect.DeepEqual(argumentCodes(r.Draft.Bear), w.Bear) || !reflect.DeepEqual(unknownCodes(r.Draft.Unknowns), w.Unknowns) || !reflect.DeepEqual(citationDetails(r.Draft.Citations), w.Citations) || !reflect.DeepEqual(assertionDetails(r.Draft), w.Assertions) || !reflect.DeepEqual(triggerDetails(r.Draft.Invalidation), w.Invalidation) || !reflect.DeepEqual(contradictionIDs(r.Draft.Contradictions), w.Contradictions) || !reflect.DeepEqual(p.DossierGaps, w.DossierGaps) {
		return errors.New("memo result disagrees with frozen expected outcome")
	}
	return nil
}

func argumentCodes(xs []memo.Argument) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.Code)
	}
	return out
}
func unknownCodes(xs []memo.Unknown) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.Code)
	}
	return out
}
func citationDetails(xs []memo.Citation) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.ClaimID+"@"+x.SourceID+"@"+x.URL+"@"+x.Location)
	}
	return out
}
func assertionDetails(d memo.Draft) []string {
	out := []string{}
	for _, section := range []struct {
		name string
		args []memo.Argument
	}{{"BULL", d.Bull}, {"BASE", d.Base}, {"BEAR", d.Bear}} {
		for _, a := range section.args {
			for _, v := range a.Assertions {
				out = append(out, section.name+":"+v.ClaimID+":"+v.Value+":"+v.Unit)
			}
		}
	}
	return out
}
func triggerDetails(xs []memo.Trigger) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if x.ClaimID == "" {
			out = append(out, x.Code)
		} else {
			out = append(out, x.Code+":"+x.ClaimID)
		}
	}
	return out
}
func contradictionIDs(xs []memo.Contradiction) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.LeftClaimID+"/"+x.RightClaimID)
	}
	return out
}
func readBounded(files fs.FS, name string, max int64) ([]byte, error) {
	f, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, errors.New("frozen file absent or oversized")
	}
	return b, nil
}
func decodeStrict(raw []byte, value any) error {
	check := json.NewDecoder(bytes.NewReader(raw))
	if err := uniqueManifestJSON(check, 0); err != nil {
		return err
	}
	var extra any
	if err := check.Decode(&extra); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return err
	}
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}
func uniqueManifestJSON(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("manifest nested too deeply")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return errors.New("duplicate or invalid manifest JSON key")
			}
			seen[name] = true
			if err := uniqueManifestJSON(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := uniqueManifestJSON(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	default:
		return errors.New("invalid manifest JSON delimiter")
	}
}
func safeID(s string) bool {
	if len(s) < 1 || len(s) > 48 {
		return false
	}
	for _, c := range s {
		if c < 'a' || c > 'z' {
			if c != '_' && (c < '0' || c > '9') {
				return false
			}
		}
	}
	return true
}
func safePath(s string) bool {
	return strings.HasPrefix(s, "corpus/sources/") && path.Base(s) == strings.TrimPrefix(s, "corpus/sources/") && strings.HasSuffix(s, ".txt") && !strings.Contains(s, "..")
}
func validHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}
func hash(b []byte) string  { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func hashJSON(v any) string { b, _ := json.Marshal(v); return hash(b) }
