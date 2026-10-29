// Package bridge assembles synthetic provider probes into retrieval-only research.
// It never produces decision-grade canonical facts or persists account payloads.
package bridge

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"time"
)

const Version = "m1e-retrieval-research-v1"
const PublicationUnknown = "UNKNOWN"

var ErrUnsafe = errors.New("synthetic research bridge rejected inconsistent source evidence")

// RawRecord keeps source bytes private in this research bundle.
type RawRecord struct {
	Provider, Resource, AccountScope string
	RequestSHA256, ResponseSHA256    string
	RetrievedAt                      time.Time
	raw                              []byte
}

func (r RawRecord) String() string   { return "RawRecord{raw:REDACTED account:REDACTED}" }
func (r RawRecord) GoString() string { return r.String() }

// Observation is a non-decision projection. A source event date is not publication.
type Observation struct {
	Kind, EntityKey, Provider, Resource, AccountScope string
	SourceHashes                                      []string
	RetrievedAt                                       time.Time
	EffectiveAt                                       *time.Time
	PublishedAt                                       *time.Time
	PublicationQuality                                string
	Data                                              json.RawMessage
	SHA256                                            string
	DecisionReady                                     bool
}

func (o Observation) String() string {
	return "Observation{data:REDACTED account:REDACTED publication:UNKNOWN}"
}
func (o Observation) GoString() string { return o.String() }

type Summary struct {
	Version, Mode, State string
	AsOf                 time.Time
	AccountCount         int
	RawCount             int
	ObservationCount     int
	Digest               string
	DecisionReady        bool
	Gaps                 []string
}

type Bundle struct {
	asOf         time.Time
	accountCount int
	raw          []RawRecord
	observations []Observation
	gaps         []string
	digest       string
}

func (b Bundle) String() string {
	return "Bundle{synthetic retrieval-only account:REDACTED raw:REDACTED}"
}
func (b Bundle) GoString() string { return b.String() }

func hash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func (b Bundle) Summary() Summary {
	return Summary{Version: Version, Mode: "SYNTHETIC_OFFLINE_RESEARCH", State: "RECONCILIATION_UNPROVEN", AsOf: b.asOf,
		AccountCount: b.accountCount, RawCount: len(b.raw), ObservationCount: len(b.observations), Digest: b.digest,
		DecisionReady: false, Gaps: append([]string(nil), b.gaps...)}
}

// AvailableAt is a retrieval-time research view, not a historical decision query.
// It retains every differing observation instead of selecting a correction winner.
func (b Bundle) AvailableAt(t time.Time) []Observation {
	if t.IsZero() {
		return nil
	}
	out := make([]Observation, 0, len(b.observations))
	for _, o := range b.observations {
		if o.RetrievedAt.After(t) {
			continue
		}
		o.Data = append(json.RawMessage(nil), o.Data...)
		o.SourceHashes = append([]string(nil), o.SourceHashes...)
		if o.EffectiveAt != nil {
			x := *o.EffectiveAt
			o.EffectiveAt = &x
		}
		out = append(out, o)
	}
	return out
}

// Verify checks copied raw bytes and a deterministic research projection digest.
func (b Bundle) Verify() error {
	for _, r := range b.raw {
		if hash(r.raw) != r.ResponseSHA256 {
			return ErrUnsafe
		}
	}
	for _, o := range b.observations {
		if o.PublicationQuality != PublicationUnknown || o.PublishedAt != nil || o.DecisionReady || hashObservation(o) != o.SHA256 {
			return ErrUnsafe
		}
	}
	if bundleHash(b.asOf, b.accountCount, b.raw, b.observations, b.gaps) != b.digest {
		return ErrUnsafe
	}
	return nil
}

func hashObservation(o Observation) string {
	x := struct {
		Version, Kind, EntityKey, Provider, Resource, AccountScope string
		SourceHashes                                               []string
		RetrievedAt                                                time.Time
		EffectiveAt                                                *time.Time
		Data                                                       json.RawMessage
	}{Version, o.Kind, o.EntityKey, o.Provider, o.Resource, o.AccountScope, o.SourceHashes, o.RetrievedAt, o.EffectiveAt, o.Data}
	b, _ := json.Marshal(x)
	return hash(b)
}

func bundleHash(asOf time.Time, accountCount int, raw []RawRecord, facts []Observation, gaps []string) string {
	type rawRef struct {
		Provider, Resource, Scope, Request, Response string
		Retrieved                                    time.Time
	}
	refs := make([]rawRef, len(raw))
	for i, r := range raw {
		refs[i] = rawRef{r.Provider, r.Resource, r.AccountScope, r.RequestSHA256, r.ResponseSHA256, r.RetrievedAt}
	}
	ids := make([]string, len(facts))
	for i, f := range facts {
		ids[i] = f.SHA256
	}
	b, _ := json.Marshal(struct {
		Version      string
		AsOf         time.Time
		AccountCount int
		Raw          []rawRef
		Facts, Gaps  []string
	}{Version, asOf, accountCount, refs, ids, gaps})
	return hash(b)
}

type builder struct {
	asOf  time.Time
	raw   []RawRecord
	facts []Observation
	gaps  map[string]bool
}

func (w *builder) gap(code string) { w.gaps[code] = true }

func (w *builder) rawPage(provider, resource, scope, request, response string, retrieved time.Time, data []byte) error {
	if len(w.raw) >= 300 || len(data) == 0 || len(data) > 4<<20 || retrieved.IsZero() || retrieved.After(w.asOf) || hash(data) != response || len(request) != 64 {
		return ErrUnsafe
	}
	w.raw = append(w.raw, RawRecord{provider, resource, scope, request, response, retrieved.UTC(), append([]byte(nil), data...)})
	return nil
}

func (w *builder) fact(kind, key, provider, resource, scope string, hashes []string, retrieved time.Time, effective *time.Time, data any) error {
	if len(w.facts) >= 20000 || kind == "" || key == "" || provider == "" || resource == "" || len(hashes) == 0 || retrieved.IsZero() || retrieved.After(w.asOf) {
		return ErrUnsafe
	}
	for _, h := range hashes {
		found := false
		for _, r := range w.raw {
			if r.Provider == provider && r.AccountScope == scope && sourceMatches(provider, resource, r.Resource) && r.ResponseSHA256 == h && !r.RetrievedAt.After(retrieved) {
				found = true
				break
			}
		}
		if !found {
			return ErrUnsafe
		}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return ErrUnsafe
	}
	o := Observation{Kind: kind, EntityKey: key, Provider: provider, Resource: resource, AccountScope: scope,
		SourceHashes: append([]string(nil), hashes...), RetrievedAt: retrieved.UTC(), PublicationQuality: PublicationUnknown, Data: payload}
	if effective != nil {
		t := effective.UTC()
		o.EffectiveAt = &t
	}
	o.SHA256 = hashObservation(o)
	w.facts = append(w.facts, o)
	return nil
}

func sourceMatches(provider, factResource, rawResource string) bool {
	if provider == "MOEX" {
		return factResource == "listing" && rawResource == "/iss/statistics/engines/stock/securitieslisting.json"
	}
	if provider == "CBR" {
		return factResource == rawResource && factResource == "SYNTHETIC_MANUAL_TABLE_TRANSCRIPTION_NOT_CBR_RESPONSE"
	}
	if provider != "TINVEST" {
		return false
	}
	for _, suffix := range tinvestSourceSuffixes[factResource] {
		if len(rawResource) >= len(suffix) && rawResource[len(rawResource)-len(suffix):] == suffix {
			return true
		}
	}
	return false
}

var tinvestSourceSuffixes = map[string][]string{
	"accounts": {"/GetAccounts"}, "positions": {"/GetPositions"}, "orders": {"/GetOrders"}, "operations": {"/GetOperationsByCursor"},
	"bond_by": {"/BondBy"}, "coupons": {"/GetBondCoupons"}, "bond_events": {"/GetBondEvents"},
	"accrued": {"/GetAccruedInterests"}, "order_book": {"/GetOrderBook"},
	"derived_price":  {"/Bonds", "/BondBy", "/GetBondCoupons", "/GetBondEvents", "/GetAccruedInterests", "/GetOrderBook", "/GetTradingStatus"},
	"reconciliation": {"/GetPositions", "/GetOrders", "/GetOperationsByCursor"},
}

func mulExact(a, b int64) (int64, bool) {
	x := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return x.Int64(), x.IsInt64()
}

// feeNumerator expresses provisional four basis points as kopecks/2500.
// No broker-specific kopeck rounding is assumed.
func feeNumerator(dirtyPerPiece, pieces int64) (int64, bool) { return mulExact(dirtyPerPiece, pieces) }

func sortedGaps(gaps map[string]bool) []string {
	out := make([]string, 0, len(gaps))
	for code := range gaps {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

func (w *builder) finish() (Bundle, error) {
	sort.Slice(w.raw, func(i, j int) bool {
		a, b := w.raw[i], w.raw[j]
		for _, pair := range [][2]string{{a.Provider, b.Provider}, {a.AccountScope, b.AccountScope}, {a.Resource, b.Resource}, {a.RetrievedAt.Format(time.RFC3339Nano), b.RetrievedAt.Format(time.RFC3339Nano)}, {a.ResponseSHA256, b.ResponseSHA256}, {a.RequestSHA256, b.RequestSHA256}} {
			if n := cmp.Compare(pair[0], pair[1]); n != 0 {
				return n < 0
			}
		}
		return false
	})
	sort.Slice(w.facts, func(i, j int) bool {
		a, b := w.facts[i], w.facts[j]
		for _, pair := range [][2]string{{a.Provider, b.Provider}, {a.AccountScope, b.AccountScope}, {a.Kind, b.Kind}, {a.EntityKey, b.EntityKey}, {a.RetrievedAt.Format(time.RFC3339Nano), b.RetrievedAt.Format(time.RFC3339Nano)}, {a.SHA256, b.SHA256}} {
			if n := cmp.Compare(pair[0], pair[1]); n != 0 {
				return n < 0
			}
		}
		return false
	})
	if len(w.facts) > 20000 {
		return Bundle{}, ErrUnsafe
	}
	b := Bundle{asOf: w.asOf, accountCount: 2, raw: w.raw, observations: w.facts, gaps: sortedGaps(w.gaps)}
	b.digest = bundleHash(b.asOf, b.accountCount, b.raw, b.observations, b.gaps)
	return b, b.Verify()
}
