// Package crosssource checks invented offline catalog identities against invented MOEX listings.
package crosssource

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/sigaziev/bond-screener/internal/connectors/reference"
	"github.com/sigaziev/bond-screener/internal/connectors/tinvest"
)

const Version = "m3b-offline-cross-source-v1"
const maxObservationAge = 5 * time.Minute

var ErrUnsafe = errors.New("offline cross-source evidence is inconsistent or unbounded")

const (
	Matched      = "MATCHED_REFERENCE_ONLY"
	MissingID    = "MISSING_BROKER_SECONDARY_ID"
	AmbiguousID  = "AMBIGUOUS_BROKER_SECONDARY_ID"
	MissingMOEX  = "MISSING_MOEX_REFERENCE"
	ConflictMOEX = "CONFLICTING_MOEX_REFERENCE"
)

type SelectedCase struct {
	UID      string
	Category string
	Snapshot tinvest.BondMarketSnapshot
}

type Row struct {
	UID              string   `json:"uid"`
	ISIN             string   `json:"isin,omitempty"`
	InBase           bool     `json:"in_base"`
	IdentityState    string   `json:"identity_state"`
	SECID            string   `json:"secid,omitempty"`
	Boards           []string `json:"boards,omitempty"`
	SampleCategory   string   `json:"sample_category,omitempty"`
	SampleQuality    string   `json:"sample_quality,omitempty"`
	OwnerEligibility string   `json:"owner_eligibility"`
}

type Report struct {
	Version              string         `json:"version"`
	Mode                 string         `json:"mode"`
	State                string         `json:"state"`
	AsOf                 time.Time      `json:"as_of"`
	BaseCount            int            `json:"base_count"`
	AllCount             int            `json:"all_count"`
	MOEXRows             int            `json:"moex_rows"`
	MOEXUnmatchedRows    int            `json:"moex_unmatched_rows"`
	MOEXMultiBoardISINs  int            `json:"moex_multi_board_isins"`
	MOEXConflictingISINs int            `json:"moex_conflicting_isins"`
	Counts               map[string]int `json:"identity_counts"`
	Rows                 []Row          `json:"rows"`
	SourceSHA256s        []string       `json:"source_sha256s"`
	Digest               string         `json:"digest"`
	DecisionReady        bool           `json:"decision_ready"`
	Gaps                 []string       `json:"gaps"`
}

func (r Report) String() string {
	return "CrossSourceReport{synthetic identities:REDACTED decision_ready:false}"
}
func (r Report) GoString() string { return r.String() }

func hash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (r Report) ValidDigest() bool {
	want := r.Digest
	r.Digest = ""
	return want != "" && hash(r) == want
}

// Build never infers owner eligibility or historical publication time.
func Build(catalog tinvest.UniverseProjection, listing reference.MOEXSnapshot, cases []SelectedCase, asOf time.Time) (Report, error) {
	if !catalog.IntegrityOK() || !listing.IntegrityOK() || asOf.IsZero() || len(cases) == 0 || len(cases) > 5 {
		return Report{}, ErrUnsafe
	}
	summary := catalog.Summary()
	if summary.Version != tinvest.UniverseContractVersion || summary.Mode != tinvest.ReadOnlyContractMode || summary.State != "COVERAGE_UNKNOWN" || !summary.BoundedResponsesComplete || summary.DecisionReady || summary.OwnerEligibilityKnown ||
		listing.SchemaVersion != reference.SchemaVersion || listing.Mode != "OFFLINE_MOEX_ISS_FIXTURE_PROBE" || listing.DecisionReady || !listing.AsOf.Equal(asOf) || summary.CompletedAt.After(asOf) || summary.AllRetrievedAt.After(asOf) || summary.BaseRetrievedAt.After(asOf) || asOf.Sub(summary.BaseRetrievedAt) > maxObservationAge || asOf.Sub(summary.AllRetrievedAt) > maxObservationAge {
		return Report{}, ErrUnsafe
	}
	for _, page := range listing.RawPages {
		if page.RetrievedAt.After(asOf) || asOf.Sub(page.RetrievedAt) > maxObservationAge {
			return Report{}, ErrUnsafe
		}
	}
	entries := catalog.Entries()
	if len(entries) != summary.AllCount || summary.BaseCount > summary.AllCount {
		return Report{}, ErrUnsafe
	}
	baseUIDs := make([]string, 0, summary.BaseCount)
	allUIDs := make([]string, 0, summary.AllCount)
	byUID := make(map[string]tinvest.UniverseEntry, len(entries))
	isinCount := make(map[string]int)
	figiCount := make(map[string]int)
	for _, entry := range entries {
		if _, exists := byUID[entry.UID]; exists || entry.UID == "" {
			return Report{}, ErrUnsafe
		}
		byUID[entry.UID] = entry
		allUIDs = append(allUIDs, entry.UID)
		if entry.InBase {
			baseUIDs = append(baseUIDs, entry.UID)
		}
		if entry.ISIN != "" {
			isinCount[entry.ISIN]++
		}
		if entry.FIGI != "" {
			figiCount[entry.FIGI]++
		}
	}
	if len(baseUIDs) != summary.BaseCount {
		return Report{}, ErrUnsafe
	}
	moexByISIN := map[string]map[string]map[string]bool{}
	isinBySECID := map[string]map[string]bool{}
	brokerISINs := map[string]bool{}
	for _, entry := range entries {
		if entry.ISIN != "" {
			brokerISINs[entry.ISIN] = true
		}
	}
	unmatchedMOEXRows := 0
	for _, row := range listing.Rows {
		if row.ISIN == "" || row.SECID == "" || row.BOARDID == "" {
			return Report{}, ErrUnsafe
		}
		if !brokerISINs[row.ISIN] {
			unmatchedMOEXRows++
		}
		if moexByISIN[row.ISIN] == nil {
			moexByISIN[row.ISIN] = map[string]map[string]bool{}
		}
		if moexByISIN[row.ISIN][row.SECID] == nil {
			moexByISIN[row.ISIN][row.SECID] = map[string]bool{}
		}
		moexByISIN[row.ISIN][row.SECID][row.BOARDID] = true
		if isinBySECID[row.SECID] == nil {
			isinBySECID[row.SECID] = map[string]bool{}
		}
		isinBySECID[row.SECID][row.ISIN] = true
	}
	samples := map[string]SelectedCase{}
	for _, sample := range cases {
		entry, found := byUID[sample.UID]
		if !found || samples[sample.UID].UID != "" || !validSelectedCase(sample, entry, summary, baseUIDs, allUIDs, asOf) {
			return Report{}, ErrUnsafe
		}
		samples[sample.UID] = sample
	}
	r := Report{Version: Version, Mode: "OFFLINE_SYNTHETIC_RESEARCH", State: "PARTIAL_SYNTHETIC_COVERAGE", AsOf: asOf.UTC(), BaseCount: summary.BaseCount, AllCount: summary.AllCount, MOEXRows: len(listing.Rows), Counts: map[string]int{}, DecisionReady: false,
		Gaps: []string{"OWNER_ELIGIBILITY_UNKNOWN", "PROVIDER_PUBLICATION_TIME_UNKNOWN", "MOEX_LISTING_DATE_NOT_CURRENT_TRADING_PROOF", "SOURCE_RIGHTS_AND_LIVE_COVERAGE_UNVERIFIED", "SELECTED_BOND_TERMS_NOT_DECISION_READY"}}
	r.MOEXUnmatchedRows = unmatchedMOEXRows
	for _, secids := range moexByISIN {
		if len(secids) != 1 {
			r.MOEXConflictingISINs++
			continue
		}
		for secid, boards := range secids {
			if len(isinBySECID[secid]) != 1 {
				r.MOEXConflictingISINs++
			} else if len(boards) > 1 {
				r.MOEXMultiBoardISINs++
			}
		}
	}
	if r.MOEXUnmatchedRows > 0 {
		r.Gaps = append(r.Gaps, "MOEX_ROWS_OUTSIDE_BOUNDED_BROKER_CATALOG")
	}
	if r.MOEXConflictingISINs > 0 {
		r.Gaps = append(r.Gaps, "MOEX_IDENTITY_CONFLICT")
	}
	r.SourceSHA256s = []string{summary.BaseRequestSHA256, summary.BaseResponseSHA256, summary.AllRequestSHA256, summary.AllResponseSHA256, listing.TableSchemaSHA256}
	for _, page := range listing.RawPages {
		r.SourceSHA256s = append(r.SourceSHA256s, page.RequestSHA256, page.ResponseSHA256)
	}
	for _, entry := range entries {
		row := Row{UID: entry.UID, ISIN: entry.ISIN, InBase: entry.InBase, OwnerEligibility: "UNKNOWN"}
		switch {
		case entry.ISIN == "" || entry.FIGI == "":
			row.IdentityState = MissingID
		case isinCount[entry.ISIN] != 1 || figiCount[entry.FIGI] != 1:
			row.IdentityState = AmbiguousID
		case len(moexByISIN[entry.ISIN]) == 0:
			row.IdentityState = MissingMOEX
		case len(moexByISIN[entry.ISIN]) != 1:
			row.IdentityState = ConflictMOEX
		default:
			for secid, boards := range moexByISIN[entry.ISIN] {
				if len(isinBySECID[secid]) != 1 {
					row.IdentityState = ConflictMOEX
					break
				}
				row.IdentityState = Matched
				row.SECID = secid
				for board := range boards {
					row.Boards = append(row.Boards, board)
				}
				slices.Sort(row.Boards)
			}
		}
		if sample, ok := samples[entry.UID]; ok {
			row.SampleCategory = sample.Category
			row.SampleQuality = "FIXTURE_LABEL_NOT_PROVIDER_CLASSIFICATION"
			for _, page := range sample.Snapshot.RawPages {
				r.SourceSHA256s = append(r.SourceSHA256s, page.RequestSHA256, page.ResponseSHA256)
			}
		}
		r.Counts[row.IdentityState]++
		r.Rows = append(r.Rows, row)
	}
	if len(r.Rows) != r.AllCount || countRows(r.Counts) != r.AllCount {
		return Report{}, ErrUnsafe
	}
	slices.Sort(r.SourceSHA256s)
	r.SourceSHA256s = slices.Compact(r.SourceSHA256s)
	r.Digest = hash(r)
	return r, nil
}

func validSelectedCase(sample SelectedCase, entry tinvest.UniverseEntry, summary tinvest.UniverseSummary, baseUIDs, allUIDs []string, asOf time.Time) bool {
	s := sample.Snapshot
	if !s.IntegrityOK() || s.SchemaVersion != tinvest.BondMarketSchemaVersion || s.DecisionReady || s.Mode != "OFFLINE_LOOPBACK_BOND_MARKET_PROBE" || !s.AsOf.Equal(asOf) || s.RetrievedAt.After(asOf) || asOf.Sub(s.RetrievedAt) > maxObservationAge {
		return false
	}
	if s.SelectedUID != sample.UID || s.Bond.UID != sample.UID || s.Bond.FIGI != entry.FIGI || s.Bond.ISIN != entry.ISIN || len(s.RawPages) < 2 {
		return false
	}
	if s.RawPages[0].ResponseSHA256 != summary.BaseResponseSHA256 || s.RawPages[1].ResponseSHA256 != summary.AllResponseSHA256 || !slices.Equal(s.BaseUIDs, baseUIDs) || !slices.Equal(s.AllUIDs, allUIDs) {
		return false
	}
	return validCategory(sample.Category, s, entry)
}

func countRows(counts map[string]int) int {
	total := 0
	for _, n := range counts {
		total += n
	}
	return total
}

func validCategory(category string, s tinvest.BondMarketSnapshot, entry tinvest.UniverseEntry) bool {
	switch category {
	case "SYNTHETIC_OFZ", "SYNTHETIC_CORPORATE_FIXED":
		return true
	case "SYNTHETIC_AMORTIZING":
		return s.Bond.Amortization != nil && *s.Bond.Amortization
	case "SYNTHETIC_OFFER":
		return s.Bond.CallDate != nil
	case "SYNTHETIC_RESTRICTED":
		return !entry.InBase || (s.Bond.QualifiedOnly != nil && *s.Bond.QualifiedOnly) || len(s.Bond.RequiredTests) > 0
	default:
		return false
	}
}
