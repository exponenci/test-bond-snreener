package riskreview

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func fixtureTime(day int) time.Time { return time.Date(2026, time.October, day, 12, 0, 0, 0, time.UTC) }

func fixtureEvidence(text string, day int) *Evidence {
	h := sha256.Sum256([]byte(text))
	return &Evidence{
		Locator: "synthetic://invented-issuer-disclosure", Text: text, SHA256: hex.EncodeToString(h[:]),
		PublishedAt: fixtureTime(day), EffectiveAt: fixtureTime(day), RetrievedAt: fixtureTime(day),
	}
}

// SyntheticFixture is an invented journal; its reviewer is not an authenticated owner.
func SyntheticFixture() Journal {
	return Journal{Version: Version, Synthetic: true, Events: []Event{
		{ID: "p-active", Kind: Propose, InstrumentRef: "SYNTH-BOND-ALPHA", IssuerRef: "SYNTH-ISSUER-ALPHA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented fixture: a payment was missed.", 20), RecordedAt: fixtureTime(21), EffectiveAt: fixtureTime(20)},
		{ID: "r-active", Kind: Approve, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(22), EffectiveAt: fixtureTime(22)},
		{ID: "p-pending", Kind: Propose, InstrumentRef: "SYNTH-BOND-BETA", IssuerRef: "SYNTH-ISSUER-BETA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented fixture: covenant breach to investigate.", 23), RecordedAt: fixtureTime(24), EffectiveAt: fixtureTime(23)},
		{ID: "p-conflict-a", Kind: Propose, InstrumentRef: "SYNTH-BOND-CONFLICT", IssuerRef: "SYNTH-ISSUER-GAMMA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented fixture: mapping A and distress signal.", 25), RecordedAt: fixtureTime(26), EffectiveAt: fixtureTime(25)},
		{ID: "p-conflict-b", Kind: Propose, InstrumentRef: "SYNTH-BOND-CONFLICT", IssuerRef: "SYNTH-ISSUER-DELTA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented fixture: contradictory mapping B.", 25), RecordedAt: fixtureTime(27), EffectiveAt: fixtureTime(25)},
	}}
}

func SyntheticReport(asOf time.Time) (Report, error) {
	return SyntheticFixture().Project(asOf, []string{"SYNTH-BOND-ALPHA", "SYNTH-BOND-BETA", "SYNTH-BOND-CONFLICT", "SYNTH-BOND-UNKNOWN"})
}
