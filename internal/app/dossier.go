package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/internal/research/credit"
	"github.com/sigaziev/bond-screener/internal/research/market"
	"github.com/sigaziev/bond-screener/internal/store"
)

const DossierEngineVersion = "m4-dossier-v1"

type DossierService struct {
	Reader   PortfolioReader
	Evidence *acquire.Store
}

type IssuerDossier struct {
	IssuerRef              string            `json:"issuer_ref"`
	DisplayName            string            `json:"display_name"`
	LegalIdentityState     string            `json:"legal_identity_state"`
	GroupRef               string            `json:"group_ref,omitempty"`
	GroupState             string            `json:"group_state"`
	InstrumentRefs         []string          `json:"instrument_refs"`
	GuarantorRefs          []string          `json:"guarantor_refs"`
	GuarantorStates        map[string]string `json:"guarantor_states"`
	CaptureRunID           string            `json:"capture_run_id"`
	AsOf                   time.Time         `json:"as_of"`
	CaptureFactSHA256      string            `json:"capture_fact_sha256"`
	EvidenceInputSHA256    string            `json:"evidence_input_sha256"`
	EngineVersion          string            `json:"engine_version"`
	Synthetic              bool              `json:"synthetic"`
	CoverageState          string            `json:"coverage_state"`
	Gaps                   []string          `json:"gaps"`
	Conflicts              []string          `json:"conflicts"`
	Evidence               acquire.Snapshot  `json:"evidence"`
	Scorecard              credit.Scorecard  `json:"scorecard"`
	Ratings                []acquire.Claim   `json:"ratings"`
	Events                 []acquire.Claim   `json:"events"`
	MarketSignalState      string            `json:"market_signal_state"`
	MarketObservations     market.Result     `json:"market_observations"`
	RecommendationsAllowed bool              `json:"recommendations_allowed"`
}

type DossierIndex struct {
	CaptureRunID string          `json:"capture_run_id"`
	AsOf         time.Time       `json:"as_of"`
	Synthetic    bool            `json:"synthetic"`
	Dossiers     []IssuerDossier `json:"dossiers"`
}

func (s DossierService) Index(ctx context.Context, runID string) (DossierIndex, error) {
	if s.Evidence == nil {
		return DossierIndex{}, errors.New("issuer evidence repository unavailable")
	}
	capture, facts, _, factHash, err := (PortfolioService{Reader: s.Reader}).load(ctx, runID)
	if err != nil {
		return DossierIndex{}, err
	}
	if capture.Cycle.Mode != "mock" {
		return DossierIndex{}, errors.New("live issuer evidence integration not validated")
	}
	type identity struct {
		name, group, groupState string
		instruments, guarantors []string
		mapped                  bool
	}
	ids := map[string]*identity{}
	issuerForInstrument := map[string]string{}
	for _, f := range facts {
		if f.Kind != store.Instrument {
			continue
		}
		var data struct {
			Instrument string `json:"instrument_ref"`
			Issuer     string `json:"issuer_ref"`
		}
		if json.Unmarshal(f.Data, &data) != nil || data.Instrument == "" {
			return DossierIndex{}, errors.New("invalid instrument identity fact")
		}
		issuer := data.Issuer
		if issuer == "" {
			issuer = "UNMAPPED:" + data.Instrument
		}
		if old := issuerForInstrument[data.Instrument]; old != "" && old != issuer {
			return DossierIndex{}, errors.New("conflicting instrument-to-issuer identity")
		}
		issuerForInstrument[data.Instrument] = issuer
		if ids[issuer] == nil {
			ids[issuer] = &identity{}
		}
		ids[issuer].instruments = append(ids[issuer].instruments, data.Instrument)
	}
	for _, f := range facts {
		switch f.Kind {
		case store.Issuer:
			var data struct {
				Issuer string `json:"issuer_ref"`
				Name   string `json:"display_name"`
			}
			if json.Unmarshal(f.Data, &data) != nil || data.Issuer == "" || data.Issuer != f.EntityKey {
				return DossierIndex{}, errors.New("invalid legal issuer fact")
			}
			if ids[data.Issuer] == nil {
				ids[data.Issuer] = &identity{}
			}
			id := ids[data.Issuer]
			if id.mapped && id.name != data.Name {
				return DossierIndex{}, errors.New("conflicting legal issuer names")
			}
			id.name, id.mapped = data.Name, true
		case store.IssuerGroupMembership:
			var data struct {
				Issuer string `json:"issuer_ref"`
				Group  string `json:"group_ref"`
				Review string `json:"review_state"`
			}
			if json.Unmarshal(f.Data, &data) != nil || data.Issuer == "" {
				return DossierIndex{}, errors.New("invalid issuer group fact")
			}
			if ids[data.Issuer] == nil {
				ids[data.Issuer] = &identity{}
			}
			id := ids[data.Issuer]
			if id.group != "" && id.group != data.Group {
				return DossierIndex{}, errors.New("conflicting issuer group facts")
			}
			id.group, id.groupState = data.Group, data.Review
		case store.Guarantor:
			var data struct {
				Issuer    string `json:"issuer_ref"`
				Guarantor string `json:"guarantor_ref"`
			}
			if json.Unmarshal(f.Data, &data) != nil || data.Issuer == "" || data.Guarantor == "" {
				return DossierIndex{}, errors.New("invalid guarantor fact")
			}
			if ids[data.Issuer] == nil {
				ids[data.Issuer] = &identity{}
			}
			ids[data.Issuer].guarantors = append(ids[data.Issuer].guarantors, data.Guarantor)
		}
	}
	refs := make([]string, 0, len(ids))
	for ref := range ids {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	out := DossierIndex{CaptureRunID: capture.Cycle.RunID, AsOf: capture.Cycle.AsOf, Synthetic: true, Dossiers: make([]IssuerDossier, 0, len(refs))}
	for _, ref := range refs {
		id := ids[ref]
		sort.Strings(id.instruments)
		id.instruments = uniqueStrings(id.instruments)
		sort.Strings(id.guarantors)
		id.guarantors = uniqueStrings(id.guarantors)
		evidence, err := s.Evidence.AsKnown(acquire.Query{IssuerRef: ref, DecisionAt: capture.Cycle.AsOf, EffectiveAt: capture.Cycle.AsOf})
		if err != nil {
			return DossierIndex{}, err
		}
		dossier := IssuerDossier{IssuerRef: ref, DisplayName: id.name, LegalIdentityState: "UNMAPPED", GroupRef: id.group, GroupState: "UNVERIFIED", InstrumentRefs: id.instruments, GuarantorRefs: id.guarantors, GuarantorStates: map[string]string{}, CaptureRunID: capture.Cycle.RunID, AsOf: capture.Cycle.AsOf, CaptureFactSHA256: factHash, EngineVersion: DossierEngineVersion, Synthetic: true, Evidence: evidence, MarketSignalState: "INSUFFICIENT_CROSS_ISSUE_HISTORY", Gaps: []string{}, Conflicts: []string{}, Ratings: []acquire.Claim{}, Events: []acquire.Claim{}, RecommendationsAllowed: false}
		retrievable := map[string]bool{}
		artifactSynthetic := map[string]bool{}
		retrievableIDs := []string{}
		for _, artifact := range evidence.Artifacts {
			artifactSynthetic[artifact.ID] = artifact.Synthetic
			body, ok := s.Evidence.Bytes(artifact.ID)
			if artifact.Synthetic && ok && acquire.ContentSHA256(body) == artifact.SHA256 {
				retrievable[artifact.ID] = true
				retrievableIDs = append(retrievableIDs, artifact.ID)
			} else {
				dossier.Gaps = append(dossier.Gaps, "SOURCE_BYTES_UNAVAILABLE:"+artifact.ID)
			}
		}
		if id.mapped && id.name != "" {
			dossier.LegalIdentityState = "SYNTHETIC_MAPPING"
		} else {
			dossier.Gaps = append(dossier.Gaps, "LEGAL_IDENTITY_UNMAPPED")
		}
		if id.group == "" {
			dossier.GroupState = "MISSING"
			dossier.Gaps = append(dossier.Gaps, "ECONOMIC_GROUP_UNMAPPED")
		}
		var matchingHumanApproval, matchingSyntheticApproval, groupConflict bool
		for _, review := range evidence.Reviews {
			if review.Relation != "GROUP" {
				continue
			}
			if review.Decision == "APPROVE" && dossier.GroupRef != "" && review.TargetRef == dossier.GroupRef {
				if reviewSourcesAvailable(review, retrievable, artifactSynthetic) {
					if review.Synthetic {
						matchingSyntheticApproval = true
					} else {
						matchingHumanApproval = true
					}
				} else {
					dossier.Gaps = append(dossier.Gaps, "GROUP_REVIEW_SOURCE_UNAVAILABLE")
				}
			} else if review.Decision == "REJECT" && review.TargetRef == dossier.GroupRef || review.Decision == "APPROVE" && review.TargetRef != dossier.GroupRef {
				groupConflict = true
			}
		}
		if groupConflict {
			dossier.GroupState = "CONFLICT"
			dossier.Conflicts = append(dossier.Conflicts, "GROUP_REVIEW_CONFLICT")
		} else if matchingHumanApproval {
			dossier.GroupState = "HUMAN_REVIEWED"
		} else if matchingSyntheticApproval {
			dossier.GroupState = "SYNTHETIC_REVIEW_ONLY"
		}
		if dossier.GroupState != "HUMAN_REVIEWED" {
			dossier.Gaps = append(dossier.Gaps, "GROUP_MAPPING_NOT_HUMAN_REVIEWED")
		}
		if id.groupState == "HUMAN_REVIEWED" && dossier.GroupState != "HUMAN_REVIEWED" {
			dossier.Conflicts = append(dossier.Conflicts, "UNBACKED_HUMAN_REVIEW_FLAG")
		}
		for _, guarantor := range id.guarantors {
			var approvedHuman, approvedSynthetic, conflicted bool
			for _, review := range evidence.Reviews {
				if review.Relation != "GUARANTOR" {
					continue
				}
				if review.TargetRef == guarantor && review.Decision == "APPROVE" {
					if reviewSourcesAvailable(review, retrievable, artifactSynthetic) {
						if review.Synthetic {
							approvedSynthetic = true
						} else {
							approvedHuman = true
						}
					} else {
						dossier.Gaps = append(dossier.Gaps, "GUARANTOR_REVIEW_SOURCE_UNAVAILABLE:"+guarantor)
					}
				} else if review.TargetRef == guarantor && review.Decision == "REJECT" || review.TargetRef != guarantor && review.Decision == "APPROVE" {
					conflicted = true
				}
			}
			state := "UNVERIFIED"
			if conflicted {
				state = "CONFLICT"
				dossier.Conflicts = append(dossier.Conflicts, "GUARANTOR_REVIEW_CONFLICT:"+guarantor)
			} else if approvedHuman {
				state = "HUMAN_REVIEWED"
			} else if approvedSynthetic {
				state = "SYNTHETIC_REVIEW_ONLY"
			}
			dossier.GuarantorStates[guarantor] = state
			if state != "HUMAN_REVIEWED" {
				dossier.Gaps = append(dossier.Gaps, "GUARANTOR_MAPPING_NOT_HUMAN_REVIEWED:"+guarantor)
			}
		}
		artifactSource := map[string]string{}
		for _, artifact := range evidence.Artifacts {
			artifactSource[artifact.ID] = artifact.Source
		}
		materialClaims := map[string]acquire.Claim{}
		usableClaims := make([]acquire.Claim, 0, len(evidence.Claims))
		for _, rawClaim := range evidence.Claims {
			c := rawClaim
			if !retrievable[c.ArtifactID] {
				c.Status = "UNRETRIEVABLE_SOURCE"
				dossier.Gaps = append(dossier.Gaps, "UNRETRIEVABLE_CLAIM:"+c.ID)
			}
			usableClaims = append(usableClaims, c)
			switch c.Kind {
			case "RATING":
				dossier.Ratings = append(dossier.Ratings, c)
			case "PAYMENT_EVENT", "COVENANT_EVENT", "DISCLOSURE_EVENT":
				dossier.Events = append(dossier.Events, c)
			}
			if c.Kind == "RATING" || c.Kind == "PAYMENT_EVENT" || c.Kind == "COVENANT_EVENT" {
				if c.Status != "VERIFIED_SYNTHETIC" {
					dossier.Gaps = append(dossier.Gaps, "UNVERIFIED_MATERIAL_CLAIM:"+c.ID)
				}
				key := c.Kind + "\x00" + c.Period + "\x00" + c.EffectiveFrom.Format(time.RFC3339Nano)
				if c.Kind == "RATING" {
					key += "\x00" + artifactSource[c.ArtifactID]
				} // Different rating agencies remain distinct opinions.
				if c.Period == "" {
					dossier.Gaps = append(dossier.Gaps, "MATERIAL_EVENT_IDENTITY_MISSING:"+c.ID)
				}
				if old, exists := materialClaims[key]; exists && old.Value != c.Value {
					dossier.Conflicts = append(dossier.Conflicts, "MATERIAL_CLAIM_CONFLICT:"+c.Kind)
				}
				materialClaims[key] = c
			}
		}
		dossier.Evidence.Claims = usableClaims
		financial := financialFacts(ref, usableClaims, &dossier)
		const maxStatementAge = 18 * 30 * 24 * time.Hour
		card, err := credit.Build(ref, capture.Cycle.AsOf, maxStatementAge, financial)
		if err != nil {
			return DossierIndex{}, err
		}
		dossier.Scorecard = card
		marketConfig := market.DefaultConfig()
		marketResult, err := market.Evaluate(ref, capture.Cycle.AsOf, marketConfig, nil)
		if err != nil {
			return DossierIndex{}, err
		}
		dossier.MarketObservations, dossier.MarketSignalState = marketResult, marketResult.State
		dossier.Gaps = append(dossier.Gaps, card.Gaps...)
		dossier.Conflicts = append(dossier.Conflicts, card.Conflicts...)
		if len(retrievableIDs) == 0 {
			dossier.CoverageState = "NO_RETRIEVABLE_EVIDENCE"
			for _, failure := range evidence.Failures {
				if failure.Code == "SOURCE_RIGHTS_UNVERIFIED" {
					dossier.CoverageState = "SOURCE_DISABLED_ACCESS_RIGHTS"
				}
			}
		} else if len(dossier.Conflicts) > 0 || containsString(dossier.Gaps, "STALE_FINANCIAL_PERIOD") {
			dossier.CoverageState = "VERIFIED_BUT_STALE_OR_CONFLICTING"
		} else {
			dossier.CoverageState = "SYNTHETIC_PARTIAL_EVIDENCE"
		}
		if dossier.LegalIdentityState == "UNMAPPED" {
			dossier.CoverageState = "LEGAL_IDENTITY_UNMAPPED"
		}
		input, err := json.Marshal(struct {
			FactHash             string
			Version              string
			AsOf                 time.Time
			StatementMaxAgeNanos int64
			MarketConfig         market.Config
			RetrievableIDs       []string
			Evidence             acquire.Snapshot
		}{factHash, DossierEngineVersion, capture.Cycle.AsOf, int64(maxStatementAge), marketConfig, retrievableIDs, evidence})
		if err != nil {
			return DossierIndex{}, err
		}
		digest := sha256.Sum256(input)
		dossier.EvidenceInputSHA256 = hex.EncodeToString(digest[:])
		sort.Strings(dossier.Gaps)
		sort.Strings(dossier.Conflicts)
		out.Dossiers = append(out.Dossiers, dossier)
	}
	return out, nil
}

func (s DossierService) Dossier(ctx context.Context, runID, issuerRef string) (IssuerDossier, error) {
	if issuerRef == "" {
		return IssuerDossier{}, errors.New("issuer reference required")
	}
	index, err := s.Index(ctx, runID)
	if err != nil {
		return IssuerDossier{}, err
	}
	for _, d := range index.Dossiers {
		if d.IssuerRef == issuerRef {
			return d, nil
		}
	}
	return IssuerDossier{}, errors.New("issuer not in capture")
}

func (s DossierService) Source(ctx context.Context, runID, issuerRef, artifactID string) ([]byte, acquire.Artifact, error) {
	d, err := s.Dossier(ctx, runID, issuerRef)
	if err != nil {
		return nil, acquire.Artifact{}, err
	}
	for _, a := range d.Evidence.Artifacts {
		if a.ID != artifactID {
			continue
		}
		if !a.Synthetic || a.MediaType != "text/plain" {
			return nil, acquire.Artifact{}, errors.New("external source viewer unavailable; use source URL under approved rights")
		}
		body, ok := s.Evidence.Bytes(a.ID)
		if !ok || acquire.ContentSHA256(body) != a.SHA256 {
			return nil, acquire.Artifact{}, errors.New("source bytes unavailable or checksum mismatch")
		}
		return body, a, nil
	}
	return nil, acquire.Artifact{}, errors.New("artifact not visible at capture as-of")
}

func financialFacts(issuerRef string, claims []acquire.Claim, dossier *IssuerDossier) []credit.Fact {
	out := []credit.Fact{}
	for _, c := range claims {
		if !strings.HasPrefix(c.Kind, "FINANCIAL_") {
			continue
		}
		value, err := strconv.ParseInt(c.Value, 10, 64)
		parts := strings.Split(c.Period, "/")
		if err != nil || len(parts) != 2 || c.Unit != "RUB_KOPECKS_IFRS" {
			dossier.Gaps = append(dossier.Gaps, "INVALID_FINANCIAL_CLAIM:"+c.ID)
			continue
		}
		start, err1 := time.Parse("2006-01-02", parts[0])
		end, err2 := time.Parse("2006-01-02", parts[1])
		if err1 != nil || err2 != nil {
			dossier.Gaps = append(dossier.Gaps, "INVALID_FINANCIAL_PERIOD:"+c.ID)
			continue
		}
		out = append(out, credit.Fact{IssuerRef: issuerRef, Line: credit.Line(strings.TrimPrefix(c.Kind, "FINANCIAL_")), Value: value, Currency: "RUB", Unit: "KOPECKS", Standard: "IFRS", PeriodStart: start, PeriodEnd: end, PublishedAt: c.PublishedAt, EffectiveAt: c.EffectiveFrom, RetrievedAt: c.RetrievedAt, ClaimRef: c.ID, Verified: c.Status == "VERIFIED_SYNTHETIC"})
	}
	return out
}

func uniqueStrings(values []string) []string {
	if len(values) == 0 {
		return values
	}
	n := 1
	for _, v := range values[1:] {
		if v != values[n-1] {
			values[n] = v
			n++
		}
	}
	return values[:n]
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func reviewSourcesAvailable(review acquire.MappingReview, retrievable map[string]bool, artifactSynthetic map[string]bool) bool {
	if len(review.EvidenceIDs) == 0 {
		return false
	}
	for _, id := range review.EvidenceIDs {
		if !retrievable[id] || artifactSynthetic[id] != review.Synthetic {
			return false
		}
	}
	return true
}

// RetryPlan describes an operator action; it never fetches or bypasses source policy.
func RetryPlan(issuerRef, source string) (string, error) {
	if issuerRef == "" || source == "" || len(issuerRef) > 128 || len(source) > 128 {
		return "", errors.New("issuer and source required")
	}
	return fmt.Sprintf("Review source rights and issuer identity for %s; retry %s through an approved adapter, then inspect new dated evidence before use", issuerRef, source), nil
}
