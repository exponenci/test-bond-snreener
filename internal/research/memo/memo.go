// Package memo keeps AI-authored arguments inside a deterministic evidence and policy boundary.
package memo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	PackVersion      = "m6-evidence-pack-v1"
	SchemaVersion    = "m6-memo-schema-v1"
	ValidatorVersion = "m6-memo-validator-v1"
	MockVersion      = "m6-mock-model-v1"
	maxSources       = 16
	maxFacts         = 64
	maxList          = 32
)

var token = regexp.MustCompile(`^[A-Za-z0-9_.:/+-]{1,96}$`)
var factValue = regexp.MustCompile(`^[A-Z0-9_.+-]{1,64}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var coordinate = regexp.MustCompile(`^(line|page) [0-9]{1,6}(, [A-Za-z0-9_]{1,64})?$`)

// Source is metadata for a separately checksum-verified, retrievable artifact.
// Original document prose is intentionally absent from the model pack.
type Source struct {
	ID            string     `json:"id"`
	URL           string     `json:"url"`
	SHA256        string     `json:"sha256"`
	PublishedAt   time.Time  `json:"published_at"`
	EffectiveFrom time.Time  `json:"effective_from"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty"`
	RetrievedAt   time.Time  `json:"retrieved_at"`
	Retrievable   bool       `json:"retrievable"`
	Synthetic     bool       `json:"synthetic"`
}

// Fact is a reviewed, atomic assertion; values cannot contain instructions.
type Fact struct {
	ID            string     `json:"id"`
	SourceID      string     `json:"source_id"`
	IssuerRef     string     `json:"issuer_ref"`
	Kind          string     `json:"kind"`
	Period        string     `json:"period"`
	Value         string     `json:"value"`
	Unit          string     `json:"unit"`
	Location      string     `json:"location"`
	PublishedAt   time.Time  `json:"published_at"`
	EffectiveFrom time.Time  `json:"effective_from"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty"`
	RetrievedAt   time.Time  `json:"retrieved_at"`
	Verified      bool       `json:"verified"`
	Synthetic     bool       `json:"synthetic"`
}

type MarketItem struct {
	InstrumentRef    string   `json:"instrument_ref"`
	EligibilityState string   `json:"eligibility_state"`
	ReasonCodes      []string `json:"reason_codes"`
}

type PackInput struct {
	CaptureRunID        string       `json:"capture_run_id"`
	AsOf                time.Time    `json:"as_of"`
	IssuerRef           string       `json:"issuer_ref"`
	InstrumentRefs      []string     `json:"instrument_refs"`
	CaptureSHA256       string       `json:"capture_sha256"`
	ScreenSHA256        string       `json:"screen_sha256"`
	ProposalSHA256      string       `json:"proposal_sha256"`
	EvidenceSHA256      string       `json:"evidence_sha256"`
	DossierVersion      string       `json:"dossier_version"`
	ScreenVersion       string       `json:"screen_version"`
	ScreenCoverageState string       `json:"screen_coverage_state"`
	ScreenGaps          []string     `json:"screen_gaps"`
	ProposalVersion     string       `json:"proposal_version"`
	CoverageState       string       `json:"coverage_state"`
	ProposalState       string       `json:"proposal_state"`
	ProposalGaps        []string     `json:"proposal_gaps"`
	DossierGaps         []string     `json:"dossier_gaps"`
	Conflicts           []string     `json:"conflicts"`
	Sources             []Source     `json:"sources"`
	Facts               []Fact       `json:"facts"`
	MarketItems         []MarketItem `json:"market_items"`
}

type Pack struct {
	PackInput
	Version  string `json:"version"`
	Decision string `json:"decision"`
	Hash     string `json:"hash"`
}

func BuildPack(in PackInput) (Pack, error) {
	if !token.MatchString(in.CaptureRunID) || !token.MatchString(in.IssuerRef) || in.AsOf.IsZero() || !digest.MatchString(in.CaptureSHA256) || !digest.MatchString(in.ProposalSHA256) || !digest.MatchString(in.EvidenceSHA256) || !token.MatchString(in.DossierVersion) || !token.MatchString(in.ProposalVersion) || !known(in.CoverageState, "NO_RETRIEVABLE_EVIDENCE", "SOURCE_DISABLED_ACCESS_RIGHTS", "VERIFIED_BUT_STALE_OR_CONFLICTING", "SYNTHETIC_PARTIAL_EVIDENCE", "LEGAL_IDENTITY_UNMAPPED") || in.ProposalState != "ABSTAIN" || !known(in.ScreenCoverageState, "UNAVAILABLE", "UNKNOWN", "SYNTHETIC_PARTIAL", "CONFLICT", "COMPLETE") {
		return Pack{}, errors.New("incomplete memo provenance")
	}
	if in.ScreenSHA256 != "" && !digest.MatchString(in.ScreenSHA256) || in.ScreenVersion != "" && !token.MatchString(in.ScreenVersion) {
		return Pack{}, errors.New("invalid screen provenance")
	}
	if len(in.Sources) > 256 || len(in.Facts) > 1024 || len(in.MarketItems) > maxList || len(in.ProposalGaps) > maxList || len(in.DossierGaps) > maxList || len(in.ScreenGaps) > maxList || len(in.Conflicts) > maxList || len(in.InstrumentRefs) > maxList {
		return Pack{}, errors.New("unbounded memo input")
	}
	in.AsOf = in.AsOf.UTC()
	for _, ref := range in.InstrumentRefs {
		if !token.MatchString(ref) {
			return Pack{}, errors.New("invalid instrument reference")
		}
	}
	in.InstrumentRefs = unique(in.InstrumentRefs)
	in.MarketItems = append([]MarketItem{}, in.MarketItems...)
	refs := map[string]bool{}
	for _, ref := range in.InstrumentRefs {
		refs[ref] = true
	}
	for i := range in.MarketItems {
		item := &in.MarketItems[i]
		if !refs[item.InstrumentRef] || !known(item.EligibilityState, "EXCLUDED", "PROVISIONAL_SCREEN_PASS") || len(item.ReasonCodes) > maxList {
			return Pack{}, errors.New("invalid market item")
		}
		item.ReasonCodes = safeCodes(item.ReasonCodes)
		if item.ReasonCodes == nil {
			return Pack{}, errors.New("unsafe market reason")
		}
	}
	sort.Slice(in.MarketItems, func(i, j int) bool { return in.MarketItems[i].InstrumentRef < in.MarketItems[j].InstrumentRef })
	for i := 1; i < len(in.MarketItems); i++ {
		if in.MarketItems[i].InstrumentRef == in.MarketItems[i-1].InstrumentRef {
			return Pack{}, errors.New("duplicate market item")
		}
	}
	var sources []Source
	excludedSource := false
	for _, s := range in.Sources {
		if !token.MatchString(s.ID) || !digest.MatchString(s.SHA256) || !safeURL(s.URL) || !asKnown(s.PublishedAt, s.EffectiveFrom, s.EffectiveTo, s.RetrievedAt, in.AsOf) || !s.Retrievable || !s.Synthetic {
			excludedSource = true
			continue
		}
		s.PublishedAt, s.EffectiveFrom, s.RetrievedAt = s.PublishedAt.UTC(), s.EffectiveFrom.UTC(), s.RetrievedAt.UTC()
		if s.EffectiveTo != nil {
			t := s.EffectiveTo.UTC()
			s.EffectiveTo = &t
		}
		sources = append(sources, s)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].ID < sources[j].ID })
	if len(sources) > maxSources {
		return Pack{}, errors.New("too many retrievable sources for bounded pack")
	}
	sourceByID := map[string]Source{}
	for _, s := range sources {
		if _, ok := sourceByID[s.ID]; ok {
			return Pack{}, errors.New("duplicate source ID")
		}
		sourceByID[s.ID] = s
	}
	var facts []Fact
	excludedFact := false
	for _, f := range in.Facts {
		s, ok := sourceByID[f.SourceID]
		if !ok || !f.Verified || f.IssuerRef != in.IssuerRef || !f.Synthetic || f.Synthetic != s.Synthetic || !token.MatchString(f.ID) || !token.MatchString(f.Period) || !validFactValue(f) || !safeLocation(f.Location) || !asKnown(f.PublishedAt, f.EffectiveFrom, f.EffectiveTo, f.RetrievedAt, in.AsOf) || f.PublishedAt.Before(s.PublishedAt) || f.RetrievedAt.Before(s.RetrievedAt) {
			excludedFact = true
			continue
		}
		f.PublishedAt, f.EffectiveFrom, f.RetrievedAt = f.PublishedAt.UTC(), f.EffectiveFrom.UTC(), f.RetrievedAt.UTC()
		if f.EffectiveTo != nil {
			t := f.EffectiveTo.UTC()
			f.EffectiveTo = &t
		}
		facts = append(facts, f)
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	if len(facts) > maxFacts {
		return Pack{}, errors.New("too many verified facts for bounded pack")
	}
	for i := 1; i < len(facts); i++ {
		if facts[i].ID == facts[i-1].ID {
			return Pack{}, errors.New("duplicate fact ID")
		}
	}
	conflictingFacts := false
	materialAdverse := false
	for i := 0; i < len(facts); i++ {
		if facts[i].Kind == "PAYMENT_EVENT" && (facts[i].Value == "DEFAULTED" || facts[i].Value == "LATE") || facts[i].Kind == "COVENANT_EVENT" && facts[i].Value == "BREACHED" {
			materialAdverse = true
		}
		for j := i + 1; j < len(facts); j++ {
			if facts[i].Kind == facts[j].Kind && facts[i].Period == facts[j].Period && (facts[i].Value != facts[j].Value || facts[i].Unit != facts[j].Unit) {
				conflictingFacts = true
			}
		}
	}
	in.Sources, in.Facts = sources, facts
	in.ProposalGaps, in.DossierGaps, in.ScreenGaps, in.Conflicts = safeCodes(in.ProposalGaps), safeCodes(in.DossierGaps), safeCodes(in.ScreenGaps), safeCodes(in.Conflicts)
	if in.ProposalGaps == nil || in.DossierGaps == nil || in.ScreenGaps == nil || in.Conflicts == nil {
		return Pack{}, errors.New("unsafe gap or conflict code")
	}
	if excludedSource {
		in.DossierGaps = unique(append(in.DossierGaps, "PACK_SOURCE_EXCLUDED"))
	}
	if excludedFact {
		in.DossierGaps = unique(append(in.DossierGaps, "PACK_FACT_EXCLUDED"))
	}
	if conflictingFacts {
		in.Conflicts = unique(append(in.Conflicts, "PACK_FACT_CONFLICT"))
	}
	if materialAdverse {
		in.DossierGaps = unique(append(in.DossierGaps, "MATERIAL_ADVERSE_EVENT"))
	}
	staleOrUnmapped := strings.Contains(in.CoverageState, "STALE") || in.CoverageState == "LEGAL_IDENTITY_UNMAPPED" || in.CoverageState == "SOURCE_DISABLED_ACCESS_RIGHTS" || hasCode(in.DossierGaps, "STALE_FINANCIAL_PERIOD")
	p := Pack{PackInput: in, Version: PackVersion, Decision: "ABSTAIN"}
	if len(facts) > 0 && len(in.Conflicts) == 0 && !excludedSource && !excludedFact && !materialAdverse && !staleOrUnmapped && !hasCode(in.DossierGaps, "PACK_SOURCE_EXCLUDED") && !hasCode(in.DossierGaps, "PACK_FACT_EXCLUDED") {
		p.Decision = "WATCH"
	}
	p.Hash = packHash(p)
	return p, nil
}

func hasCode(xs []string, code string) bool {
	for _, x := range xs {
		if x == code {
			return true
		}
	}
	return false
}

func known(s string, allowed ...string) bool {
	for _, a := range allowed {
		if s == a {
			return true
		}
	}
	return false
}

func asKnown(pub, eff time.Time, end *time.Time, retrieved, asOf time.Time) bool {
	if pub.IsZero() || eff.IsZero() || retrieved.IsZero() || pub.After(asOf) || eff.After(asOf) || retrieved.After(asOf) || retrieved.Before(pub) {
		return false
	}
	return end == nil || end.After(asOf)
}

func safeURL(s string) bool {
	if len(s) < 4 || len(s) > 256 || strings.ContainsAny(s, "\r\n\t <>\"'`{}") {
		return false
	}
	if strings.ContainsAny(s, "?#@") {
		return false
	}
	if strings.HasPrefix(s, "/") {
		return !strings.HasPrefix(s, "//")
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "fixture") && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func validFactValue(f Fact) bool {
	if !factValue.MatchString(f.Value) {
		return false
	}
	switch f.Kind {
	case "FINANCIAL_DEBT", "FINANCIAL_EBITDA", "FINANCIAL_INTEREST_EXPENSE", "FINANCIAL_OPERATING_CASH_FLOW", "FINANCIAL_CASH", "FINANCIAL_CURRENT_ASSETS", "FINANCIAL_CURRENT_LIABILITIES", "FINANCIAL_DEBT_DUE_12M", "FINANCIAL_DEBT_DUE_24M":
		if f.Unit != "RUB_KOPECKS_IFRS" {
			return false
		}
		n, err := strconv.ParseInt(f.Value, 10, 64)
		return err == nil && strconv.FormatInt(n, 10) == f.Value
	case "RATING":
		return f.Unit == "RATING_ACTION" && (f.Value == "WITHDRAWN" || f.Value == "UPGRADED" || f.Value == "DOWNGRADED")
	case "PAYMENT_EVENT":
		return f.Unit == "EVENT_STATUS" && (f.Value == "DEFAULTED" || f.Value == "LATE" || f.Value == "PAID")
	case "COVENANT_EVENT":
		return f.Unit == "EVENT_STATUS" && (f.Value == "BREACHED" || f.Value == "WAIVED" || f.Value == "CURED")
	}
	return false
}

func safeLocation(s string) bool {
	return coordinate.MatchString(s)
}

func safeCodes(xs []string) []string {
	for _, s := range xs {
		if !token.MatchString(s) {
			return nil
		}
	}
	return unique(xs)
}

func unique(xs []string) []string {
	y := append([]string{}, xs...)
	sort.Strings(y)
	out := y[:0]
	for _, s := range y {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

func packHash(p Pack) string {
	p.Hash = ""
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type Assertion struct {
	ClaimID string `json:"claim_id"`
	Value   string `json:"value"`
	Unit    string `json:"unit"`
}
type Argument struct {
	Code       string      `json:"code"`
	ClaimIDs   []string    `json:"claim_ids"`
	Assertions []Assertion `json:"assertions"`
}
type Contradiction struct {
	LeftClaimID  string `json:"left_claim_id"`
	RightClaimID string `json:"right_claim_id"`
}
type Unknown struct {
	Code string `json:"code"`
}
type Trigger struct {
	Code    string `json:"code"`
	ClaimID string `json:"claim_id,omitempty"`
}
type Citation struct {
	ClaimID  string `json:"claim_id"`
	SourceID string `json:"source_id"`
	URL      string `json:"url"`
	Location string `json:"location"`
}

// Draft deliberately has no free-form factual prose. A future model adapter
// must parse a strict schema before calling Validate.
type Draft struct {
	SchemaVersion  string          `json:"schema_version"`
	Action         string          `json:"action"`
	Bull           []Argument      `json:"bull"`
	Base           []Argument      `json:"base"`
	Bear           []Argument      `json:"bear"`
	Contradictions []Contradiction `json:"contradictions"`
	Unknowns       []Unknown       `json:"unknowns"`
	Invalidation   []Trigger       `json:"invalidation"`
	Citations      []Citation      `json:"citations"`
}

type Result struct {
	State            string   `json:"state"`
	Action           string   `json:"action"`
	Draft            Draft    `json:"draft"`
	ValidationCodes  []string `json:"validation_codes"`
	PackHash         string   `json:"pack_hash"`
	ModelVersion     string   `json:"model_version"`
	ValidatorVersion string   `json:"validator_version"`
	Hash             string   `json:"hash"`
}

type Model interface {
	Generate(context.Context, Pack) (Draft, error)
	Version() string
}

type MockModel struct{}

func (MockModel) Version() string { return MockVersion }
func (MockModel) Generate(ctx context.Context, p Pack) (Draft, error) {
	if err := ctx.Err(); err != nil {
		return Draft{}, err
	}
	d := Draft{SchemaVersion: SchemaVersion, Action: p.Decision, Bull: []Argument{{Code: "EVIDENCE_INSUFFICIENT"}}, Base: []Argument{{Code: "EVIDENCE_INSUFFICIENT"}}, Bear: []Argument{{Code: "EVIDENCE_INSUFFICIENT"}}, Contradictions: []Contradiction{}, Unknowns: []Unknown{}, Invalidation: []Trigger{{Code: "SOURCE_UPDATE"}}, Citations: []Citation{}}
	if p.ProposalState != "READY" {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "POLICY_BLOCK"})
	}
	if len(p.Facts) == 0 {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "NO_VERIFIED_FACTS"})
	}
	if len(p.Conflicts) > 0 {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "CONFLICT"})
	}
	if len(p.DossierGaps)+len(p.ProposalGaps) > 0 {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "RESEARCH_GAP"})
	}
	if len(p.ScreenGaps) > 0 {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "MARKET_GAP"})
	}
	if strings.Contains(p.CoverageState, "STALE") || hasCode(p.DossierGaps, "STALE_FINANCIAL_PERIOD") {
		d.Unknowns = append(d.Unknowns, Unknown{Code: "STALE_EVIDENCE"})
	}
	for _, f := range p.Facts {
		if factConflicted(p.Facts, f) {
			continue
		}
		d.Base = []Argument{{Code: "EVIDENCE_PRESENT", ClaimIDs: []string{f.ID}, Assertions: []Assertion{{ClaimID: f.ID, Value: f.Value, Unit: f.Unit}}}}
		d.Invalidation = append(d.Invalidation, Trigger{Code: "FACT_REVISION", ClaimID: f.ID})
		break
	}
	for _, f := range p.Facts {
		if factConflicted(p.Facts, f) {
			continue
		}
		code, side := templateFor(f)
		if code == "" {
			continue
		}
		a := Argument{Code: code, ClaimIDs: []string{f.ID}, Assertions: []Assertion{{ClaimID: f.ID, Value: f.Value, Unit: f.Unit}}}
		if side == "BASE" {
			if len(d.Base) > 0 && d.Base[0].Code == "EVIDENCE_INSUFFICIENT" {
				d.Base = []Argument{}
			} else if len(d.Base) == 1 && d.Base[0].Code == "EVIDENCE_PRESENT" && len(d.Base[0].ClaimIDs) == 1 && d.Base[0].ClaimIDs[0] == f.ID {
				d.Base = []Argument{}
			}
			d.Base = append(d.Base, a)
		} else if side == "BULL" {
			if len(d.Bull) > 0 && d.Bull[0].Code == "EVIDENCE_INSUFFICIENT" {
				d.Bull = []Argument{}
			}
			d.Bull = append(d.Bull, a)
		} else {
			if len(d.Bear) > 0 && d.Bear[0].Code == "EVIDENCE_INSUFFICIENT" {
				d.Bear = []Argument{}
			}
			d.Bear = append(d.Bear, a)
		}
	}
	for i := 0; i < len(p.Facts); i++ {
		for j := i + 1; j < len(p.Facts); j++ {
			a, b := p.Facts[i], p.Facts[j]
			if a.Kind == b.Kind && a.Period == b.Period && (a.Value != b.Value || a.Unit != b.Unit) {
				d.Contradictions = append(d.Contradictions, Contradiction{LeftClaimID: a.ID, RightClaimID: b.ID})
			}
		}
	}
	used := map[string]bool{}
	for _, args := range [][]Argument{d.Bull, d.Base, d.Bear} {
		for _, a := range args {
			for _, id := range a.ClaimIDs {
				used[id] = true
			}
		}
	}
	for _, c := range d.Contradictions {
		used[c.LeftClaimID], used[c.RightClaimID] = true, true
	}
	for _, t := range d.Invalidation {
		if t.ClaimID != "" {
			used[t.ClaimID] = true
		}
	}
	for _, f := range p.Facts {
		if used[f.ID] {
			for _, s := range p.Sources {
				if s.ID == f.SourceID {
					d.Citations = append(d.Citations, Citation{ClaimID: f.ID, SourceID: s.ID, URL: s.URL, Location: f.Location})
					break
				}
			}
		}
	}
	return d, nil
}

func factConflicted(facts []Fact, f Fact) bool {
	for _, other := range facts {
		if other.ID != f.ID && other.Kind == f.Kind && other.Period == f.Period && (other.Value != f.Value || other.Unit != f.Unit) {
			return true
		}
	}
	return false
}

func templateFor(f Fact) (code, side string) {
	switch {
	case f.Kind == "FINANCIAL_CASH" && f.Unit == "RUB_KOPECKS_IFRS" && positive(f.Value):
		return "REPORTED_CASH", "BASE"
	case f.Kind == "FINANCIAL_OPERATING_CASH_FLOW" && f.Unit == "RUB_KOPECKS_IFRS" && negative(f.Value):
		return "NEGATIVE_OPERATING_CASH_FLOW", "BEAR"
	case f.Kind == "RATING" && f.Unit == "RATING_ACTION" && f.Value == "WITHDRAWN":
		return "RATING_WITHDRAWN", "BEAR"
	case f.Kind == "PAYMENT_EVENT" && f.Unit == "EVENT_STATUS" && f.Value == "DEFAULTED":
		return "PAYMENT_DEFAULT_REPORTED", "BEAR"
	case f.Kind == "PAYMENT_EVENT" && f.Unit == "EVENT_STATUS" && f.Value == "LATE":
		return "PAYMENT_LATE_REPORTED", "BEAR"
	case f.Kind == "COVENANT_EVENT" && f.Unit == "EVENT_STATUS" && f.Value == "BREACHED":
		return "COVENANT_BREACH_REPORTED", "BEAR"
	}
	return "", ""
}

func positive(s string) bool {
	if s == "" || s[0] == '-' || s == "0" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func negative(s string) bool { return len(s) > 1 && s[0] == '-' && positive(s[1:]) }

func resultHash(r Result) string {
	r.Hash = ""
	b, _ := json.Marshal(r)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func Generate(ctx context.Context, p Pack, model Model) Result {
	version := "UNAVAILABLE"
	if model != nil {
		version = model.Version()
	}
	if model == nil || !token.MatchString(version) || packHash(p) != p.Hash {
		return abstain(p, version, "MODEL_OR_PACK_UNAVAILABLE")
	}
	d, err := model.Generate(ctx, p)
	if err != nil {
		return abstain(p, version, "MODEL_FAILURE")
	}
	r, err := Validate(p, d)
	if err != nil {
		return abstain(p, version, "MODEL_OUTPUT_REJECTED")
	}
	r.ModelVersion = version
	r.Hash = resultHash(r)
	return r
}

func abstain(p Pack, version, code string) Result {
	unknown := code
	if code == "MODEL_OR_PACK_UNAVAILABLE" {
		unknown = "MODEL_UNAVAILABLE"
	}
	r := Result{State: "ABSTAIN", Action: "ABSTAIN", Draft: Draft{SchemaVersion: SchemaVersion, Action: "ABSTAIN", Bull: []Argument{}, Base: []Argument{}, Bear: []Argument{}, Contradictions: []Contradiction{}, Unknowns: []Unknown{{Code: "MODEL_FAILURE"}}, Invalidation: []Trigger{}, Citations: []Citation{}}, ValidationCodes: []string{code}, PackHash: p.Hash, ModelVersion: version, ValidatorVersion: ValidatorVersion}
	r.Draft.Unknowns[0].Code = unknown
	r.Hash = resultHash(r)
	return r
}

func fail(format string, args ...any) (Result, error) { return Result{}, fmt.Errorf(format, args...) }
