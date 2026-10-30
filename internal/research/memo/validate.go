package memo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DecodeDraft rejects unknown JSON fields and trailing data before semantic validation.
func DecodeDraft(raw []byte) (Draft, error) {
	if len(raw) == 0 || len(raw) > 64<<10 {
		return Draft{}, errors.New("memo JSON absent or oversized")
	}
	// A duplicate key can hide a conflicting action or citation from review.
	check := json.NewDecoder(bytes.NewReader(raw))
	if err := uniqueJSON(check, 0); err != nil {
		return Draft{}, err
	}
	var leftover any
	if err := check.Decode(&leftover); err != io.EOF {
		return Draft{}, errors.New("trailing memo JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var d Draft
	if err := dec.Decode(&d); err != nil {
		return Draft{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Draft{}, errors.New("trailing memo JSON")
	}
	return d, nil
}

func uniqueJSON(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("memo JSON nested too deeply")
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
				return errors.New("duplicate or invalid memo JSON key")
			}
			seen[name] = true
			if err := uniqueJSON(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := uniqueJSON(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	default:
		return errors.New("invalid memo JSON delimiter")
	}
}

func Validate(p Pack, d Draft) (Result, error) {
	if p.Version != PackVersion || p.Hash == "" || packHash(p) != p.Hash || p.Decision != "WATCH" && p.Decision != "ABSTAIN" {
		return fail("invalid or mutated evidence pack")
	}
	canonical, err := BuildPack(p.PackInput)
	if err != nil || canonical.Hash != p.Hash {
		return fail("evidence pack bypasses canonical validation")
	}
	if d.SchemaVersion != SchemaVersion || d.Action != p.Decision {
		return fail("schema or policy action mismatch")
	}
	if len(d.Bull) == 0 || len(d.Base) == 0 || len(d.Bear) == 0 || len(d.Bull) > 8 || len(d.Base) > 8 || len(d.Bear) > 8 || len(d.Contradictions) > 16 || len(d.Unknowns) > 16 || len(d.Invalidation) > 16 || len(d.Citations) > maxFacts {
		return fail("memo sections absent or oversized")
	}
	facts := map[string]Fact{}
	sources := map[string]Source{}
	for _, f := range p.Facts {
		facts[f.ID] = f
	}
	for _, s := range p.Sources {
		sources[s.ID] = s
	}
	referenced := map[string]bool{}
	checkArgs := func(args []Argument, side string) error {
		for _, a := range args {
			switch a.Code {
			case "EVIDENCE_PRESENT", "EVIDENCE_INSUFFICIENT", "REPORTED_CASH", "NEGATIVE_OPERATING_CASH_FLOW", "RATING_WITHDRAWN", "PAYMENT_DEFAULT_REPORTED", "PAYMENT_LATE_REPORTED", "COVENANT_BREACH_REPORTED":
			default:
				return fmt.Errorf("unknown argument template %q", a.Code)
			}
			if len(a.ClaimIDs) > 4 || len(a.Assertions) > 4 {
				return errors.New("argument oversized")
			}
			if a.Code == "EVIDENCE_INSUFFICIENT" {
				if len(a.ClaimIDs) != 0 || len(a.Assertions) != 0 {
					return errors.New("insufficient evidence template has factual claims")
				}
				continue
			}
			if len(a.ClaimIDs) == 0 {
				return errors.New("material argument has no fact")
			}
			if a.Code == "EVIDENCE_PRESENT" && side != "BASE" {
				return errors.New("generic evidence belongs only in base case")
			}
			if a.Code != "EVIDENCE_PRESENT" && len(a.ClaimIDs) != 1 {
				return errors.New("evidence template must name one fact")
			}
			local := map[string]bool{}
			for _, id := range a.ClaimIDs {
				f, ok := facts[id]
				if !ok || local[id] {
					return errors.New("unknown or repeated claim")
				}
				if factConflicted(p.Facts, f) {
					return errors.New("conflicted fact presented as directional or settled evidence")
				}
				if a.Code != "EVIDENCE_PRESENT" {
					code, expectedSide := templateFor(f)
					if code != a.Code || expectedSide != side {
						return errors.New("argument interpretation does not follow fact")
					}
				}
				local[id], referenced[id] = true, true
			}
			for _, v := range a.Assertions {
				f, ok := facts[v.ClaimID]
				if !ok || !local[v.ClaimID] || v.Value != f.Value || v.Unit != f.Unit {
					return errors.New("numeric or unit assertion disagrees with evidence")
				}
			}
		}
		return nil
	}
	for i, args := range [][]Argument{d.Bull, d.Base, d.Bear} {
		side := []string{"BULL", "BASE", "BEAR"}[i]
		if err := checkArgs(args, side); err != nil {
			return Result{}, err
		}
	}
	for _, c := range d.Contradictions {
		a, okA := facts[c.LeftClaimID]
		b, okB := facts[c.RightClaimID]
		if !okA || !okB || a.ID == b.ID || a.Kind != b.Kind || a.Period != b.Period || a.Value == b.Value && a.Unit == b.Unit {
			return fail("invalid contradiction")
		}
		referenced[a.ID], referenced[b.ID] = true, true
	}
	for i := 0; i < len(p.Facts); i++ {
		for j := i + 1; j < len(p.Facts); j++ {
			a, b := p.Facts[i], p.Facts[j]
			if a.Kind != b.Kind || a.Period != b.Period || a.Value == b.Value && a.Unit == b.Unit {
				continue
			}
			found := false
			for _, c := range d.Contradictions {
				if c.LeftClaimID == a.ID && c.RightClaimID == b.ID || c.LeftClaimID == b.ID && c.RightClaimID == a.ID {
					found = true
					break
				}
			}
			if !found {
				return fail("contradictory verified facts omitted")
			}
		}
	}
	if len(p.Conflicts) > 0 && !hasUnknown(d.Unknowns, "CONFLICT") {
		return fail("known conflict omitted")
	}
	if len(p.Facts) == 0 && !hasUnknown(d.Unknowns, "NO_VERIFIED_FACTS") {
		return fail("missing evidence not disclosed")
	}
	if len(p.ScreenGaps) > 0 && !hasUnknown(d.Unknowns, "MARKET_GAP") {
		return fail("market gaps omitted")
	}
	if len(p.DossierGaps)+len(p.ProposalGaps) > 0 && !hasUnknown(d.Unknowns, "RESEARCH_GAP") {
		return fail("research or proposal gaps omitted")
	}
	if p.ProposalState != "READY" && !hasUnknown(d.Unknowns, "POLICY_BLOCK") {
		return fail("proposal policy block omitted")
	}
	if (hasCode(p.DossierGaps, "STALE_FINANCIAL_PERIOD") || strings.Contains(p.CoverageState, "STALE")) && !hasUnknown(d.Unknowns, "STALE_EVIDENCE") {
		return fail("stale evidence not disclosed")
	}
	for _, f := range p.Facts {
		if factConflicted(p.Facts, f) {
			continue
		}
		code, side := templateFor(f)
		if code == "" {
			continue
		}
		if code == "REPORTED_CASH" {
			continue
		} // A cash balance alone is not a mandatory bullish thesis.
		if side == "BEAR" && !hasArgument(d.Bear, code, f.ID) {
			return fail("material adverse evidence omitted")
		}
	}
	for _, u := range d.Unknowns {
		switch u.Code {
		case "POLICY_BLOCK", "NO_VERIFIED_FACTS", "RESEARCH_GAP", "CONFLICT", "STALE_EVIDENCE", "MARKET_GAP":
		default:
			return fail("unknown gap template")
		}
	}
	for _, t := range d.Invalidation {
		switch t.Code {
		case "SOURCE_UPDATE", "FACT_REVISION", "RATING_CHANGE", "PAYMENT_EVENT", "MARKET_PRICE_CHANGE", "POLICY_CHANGE":
		default:
			return fail("unknown invalidation template")
		}
		if t.ClaimID != "" {
			if _, ok := facts[t.ClaimID]; !ok {
				return fail("invalidation refers to unknown fact")
			}
			referenced[t.ClaimID] = true
		}
		if t.Code == "FACT_REVISION" && t.ClaimID == "" {
			return fail("fact revision has no fact")
		}
	}
	seen := map[string]bool{}
	for _, c := range d.Citations {
		f, ok := facts[c.ClaimID]
		if !ok || seen[c.ClaimID] {
			return fail("unknown or repeated citation")
		}
		s, ok := sources[f.SourceID]
		if !ok || c.SourceID != s.ID || c.URL != s.URL || c.Location != f.Location {
			return fail("citation does not resolve to verified source")
		}
		seen[c.ClaimID] = true
	}
	for id := range referenced {
		if !seen[id] {
			return fail("material fact is uncited")
		}
	}
	for id := range seen {
		if !referenced[id] {
			return fail("citation is not used")
		}
	}
	if len(p.Facts) == 0 && d.Action != "ABSTAIN" {
		return fail("no verified facts must abstain")
	}
	r := Result{State: p.Decision, Action: p.Decision, Draft: d, ValidationCodes: []string{"VALIDATED", "HUMAN_REVIEW_REQUIRED"}, PackHash: p.Hash, ValidatorVersion: ValidatorVersion}
	r.Hash = resultHash(r)
	return r, nil
}

func hasUnknown(xs []Unknown, code string) bool {
	for _, x := range xs {
		if x.Code == code {
			return true
		}
	}
	return false
}

func hasArgument(xs []Argument, code, id string) bool {
	for _, a := range xs {
		if a.Code == code && len(a.ClaimIDs) == 1 && a.ClaimIDs[0] == id {
			return true
		}
	}
	return false
}
