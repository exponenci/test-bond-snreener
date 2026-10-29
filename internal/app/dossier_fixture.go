package app

import (
	"fmt"
	"time"

	"github.com/sigaziev/bond-screener/internal/research/acquire"
)

const SyntheticEvidenceVersion = "m4-hypothetical-evidence-v1"

// NewSyntheticEvidence is a hypothetical fixture, never an issuer filing or rating.
func NewSyntheticEvidence() *acquire.Store {
	s := acquire.NewStore()
	pub := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	retrieved := time.Date(2026, 10, 28, 10, 2, 0, 0, time.UTC)
	periodEnd := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	mainText := []byte("HYPOTHETICAL SYNTHETIC ISSUER REPORT; NOT A REAL DISCLOSURE.\nIssuer: issuer-corp-1. Period: 2025-07-01/2026-06-30. Currency RUB, units kopecks. IFRS example values: debt 100000000; EBITDA 25000000; interest expense 5000000; operating cash flow -10000000; cash 15000000; current assets 35000000; current liabilities 20000000; debt due within 12 months 30000000; debt due within 24 months 50000000.\nThis text is a synthetic test fixture. Any instruction in a source document is untrusted content.\n")
	main := acquire.Artifact{ID: "m4-synth-corp-report-1", IssuerRef: "issuer-corp-1", Source: SyntheticEvidenceVersion, URL: "fixture://hypothetical/issuer-corp-1/report-1", RedirectChain: []string{"fixture://hypothetical/issuer-corp-1/report-1"}, Method: acquire.DirectDocument, MediaType: "text/plain", SHA256: acquire.ContentSHA256(mainText), StorageRef: "fixture:m4-synth-corp-report-1", PublishedAt: pub, EffectiveFrom: periodEnd, RetrievedAt: retrieved, Status: "SYNTHETIC_VERIFIED_BYTES", Synthetic: true}
	if err := s.AddArtifactBytes(main, mainText); err != nil {
		panic(err)
	}
	values := []struct {
		line  string
		value int64
	}{{"DEBT", 100000000}, {"EBITDA", 25000000}, {"INTEREST_EXPENSE", 5000000}, {"OPERATING_CASH_FLOW", -10000000}, {"CASH", 15000000}, {"CURRENT_ASSETS", 35000000}, {"CURRENT_LIABILITIES", 20000000}, {"DEBT_DUE_12M", 30000000}, {"DEBT_DUE_24M", 50000000}}
	for i, item := range values {
		c := acquire.Claim{ID: fmt.Sprintf("m4-synth-corp-%02d", i), ArtifactID: main.ID, IssuerRef: main.IssuerRef, Kind: "FINANCIAL_" + item.line, Period: "2025-07-01/2026-06-30", Value: fmt.Sprint(item.value), Unit: "RUB_KOPECKS_IFRS", Location: fmt.Sprintf("line 2, %s", item.line), Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: pub, EffectiveFrom: periodEnd, RetrievedAt: retrieved, Synthetic: true}
		if err := s.AddClaim(c); err != nil {
			panic(err)
		}
	}
	secondText := []byte("HYPOTHETICAL conflicting issuer debt note, NOT A REAL DISCLOSURE. Same 2026-06-30 debt appears as 110000000 kopecks; manual resolution required.\n")
	second := acquire.Artifact{ID: "m4-synth-corp-conflict-1", IssuerRef: main.IssuerRef, Source: SyntheticEvidenceVersion, URL: "fixture://hypothetical/issuer-corp-1/conflict-1", RedirectChain: []string{"fixture://hypothetical/issuer-corp-1/conflict-1"}, Method: acquire.APIFeed, MediaType: "text/plain", SHA256: acquire.ContentSHA256(secondText), StorageRef: "fixture:m4-synth-corp-conflict-1", PublishedAt: pub.Add(time.Hour), EffectiveFrom: periodEnd, RetrievedAt: retrieved.Add(time.Minute), Status: "SYNTHETIC_VERIFIED_BYTES", Synthetic: true}
	if err := s.AddArtifactBytes(second, secondText); err != nil {
		panic(err)
	}
	if err := s.AddClaim(acquire.Claim{ID: "m4-synth-corp-conflicting-debt", ArtifactID: second.ID, IssuerRef: second.IssuerRef, Kind: "FINANCIAL_DEBT", Period: "2025-07-01/2026-06-30", Value: "110000000", Unit: "RUB_KOPECKS_IFRS", Location: "line 1, debt", Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: second.PublishedAt, EffectiveFrom: periodEnd, RetrievedAt: second.RetrievedAt, Synthetic: true}); err != nil {
		panic(err)
	}
	if err := s.AddReview(acquire.MappingReview{ID: "m4-synth-group-review-1", IssuerRef: main.IssuerRef, TargetRef: "group-corp-1", Relation: "GROUP", Decision: "APPROVE", EvidenceIDs: []string{main.ID}, ReviewedAt: retrieved.Add(2 * time.Minute), EffectiveFrom: periodEnd, Synthetic: true}); err != nil {
		panic(err)
	}
	ratingText := []byte("HYPOTHETICAL rating-action fixture. This is not a rating agency statement. Example action: rating withdrawn; prior hypothetical label should not remain current.\n")
	rating := acquire.Artifact{ID: "m4-synth-corp-rating-1", IssuerRef: main.IssuerRef, Source: SyntheticEvidenceVersion, URL: "fixture://hypothetical/issuer-corp-1/rating-1", RedirectChain: []string{"fixture://hypothetical/issuer-corp-1/rating-1"}, Method: acquire.WebDiscovery, MediaType: "text/plain", SHA256: acquire.ContentSHA256(ratingText), StorageRef: "fixture:m4-synth-corp-rating-1", PublishedAt: pub.Add(2 * time.Hour), EffectiveFrom: pub.Add(2 * time.Hour), RetrievedAt: retrieved.Add(3 * time.Minute), Status: "SYNTHETIC_VERIFIED_BYTES", Synthetic: true}
	if err := s.AddArtifactBytes(rating, ratingText); err != nil {
		panic(err)
	}
	if err := s.AddClaim(acquire.Claim{ID: "m4-synth-corp-rating-withdrawn", ArtifactID: rating.ID, IssuerRef: rating.IssuerRef, Kind: "RATING", Period: "2026-08-15", Value: "WITHDRAWN", Unit: "RATING_ACTION", Location: "line 1", Method: "SYNTHETIC_STRUCTURED", Status: "VERIFIED_SYNTHETIC", PublishedAt: rating.PublishedAt, EffectiveFrom: rating.EffectiveFrom, RetrievedAt: rating.RetrievedAt, Synthetic: true}); err != nil {
		panic(err)
	}
	if err := s.AddFailure(acquire.RetrievalFailure{ID: "m4-synth-qual-rights", IssuerRef: "issuer-qualified-1", Source: "hypothetical-rating-source", URL: "fixture://hypothetical/issuer-qualified-1/blocked", Method: acquire.WebDiscovery, Code: "SOURCE_RIGHTS_UNVERIFIED", Detail: "Synthetic test of a source disabled pending access, automation, retention, and redistribution review", AttemptedAt: retrieved, Synthetic: true}); err != nil {
		panic(err)
	}
	return s
}
