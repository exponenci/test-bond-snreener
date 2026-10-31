package riskreview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

const Version = "synthetic-risk-review-v1"

type Kind string

const (
	Propose Kind = "PROPOSE"
	Approve Kind = "APPROVE"
	Revoke  Kind = "REVOKE"
	Correct Kind = "CORRECT"
)

type Evidence struct {
	Locator     string    `json:"locator"`
	Text        string    `json:"text"`
	SHA256      string    `json:"sha256"`
	PublishedAt time.Time `json:"published_at"`
	EffectiveAt time.Time `json:"effective_at"`
	RetrievedAt time.Time `json:"retrieved_at"`
}

type Event struct {
	ID            string    `json:"id"`
	Kind          Kind      `json:"kind"`
	TargetID      string    `json:"target_id,omitempty"`
	SupersedesID  string    `json:"supersedes_id,omitempty"`
	InstrumentRef string    `json:"instrument_ref,omitempty"`
	IssuerRef     string    `json:"issuer_ref,omitempty"`
	Signal        string    `json:"signal,omitempty"`
	Evidence      *Evidence `json:"evidence,omitempty"`
	RecordedAt    time.Time `json:"recorded_at"`
	EffectiveAt   time.Time `json:"effective_at"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
	Reviewer      string    `json:"reviewer,omitempty"`
	ReviewerKind  string    `json:"reviewer_kind,omitempty"`
}

type Journal struct {
	Version   string  `json:"version"`
	Synthetic bool    `json:"synthetic"`
	Events    []Event `json:"events"`
}

type Entry struct {
	InstrumentRef string   `json:"instrument_ref"`
	IssuerRefs    []string `json:"issuer_refs"`
	State         string   `json:"state"`
	ReasonCodes   []string `json:"reason_codes"`
	EvidenceIDs   []string `json:"evidence_ids"`
	ActiveDeny    bool     `json:"active_deny"`
	BuyBlocked    bool     `json:"buy_blocked"`
	DecisionReady bool     `json:"decision_ready"`
}

type Report struct {
	Version               string    `json:"version"`
	Synthetic             bool      `json:"synthetic"`
	AsOf                  time.Time `json:"as_of"`
	RecommendationAllowed bool      `json:"recommendation_allowed"`
	OrdersAllowed         bool      `json:"orders_allowed"`
	InputSHA256           string    `json:"input_sha256"`
	ResultSHA256          string    `json:"result_sha256"`
	Entries               []Entry   `json:"entries"`
	Events                []Event   `json:"events"`
}

func (j Journal) Validate() error {
	if j.Version != Version || !j.Synthetic {
		return errors.New("synthetic versioned journal required")
	}
	ids := map[string]Event{}
	reviewState := map[string]Kind{}
	reviewTime := map[string]time.Time{}
	reviewEffective := map[string]time.Time{}
	for _, e := range j.Events {
		if e.ID == "" || !validUTC(e.RecordedAt) || !validUTC(e.EffectiveAt) {
			return fmt.Errorf("invalid event identity or chronology: %s", e.ID)
		}
		if _, ok := ids[e.ID]; ok {
			return fmt.Errorf("duplicate event: %s", e.ID)
		}
		switch e.Kind {
		case Propose:
			if e.TargetID != "" || e.InstrumentRef == "" || e.IssuerRef == "" || e.Signal != "SEVERE_RISK" || e.Evidence == nil || e.Reviewer != "" || e.ReviewerKind != "" {
				return fmt.Errorf("invalid proposal: %s", e.ID)
			}
			v := e.Evidence
			h := sha256.Sum256([]byte(v.Text))
			if v.Text == "" || v.Locator == "" || v.SHA256 != hex.EncodeToString(h[:]) || !validUTC(v.PublishedAt) || !validUTC(v.EffectiveAt) || !validUTC(v.RetrievedAt) || v.PublishedAt.After(v.RetrievedAt) || v.RetrievedAt.After(e.RecordedAt) || (!e.ExpiresAt.IsZero() && (!validUTC(e.ExpiresAt) || !e.ExpiresAt.After(e.EffectiveAt))) {
				return fmt.Errorf("invalid proposal evidence or expiry: %s", e.ID)
			}
			if e.SupersedesID != "" {
				old, ok := ids[e.SupersedesID]
				if !ok || old.Kind != Propose || old.InstrumentRef != e.InstrumentRef || reviewState[e.SupersedesID] != Correct || !e.RecordedAt.After(reviewTime[e.SupersedesID]) || e.EffectiveAt.Before(reviewEffective[e.SupersedesID]) {
					return fmt.Errorf("invalid correction lineage: %s", e.ID)
				}
			}
		case Approve, Revoke, Correct:
			if e.TargetID == "" || e.SupersedesID != "" || e.InstrumentRef != "" || e.IssuerRef != "" || e.Signal != "" || e.Evidence != nil || e.ExpiresAt != (time.Time{}) || e.Reviewer == "" || e.ReviewerKind != "SYNTHETIC_HUMAN" {
				return fmt.Errorf("invalid review event: %s", e.ID)
			}
			target, ok := ids[e.TargetID]
			if !ok || target.Kind != Propose || !e.RecordedAt.After(target.RecordedAt) || e.EffectiveAt.Before(target.EffectiveAt) {
				return fmt.Errorf("invalid review target or chronology: %s", e.ID)
			}
			if last := reviewState[e.TargetID]; (last != "" && (last != Approve || e.Kind == Approve)) || (e.Kind == Revoke && last != Approve) || (!reviewTime[e.TargetID].IsZero() && !e.RecordedAt.After(reviewTime[e.TargetID])) {
				return fmt.Errorf("invalid review transition: %s", e.ID)
			}
			reviewState[e.TargetID] = e.Kind
			reviewTime[e.TargetID] = e.RecordedAt
			reviewEffective[e.TargetID] = e.EffectiveAt
		default:
			return fmt.Errorf("unknown event kind: %s", e.ID)
		}
		ids[e.ID] = e
	}
	return nil
}

func validUTC(t time.Time) bool { return !t.IsZero() && t.Location() == time.UTC }

// Project is point-in-time research only; even an approved synthetic deny never authorizes a live decision.
func (j Journal) Project(asOf time.Time, instruments []string) (Report, error) {
	if !validUTC(asOf) {
		return Report{}, errors.New("UTC as-of required")
	}
	visible := map[string]Event{}
	visibleEvents := make([]Event, 0, len(j.Events))
	for _, e := range j.Events {
		if e.RecordedAt.After(asOf) || e.EffectiveAt.After(asOf) {
			continue
		}
		if e.Kind == Propose && e.Evidence != nil && (e.Evidence.PublishedAt.After(asOf) || e.Evidence.RetrievedAt.After(asOf) || e.Evidence.EffectiveAt.After(asOf)) {
			continue
		}
		visible[e.ID] = e
		visibleEvents = append(visibleEvents, e)
	}
	if err := (Journal{Version: j.Version, Synthetic: j.Synthetic, Events: visibleEvents}).Validate(); err != nil {
		return Report{}, err
	}
	insts := append([]string(nil), instruments...)
	sort.Strings(insts)
	for i, id := range insts {
		if id == "" || (i > 0 && id == insts[i-1]) {
			return Report{}, errors.New("instrument identifiers must be nonempty and unique")
		}
	}
	report := Report{Version: Version, Synthetic: true, AsOf: asOf, Entries: make([]Entry, 0, len(insts)), Events: visibleEvents}
	input, err := json.Marshal(struct {
		Version     string
		AsOf        time.Time
		Instruments []string
		Events      []Event
	}{Version, asOf, insts, visibleEvents})
	if err != nil {
		return Report{}, err
	}
	inputHash := sha256.Sum256(input)
	report.InputSHA256 = hex.EncodeToString(inputHash[:])
	for _, instrument := range insts {
		entry := Entry{InstrumentRef: instrument, DecisionReady: false, BuyBlocked: true}
		issuers := map[string]bool{}
		correctedIDs := map[string]bool{}
		for _, e := range visibleEvents {
			if e.Kind == Correct {
				correctedIDs[e.TargetID] = true
			}
		}
		var proposals []Event
		for _, e := range j.Events {
			if e.Kind == Propose && e.InstrumentRef == instrument {
				if _, ok := visible[e.ID]; ok {
					proposals = append(proposals, e)
					if !correctedIDs[e.ID] {
						issuers[e.IssuerRef] = true
					}
				}
			}
		}
		for issuer := range issuers {
			entry.IssuerRefs = append(entry.IssuerRefs, issuer)
		}
		sort.Strings(entry.IssuerRefs)
		for _, p := range proposals {
			entry.EvidenceIDs = append(entry.EvidenceIDs, p.ID)
		}
		if len(proposals) == 0 {
			entry.State, entry.ReasonCodes = "UNKNOWN_BLOCK", []string{"NO_VERIFIED_RISK_REVIEW"}
		} else if len(issuers) > 1 {
			entry.State, entry.ReasonCodes = "CONFLICT_BLOCK", []string{"ISSUER_MAPPING_CONFLICT"}
		} else {
			active, pending, expired, revoked, corrected := false, false, false, false, false
			for _, p := range proposals {
				approved, stopped, wasCorrected := false, false, false
				for _, e := range j.Events {
					if _, ok := visible[e.ID]; !ok || e.TargetID != p.ID {
						continue
					}
					switch e.Kind {
					case Approve:
						approved = true
					case Revoke:
						stopped = true
					case Correct:
						stopped, wasCorrected = true, true
					}
				}
				if wasCorrected {
					corrected = true
				} else if stopped {
					revoked = true
				} else if !p.ExpiresAt.IsZero() && !asOf.Before(p.ExpiresAt) {
					expired = true
				} else if approved {
					active = true
				} else {
					pending = true
				}
			}
			switch {
			case active:
				entry.State, entry.ReasonCodes, entry.ActiveDeny = "ACTIVE_DENY", []string{"SYNTHETIC_HUMAN_REVIEWED_SEVERE_RISK"}, true
			case pending:
				entry.State, entry.ReasonCodes = "PENDING_REVIEW_BLOCK", []string{"UNREVIEWED_SEVERE_RISK"}
			case corrected:
				entry.State, entry.ReasonCodes = "CORRECTED_BLOCK", []string{"CORRECTED_SEVERE_RISK_REASSESS"}
			case revoked:
				entry.State, entry.ReasonCodes = "REVOKED_BLOCK", []string{"REVOKED_SEVERE_RISK_REASSESS"}
			case expired:
				entry.State, entry.ReasonCodes = "EXPIRED_BLOCK", []string{"EXPIRED_SEVERE_RISK_REASSESS"}
			}
		}
		report.Entries = append(report.Entries, entry)
	}
	result, err := json.Marshal(report)
	if err != nil {
		return Report{}, err
	}
	resultHash := sha256.Sum256(result)
	report.ResultSHA256 = hex.EncodeToString(resultHash[:])
	return report, nil
}
