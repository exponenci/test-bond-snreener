package tinvest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sort"
	"time"
	"unicode"
)

const (
	UniverseContractVersion = 1
	maxUniverseBodyBytes    = 32 << 20
	maxUniverseRows         = 100000
)

// UniverseSummary is a redacted, mock-contract diagnostic. It never proves
// owner eligibility or complete exchange coverage.
type UniverseSummary struct {
	Version                  int       `json:"version"`
	Mode                     string    `json:"mode"`
	State                    string    `json:"state"`
	BoundedResponsesComplete bool      `json:"bounded_responses_complete"`
	DecisionReady            bool      `json:"decision_ready"`
	OwnerEligibilityKnown    bool      `json:"owner_eligibility_known"`
	BaseCount                int       `json:"base_count"`
	AllCount                 int       `json:"all_count"`
	MissingISINCount         int       `json:"missing_isin_count"`
	MissingFIGICount         int       `json:"missing_figi_count"`
	AmbiguousSecondaryIDs    bool      `json:"ambiguous_secondary_ids"`
	BaseRequestSHA256        string    `json:"base_request_sha256"`
	AllRequestSHA256         string    `json:"all_request_sha256"`
	BaseResponseSHA256       string    `json:"base_response_sha256"`
	AllResponseSHA256        string    `json:"all_response_sha256"`
	BaseRetrievedAt          time.Time `json:"base_retrieved_at"`
	AllRetrievedAt           time.Time `json:"all_retrieved_at"`
	StartedAt                time.Time `json:"started_at"`
	CompletedAt              time.Time `json:"completed_at"`
	Gaps                     []string  `json:"gaps"`
}

type universeBond struct{ uid, figi, isin string }

// parseUniverseBody consumes exactly one full BondsResponse. Bond fields not
// needed for identity are checked for JSON shape/duplicate keys but not copied.
func parseUniverseBody(raw []byte) (map[string]universeBond, bool, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false, ErrUnsafeData
	}
	seenTop := map[string]bool{}
	rows := make(map[string]universeBond)
	secondary := map[string]string{}
	ambiguous := false
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || seenTop[key] {
			return nil, false, ErrUnsafeData
		}
		seenTop[key] = true
		if key != "instruments" {
			// A new response envelope can change completeness semantics.
			return nil, false, ErrUnsafeData
		}
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return nil, false, ErrUnsafeData
		}
		for d.More() {
			if len(rows) >= maxUniverseRows {
				return nil, false, ErrUnsafeData
			}
			r, err := parseUniverseRow(d)
			if err != nil || rows[r.uid].uid != "" {
				return nil, false, ErrUnsafeData
			}
			rows[r.uid] = r
			for _, pair := range [][2]string{{"figi", r.figi}, {"isin", r.isin}} {
				if pair[1] == "" {
					continue
				}
				key := pair[0] + ":" + pair[1]
				if prior := secondary[key]; prior != "" && prior != r.uid {
					ambiguous = true
				}
				secondary[key] = r.uid
			}
		}
		if t, err := d.Token(); err != nil || t != json.Delim(']') {
			return nil, false, ErrUnsafeData
		}
	}
	if !seenTop["instruments"] || len(rows) == 0 {
		return nil, false, ErrUnsafeData
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, false, ErrUnsafeData
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false, ErrUnsafeData
	}
	return rows, ambiguous, nil
}

func parseUniverseRow(d *json.Decoder) (universeBond, error) {
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return universeBond{}, ErrUnsafeData
	}
	var r universeBond
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || seen[key] {
			return universeBond{}, ErrUnsafeData
		}
		seen[key] = true
		switch key {
		case "uid", "figi", "isin":
			var value string
			if err := d.Decode(&value); err != nil || len(value) > 128 {
				return universeBond{}, ErrUnsafeData
			}
			for _, ch := range value {
				if unicode.IsControl(ch) || unicode.IsSpace(ch) {
					return universeBond{}, ErrUnsafeData
				}
			}
			switch key {
			case "uid":
				r.uid = value
			case "figi":
				r.figi = value
			case "isin":
				r.isin = value
			}
		default:
			if err := skipUniqueJSON(d, 0); err != nil {
				return universeBond{}, err
			}
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || r.uid == "" {
		return universeBond{}, ErrUnsafeData
	}
	return r, nil
}

func skipUniqueJSON(d *json.Decoder, depth int) error {
	if depth > 32 {
		return ErrUnsafeData
	}
	t, err := d.Token()
	if err != nil {
		return ErrUnsafeData
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok || seen[key] {
				return ErrUnsafeData
			}
			seen[key] = true
			if err := skipUniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
		if end, err := d.Token(); err != nil || end != json.Delim('}') {
			return ErrUnsafeData
		}
	case json.Delim('['):
		for d.More() {
			if err := skipUniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
		if end, err := d.Token(); err != nil || end != json.Delim(']') {
			return ErrUnsafeData
		}
	case json.Delim('}'), json.Delim(']'):
		return ErrUnsafeData
	}
	return nil
}

// collectUniverseContract is deliberately private: only fake-transport tests
// invoke it. No CLI/browser/owner pipeline can activate a live inventory run.
func (a *ReadOnlyAdapter) collectUniverseContract(ctx context.Context) (UniverseSummary, error) {
	p, err := a.collectUniverseProjectionContract(ctx)
	if err != nil {
		return UniverseSummary{}, err
	}
	return p.Summary(), nil
}

func (a *ReadOnlyAdapter) collectUniverseProjectionContract(ctx context.Context) (UniverseProjection, error) {
	if a == nil || a.probe == nil || a.auth == nil || a.clock == nil || !a.fixtureInjected {
		return UniverseProjection{}, ErrReadOnlyDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var err error
	ctx, err = a.pinCredential(ctx)
	if err != nil {
		return UniverseProjection{}, err
	}
	started := a.clock().UTC()
	basePage, err := a.probe.postLimited(ctx, bondsPath, "", "", map[string]string{"instrumentStatus": "INSTRUMENT_STATUS_BASE"}, maxUniverseBodyBytes)
	if err != nil {
		return UniverseProjection{}, sanitizedReadError(err)
	}
	base, baseAmbiguous, err := parseUniverseBody(basePage.raw)
	if err != nil {
		return UniverseProjection{}, ErrReadOnlyUnsafe
	}
	allPage, err := a.probe.postLimited(ctx, bondsPath, "", "", map[string]string{"instrumentStatus": "INSTRUMENT_STATUS_ALL"}, maxUniverseBodyBytes)
	if err != nil {
		return UniverseProjection{}, sanitizedReadError(err)
	}
	all, allAmbiguous, err := parseUniverseBody(allPage.raw)
	if err != nil {
		return UniverseProjection{}, ErrReadOnlyUnsafe
	}
	for uid, b := range base {
		v, ok := all[uid]
		if !ok || (b.figi != "" && v.figi != "" && b.figi != v.figi) || (b.isin != "" && v.isin != "" && b.isin != v.isin) {
			return UniverseProjection{}, ErrReadOnlyUnsafe
		}
	}
	completed := a.clock().UTC()
	if ctx.Err() != nil {
		return UniverseProjection{}, ErrReadOnlyInterrupted
	}
	if started.IsZero() || basePage.RetrievedAt.Before(started) || allPage.RetrievedAt.Before(basePage.RetrievedAt) || completed.Before(allPage.RetrievedAt) || completed.Sub(started) > 20*time.Second {
		return UniverseProjection{}, ErrReadOnlyUnsafe
	}
	gaps := []string{"NO_PROVIDER_PAGINATION_OR_CATALOG_COMPLETENESS_PROOF", "TOKEN_SCOPE_AND_OWNER_ELIGIBILITY_UNKNOWN", "MOEX_ALL_BOND_COVERAGE_UNKNOWN", "BASE_ALL_NONATOMIC", "NO_PUBLICATION_TIMES", "LIVE_RESPONSE_COMPATIBILITY_UNVERIFIED"}
	ambiguous := baseAmbiguous || allAmbiguous
	if ambiguous {
		gaps = append(gaps, "AMBIGUOUS_SECONDARY_IDENTIFIER_MAPPING")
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
	if missingISIN != 0 || missingFIGI != 0 {
		gaps = append(gaps, "SECONDARY_IDENTIFIER_MAPPING_INCOMPLETE")
	}
	sort.Strings(gaps)
	summary := UniverseSummary{Version: UniverseContractVersion, Mode: ReadOnlyContractMode, State: "COVERAGE_UNKNOWN", BoundedResponsesComplete: true, DecisionReady: false, OwnerEligibilityKnown: false, BaseCount: len(base), AllCount: len(all), MissingISINCount: missingISIN, MissingFIGICount: missingFIGI, AmbiguousSecondaryIDs: ambiguous, BaseRequestSHA256: basePage.RequestSHA256, AllRequestSHA256: allPage.RequestSHA256, BaseResponseSHA256: basePage.ResponseSHA256, AllResponseSHA256: allPage.ResponseSHA256, BaseRetrievedAt: basePage.RetrievedAt, AllRetrievedAt: allPage.RetrievedAt, StartedAt: started, CompletedAt: completed, Gaps: gaps}
	projection := newUniverseProjection(summary, base, all, basePage.raw, allPage.raw)
	if !projection.IntegrityOK() {
		return UniverseProjection{}, ErrReadOnlyUnsafe
	}
	return projection, nil
}
