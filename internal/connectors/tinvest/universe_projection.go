package tinvest

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// UniverseEntry is a synthetic identity observation, not a tradability decision.
type UniverseEntry struct {
	UID    string `json:"uid"`
	FIGI   string `json:"figi,omitempty"`
	ISIN   string `json:"isin,omitempty"`
	InBase bool   `json:"in_base"`
}

// UniverseProjection retains bounded fake-transport source bytes privately.
type UniverseProjection struct {
	summary UniverseSummary
	entries []UniverseEntry
	baseRaw []byte
	allRaw  []byte
	seal    string
}

func (p UniverseProjection) String() string {
	return "UniverseProjection{synthetic identities:REDACTED}"
}
func (p UniverseProjection) GoString() string { return p.String() }

func (p UniverseProjection) Summary() UniverseSummary {
	s := p.summary
	s.Gaps = slices.Clone(s.Gaps)
	return s
}

func (p UniverseProjection) Entries() []UniverseEntry { return slices.Clone(p.entries) }

func newUniverseProjection(summary UniverseSummary, base, all map[string]universeBond, baseRaw, allRaw []byte) UniverseProjection {
	p := UniverseProjection{summary: summary, baseRaw: slices.Clone(baseRaw), allRaw: slices.Clone(allRaw)}
	for uid, row := range all {
		p.entries = append(p.entries, UniverseEntry{UID: uid, FIGI: row.figi, ISIN: row.isin, InBase: base[uid].uid != ""})
	}
	slices.SortFunc(p.entries, func(a, b UniverseEntry) int {
		if a.UID < b.UID {
			return -1
		}
		if a.UID > b.UID {
			return 1
		}
		return 0
	})
	p.seal = p.projectionSeal()
	return p
}

// SyntheticUniverseProjection parses invented fixture bodies for offline contract tests.
func SyntheticUniverseProjection(baseRaw, allRaw []byte, asOf time.Time) (UniverseProjection, error) {
	if asOf.IsZero() || len(baseRaw) > maxUniverseBodyBytes || len(allRaw) > maxUniverseBodyBytes {
		return UniverseProjection{}, ErrUnsafeData
	}
	base, _, err := parseUniverseBody(baseRaw)
	if err != nil {
		return UniverseProjection{}, err
	}
	all, ambiguous, err := parseUniverseBody(allRaw)
	if err != nil {
		return UniverseProjection{}, err
	}
	for uid, row := range base {
		other, ok := all[uid]
		if !ok || (row.figi != "" && other.figi != "" && row.figi != other.figi) || (row.isin != "" && other.isin != "" && row.isin != other.isin) {
			return UniverseProjection{}, ErrUnsafeData
		}
	}
	for uid, row := range all {
		if !strings.HasPrefix(uid, "synthetic-") || (row.figi != "" && !strings.HasPrefix(row.figi, "SYN")) || (row.isin != "" && !strings.HasPrefix(row.isin, "RU000SYN")) {
			return UniverseProjection{}, ErrUnsafeData
		}
	}
	missingISIN, missingFIGI := 0, 0
	for _, row := range all {
		if row.isin == "" {
			missingISIN++
		}
		if row.figi == "" {
			missingFIGI++
		}
	}
	gaps := []string{"SYNTHETIC_RAW_FIXTURE_NOT_PROVIDER_PROOF", "NO_PUBLICATION_TIMES", "OWNER_ELIGIBILITY_UNKNOWN"}
	if ambiguous {
		gaps = append(gaps, "AMBIGUOUS_SECONDARY_IDENTIFIER_MAPPING")
	}
	if missingISIN != 0 || missingFIGI != 0 {
		gaps = append(gaps, "SECONDARY_IDENTIFIER_MAPPING_INCOMPLETE")
	}
	slices.Sort(gaps)
	summary := UniverseSummary{Version: UniverseContractVersion, Mode: ReadOnlyContractMode, State: "COVERAGE_UNKNOWN", BoundedResponsesComplete: true, DecisionReady: false, OwnerEligibilityKnown: false,
		BaseCount: len(base), AllCount: len(all), AmbiguousSecondaryIDs: ambiguous, MissingISINCount: missingISIN, MissingFIGICount: missingFIGI,
		BaseRequestSHA256: digest([]byte("synthetic-base-request")), AllRequestSHA256: digest([]byte("synthetic-all-request")), BaseResponseSHA256: digest(baseRaw), AllResponseSHA256: digest(allRaw),
		BaseRetrievedAt: asOf.UTC(), AllRetrievedAt: asOf.UTC(), StartedAt: asOf.UTC(), CompletedAt: asOf.UTC(), Gaps: gaps}
	projection := newUniverseProjection(summary, base, all, baseRaw, allRaw)
	if !projection.IntegrityOK() {
		return UniverseProjection{}, ErrUnsafeData
	}
	return projection, nil
}

func (p UniverseProjection) projectionSeal() string {
	b, err := json.Marshal(struct {
		Summary UniverseSummary
		Entries []UniverseEntry
	}{p.summary, p.entries})
	if err != nil {
		return ""
	}
	return digest(b)
}

// IntegrityOK rechecks retained raw bodies and their typed projection.
func (p UniverseProjection) IntegrityOK() bool {
	if p.seal == "" || p.projectionSeal() != p.seal || len(p.baseRaw) == 0 || len(p.allRaw) == 0 || digest(p.baseRaw) != p.summary.BaseResponseSHA256 || digest(p.allRaw) != p.summary.AllResponseSHA256 || len(p.entries) != p.summary.AllCount {
		return false
	}
	base, _, err := parseUniverseBody(p.baseRaw)
	if err != nil || len(base) != p.summary.BaseCount {
		return false
	}
	all, _, err := parseUniverseBody(p.allRaw)
	if err != nil || len(all) != p.summary.AllCount {
		return false
	}
	for i, entry := range p.entries {
		if i > 0 && p.entries[i-1].UID >= entry.UID {
			return false
		}
		row, ok := all[entry.UID]
		if !ok || row.figi != entry.FIGI || row.isin != entry.ISIN || (base[entry.UID].uid != "") != entry.InBase {
			return false
		}
	}
	return true
}
