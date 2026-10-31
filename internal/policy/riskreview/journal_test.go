package riskreview

import (
	"reflect"
	"testing"
)

func stateFor(t *testing.T, j Journal, day int, instrument string) Entry {
	t.Helper()
	r, err := j.Project(fixtureTime(day), []string{instrument})
	if err != nil {
		t.Fatal(err)
	}
	if r.RecommendationAllowed || r.OrdersAllowed || !r.Synthetic || r.InputSHA256 == "" || r.ResultSHA256 == "" || len(r.Entries) != 1 {
		t.Fatalf("unsafe or incomplete report: %+v", r)
	}
	if !r.Entries[0].BuyBlocked || r.Entries[0].DecisionReady {
		t.Fatalf("synthetic status became eligible: %+v", r.Entries[0])
	}
	for _, event := range r.Events {
		if event.RecordedAt.After(r.AsOf) || event.EffectiveAt.After(r.AsOf) || (event.Evidence != nil && (event.Evidence.PublishedAt.After(r.AsOf) || event.Evidence.RetrievedAt.After(r.AsOf))) {
			t.Fatalf("future event exposed: %+v", event)
		}
	}
	return r.Entries[0]
}

func TestSyntheticPointInTimeRiskReview(t *testing.T) {
	j := SyntheticFixture()
	cases := []struct {
		name, instrument, state string
		day                     int
		active                  bool
	}{
		{"before publication", "SYNTH-BOND-ALPHA", "UNKNOWN_BLOCK", 19, false},
		{"unreviewed severe flag", "SYNTH-BOND-ALPHA", "PENDING_REVIEW_BLOCK", 21, false},
		{"human reviewed synthetic deny", "SYNTH-BOND-ALPHA", "ACTIVE_DENY", 22, true},
		{"pending second issuer", "SYNTH-BOND-BETA", "PENDING_REVIEW_BLOCK", 31, false},
		{"mapping contradiction", "SYNTH-BOND-CONFLICT", "CONFLICT_BLOCK", 31, false},
		{"unknown is not safe", "SYNTH-BOND-UNKNOWN", "UNKNOWN_BLOCK", 31, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stateFor(t, j, tc.day, tc.instrument)
			if got.State != tc.state || got.ActiveDeny != tc.active {
				t.Fatalf("got %+v, want %s active=%t", got, tc.state, tc.active)
			}
			if tc.state == "CONFLICT_BLOCK" && (len(got.IssuerRefs) != 2 || len(got.EvidenceIDs) != 2) {
				t.Fatalf("conflict lost evidence: %+v", got)
			}
		})
	}
}

func TestExpiryRevocationCorrectionAndNoLeak(t *testing.T) {
	j := SyntheticFixture()
	j.Events[0].ExpiresAt = fixtureTime(35)
	if got := stateFor(t, j, 35, "SYNTH-BOND-ALPHA"); got.State != "EXPIRED_BLOCK" || got.ActiveDeny {
		t.Fatalf("expiry: %+v", got)
	}
	j.Events = append(j.Events, Event{ID: "r-revoke", Kind: Revoke, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(33), EffectiveAt: fixtureTime(33)})
	if got := stateFor(t, j, 31, "SYNTH-BOND-ALPHA"); got.State != "ACTIVE_DENY" {
		t.Fatalf("future revocation leaked: %+v", got)
	}
	if got := stateFor(t, j, 34, "SYNTH-BOND-ALPHA"); got.State != "REVOKED_BLOCK" || got.ActiveDeny {
		t.Fatalf("revocation: %+v", got)
	}

	base := SyntheticFixture()
	base.Events = append(base.Events, Event{ID: "r-correct", Kind: Correct, TargetID: "p-conflict-b", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(32), EffectiveAt: fixtureTime(32)})
	before := stateFor(t, base, 31, "SYNTH-BOND-CONFLICT")
	if before.State != "CONFLICT_BLOCK" {
		t.Fatalf("future correction leaked: %+v", before)
	}
	after := stateFor(t, base, 33, "SYNTH-BOND-CONFLICT")
	if after.State != "PENDING_REVIEW_BLOCK" || !reflect.DeepEqual(after.IssuerRefs, []string{"SYNTH-ISSUER-GAMMA"}) {
		t.Fatalf("corrected mapping did not resolve conflict conservatively: %+v", after)
	}
	base.Events = append(base.Events, Event{ID: "p-replacement", Kind: Propose, SupersedesID: "p-conflict-b", InstrumentRef: "SYNTH-BOND-CONFLICT", IssuerRef: "SYNTH-ISSUER-GAMMA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented replacement mapping.", 33), RecordedAt: fixtureTime(34), EffectiveAt: fixtureTime(33)})
	if got := stateFor(t, base, 35, "SYNTH-BOND-CONFLICT"); got.State != "PENDING_REVIEW_BLOCK" || len(got.EvidenceIDs) != 3 {
		t.Fatalf("replacement lineage: %+v", got)
	}
	if got := stateFor(t, base, 31, "SYNTH-BOND-CONFLICT"); !reflect.DeepEqual(got, before) {
		t.Fatalf("future replacement leaked: before %+v after %+v", before, got)
	}
}

func TestCorrectionEffectiveBoundary(t *testing.T) {
	j := SyntheticFixture()
	j.Events = append(j.Events,
		Event{ID: "r-future-correct", Kind: Correct, TargetID: "p-conflict-b", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(32), EffectiveAt: fixtureTime(36)},
		Event{ID: "p-future-replacement", Kind: Propose, SupersedesID: "p-conflict-b", InstrumentRef: "SYNTH-BOND-CONFLICT", IssuerRef: "SYNTH-ISSUER-GAMMA", Signal: "SEVERE_RISK", Evidence: fixtureEvidence("Invented corrected mapping with future effect.", 33), RecordedAt: fixtureTime(34), EffectiveAt: fixtureTime(37)},
	)
	for _, tc := range []struct {
		day      int
		state    string
		evidence int
	}{
		{35, "CONFLICT_BLOCK", 2},
		{36, "PENDING_REVIEW_BLOCK", 2},
		{37, "PENDING_REVIEW_BLOCK", 3},
	} {
		got := stateFor(t, j, tc.day, "SYNTH-BOND-CONFLICT")
		if got.State != tc.state || len(got.EvidenceIDs) != tc.evidence {
			t.Fatalf("day %d: %+v", tc.day, got)
		}
	}
	j.Events[len(j.Events)-1].EffectiveAt = fixtureTime(35)
	if err := j.Validate(); err == nil {
		t.Fatal("replacement effective before correction was accepted")
	}
}

func TestVisibleLineageHashIgnoresFutureEvents(t *testing.T) {
	j := SyntheticFixture()
	r1, err := j.Project(fixtureTime(31), []string{"SYNTH-BOND-ALPHA"})
	if err != nil {
		t.Fatal(err)
	}
	j.Events = append(j.Events, Event{ID: "r-later", Kind: Revoke, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(33), EffectiveAt: fixtureTime(33)})
	r2, err := j.Project(fixtureTime(31), []string{"SYNTH-BOND-ALPHA"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r1, r2) {
		t.Fatalf("future review changed historical output or hash: %+v %+v", r1, r2)
	}
	j.Events = append(j.Events, Event{ID: "invalid-future-review", Kind: Approve, TargetID: "missing", Reviewer: "AI", ReviewerKind: "AI", RecordedAt: fixtureTime(34), EffectiveAt: fixtureTime(34)})
	r3, err := j.Project(fixtureTime(31), []string{"SYNTH-BOND-ALPHA"})
	if err != nil || !reflect.DeepEqual(r1, r3) {
		t.Fatalf("later malformed event changed historical output: %v %+v", err, r3)
	}
}

func TestFutureEffectiveRiskDoesNotLeak(t *testing.T) {
	j := SyntheticFixture()
	j.Events[0].EffectiveAt = fixtureTime(35)
	j.Events[0].Evidence.EffectiveAt = fixtureTime(35)
	j.Events[1].EffectiveAt = fixtureTime(35)
	if got := stateFor(t, j, 31, "SYNTH-BOND-ALPHA"); got.State != "UNKNOWN_BLOCK" {
		t.Fatalf("future effective risk leaked: %+v", got)
	}
	if got := stateFor(t, j, 35, "SYNTH-BOND-ALPHA"); got.State != "ACTIVE_DENY" {
		t.Fatalf("effective risk missing: %+v", got)
	}
}

func TestInvalidJournalFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Journal)
	}{
		{"tampered source", func(j *Journal) { j.Events[0].Evidence.Text = "changed" }},
		{"duplicate ID", func(j *Journal) { j.Events[1].ID = j.Events[0].ID }},
		{"review before evidence", func(j *Journal) { j.Events[1].RecordedAt = fixtureTime(20) }},
		{"unreviewed revoke", func(j *Journal) { j.Events[1].Kind = Revoke }},
		{"AI review no actor", func(j *Journal) { j.Events[1].Reviewer = "" }},
		{"AI-only reviewer", func(j *Journal) { j.Events[1].Reviewer, j.Events[1].ReviewerKind = "AI", "AI" }},
		{"unknown signal", func(j *Journal) { j.Events[0].Signal = "MAYBE" }},
		{"future retrieval", func(j *Journal) { j.Events[0].Evidence.RetrievedAt = fixtureTime(30) }},
		{"double approval", func(j *Journal) {
			j.Events = append(j.Events, Event{ID: "again", Kind: Approve, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(33), EffectiveAt: fixtureTime(33)})
		}},
		{"review after terminal", func(j *Journal) {
			j.Events = append(j.Events, Event{ID: "correction", Kind: Correct, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(33), EffectiveAt: fixtureTime(33)}, Event{ID: "later-review", Kind: Approve, TargetID: "p-active", Reviewer: "SYNTHETIC_REVIEWER", ReviewerKind: "SYNTHETIC_HUMAN", RecordedAt: fixtureTime(34), EffectiveAt: fixtureTime(34)})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			j := SyntheticFixture()
			tc.change(&j)
			if _, err := j.Project(fixtureTime(35), []string{"SYNTH-BOND-ALPHA"}); err == nil {
				t.Fatal("invalid journal was accepted")
			}
		})
	}
}
