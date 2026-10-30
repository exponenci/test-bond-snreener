package journal

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return epoch.AddDate(0, 0, n) }

func scope(host string) Scope {
	return Scope{Source: "issuer-site", Host: host, Method: acquire.DirectDocument, IssuerRef: "SYNTH-ISSUER", Period: "2026-Q1", Purpose: "credit-review"}
}

func policyEvidence(raw string) PolicyEvidence {
	b := []byte(raw)
	return PolicyEvidence{Ref: "synthetic-policy", SHA256: digest(b), PublishedAt: day(0), RetrievedAt: day(1), Bytes: b}
}

func grant(id, host string) Grant {
	return Grant{ID: id, Scope: scope(host), Rights: Rights{true, true, true, true}, Terms: policyEvidence("terms: allowed"), Robots: policyEvidence("robots: allowed"), ReviewedAt: day(2), ValidFrom: day(2), ExpiresAt: day(30), Synthetic: true}
}

func query(n int) Query { return Query{IssuerRef: "SYNTH-ISSUER", AsOf: day(n), EffectiveAt: day(n)} }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func report(t *testing.T, j *Journal, n int) Report {
	t.Helper()
	r, e := j.AsKnown(query(n))
	must(t, e)
	return r
}
func hasGap(r Report, code string) bool {
	for _, g := range r.Gaps {
		if g == code {
			return true
		}
	}
	return false
}

func complete(t *testing.T) *Journal {
	t.Helper()
	j := New()
	must(t, j.AddGrant(grant("g1", "example.org")))
	must(t, j.AddTask(Task{ID: "t1", Scope: scope("example.org"), PlannedAt: day(3), Synthetic: true}))
	raw := []byte("revenue=100")
	must(t, j.AddArtifact(Artifact{ID: "a1", TaskID: "t1", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(3), EffectiveFrom: day(3), RetrievedAt: day(4), Synthetic: true}, raw))
	must(t, j.AddAttempt(Attempt{ID: "s1", TaskID: "t1", Outcome: Found, ArtifactID: "a1", At: day(4), Synthetic: true}))
	must(t, j.AddClaim(Claim{ID: "c1", ArtifactID: "a1", Kind: "revenue", Period: "2026-Q1", Value: "100", Unit: "RUB", Location: "byte:8-11", ByteStart: 8, ByteEnd: 11, PublishedAt: day(3), EffectiveFrom: day(3), RetrievedAt: day(4), Synthetic: true}))
	must(t, j.AddReview(Review{ID: "r1", ClaimID: "c1", Decision: Accept, ReviewedAt: day(5), ReasonCode: "synthetic-check", Synthetic: true}))
	return j
}

func TestAsKnownAndReplay(t *testing.T) {
	j := complete(t)
	before := report(t, j, 4)
	if !hasGap(before, "CLAIM_REVIEW_MISSING_OR_AMBIGUOUS") || before.DecisionReady {
		t.Fatalf("premature review: %+v", before)
	}
	after := report(t, j, 5)
	if after.State != "SYNTHETIC_EVIDENCE_PROJECTED" || after.DecisionReady || len(after.Selected) != 1 || after.Selected[0].Claim.Value != "100" {
		t.Fatalf("projection: %+v", after)
	}
	if after.Digest != report(t, j, 5).Digest {
		t.Fatal("nondeterministic replay")
	}
	newReview := Review{ID: "r-future", ClaimID: "c1", Decision: Reject, ReviewedAt: day(8), ReasonCode: "synthetic-late", Synthetic: true}
	must(t, j.AddReview(newReview))
	if after.Digest != report(t, j, 5).Digest {
		t.Fatal("future review contaminated earlier as-of")
	}
	if !hasGap(report(t, j, 8), "CLAIM_REVIEW_MISSING_OR_AMBIGUOUS") {
		t.Fatal("ambiguous review not blocked")
	}
	if !strings.Contains(fmt.Sprintf("%v", j), "REDACTED") || !strings.Contains(fmt.Sprintf("%v", after), "REDACTED") {
		t.Fatal("log rendering not redacted")
	}
}

func TestGrantDeniesWrongExpiredRevokedRedirectAndUnknownRights(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *Journal)
	}{
		{"expired", func(t *testing.T, j *Journal) { j.grants[0].ExpiresAt = day(5) }},
		{"wrong-purpose", func(t *testing.T, j *Journal) { j.grants[0].Scope.Purpose = "other" }},
		{"unknown-right", func(t *testing.T, j *Journal) { j.grants[0].Rights.Retention = false }},
		{"revoked", func(t *testing.T, j *Journal) {
			must(t, j.Revoke(Revocation{ID: "rv1", GrantID: "g1", ReviewedAt: day(6), EffectiveAt: day(6), ReasonCode: "withdrawn", Synthetic: true}))
		}},
		{"redirect", func(t *testing.T, j *Journal) {
			j.artifacts[0].RouteHosts = append(j.artifacts[0].RouteHosts, "other.org")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := complete(t)
			tc.change(t, j)
			r := report(t, j, 7)
			if r.State != "BLOCKED" || r.DecisionReady || len(r.Gaps) == 0 {
				t.Fatalf("rights not blocked: %+v", r)
			}
		})
	}
	// An exact redirect grant restores only the synthetic projection, not live access.
	j := complete(t)
	j.artifacts[0].RouteHosts = append(j.artifacts[0].RouteHosts, "other.org")
	must(t, j.AddGrant(grant("g2", "other.org")))
	if r := report(t, j, 7); r.State != "SYNTHETIC_EVIDENCE_PROJECTED" {
		t.Fatalf("exact redirect grant: %+v", r)
	}
}

func TestRedirectRightsRequiredAtEveryFoundAttempt(t *testing.T) {
	prepare := func(t *testing.T) *Journal {
		t.Helper()
		j := complete(t)
		j.artifacts[0].RouteHosts = append(j.artifacts[0].RouteHosts, "redirect.org")
		must(t, j.AddGrant(grant("redirect-before", "redirect.org")))
		must(t, j.Revoke(Revocation{ID: "revoke-redirect", GrantID: "redirect-before", ReviewedAt: day(5), EffectiveAt: day(5), ReasonCode: "withdrawn", Synthetic: true}))
		later := grant("redirect-after", "redirect.org")
		later.ReviewedAt = day(7)
		later.ValidFrom = day(7)
		must(t, j.AddGrant(later))
		return j
	}
	t.Run("latest-found", func(t *testing.T) {
		j := prepare(t)
		must(t, j.AddAttempt(Attempt{ID: "s2", TaskID: "t1", Outcome: Found, ArtifactID: "a1", At: day(6), Synthetic: true}))
		r := report(t, j, 8)
		if !hasGap(r, "ARTIFACT_OR_RIGHTS_MISSING") || r.State != "BLOCKED" {
			t.Fatalf("revoked interval accepted for latest FOUND: %+v", r)
		}
	})
	t.Run("retained-found", func(t *testing.T) {
		j := prepare(t)
		j.attempts[0].At = day(6)
		raw := []byte("assets=200")
		must(t, j.AddArtifact(Artifact{ID: "a2", TaskID: "t1", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(5), EffectiveFrom: day(5), RetrievedAt: day(6), Synthetic: true}, raw))
		must(t, j.AddAttempt(Attempt{ID: "s2", TaskID: "t1", Outcome: Found, ArtifactID: "a2", At: day(7), Synthetic: true}))
		must(t, j.AddClaim(Claim{ID: "c2", ArtifactID: "a2", Kind: "assets", Period: "2026-Q1", Value: "200", Unit: "RUB", Location: "byte:7-10", ByteStart: 7, ByteEnd: 10, PublishedAt: day(5), EffectiveFrom: day(5), RetrievedAt: day(6), Synthetic: true}))
		must(t, j.AddReview(Review{ID: "r2", ClaimID: "c2", Decision: Accept, ReviewedAt: day(7), ReasonCode: "synthetic-check", Synthetic: true}))
		r := report(t, j, 8)
		if !hasGap(r, "ARTIFACT_OR_RIGHTS_MISSING") || r.State != "BLOCKED" {
			t.Fatalf("revoked interval accepted for retained FOUND: %+v", r)
		}
	})
}

func TestPolicyAndArtifactBytesAreCopiedAndVerified(t *testing.T) {
	j := New()
	g := grant("g1", "example.org")
	must(t, j.AddGrant(g))
	g.Terms.Bytes[0] = 'X'
	if _, e := j.AsKnown(query(5)); e != nil {
		t.Fatal(e)
	}
	j.grants[0].Terms.Bytes[0] = 'X'
	if _, e := j.AsKnown(query(5)); e == nil {
		t.Fatal("tampered policy bytes accepted")
	}
	j = complete(t)
	j.artifacts[0].raw[0] = 'X'
	if _, e := j.AsKnown(query(5)); e == nil {
		t.Fatal("tampered artifact bytes accepted")
	}
	j = complete(t)
	j.claims[0].Value = "999"
	if _, e := j.AsKnown(query(5)); e == nil {
		t.Fatal("tampered claim anchor accepted")
	}
	j = New()
	must(t, j.AddTask(Task{ID: "t", Scope: scope("example.org"), PlannedAt: day(3), Synthetic: true}))
	raw := bytes.Repeat([]byte("x"), maxArtifactBytes+1)
	if e := j.AddArtifact(Artifact{ID: "a", TaskID: "t", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(3), EffectiveFrom: day(3), RetrievedAt: day(4), Synthetic: true}, raw); e == nil {
		t.Fatal("oversized artifact accepted")
	}
	j = New()
	g = grant("oversized", "example.org")
	g.Terms = policyEvidence(string(bytes.Repeat([]byte("x"), maxPolicyBytes+1)))
	if err := j.AddGrant(g); err == nil {
		t.Fatal("oversized policy evidence accepted")
	}
}

func TestFoundWithoutClaimIsCoverageGap(t *testing.T) {
	j := New()
	must(t, j.AddGrant(grant("g1", "example.org")))
	must(t, j.AddTask(Task{ID: "t1", Scope: scope("example.org"), PlannedAt: day(3), Synthetic: true}))
	raw := []byte("unparsed source")
	must(t, j.AddArtifact(Artifact{ID: "a1", TaskID: "t1", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(3), EffectiveFrom: day(3), RetrievedAt: day(4), Synthetic: true}, raw))
	must(t, j.AddAttempt(Attempt{ID: "s1", TaskID: "t1", Outcome: Found, ArtifactID: "a1", At: day(4), Synthetic: true}))
	r := report(t, j, 5)
	if !hasGap(r, "FOUND_ARTIFACT_WITHOUT_CLAIM") || !hasGap(r, "NO_SELECTED_VERIFIED_CLAIM") {
		t.Fatalf("empty found document not blocked: %+v", r)
	}
}

func TestSearchOutcomesAreExplicit(t *testing.T) {
	for _, outcome := range []string{Unsearched, Denied, Failed, NoResult} {
		t.Run(outcome, func(t *testing.T) {
			j := New()
			must(t, j.AddGrant(grant("g1", "example.org")))
			must(t, j.AddTask(Task{ID: "t1", Scope: scope("example.org"), PlannedAt: day(3), Synthetic: true}))
			if outcome != Unsearched {
				must(t, j.AddAttempt(Attempt{ID: "s1", TaskID: "t1", Outcome: outcome, ReasonCode: "synthetic-result", At: day(4), Synthetic: true}))
			}
			r := report(t, j, 5)
			if len(r.Search) != 1 || r.Search[0].Outcome != outcome || len(r.Gaps) == 0 || r.DecisionReady {
				t.Fatalf("missing gap: %+v", r)
			}
		})
	}
}

func TestChronologyAndLateFailure(t *testing.T) {
	j := New()
	must(t, j.AddGrant(grant("g1", "example.org")))
	must(t, j.AddTask(Task{ID: "t1", Scope: scope("example.org"), PlannedAt: day(3), Synthetic: true}))
	if err := j.AddAttempt(Attempt{ID: "too-early", TaskID: "t1", Outcome: Failed, At: day(2), ReasonCode: "early", Synthetic: true}); err == nil {
		t.Fatal("attempt before planning accepted")
	}
	raw := []byte("revenue=100")
	if err := j.AddArtifact(Artifact{ID: "too-early", TaskID: "t1", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(1), EffectiveFrom: day(1), RetrievedAt: day(2), Synthetic: true}, raw); err == nil {
		t.Fatal("artifact before planning accepted")
	}
	j = complete(t)
	must(t, j.AddAttempt(Attempt{ID: "late-failure", TaskID: "t1", Outcome: Failed, ReasonCode: "timeout", At: day(6), Synthetic: true}))
	r := report(t, j, 6)
	if !hasGap(r, "FAILED_SEARCH") || r.State != "BLOCKED" || r.DecisionReady {
		t.Fatalf("late failure not blocking: %+v", r)
	}
	j = complete(t)
	j.reviews[0].Decision = Reject
	r = report(t, j, 6)
	if !hasGap(r, "NO_SELECTED_VERIFIED_CLAIM") || r.State != "BLOCKED" {
		t.Fatalf("all rejected not blocking: %+v", r)
	}
}

func addCorrection(t *testing.T, j *Journal, id, value, corrects string, reviewDay int) {
	t.Helper()
	raw := []byte("revenue=" + value)
	aid := "a" + id
	cid := "c" + id
	must(t, j.AddArtifact(Artifact{ID: aid, TaskID: "t1", Scope: scope("example.org"), RouteHosts: []string{"example.org"}, SHA256: digest(raw), PublishedAt: day(5), EffectiveFrom: day(3), RetrievedAt: day(6), Synthetic: true}, raw))
	must(t, j.AddAttempt(Attempt{ID: "s" + id, TaskID: "t1", Outcome: Found, ArtifactID: aid, At: day(6), Synthetic: true}))
	must(t, j.AddClaim(Claim{ID: cid, ArtifactID: aid, Kind: "revenue", Period: "2026-Q1", Value: value, Unit: "RUB", Location: fmt.Sprintf("byte:8-%d", 8+len(value)), ByteStart: 8, ByteEnd: 8 + len(value), PublishedAt: day(5), EffectiveFrom: day(3), RetrievedAt: day(6), Synthetic: true}))
	must(t, j.AddReview(Review{ID: "r" + id, ClaimID: cid, Corrects: corrects, Decision: Accept, ReviewedAt: day(reviewDay), ReasonCode: "synthetic-correction", Synthetic: true}))
}

func TestCorrectionTimelineConflictAndFork(t *testing.T) {
	j := complete(t)
	addCorrection(t, j, "2", "200", "c1", 7)
	if r := report(t, j, 5); len(r.Selected) != 1 || r.Selected[0].Claim.ID != "c1" {
		t.Fatalf("future correction leaked: %+v", r)
	}
	r := report(t, j, 7)
	if r.State != "SYNTHETIC_EVIDENCE_PROJECTED" || len(r.Selected) != 1 || r.Selected[0].Claim.ID != "c2" || len(r.Selected[0].Chain) != 2 {
		t.Fatalf("correction not selected: %+v", r)
	}
	addCorrection(t, j, "3", "300", "c1", 8)
	if r := report(t, j, 8); !hasGap(r, "FORKED_CORRECTION_CHAIN") || r.DecisionReady {
		t.Fatalf("fork not blocked: %+v", r)
	}
	j = complete(t)
	addCorrection(t, j, "2", "200", "missing", 7)
	if r := report(t, j, 7); !hasGap(r, "INVALID_CORRECTION_CHAIN") {
		t.Fatalf("orphan not blocked: %+v", r)
	}
	j = complete(t)
	addCorrection(t, j, "2", "200", "", 7)
	if r := report(t, j, 7); !hasGap(r, "CONFLICTING_CLAIMS") {
		t.Fatalf("unlinked conflict not blocked: %+v", r)
	}
}
