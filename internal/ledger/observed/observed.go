// Package observed adjudicates bounded, explicitly synthetic ledger observations.
// It has no import, persistence, or owner-decision entry point.
package observed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"

	"github.com/sigaziev/bond-screener/internal/ledger"
)

const Version = "m2b-synthetic-observation-v1"

type Kind string

const (
	Broker      Kind = "BROKER"
	Report      Kind = "REPORT"
	SecurityIn  Kind = "SECURITY_TRANSFER_IN"
	SecurityOut Kind = "SECURITY_TRANSFER_OUT"
)

type Row struct {
	AccountRef              string    `json:"account_ref"`
	ProviderID              string    `json:"provider_id,omitempty"`
	Kind                    string    `json:"kind"`
	InstrumentRef           string    `json:"instrument_ref,omitempty"`
	TransferRef             string    `json:"transfer_ref,omitempty"`
	Units                   int64     `json:"units,omitempty"`
	CashKopecks             int64     `json:"cash_kopecks"`
	PrincipalPerUnitKopecks int64     `json:"principal_per_unit_kopecks,omitempty"`
	EffectiveAt             time.Time `json:"effective_at"`
}

// Source is a canonical synthetic row batch, not an imported broker document.
type Source struct {
	Kind        Kind      `json:"kind"`
	PublishedAt time.Time `json:"published_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	Rows        []Row     `json:"rows"`
	Synthetic   bool      `json:"synthetic"`
}

type RowRef struct {
	SourceSHA256 string `json:"source_sha256"`
	Ordinal      int    `json:"ordinal"`
}

type Observation struct {
	Ref           RowRef    `json:"ref"`
	SourceKind    Kind      `json:"source_kind"`
	PublishedAt   time.Time `json:"published_at"`
	RetrievedAt   time.Time `json:"retrieved_at"`
	VisibleAtAsOf bool      `json:"visible_at_as_of"`
	Row           Row       `json:"row"`
}

// Decision assigns fixture identity explicitly; provider IDs remain attributes.
type Decision struct {
	EventRef     string    `json:"event_ref"`
	Primary      RowRef    `json:"primary"`
	Equivalent   []RowRef  `json:"equivalent,omitempty"`
	Corrects     string    `json:"corrects,omitempty"`
	DistinctFrom []string  `json:"distinct_from,omitempty"`
	ReviewedAt   time.Time `json:"reviewed_at"`
}

type Lot struct {
	EventRef                string    `json:"event_ref"`
	InstrumentRef           string    `json:"instrument_ref"`
	AcquiredAt              time.Time `json:"acquired_at"`
	Units                   int64     `json:"units"`
	BasisKopecks            int64     `json:"basis_kopecks"`
	BasisKnown              bool      `json:"basis_known"`
	PrincipalPerUnitKopecks int64     `json:"principal_per_unit_kopecks"`
}

type Opening struct {
	At          time.Time `json:"at"`
	PublishedAt time.Time `json:"published_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
	SourceRef   string    `json:"source_ref"`
	Complete    bool      `json:"complete"`
	CashKopecks int64     `json:"cash_kopecks"`
	Lots        []Lot     `json:"lots"`
}

type Position struct {
	InstrumentRef string `json:"instrument_ref"`
	Units         int64  `json:"units"`
	BlockedUnits  int64  `json:"blocked_units"`
}

type Snapshot struct {
	At           time.Time  `json:"at"`
	PublishedAt  time.Time  `json:"published_at"`
	RetrievedAt  time.Time  `json:"retrieved_at"`
	SourceRef    string     `json:"source_ref"`
	CashKopecks  int64      `json:"cash_kopecks"`
	Positions    []Position `json:"positions"`
	PendingKnown bool       `json:"pending_known"`
	PendingCount int        `json:"pending_count"`
}

type Account struct {
	Ref      string    `json:"ref"`
	Opening  *Opening  `json:"opening,omitempty"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

type Input struct {
	Version           string     `json:"version"`
	Synthetic         bool       `json:"synthetic"`
	AsOf              time.Time  `json:"as_of"`
	RosterComplete    bool       `json:"roster_complete"`
	RosterSourceRef   string     `json:"roster_source_ref"`
	RosterPublishedAt time.Time  `json:"roster_published_at"`
	RosterRetrievedAt time.Time  `json:"roster_retrieved_at"`
	ExpectedAccounts  []string   `json:"expected_accounts"`
	Accounts          []Account  `json:"accounts"`
	Sources           []Source   `json:"sources"`
	Decisions         []Decision `json:"decisions"`
}

type AccountResult struct {
	Ref                  string `json:"ref"`
	CashKopecks          int64  `json:"cash_kopecks"`
	Lots                 []Lot  `json:"lots"`
	RealizedGrossKopecks int64  `json:"realized_gross_kopecks"`
	CouponsKopecks       int64  `json:"coupons_kopecks"`
	AmortizationKopecks  int64  `json:"amortization_kopecks"`
	FeesKopecks          int64  `json:"fees_kopecks"`
	TaxesKopecks         int64  `json:"taxes_kopecks"`
	ExternalFlowKopecks  int64  `json:"external_flow_kopecks"`
	InternalFlowKopecks  int64  `json:"internal_flow_kopecks"`
}

type Result struct {
	Version                         string           `json:"version"`
	Synthetic                       bool             `json:"synthetic"`
	State                           string           `json:"state"`
	DecisionReady                   bool             `json:"decision_ready"`
	AsOf                            time.Time        `json:"as_of"`
	InputSHA256                     string           `json:"input_sha256"`
	ResultSHA256                    string           `json:"result_sha256"`
	Observations                    []Observation    `json:"observations"`
	SelectedEventRefs               []string         `json:"selected_event_refs"`
	Gaps                            []string         `json:"gaps"`
	Accounts                        []AccountResult  `json:"accounts,omitempty"`
	ConsolidatedCashKopecks         *int64           `json:"consolidated_cash_kopecks,omitempty"`
	ConsolidatedExternalFlowKopecks *int64           `json:"consolidated_external_flow_kopecks,omitempty"`
	ConsolidatedUnits               map[string]int64 `json:"consolidated_units,omitempty"`
	ConsolidatedBasisKopecks        map[string]int64 `json:"consolidated_basis_kopecks,omitempty"`
}

func hash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func inputHash(in Input) string {
	c := in
	c.ExpectedAccounts = append([]string(nil), in.ExpectedAccounts...)
	sort.Strings(c.ExpectedAccounts)
	c.Accounts = append([]Account(nil), in.Accounts...)
	sort.Slice(c.Accounts, func(i, j int) bool { return c.Accounts[i].Ref < c.Accounts[j].Ref })
	c.Sources = append([]Source(nil), in.Sources...)
	sort.Slice(c.Sources, func(i, j int) bool { return hash(c.Sources[i]) < hash(c.Sources[j]) })
	c.Decisions = append([]Decision(nil), in.Decisions...)
	for i := range c.Decisions {
		c.Decisions[i].Equivalent = append([]RowRef(nil), c.Decisions[i].Equivalent...)
		sort.Slice(c.Decisions[i].Equivalent, func(a, b int) bool {
			return refKey(c.Decisions[i].Equivalent[a]) < refKey(c.Decisions[i].Equivalent[b])
		})
		c.Decisions[i].DistinctFrom = append([]string(nil), c.Decisions[i].DistinctFrom...)
		sort.Strings(c.Decisions[i].DistinctFrom)
	}
	sort.Slice(c.Decisions, func(i, j int) bool { return c.Decisions[i].EventRef < c.Decisions[j].EventRef })
	return hash(struct {
		Version string
		Input   Input
	}{Version, c})
}

func availableInput(in Input) Input {
	c := in
	c.Sources = nil
	for _, source := range in.Sources {
		if !source.PublishedAt.After(in.AsOf) && !source.RetrievedAt.After(in.AsOf) {
			c.Sources = append(c.Sources, source)
		}
	}
	c.Decisions = nil
	for _, decision := range in.Decisions {
		if !decision.ReviewedAt.After(in.AsOf) {
			c.Decisions = append(c.Decisions, decision)
		}
	}
	return c
}

func refKey(r RowRef) string { return fmt.Sprintf("%s:%d", r.SourceSHA256, r.Ordinal) }

func knownAt(pub, retrieved, effective, asOf time.Time) bool {
	return !pub.IsZero() && !retrieved.IsZero() && !effective.IsZero() && !pub.After(retrieved) && !pub.After(asOf) && !retrieved.After(asOf) && !effective.After(asOf)
}

func finish(r Result) Result {
	sort.Strings(r.Gaps)
	sort.Strings(r.SelectedEventRefs)
	sort.Slice(r.Observations, func(i, j int) bool { return refKey(r.Observations[i].Ref) < refKey(r.Observations[j].Ref) })
	sort.Slice(r.Accounts, func(i, j int) bool { return r.Accounts[i].Ref < r.Accounts[j].Ref })
	r.ResultSHA256 = hash(r)
	return r
}

func blocked(r Result, code string) Result {
	r.State = "BLOCKED"
	r.Gaps = append(r.Gaps, code)
	r.Accounts = nil
	r.ConsolidatedCashKopecks = nil
	r.ConsolidatedExternalFlowKopecks = nil
	r.ConsolidatedUnits = nil
	r.ConsolidatedBasisKopecks = nil
	return finish(r)
}

func validRow(row Row) bool {
	if row.AccountRef == "" || row.EffectiveAt.IsZero() || row.PrincipalPerUnitKopecks < 0 || row.Units < 0 {
		return false
	}
	switch row.Kind {
	case string(ledger.Buy):
		return row.InstrumentRef != "" && row.Units > 0 && row.CashKopecks < 0 && row.TransferRef == ""
	case string(ledger.Sell):
		return row.InstrumentRef != "" && row.Units > 0 && row.CashKopecks > 0 && row.TransferRef == ""
	case string(ledger.Coupon):
		return row.InstrumentRef != "" && row.Units == 0 && row.CashKopecks > 0 && row.TransferRef == ""
	case string(ledger.Amortize):
		return row.InstrumentRef != "" && row.Units == 0 && row.CashKopecks > 0 && row.PrincipalPerUnitKopecks > 0 && row.TransferRef == ""
	case string(ledger.Fee):
		return row.Units == 0 && row.CashKopecks < 0 && row.TransferRef == ""
	case string(ledger.Tax):
		return row.Units == 0 && row.CashKopecks != 0 && row.TransferRef == ""
	case string(ledger.Deposit), string(ledger.TransferIn):
		return row.Units == 0 && row.CashKopecks > 0 && (row.Kind != string(ledger.TransferIn) || row.TransferRef != "")
	case string(ledger.Withdrawal), string(ledger.TransferOut):
		return row.Units == 0 && row.CashKopecks < 0 && (row.Kind != string(ledger.TransferOut) || row.TransferRef != "")
	case string(SecurityIn), string(SecurityOut):
		return row.InstrumentRef != "" && row.TransferRef != "" && row.Units > 0 && row.CashKopecks == 0
	}
	return false
}

func sameEconomics(a, b Row) bool {
	a.ProviderID, b.ProviderID = "", ""
	return a == b
}

func add(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return 0, errors.New("kopeck overflow")
	}
	return a + b, nil
}

func prorate(total, part, whole int64) (int64, error) {
	if whole <= 0 || part < 0 || part > whole {
		return 0, errors.New("invalid lot allocation")
	}
	n := new(big.Int).Mul(big.NewInt(total), big.NewInt(part))
	n.Quo(n, big.NewInt(whole))
	if !n.IsInt64() {
		return 0, errors.New("lot allocation overflow")
	}
	return n.Int64(), nil
}

func multiply(a, b int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	if !n.IsInt64() {
		return 0, errors.New("kopeck overflow")
	}
	return n.Int64(), nil
}

func gather(sources []Source, expected map[string]bool, asOf time.Time) (map[string]Observation, []Observation, error) {
	observed := map[string]Observation{}
	var rows []Observation
	for _, source := range sources {
		if !source.Synthetic || (source.Kind != Broker && source.Kind != Report) || source.PublishedAt.IsZero() || source.RetrievedAt.Before(source.PublishedAt) || len(source.Rows) == 0 || len(source.Rows) > 256 {
			return nil, nil, errors.New("invalid synthetic source")
		}
		for _, row := range source.Rows {
			if !validRow(row) || !expected[row.AccountRef] || len(row.AccountRef) > 128 || len(row.ProviderID) > 128 || len(row.InstrumentRef) > 128 || len(row.TransferRef) > 128 {
				return nil, nil, errors.New("malformed synthetic row")
			}
		}
		encoded, err := json.Marshal(source)
		if err != nil || len(encoded) > 1<<20 || len(rows)+len(source.Rows) > 512 {
			return nil, nil, errors.New("synthetic source bound exceeded")
		}
		sha := digestBytes(encoded)
		for i, row := range source.Rows {
			ref := RowRef{SourceSHA256: sha, Ordinal: i}
			key := refKey(ref)
			if _, exists := observed[key]; exists {
				return nil, nil, errors.New("duplicate source and ordinal")
			}
			o := Observation{Ref: ref, SourceKind: source.Kind, PublishedAt: source.PublishedAt.UTC(), RetrievedAt: source.RetrievedAt.UTC(), VisibleAtAsOf: knownAt(source.PublishedAt, source.RetrievedAt, row.EffectiveAt, asOf), Row: row}
			observed[key] = o
			rows = append(rows, o)
		}
	}
	return observed, rows, nil
}

func digestBytes(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type selected struct {
	id     string
	row    Row
	source Observation
}

// Evaluate never promotes a fixture to an owner recommendation, even if it reconciles.
func Evaluate(in Input) (Result, error) {
	if len(in.Sources) > 1024 || len(in.Decisions) > 16384 {
		return Result{}, errors.New("synthetic observation envelope bound exceeded")
	}
	in = availableInput(in)
	if in.Version != Version || !in.Synthetic || in.AsOf.IsZero() || len(in.ExpectedAccounts) == 0 || len(in.ExpectedAccounts) > 16 || len(in.Accounts) > 16 || len(in.Sources) > 32 || len(in.Decisions) > 512 {
		return Result{}, errors.New("invalid synthetic observation envelope")
	}
	encoded, err := json.Marshal(in)
	if err != nil || len(encoded) > 4<<20 {
		return Result{}, errors.New("synthetic observation envelope bound exceeded")
	}
	r := Result{Version: Version, Synthetic: true, State: "BLOCKED", AsOf: in.AsOf.UTC(), Observations: []Observation{}, SelectedEventRefs: []string{}, Gaps: []string{}}
	accounts := map[string]Account{}
	expected := map[string]bool{}
	for _, id := range in.ExpectedAccounts {
		if id == "" || expected[id] {
			return Result{}, errors.New("duplicate expected account")
		}
		expected[id] = true
	}
	observed, observations, err := gather(in.Sources, expected, in.AsOf)
	if err != nil {
		return Result{}, err
	}
	r.InputSHA256 = inputHash(in)
	r.Observations = observations
	if !in.RosterComplete || in.RosterSourceRef == "" || !knownAt(in.RosterPublishedAt, in.RosterRetrievedAt, in.RosterPublishedAt, in.AsOf) {
		return blocked(r, "ACCOUNT_ROSTER_INCOMPLETE"), nil
	}
	for _, a := range in.Accounts {
		if !expected[a.Ref] || accounts[a.Ref].Ref != "" {
			return blocked(r, "ACCOUNT_ROSTER_MISMATCH"), nil
		}
		accounts[a.Ref] = a
	}
	if len(accounts) != len(expected) {
		return blocked(r, "ACCOUNT_ROSTER_MISMATCH"), nil
	}
	for _, a := range in.Accounts {
		if a.Opening == nil || !a.Opening.Complete || a.Opening.SourceRef == "" || a.Opening.CashKopecks < 0 || !knownAt(a.Opening.PublishedAt, a.Opening.RetrievedAt, a.Opening.At, in.AsOf) || a.Opening.PublishedAt.Before(a.Opening.At) {
			return blocked(r, "OPENING_UNKNOWN_OR_LATE"), nil
		}
		if a.Snapshot == nil || a.Snapshot.SourceRef == "" || a.Snapshot.CashKopecks < 0 || !knownAt(a.Snapshot.PublishedAt, a.Snapshot.RetrievedAt, a.Snapshot.At, in.AsOf) || a.Snapshot.PublishedAt.Before(a.Snapshot.At) || a.Snapshot.At.Before(a.Opening.At) || !a.Snapshot.PendingKnown || a.Snapshot.PendingCount != 0 || a.Snapshot.Positions == nil {
			return blocked(r, "SNAPSHOT_OR_PENDING_UNKNOWN"), nil
		}
		for _, lot := range a.Opening.Lots {
			if lot.EventRef == "" || lot.InstrumentRef == "" || lot.AcquiredAt.IsZero() || lot.AcquiredAt.After(a.Opening.At) || lot.Units <= 0 || lot.BasisKopecks < 0 || !lot.BasisKnown || lot.PrincipalPerUnitKopecks < 0 {
				return blocked(r, "OPENING_LOT_BASIS_UNKNOWN"), nil
			}
		}
	}
	decisions := map[string]Decision{}
	assigned := map[string]string{}
	active := map[string]selected{}
	for _, d := range in.Decisions {
		if d.EventRef == "" || len(d.EventRef) > 128 || len(d.Equivalent) > 16 || len(d.DistinctFrom) > 16 || d.ReviewedAt.IsZero() {
			return Result{}, errors.New("invalid adjudication")
		}
		if _, exists := decisions[d.EventRef]; exists {
			return blocked(r, "DUPLICATE_LOGICAL_EVENT"), nil
		}
		decisions[d.EventRef] = d
		if d.ReviewedAt.After(in.AsOf) {
			continue
		}
		refs := append([]RowRef{d.Primary}, d.Equivalent...)
		var primary Observation
		for i, ref := range refs {
			o, ok := observed[refKey(ref)]
			if !ok || o.PublishedAt.After(d.ReviewedAt) || o.RetrievedAt.After(d.ReviewedAt) || o.Row.EffectiveAt.After(d.ReviewedAt) || o.Row.EffectiveAt.After(in.AsOf) || assigned[refKey(ref)] != "" {
				return blocked(r, "ADJUDICATION_EVIDENCE_UNAVAILABLE"), nil
			}
			if i == 0 {
				primary = o
			} else if !sameEconomics(primary.Row, o.Row) {
				return blocked(r, "BROKER_REPORT_CONFLICT"), nil
			}
			assigned[refKey(ref)] = d.EventRef
		}
		active[d.EventRef] = selected{id: d.EventRef, row: primary.Row, source: primary}
	}
	for key, o := range observed {
		if !o.PublishedAt.After(in.AsOf) && !o.RetrievedAt.After(in.AsOf) && !o.Row.EffectiveAt.After(in.AsOf) && assigned[key] == "" {
			return blocked(r, "UNADJUDICATED_OBSERVATION"), nil
		}
	}
	children := map[string]string{}
	for id, event := range active {
		d := decisions[id]
		if d.Corrects == "" {
			continue
		}
		old, ok := active[d.Corrects]
		if !ok || old.row.AccountRef != event.row.AccountRef || !decisions[d.Corrects].ReviewedAt.Before(d.ReviewedAt) || children[d.Corrects] != "" {
			return blocked(r, "CORRECTION_ORPHAN_FORK_OR_CYCLE"), nil
		}
		children[d.Corrects] = id
	}
	for id := range active {
		seen := map[string]bool{}
		for at := id; at != ""; at = decisions[at].Corrects {
			if seen[at] {
				return blocked(r, "CORRECTION_ORPHAN_FORK_OR_CYCLE"), nil
			}
			seen[at] = true
		}
	}
	for id := range active {
		for _, other := range decisions[id].DistinctFrom {
			if other == id || active[other].id == "" || decisions[other].ReviewedAt.After(decisions[id].ReviewedAt) {
				return blocked(r, "DISTINCT_ID_EVIDENCE_UNAVAILABLE"), nil
			}
		}
	}
	providerGroups := map[string][]string{}
	for key, id := range assigned {
		o := observed[key]
		if o.Row.ProviderID != "" {
			group := o.Row.AccountRef + "\x00" + o.Row.ProviderID
			providerGroups[group] = append(providerGroups[group], id)
		}
	}
	for _, refs := range providerGroups {
		for i := range refs {
			for j := i + 1; j < len(refs); j++ {
				a, b := refs[i], refs[j]
				if a != b && !contains(decisions[a].DistinctFrom, b) && !contains(decisions[b].DistinctFrom, a) && !correctsAncestor(decisions, a, b) && !correctsAncestor(decisions, b, a) {
					return blocked(r, "PROVIDER_ID_REUSE_UNRESOLVED"), nil
				}
			}
		}
	}
	var chosen []selected
	for id, event := range active {
		if children[id] == "" {
			chosen = append(chosen, event)
			r.SelectedEventRefs = append(r.SelectedEventRefs, id)
		}
	}
	// Event names cannot establish execution order within one account and instant.
	seenTime := map[struct{ account, instant string }]bool{}
	for _, event := range chosen {
		key := struct{ account, instant string }{event.row.AccountRef, event.row.EffectiveAt.UTC().Format(time.RFC3339Nano)}
		if seenTime[key] {
			return blocked(r, "SAME_TIME_ORDER_UNKNOWN"), nil
		}
		seenTime[key] = true
	}
	sort.Slice(chosen, func(i, j int) bool {
		if !chosen[i].row.EffectiveAt.Equal(chosen[j].row.EffectiveAt) {
			return chosen[i].row.EffectiveAt.Before(chosen[j].row.EffectiveAt)
		}
		return chosen[i].id < chosen[j].id
	})
	if code := validateTransfers(chosen); code != "" {
		return blocked(r, code), nil
	}
	results, err := project(in, accounts, chosen)
	if err != nil {
		return blocked(r, "LEDGER_PROJECTION_UNAVAILABLE"), nil
	}
	r.Accounts = results
	var cash, external int64
	for _, a := range results {
		cash, err = add(cash, a.CashKopecks)
		if err != nil {
			return blocked(r, "CONSOLIDATION_OVERFLOW"), nil
		}
		external, err = add(external, a.ExternalFlowKopecks)
		if err != nil {
			return blocked(r, "CONSOLIDATION_OVERFLOW"), nil
		}
	}
	r.ConsolidatedCashKopecks = &cash
	r.ConsolidatedExternalFlowKopecks = &external
	r.ConsolidatedUnits = map[string]int64{}
	r.ConsolidatedBasisKopecks = map[string]int64{}
	for _, a := range results {
		for _, lot := range a.Lots {
			r.ConsolidatedUnits[lot.InstrumentRef], err = add(r.ConsolidatedUnits[lot.InstrumentRef], lot.Units)
			if err != nil {
				return blocked(r, "CONSOLIDATION_OVERFLOW"), nil
			}
			r.ConsolidatedBasisKopecks[lot.InstrumentRef], err = add(r.ConsolidatedBasisKopecks[lot.InstrumentRef], lot.BasisKopecks)
			if err != nil {
				return blocked(r, "CONSOLIDATION_OVERFLOW"), nil
			}
		}
	}
	r.State = "RECONCILED_SYNTHETIC"
	return finish(r), nil
}

func contains(xs []string, target string) bool {
	for _, x := range xs {
		if x == target {
			return true
		}
	}
	return false
}

func correctsAncestor(decisions map[string]Decision, descendant, ancestor string) bool {
	for at := decisions[descendant].Corrects; at != ""; at = decisions[at].Corrects {
		if at == ancestor {
			return true
		}
	}
	return false
}

func validateTransfers(events []selected) string {
	groups := map[string][]selected{}
	for _, e := range events {
		if e.row.Kind == string(ledger.TransferIn) || e.row.Kind == string(ledger.TransferOut) || e.row.Kind == string(SecurityIn) || e.row.Kind == string(SecurityOut) {
			groups[e.row.TransferRef] = append(groups[e.row.TransferRef], e)
		}
	}
	for _, pair := range groups {
		if len(pair) != 2 || pair[0].row.AccountRef == pair[1].row.AccountRef || !pair[0].row.EffectiveAt.Equal(pair[1].row.EffectiveAt) {
			return "TRANSFER_UNPAIRED_OR_UNEQUAL"
		}
		a, b := pair[0].row, pair[1].row
		if a.Kind == string(ledger.TransferOut) {
			a, b = b, a
		}
		if a.Kind == string(ledger.TransferIn) && b.Kind == string(ledger.TransferOut) && a.CashKopecks == -b.CashKopecks {
			continue
		}
		if a.Kind == string(SecurityOut) {
			a, b = b, a
		}
		if a.Kind == string(SecurityIn) && b.Kind == string(SecurityOut) && a.InstrumentRef == b.InstrumentRef && a.Units == b.Units && a.PrincipalPerUnitKopecks == b.PrincipalPerUnitKopecks {
			continue
		}
		return "TRANSFER_UNPAIRED_OR_UNEQUAL"
	}
	return ""
}
