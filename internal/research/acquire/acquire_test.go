package acquire

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func artifact() Artifact {
	return Artifact{ID: "a1", IssuerRef: "issuer-1", Source: "synthetic-official", URL: "https://reports.example.org/a.pdf", RedirectChain: []string{"https://reports.example.org/a.pdf"}, Method: DirectDocument, MediaType: "application/pdf", SHA256: ContentSHA256([]byte("synthetic report")), StorageRef: "fixture:report-1", PublishedAt: t0, EffectiveFrom: t0.Add(-24 * time.Hour), RetrievedAt: t0.Add(time.Hour), Status: "RETRIEVED", Synthetic: true}
}

func claim() Claim {
	return Claim{ID: "c1", ArtifactID: "a1", IssuerRef: "issuer-1", Kind: "rating", Value: "synthetic-A", Location: "page 2", Method: "MANUAL", Status: "UNVERIFIED", PublishedAt: t0, EffectiveFrom: t0.Add(-24 * time.Hour), RetrievedAt: t0.Add(2 * time.Hour), Synthetic: true}
}

func TestMappingReviewDecisionEnum(t *testing.T) {
	s := NewStore()
	if err := s.AddReview(MappingReview{ID: "invalid", IssuerRef: "issuer-1", TargetRef: "group-1", Relation: "GROUP", Decision: "APPROVED", ReviewedAt: t0, EffectiveFrom: t0, Synthetic: true}); err == nil {
		t.Fatal("ambiguous decision synonym accepted")
	}
	if err := s.AddReview(MappingReview{ID: "reject", IssuerRef: "issuer-1", TargetRef: "group-1", Relation: "GROUP", Decision: ReviewReject, ReviewedAt: t0, EffectiveFrom: t0, Synthetic: true}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewCannotPromoteSyntheticEvidenceToLiveApproval(t *testing.T) {
	s := NewStore()
	if err := s.AddArtifact(artifact()); err != nil {
		t.Fatal(err)
	}
	for _, relation := range []string{"GROUP", "GUARANTOR"} {
		r := MappingReview{ID: "false-live-" + relation, IssuerRef: "issuer-1", TargetRef: "target-1", Relation: relation, Decision: ReviewApprove, EvidenceIDs: []string{"a1"}, ReviewedAt: t0.Add(4 * time.Hour), EffectiveFrom: t0, Synthetic: false}
		if err := s.AddReview(r); err == nil {
			t.Fatalf("%s review promoted synthetic source", relation)
		}
		r.ID = "synthetic-" + relation
		r.Synthetic = true
		if err := s.AddReview(r); err != nil {
			t.Fatalf("synthetic review %s: %v", relation, err)
		}
	}
}

func TestAsKnownNoFuturePublicationOrRetrieval(t *testing.T) {
	s := NewStore()
	if err := s.AddArtifact(artifact()); err != nil {
		t.Fatal(err)
	}
	if err := s.AddClaim(claim()); err != nil {
		t.Fatal(err)
	}
	if err := s.AddFailure(RetrievalFailure{ID: "f1", IssuerRef: "issuer-1", Method: WebDiscovery, Code: "ROBOTS_DISALLOWED", AttemptedAt: t0.Add(3 * time.Hour), Synthetic: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReview(MappingReview{ID: "r1", IssuerRef: "issuer-1", TargetRef: "group-1", Relation: "GROUP", Decision: ReviewApprove, EvidenceIDs: []string{"a1"}, ReviewedAt: t0.Add(4 * time.Hour), EffectiveFrom: t0.Add(-24 * time.Hour), Synthetic: true}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		at                                   time.Time
		artifacts, claims, failures, reviews int
	}{
		{t0, 0, 0, 0, 0},
		{t0.Add(time.Hour), 1, 0, 0, 0},
		{t0.Add(2 * time.Hour), 1, 1, 0, 0},
		{t0.Add(3 * time.Hour), 1, 1, 1, 0},
		{t0.Add(4 * time.Hour), 1, 1, 1, 1},
	}
	for _, tc := range cases {
		got, err := s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: tc.at, EffectiveAt: t0})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Artifacts) != tc.artifacts || len(got.Claims) != tc.claims || len(got.Failures) != tc.failures || len(got.Reviews) != tc.reviews {
			t.Errorf("at %s: %+v", tc.at, got)
		}
	}
}

func TestEffectiveRangeAndCorrectionsRetained(t *testing.T) {
	s := NewStore()
	a := artifact()
	end := t0.Add(7 * 24 * time.Hour)
	a.EffectiveTo = &end
	if err := s.AddArtifact(a); err != nil {
		t.Fatal(err)
	}
	c := claim()
	c.EffectiveTo = &end
	if err := s.AddClaim(c); err != nil {
		t.Fatal(err)
	}
	c.ID = "c2"
	c.Value = "synthetic-B"
	c.PublishedAt = t0.Add(time.Hour)
	c.RetrievedAt = t0.Add(3 * time.Hour)
	if err := s.AddClaim(c); err != nil {
		t.Fatal(err)
	}
	got, err := s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: t0.Add(4 * time.Hour), EffectiveAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Claims) != 2 {
		t.Fatalf("conflict must remain visible: %+v", got.Claims)
	}
	got, err = s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: t0.Add(4 * time.Hour), EffectiveAt: end})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Claims) != 0 || len(got.Artifacts) != 0 {
		t.Fatalf("effective-to is exclusive: %+v", got)
	}
}

func TestStoreRejectsMutationAndOrphan(t *testing.T) {
	s := NewStore()
	a := artifact()
	if err := s.AddArtifact(a); err != nil {
		t.Fatal(err)
	}
	a.RedirectChain[0] = "https://evil.example/a"
	got, err := s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: t0.Add(time.Hour), EffectiveAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	if got.Artifacts[0].RedirectChain[0] != artifact().URL {
		t.Fatal("input mutation leaked")
	}
	got.Artifacts[0].RedirectChain[0] = "changed"
	if err := s.AddArtifact(artifact()); err == nil {
		t.Fatal("duplicate artifact replaced original")
	}
	c := claim()
	c.ArtifactID = "missing"
	if err := s.AddClaim(c); err == nil {
		t.Fatal("orphan claim accepted")
	}
	c = claim()
	c.Synthetic = false
	if err := s.AddClaim(c); err == nil {
		t.Fatal("synthetic mismatch accepted")
	}
	c = claim()
	if err := s.AddClaim(c); err != nil {
		t.Fatal(err)
	}
	if err := s.AddClaim(c); err == nil {
		t.Fatal("duplicate claim accepted")
	}
	end := t0.Add(24 * time.Hour)
	b := artifact()
	b.ID = "a2"
	b.EffectiveTo = &end
	if err := s.AddArtifact(b); err != nil {
		t.Fatal(err)
	}
	end = t0
	read, err := s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: t0.Add(2 * time.Hour), EffectiveAt: t0.Add(12 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Artifacts) != 2 {
		t.Fatal("caller mutated stored effective range")
	}
	for _, item := range read.Artifacts {
		if item.ID == "a2" {
			*item.EffectiveTo = t0
		}
	}
	read, err = s.AsKnown(Query{IssuerRef: "issuer-1", DecisionAt: t0.Add(2 * time.Hour), EffectiveAt: t0.Add(12 * time.Hour)})
	if err != nil || len(read.Artifacts) != 2 {
		t.Fatal("read mutation leaked into store")
	}
}

func TestFixtureBytesAndUnsafeLocator(t *testing.T) {
	s := NewStore()
	a := artifact()
	a.URL = "fixture://issuer-1/report"
	a.RedirectChain = []string{a.URL}
	a.SHA256 = ContentSHA256([]byte("fixture"))
	if err := s.AddArtifactBytes(a, []byte("wrong")); err == nil {
		t.Fatal("accepted checksum mismatch")
	}
	if err := s.AddArtifactBytes(a, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	raw, ok := s.Bytes(a.ID)
	if !ok {
		t.Fatal("missing fixture bytes")
	}
	raw[0] = 'X'
	raw, _ = s.Bytes(a.ID)
	if string(raw) != "fixture" {
		t.Fatal("bytes mutation leaked")
	}
	for _, badURL := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://user:pass@reports.example.org/a", "http://reports.example.org/a", "https://127.0.0.1/a"} {
		bad := artifact()
		bad.URL = badURL
		bad.RedirectChain = []string{badURL}
		bad.ID = badURL
		if err := s.AddArtifact(bad); err == nil {
			t.Errorf("accepted unsafe locator %q", badURL)
		}
	}
	unsafe := artifact()
	unsafe.Synthetic = false
	unsafe.ID = "live"
	if err := s.AddArtifact(unsafe); err == nil {
		t.Fatal("accepted unsupported live artifact")
	}
}

func TestMockRunnerReturnsCoverageGap(t *testing.T) {
	r := NewMockRunner()
	for _, method := range []Method{APIFeed, DirectDocument, WebDiscovery} {
		got, err := r.Acquire(context.Background(), Task{IssuerRef: "synthetic-issuer", Period: "2025", Kind: "financials", Method: method, AsOf: t0})
		if err != nil || len(got.Artifacts) != 0 || len(got.Failures) != 1 || got.Failures[0].Code != "LIVE_ACQUISITION_NOT_CONFIGURED" {
			t.Fatalf("method %s: %+v %v", method, got, err)
		}
	}
}

func TestSourcePolicyFailClosed(t *testing.T) {
	grant := SourceGrant{Host: "reports.example.org", AccessApproved: true, AutomationApproved: true, RetentionApproved: true, RedistributionApproved: true}
	policy := SourcePolicy{Grants: map[string]SourceGrant{"reports.example.org": grant}}
	resolver := func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	for _, raw := range []string{"http://reports.example.org/a", "https://user:pass@reports.example.org/a", "https://127.0.0.1/a", "https://localhost/a", "https://unapproved.example.org/a", "https://reports.example.org:8443/a", "https://reports.example.org/a?api_key=x", "https://reports.example.org/a#secret"} {
		if _, err := policy.Check(context.Background(), raw, nil, resolver); err == nil {
			t.Errorf("accepted unsafe URL %s", raw)
		}
	}
	first, err := policy.Check(context.Background(), "https://reports.example.org/a", nil, resolver)
	if err != nil || first.Host != "reports.example.org" {
		t.Fatalf("approved source: %v %+v", err, first)
	}
	if _, err := policy.Check(context.Background(), "https://unapproved.example.org/redirect", &first, resolver); err == nil {
		t.Fatal("redirect to unapproved source accepted")
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "240.0.0.1", "64:ff9b::a9fe:a9fe", "2001:db8::1"} {
		bad := func(_ context.Context, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(ip)}, nil
		}
		if _, err := policy.Check(context.Background(), "https://reports.example.org/a", nil, bad); err == nil {
			t.Errorf("accepted %s", ip)
		}
	}
	grant.RedistributionApproved = false
	policy.Grants["reports.example.org"] = grant
	if _, err := policy.Check(context.Background(), "https://reports.example.org/a", nil, resolver); err == nil || !strings.Contains(err.Error(), "unknown/disallowed") {
		t.Fatalf("unknown rights accepted: %v", err)
	}
}
