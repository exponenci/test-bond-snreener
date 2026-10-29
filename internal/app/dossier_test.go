package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
	"github.com/sigaziev/bond-screener/internal/store"
)

func issuerReader(asOf time.Time) portfolioReaderFixture {
	when := fixtureDate("2026-10-28T10:00:00Z")
	return portfolioReaderFixture{capture: store.CaptureRecord{Cycle: store.CycleSummary{RunID: "m4-capture", Mode: "mock", State: "READY", AsOf: asOf}}, facts: []store.Fact{
		fact("corp", store.Issuer, "", "issuer-corp-1", map[string]any{"issuer_ref": "issuer-corp-1", "display_name": "Hypothetical Synthetic Corp"}, when),
		fact("corp-issue", store.Instrument, "", "bond-corp-1", map[string]any{"instrument_ref": "bond-corp-1", "issuer_ref": "issuer-corp-1"}, when),
		fact("corp-group", store.IssuerGroupMembership, "", "corp-group", map[string]any{"issuer_ref": "issuer-corp-1", "group_ref": "group-corp-1", "review_state": "SYNTHETIC"}, when),
		fact("held-issue", store.Instrument, "", "bond-1", map[string]any{"instrument_ref": "bond-1", "issuer_ref": "issuer-1"}, when),
		fact("held-issuer", store.Issuer, "", "issuer-1", map[string]any{"issuer_ref": "issuer-1", "display_name": "Hypothetical Held Issuer"}, when),
		fact("unmapped-issue", store.Instrument, "", "bond-unmapped", map[string]any{"instrument_ref": "bond-unmapped", "issuer_ref": ""}, when),
		fact("qualified-issuer", store.Issuer, "", "issuer-qualified-1", map[string]any{"issuer_ref": "issuer-qualified-1", "display_name": "Hypothetical Restricted Issuer"}, when),
		fact("qualified-issue", store.Instrument, "", "bond-qualified-1", map[string]any{"instrument_ref": "bond-qualified-1", "issuer_ref": "issuer-qualified-1"}, when),
	}}
}

func TestDossierStatesAndSourceIntegrity(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	s := DossierService{Reader: issuerReader(asOf), Evidence: NewSyntheticEvidence()}
	index, err := s.Index(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Dossiers) != 4 {
		t.Fatalf("all issuers and unmapped issue needed: %+v", index.Dossiers)
	}
	corp, err := s.Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil {
		t.Fatal(err)
	}
	if corp.CoverageState != "VERIFIED_BUT_STALE_OR_CONFLICTING" || !slices.Contains(corp.Conflicts, "DEBT_TO_EBITDA_CONFLICT_OR_UNVERIFIED") || corp.RecommendationsAllowed || corp.MarketSignalState != "INSUFFICIENT_HISTORY" {
		t.Fatalf("corp dossier %+v", corp)
	}
	if corp.GroupState != "SYNTHETIC_REVIEW_ONLY" {
		t.Fatal("synthetic group review promoted to human-reviewed")
	}
	if len(corp.Ratings) != 1 || corp.Ratings[0].Value != "WITHDRAWN" {
		t.Fatal("rating withdrawal history absent")
	}
	body, artifact, err := s.Source(context.Background(), "", "issuer-corp-1", "m4-synth-corp-report-1")
	if err != nil || !strings.Contains(string(body), "HYPOTHETICAL") || artifact.SHA256 == "" {
		t.Fatalf("source: %v", err)
	}
	if _, _, err := s.Source(context.Background(), "", "issuer-1", "m4-synth-corp-report-1"); err == nil {
		t.Fatal("cross-issuer artifact exposure")
	}
	held, err := s.Dossier(context.Background(), "", "issuer-1")
	if err != nil || held.CoverageState != "NO_RETRIEVABLE_EVIDENCE" {
		t.Fatalf("held coverage %+v %v", held, err)
	}
	qualified, err := s.Dossier(context.Background(), "", "issuer-qualified-1")
	if err != nil || qualified.CoverageState != "SOURCE_DISABLED_ACCESS_RIGHTS" {
		t.Fatalf("rights coverage %+v %v", qualified, err)
	}
	unmapped, err := s.Dossier(context.Background(), "", "UNMAPPED:bond-unmapped")
	if err != nil || unmapped.CoverageState != "LEGAL_IDENTITY_UNMAPPED" {
		t.Fatalf("identity coverage %+v %v", unmapped, err)
	}
}

func TestDossierTemporalGateAndReproducibleHash(t *testing.T) {
	asOf := fixtureDate("2026-10-28T10:00:30Z")
	s := DossierService{Reader: issuerReader(asOf), Evidence: NewSyntheticEvidence()}
	a, err := s.Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Evidence.Artifacts) != 0 || a.CoverageState != "NO_RETRIEVABLE_EVIDENCE" {
		t.Fatal("later retrieval leaked into earlier capture")
	}
	s.Reader = issuerReader(asOf.Add(2 * time.Hour))
	b, err := s.Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || b.EvidenceInputSHA256 != c.EvidenceInputSHA256 || b.EvidenceInputSHA256 == a.EvidenceInputSHA256 {
		t.Fatal("evidence hash is not pinned")
	}
	s.Reader = issuerReader(asOf.Add(3 * time.Hour))
	d, err := s.Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || d.EvidenceInputSHA256 == b.EvidenceInputSHA256 {
		t.Fatal("as-of freshness policy missing from hash")
	}
}

func TestDossierMappingConflictAndRetryPreview(t *testing.T) {
	r := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	when := fixtureDate("2026-10-28T10:00:00Z")
	r.facts = append(r.facts, fact("bad-group", store.IssuerGroupMembership, "", "corp-group-2", map[string]any{"issuer_ref": "issuer-corp-1", "group_ref": "different-group", "review_state": "SYNTHETIC"}, when))
	_, err := (DossierService{Reader: r, Evidence: NewSyntheticEvidence()}).Index(context.Background(), "")
	if err == nil {
		t.Fatal("conflicting group mapping accepted")
	}
	r = issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	r.facts = append(r.facts, fact("guarantor", store.Guarantor, "", "corp-guarantor", map[string]any{"issuer_ref": "issuer-corp-1", "guarantor_ref": "synthetic-guarantor"}, when))
	for i := range r.facts {
		if r.facts[i].Kind == store.IssuerGroupMembership {
			r.facts[i].Data = []byte(`{"issuer_ref":"issuer-corp-1","group_ref":"group-corp-1","review_state":"HUMAN_REVIEWED"}`)
		}
	}
	d, err := (DossierService{Reader: r, Evidence: NewSyntheticEvidence()}).Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || d.GroupState == "HUMAN_REVIEWED" || !slices.Contains(d.Conflicts, "UNBACKED_HUMAN_REVIEW_FLAG") || d.GuarantorStates["synthetic-guarantor"] != "UNVERIFIED" || !slices.Contains(d.Gaps, "GUARANTOR_MAPPING_NOT_HUMAN_REVIEWED:synthetic-guarantor") {
		t.Fatalf("unreviewed mapping accepted: %+v %v", d, err)
	}
	if _, err := RetryPlan("", "source"); err == nil {
		t.Fatal("blank issuer accepted")
	}
	plan, err := RetryPlan("issuer-corp-1", "official-disclosure")
	if err != nil || !strings.Contains(plan, "approved adapter") {
		t.Fatalf("retry plan %q %v", plan, err)
	}
}

func TestUnverifiedPaymentClaimIsVisibleButNotConfirmed(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	evidence := NewSyntheticEvidence()
	pub := fixtureDate("2026-08-15T02:00:00Z")
	retrieved := fixtureDate("2026-10-28T10:06:00Z")
	for _, tc := range []struct{ id, value string }{{"unverified-default", "DEFAULT"}, {"unverified-current", "CURRENT"}} {
		err := evidence.AddClaim(acquire.Claim{ID: tc.id, ArtifactID: "m4-synth-corp-rating-1", IssuerRef: "issuer-corp-1", Kind: "PAYMENT_EVENT", Period: "2026-08-15", Value: tc.value, Unit: "EVENT_STATUS", Location: "line 1", Method: "SYNTHETIC_STRUCTURED", Status: "UNVERIFIED", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: retrieved, Synthetic: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := (DossierService{Reader: issuerReader(asOf), Evidence: evidence}).Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || !slices.Contains(d.Gaps, "UNVERIFIED_MATERIAL_CLAIM:unverified-default") || !slices.Contains(d.Conflicts, "MATERIAL_CLAIM_CONFLICT:PAYMENT_EVENT") || d.CoverageState != "VERIFIED_BUT_STALE_OR_CONFLICTING" {
		t.Fatalf("material claim not gated: %+v %v", d, err)
	}
}

func TestMetadataOnlyArtifactCannotSupportClaim(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	pub := fixtureDate("2026-08-15T00:00:00Z")
	retrieved := fixtureDate("2026-10-28T10:02:00Z")
	evidence := acquire.NewStore()
	artifact := acquire.Artifact{ID: "metadata-only", IssuerRef: "issuer-corp-1", Source: "synthetic-fixture", URL: "fixture://hypothetical/metadata-only", RedirectChain: []string{"fixture://hypothetical/metadata-only"}, Method: acquire.DirectDocument, MediaType: "text/plain", SHA256: acquire.ContentSHA256([]byte("not stored")), StorageRef: "fixture:missing", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: retrieved, Status: "SYNTHETIC_METADATA_ONLY", Synthetic: true}
	if err := evidence.AddArtifact(artifact); err != nil {
		t.Fatal(err)
	}
	if err := evidence.AddClaim(acquire.Claim{ID: "unsupported-debt", ArtifactID: artifact.ID, IssuerRef: artifact.IssuerRef, Kind: "FINANCIAL_DEBT", Period: "2025-07-01/2026-06-30", Value: "100000000", Unit: "RUB_KOPECKS_IFRS", Location: "line 1", Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: retrieved, Synthetic: true}); err != nil {
		t.Fatal(err)
	}
	d, err := (DossierService{Reader: issuerReader(asOf), Evidence: evidence}).Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || d.CoverageState != "NO_RETRIEVABLE_EVIDENCE" || !slices.Contains(d.Gaps, "SOURCE_BYTES_UNAVAILABLE:metadata-only") || !slices.Contains(d.Gaps, "UNRETRIEVABLE_CLAIM:unsupported-debt") {
		t.Fatalf("metadata treated as evidence: %+v %v", d, err)
	}
}

func TestGuarantorReviewConflictIndependentOfOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		r := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
		when := fixtureDate("2026-10-28T10:00:00Z")
		r.facts = append(r.facts, fact("guarantor", store.Guarantor, "", "corp-guarantor", map[string]any{"issuer_ref": "issuer-corp-1", "guarantor_ref": "synthetic-guarantor"}, when))
		evidence := NewSyntheticEvidence()
		decisions := []string{acquire.ReviewApprove, acquire.ReviewReject}
		if reverse {
			decisions[0], decisions[1] = decisions[1], decisions[0]
		}
		for i, decision := range decisions {
			review := acquire.MappingReview{ID: "test-guarantor-" + string(rune('a'+i)), IssuerRef: "issuer-corp-1", TargetRef: "synthetic-guarantor", Relation: "GUARANTOR", Decision: decision, EvidenceIDs: []string{"m4-synth-corp-report-1"}, ReviewedAt: when.Add(time.Duration(10+i) * time.Minute), EffectiveFrom: fixtureDate("2026-06-30T00:00:00Z"), Synthetic: true}
			if err := evidence.AddReview(review); err != nil {
				t.Fatal(err)
			}
		}
		d, err := (DossierService{Reader: r, Evidence: evidence}).Dossier(context.Background(), "", "issuer-corp-1")
		if err != nil || d.GuarantorStates["synthetic-guarantor"] != "CONFLICT" || !slices.Contains(d.Conflicts, "GUARANTOR_REVIEW_CONFLICT:synthetic-guarantor") {
			t.Fatalf("order %t: %+v %v", reverse, d, err)
		}
	}
}

func TestSyntheticGuarantorApprovalDoesNotPromote(t *testing.T) {
	r := issuerReader(fixtureDate("2026-10-29T00:00:00Z"))
	when := fixtureDate("2026-10-28T10:00:00Z")
	r.facts = append(r.facts, fact("guarantor", store.Guarantor, "", "corp-guarantor", map[string]any{"issuer_ref": "issuer-corp-1", "guarantor_ref": "synthetic-guarantor"}, when))
	evidence := NewSyntheticEvidence()
	if err := evidence.AddReview(acquire.MappingReview{ID: "test-guarantor-approved", IssuerRef: "issuer-corp-1", TargetRef: "synthetic-guarantor", Relation: "GUARANTOR", Decision: acquire.ReviewApprove, EvidenceIDs: []string{"m4-synth-corp-report-1"}, ReviewedAt: when.Add(10 * time.Minute), EffectiveFrom: fixtureDate("2026-06-30T00:00:00Z"), Synthetic: true}); err != nil {
		t.Fatal(err)
	}
	d, err := (DossierService{Reader: r, Evidence: evidence}).Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || d.GroupState != "SYNTHETIC_REVIEW_ONLY" || d.GuarantorStates["synthetic-guarantor"] != "SYNTHETIC_REVIEW_ONLY" || !slices.Contains(d.Gaps, "GUARANTOR_MAPPING_NOT_HUMAN_REVIEWED:synthetic-guarantor") {
		t.Fatalf("synthetic evidence promoted: %+v %v", d, err)
	}
}

func TestCrossSourcePaymentConflict(t *testing.T) {
	asOf := fixtureDate("2026-10-29T00:00:00Z")
	pub := fixtureDate("2026-08-15T02:00:00Z")
	retrieved := fixtureDate("2026-10-28T10:07:00Z")
	evidence := NewSyntheticEvidence()
	text := []byte("HYPOTHETICAL payment status source, not a real disclosure")
	a := acquire.Artifact{ID: "other-source", IssuerRef: "issuer-corp-1", Source: "different-hypothetical-source", URL: "fixture://hypothetical/other-payment", RedirectChain: []string{"fixture://hypothetical/other-payment"}, Method: acquire.APIFeed, MediaType: "text/plain", SHA256: acquire.ContentSHA256(text), StorageRef: "fixture:other-source", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: retrieved, Status: "SYNTHETIC_VERIFIED_BYTES", Synthetic: true}
	if err := evidence.AddArtifactBytes(a, text); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, artifact, value string }{{"source-one", "m4-synth-corp-rating-1", "PAID"}, {"source-two", "other-source", "MISSED"}} {
		if err := evidence.AddClaim(acquire.Claim{ID: tc.id, ArtifactID: tc.artifact, IssuerRef: "issuer-corp-1", Kind: "PAYMENT_EVENT", Period: "coupon-2026-08-15", Value: tc.value, Unit: "EVENT_STATUS", Location: "line 1", Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: pub, EffectiveFrom: pub, RetrievedAt: retrieved, Synthetic: true}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := (DossierService{Reader: issuerReader(asOf), Evidence: evidence}).Dossier(context.Background(), "", "issuer-corp-1")
	if err != nil || !slices.Contains(d.Conflicts, "MATERIAL_CLAIM_CONFLICT:PAYMENT_EVENT") {
		t.Fatalf("cross-source contradiction hidden: %+v %v", d, err)
	}
}
